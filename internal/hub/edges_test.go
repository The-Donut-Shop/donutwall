package hub

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"math/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"
	"unsafe"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// slowDisk needs a moment for every file, like a real one.
type slowDisk struct{ fs.FS }

func (s slowDisk) Open(name string) (fs.File, error) {
	time.Sleep(time.Millisecond)
	return s.FS.Open(name)
}

// The hub happens to start just before a full second. Looking for edited files must not cost a second of the graphs every time.
func TestNoSecondIsLostWhileThePageIsChecked(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		h := testHub(t, dir)
		h.page = slowDisk{h.page}
		time.Sleep(998 * time.Millisecond)
		ctx, stop := context.WithTimeout(t.Context(), time.Minute)
		defer stop()
		go h.run(ctx)
		_, next := h.watch(t)
		time.Sleep(time.Minute + time.Second)
		seconds := 0
		for e := next(); e.Name != ""; e = next() {
			seconds++
		}
		if seconds != 60 {
			t.Errorf("the page got %d of 60 seconds", seconds)
		}
	})
}

// Started twice in a row, or stopped at once: the last 15 minutes are still on the disk and must not be replaced by nothing.
func TestStoppedInTheFirstSecond(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	h.live(0, 600)
	h.save(at(600))
	for i := range 2 {
		h = testHub(t, dir)
		h.load(at(602 + i))
		h.save(at(602 + i))
	}
	if n := drawn(h.nodes["nas"].recent["cpu"]); n != 600 {
		t.Errorf("%d of 600 seconds are left", n)
	}
}

// spy remembers what was opened.
type spy struct {
	fs.FS
	opened *[]string
}

func (s spy) Open(name string) (fs.File, error) {
	*s.opened = append(*s.opened, name)
	return s.FS.Open(name)
}

// hub.json may lie in a large folder, like the home folder. That one must not be searched from top to bottom every five seconds.
func TestOnlyOwnFilesAreLookedFor(t *testing.T) {
	var opened []string
	own := spy{fstest.MapFS{"hub.json": {}, "custom.css": {}, "panels/mine.js": {}, "panels/old/a.js": {}, "photos/2020/a.jpg": {}}, &opened}
	cfg, _ := parseConfig([]byte(`{"ping":[]}`))
	if _, err := newHub(cfg, "0123456789abcdef", t.TempDir(), overlay{own, fstest.MapFS{"index.html": {}}}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(opened, " "); strings.Contains(got, "photos") || !strings.Contains(got, "custom.css") || !strings.Contains(got, "panels/mine.js") {
		t.Errorf("opened: %s", got)
	}
}

// The day on which summer time ends has 25 hours. A restart in the night after it must still find the file of that day.
func TestRestartAfterTheEndOfSummerTime(t *testing.T) {
	const config = `{"tz":"Europe/Berlin","ping":[],"machines":[{"id":"nas"}]}`
	berlin, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2026, 10, 26, 1, 30, 0, 0, berlin) // 00:30 UTC
	dir := t.TempDir()
	h := hubWith(t, dir, config)
	for i := range 121 {
		h.feed("nas", message(5, 1), now.Add(time.Duration(i-7200)*time.Second))
		h.tick(now.Add(time.Duration(i-7200) * time.Second))
	}
	h.flush()
	h = hubWith(t, dir, config)
	h.load(now)
	if n := drawn(h.nodes["nas"].day["cpu"]); n != 2 {
		t.Errorf("%d of 2 minutes are there", n)
	}
}

// The computer slept over midnight (a laptop, or Docker Desktop on one). Go's second clock, the one for durations, stood still meanwhile.
func TestTheServerSleptOverMidnight(t *testing.T) {
	h := testHub(t, t.TempDir())
	y, m, d := time.Now().In(h.tz).Date()
	midnight := time.Until(time.Date(y, m, d+1, 0, 0, 0, 0, h.tz))
	evening, morning := time.Now().Add(midnight-time.Hour), time.Now().Add(midnight+7*time.Hour)
	(*struct {
		wall uint64
		ext  int64 // the second clock
	})(unsafe.Pointer(&morning)).ext -= int64(8*time.Hour - 2*time.Second)
	h.feed("nas", steady("nas", 1*GB), evening)
	h.feed("nas", steady("nas", 9*GB), morning)
	if got := h.nodes["nas"].rxDay / GB; got != 7 && got != 6 {
		t.Errorf("8 GB came in 8 hours, 7 of them today, but the wall says %d GB", got)
	}
}

// A folder may be called "wall [old]". Its files have to be deleted after two weeks too.
func TestOldFilesInAFolderWithBrackets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wall [old]")
	os.Mkdir(dir, 0o755)
	h := testHub(t, dir)
	h.tick(at(0))
	os.WriteFile(h.file("minutes-2020-01-01.jsonl"), nil, 0o644)
	h.save(at(0))
	if _, err := os.Stat(h.file("minutes-2020-01-01.jsonl")); err == nil {
		t.Error("old files stay for ever")
	}
}

// The clock is corrected while everything runs. What the machines have just said must not be replaced by what they said before the restart.
func TestAClockCorrectionKeepsTheNewestMessages(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	h.live(0, 61)
	h.save(at(60))
	h = testHub(t, dir)
	const ahead = 330 * 60
	h.load(at(ahead))
	h.live(ahead, ahead+5)
	h.live(600, 601)
	if s := h.state(at(600)); !s.M["nas"].Online || *s.M["nas"].CPU != 10 || len(s.Alerts) != 0 {
		t.Errorf("online %v, cpu %v, alerts %v", s.M["nas"].Online, *s.M["nas"].CPU, levels(s.Alerts))
	}
}

// First the new panel is named in hub.json, then its file is written. The wall has to notice the second step too.
func TestAPanelThatIsAddedLater(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "panels"), 0o755)
	os.WriteFile(filepath.Join(dir, "hub.json"), []byte(`{"title":"My Lab","ping":[],"panels":[["load"]]}`), 0o644)
	output, _ := os.Create(filepath.Join(dir, "output"))
	hub := exec.Command(os.Args[0], "hub", "-config", filepath.Join(dir, "hub.json"), "-data", dir, "-listen", "127.0.0.1:0")
	hub.Stdout, hub.Stderr = output, output
	if err := hub.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { hub.Process.Kill(); hub.Wait(); output.Close() }()
	wait := func(text string, limit time.Duration) {
		t.Helper()
		for end := time.Now().Add(limit); ; time.Sleep(20 * time.Millisecond) {
			said, _ := os.ReadFile(output.Name())
			if strings.Contains(string(said), text) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("no %q:\n%s", text, said)
			}
		}
	}
	wait(`there is no panel "load"`, 5*time.Second)
	os.WriteFile(filepath.Join(dir, "panels", "load.js"), []byte("x"), 0o644)
	t.Parallel() // the hub looks only every five seconds, and the other tests need not wait for that
	wait("starting again", 8*time.Second)
}

// Two machines with one id that report only every 20 seconds are as wrong as two fast ones.
func TestSlowTwins(t *testing.T) {
	for _, every := range []int{1, 5, 20, 60} {
		h := testHub(t, t.TempDir())
		warned := false
		for s := range 600 {
			for i, run := range []string{"first", "second"} {
				if s%every == i*every/2 {
					m := from(run, wire.Int(1000+s))
					m.Every = float64(every)
					h.accept(h.nodes["nas"], m, at(s).Add(time.Duration(i)*time.Millisecond))
				}
			}
			warned = warned || strings.Contains(fmt.Sprint(levels(h.alerts(at(s).Add(500*time.Millisecond)))), "Two machines")
		}
		if !warned {
			t.Errorf("every %d s: nobody says that two machines have the same id", every)
		}
	}
}

// Glass fibre answers in 3 ms, a line over the telephone in 25, a satellite in 600: the histogram must show a hill for each
// of them and not a single bar at the edge, and its scale must not jump to and fro.
func TestPingsOfEveryKindOfLine(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for ms, want := range map[float64]float64{3: .25, 8.5: .25, 14: .5, 25: 1, 70: 2.5, 150: 5, 300: 10, 620: 25, 850: 25} {
		h := testHub(t, t.TempDir())
		scale, changes := 0.0, 0
		for i := range 3600 {
			h.wan.record(ms*(.9+.2*r.Float64()), .5)
			if i%60 == 59 {
				if s := h.wan.histogram().BinMs; s != scale {
					scale = s
					changes++
				}
			}
		}
		got := h.wan.histogram()
		used := 0
		for _, n := range got.Counts {
			if n > 0 {
				used++
			}
		}
		if got.BinMs != want || used < 4 && ms > 3 || got.Counts[histBins-1] > 200 || changes > 1 {
			t.Errorf("%v ms: bars of %v ms (want %v), %d of them used, %d at the edge, %d changes of the scale", ms, got.BinMs, want, used, got.Counts[histBins-1], changes)
		}
	}
}

// A collector that reports only now and then is started again. That is no second machine with the same id.
func TestARestartOfASlowCollector(t *testing.T) {
	for _, every := range []int{1, 2, 5, 20, 60} {
		for pause := range every { // seconds between the last message of the old one and the first one of the new one
			h := testHub(t, t.TempDir())
			say := func(run string, s int) {
				m := from(run, 1)
				m.Every = float64(every)
				h.accept(h.nodes["nas"], m, at(s))
			}
			say("before", 0)
			for s := 1; s < 7*every; s++ {
				if s > pause && (s-pause-1)%every == 0 {
					say("after", s)
				}
				if got := levels(h.alerts(at(s))); len(got) > 0 {
					t.Fatalf("every %d s, a pause of %d s: after %d s the wall says %v", every, pause+1, s, got)
				}
			}
			if h.nodes["nas"].m.Run != "after" {
				t.Errorf("every %d s, a pause of %d s: the new one is never let in", every, pause+1)
			}
		}
	}
}

// post is a network that hands out what the test has put into it.
type post struct {
	net.PacketConn
	in  [][]byte
	end error
}

func (p *post) SetDeadline(time.Time) error               { return nil }
func (p *post) WriteTo(b []byte, _ net.Addr) (int, error) { return len(b), nil }
func (p *post) ReadFrom(b []byte) (int, net.Addr, error) {
	if len(p.in) == 0 {
		return 0, nil, p.end
	}
	n := copy(b, p.in[0])
	p.in = p.in[1:]
	return n, nil, nil
}

// The answer to an earlier ping can come while the hub waits for the next one. Taken for that it would look very fast.
func TestLateAnswers(t *testing.T) {
	answer := func(kind icmp.Type, seq int) []byte {
		b, _ := (&icmp.Message{Type: kind, Body: &icmp.Echo{Seq: seq}}).Marshal(nil)
		return b
	}
	late, right, other := answer(ipv4.ICMPTypeEchoReply, 4), answer(ipv4.ICMPTypeEchoReply, 5), answer(ipv4.ICMPTypeEcho, 5)
	broken := errors.New("network is unreachable")
	for _, c := range []struct {
		name     string
		net      post
		answered bool
		err      error
	}{
		{"at once", post{in: [][]byte{right}}, true, nil},
		{"after other things", post{in: [][]byte{late, other, {1, 2}, right}}, true, nil},
		{"only a late one", post{in: [][]byte{late}, end: os.ErrDeadlineExceeded}, false, nil},
		{"the network is gone", post{end: broken}, false, broken},
	} {
		ms, err := ping(&c.net, nil, 5)
		if !math.IsNaN(ms) != c.answered || !errors.Is(err, c.err) || len(c.net.in) > 0 {
			t.Errorf("%s: got %v ms, %v, and %d messages are left", c.name, ms, err, len(c.net.in))
		}
	}
}
