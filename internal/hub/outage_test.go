package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// Outages, wrong clocks and restarts: each of these went wrong in the first version.

const GB = 1_000_000_000

func steady(id string, total wire.Int) wire.Machine {
	cpu := 10.0
	return wire.Machine{ID: id, CPU: &cpu, Uptime: 1e6, Mem: wire.Mem{Used: 25, Cached: 25, Total: 100}, Net: &wire.Net{Rx: 1, RxTot: total, TxTot: total}}
}

// The hub (or Web Server alone) dies without a clean stop. Media Box keeps sending 10 MB/s all the time.
func TestCrashDoesNotCountTrafficTwice(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	t0 := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC) // 11:30 in India
	const rate = 10_000_000
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }
	for i := 0; i < 595; i++ {
		h.feed("nas", steady("nas", 1+wire.Int(i)*rate), at(i))
		h.tick(at(i))
		h.flush()
		if i == 300 { // the save that comes every five minutes
			h.save(at(i))
		}
	}
	// killed here (595 s in), back 5 s later
	h2 := testHub(t, dir)
	h2.load(at(600))
	h2.feed("nas", steady("nas", wire.Int(1+600*rate)), at(600))
	got, want := h2.nodes["nas"].rxDay, int64(600*rate)
	t.Logf("moved in reality %.2f GB, wall says %.2f GB", float64(want)/GB, float64(got)/GB)
	if math.Abs(float64(got-want)) > 0.02*float64(want) {
		t.Errorf("day total is off by %+.2f GB", float64(got-want)/GB)
	}
}

// A laptop had 200 GB by cable and 5 GB by wireless. Its collector counts across both, but only until it is started again.
// That is no reboot, after which everything in the counter would be new.
func TestCollectorStartedAgainCountsDifferently(t *testing.T) {
	for _, c := range []struct {
		uptime float64
		want   int64
	}{{1e6, 0}, {20, 5 * GB}} {
		h := testHub(t, t.TempDir())
		say := func(run string, uptime float64, total wire.Int, sec int) {
			m := steady("nas", total)
			m.Run, m.Uptime = run, uptime
			if err := h.accept(h.nodes["nas"], m, time.Date(2026, 12, 24, 6, 0, sec, 0, time.UTC)); err != nil {
				t.Fatal(err)
			}
		}
		say("before", 1e6, 205*GB, 0)
		say("after", c.uptime, 5*GB, 30)
		if got := h.nodes["nas"].rxDay; got != c.want {
			t.Errorf("up for %v s: %d bytes today, want %d", c.uptime, got, c.want)
		}
		say("after", c.uptime+1, 5*GB+1000, 31)
		if got := h.nodes["nas"].rxDay; got != c.want+1000 {
			t.Errorf("up for %v s: then %d bytes today, want %d", c.uptime, got, c.want+1000)
		}
	}
}

// A clean restart (docker compose up --build, reboot) must not lose traffic either.
func TestCleanRestartKeepsTraffic(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	t0 := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	const rate = 10_000_000
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }
	for i := 0; i < 599; i++ {
		h.feed("nas", steady("nas", 1+wire.Int(i)*rate), at(i))
		h.tick(at(i))
	}
	h.save(at(599)) // SIGTERM
	h2 := testHub(t, dir)
	h2.load(at(601))
	h2.feed("nas", steady("nas", wire.Int(1+601*rate)), at(601))
	got, want := h2.nodes["nas"].rxDay, int64(601*rate)
	t.Logf("moved in reality %.2f GB, wall says %.2f GB", float64(want)/GB, float64(got)/GB)
	if math.Abs(float64(got-want)) > 0.02*float64(want) {
		t.Errorf("day total is off by %+.2f GB", float64(got-want)/GB)
	}
}

// Web Server is off (or donutwall-hub stopped) from Thursday 11:30 to Saturday 11:30. Media Box runs on at 1 MB/s.
func TestDaysAwayAreNotToday(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	t0 := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	const rate = 1_000_000
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }
	for i := 0; i < 120; i++ {
		h.feed("nas", steady("nas", 1+wire.Int(i)*rate), at(i))
		h.tick(at(i))
	}
	h.save(at(119))
	back := 2 * 86400
	h2 := testHub(t, dir)
	h2.load(at(back))
	h2.tick(at(back))
	h2.feed("nas", steady("nas", 1+wire.Int(back)*rate), at(back+1))
	got := h2.nodes["nas"].rxDay
	want := int64(11.5 * 3600 * rate) // since midnight in India
	t.Logf("since midnight %.1f GB, wall says %.1f GB", float64(want)/GB, float64(got)/GB)
	if float64(got) > 1.05*float64(want) {
		t.Errorf("traffic of two past days is shown as moved today")
	}
}

// The same without any hub restart: the desktop's collector was not running or could not reach the hub for two days.
func TestAgentAwayForDays(t *testing.T) {
	h := testHub(t, t.TempDir())
	n := h.nodes["desk"]
	t0 := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	h.accept(n, steady("desk", 1*GB), t0)
	h.tick(t0)
	later := t0.Add(48 * time.Hour)
	h.tick(later)
	h.accept(n, steady("desk", 201*GB), later)
	if n.rxDay > 100*GB {
		t.Errorf("the first message after two days adds %d GB to today", n.rxDay/GB)
	}
}

// The hub process stands still for a few minutes (host suspended or stalled, clock moved forward).
func TestMinuteBeforeAGapStaysInPlace(t *testing.T) {
	h := testHub(t, t.TempDir())
	n := h.nodes["web"]
	t0 := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	i := 0
	for ; i < 90; i++ { // 01:00 complete, 01:01 half
		now := t0.Add(time.Duration(i) * time.Second)
		h.accept(n, message(float64(10*(1+i/60)), 1), now)
		h.tick(now)
	}
	h.tick(t0.Add(6 * time.Minute)) // back at 01:06
	var day []float64
	n.day["cpu"].each(func(x float64) { day = append(day, x) })
	got := fmt.Sprint(day[len(day)-6:]) // minutes 01:00 .. 01:05
	if want := "[10 20 NaN NaN NaN NaN]"; got != want {
		t.Errorf("minutes 01:00 to 01:05: got %s, want %s", got, want)
	}
}

// Power comes back with the hardware clock 5.5 h ahead (set to local time in the BIOS); time sync corrects it.
func TestClockSetBack(t *testing.T) {
	h := testHub(t, t.TempDir())
	c := make(chan []byte, 100000)
	h.conns[c] = netip.Addr{}
	wrong := time.Date(2026, 12, 24, 11, 30, 0, 0, time.UTC)
	h.tick(wrong)
	<-c
	right := wrong.Add(-330 * time.Minute)
	sent, first := 0, -1
	for i := 0; i < 6*3600; i++ {
		h.tick(right.Add(time.Duration(i) * time.Second))
		if len(c) > 0 {
			if first < 0 {
				first = i
			}
			sent++
			<-c
		}
	}
	t.Logf("first update after the correction came %.1f h later", float64(first)/3600)
	if first > 10 {
		t.Errorf("no update for %d s: the page freezes, and browser.sh restarts the browser about every 100 s for that long", first)
	}
}

// Power comes back with the clock behind (empty CMOS battery: systemd resumes at the last sync, up to 34 min before the
// cut). The hub starts before the router is up, time sync corrects the clock 3 minutes later.
func TestClockBehindAtBoot(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	t0 := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }
	for i := 0; i < 3600; i++ {
		h.feed("nas", steady("nas", 1+wire.Int(i)*1_000_000), at(i))
		h.tick(at(i))
	}
	h.save(at(3599))
	was := h.nodes["nas"].rxDay
	h2 := testHub(t, dir)
	wrong := at(3600 - 20*60) // 20 minutes before the cut
	h2.load(wrong)
	for i := 0; i < 180; i++ {
		h2.tick(wrong.Add(time.Duration(i) * time.Second))
	}
	h2.tick(at(3600 + 300)) // corrected: 5 minutes after the cut
	var day []float64
	h2.nodes["nas"].day["cpu"].each(func(x float64) { day = append(day, x) })
	lost := 0
	for _, x := range day[len(day)-5-20 : len(day)-5] { // the 20 minutes before the cut
		if math.IsNaN(x) {
			lost++
		}
	}
	n := 0
	h2.nodes["nas"].recent["cpu"].each(func(x float64) {
		if !math.IsNaN(x) {
			n++
		}
	})
	t.Logf("of the 20 min before the cut %d are missing; 15-minute graph has %d of 595 values; day total %.1f GB of %.1f GB", lost, n, float64(h2.nodes["nas"].rxDay)/GB, float64(was)/GB)
	if lost > 1 || n == 0 {
		t.Error("history that is on disk is not shown after the clock is corrected")
	}
}

// Power cut in the middle of a line. The next line must not be swallowed.
func TestTornLineDoesNotSwallowTheNext(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	t0 := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	feed := func(h *hub, from, to int) {
		for i := from; i < to; i++ {
			now := t0.Add(time.Duration(i) * time.Second)
			h.feed("nas", message(50, wire.Int(1000+i*100)), now)
			h.tick(now)
			h.flush()
		}
	}
	feed(h, 0, 121)
	f, _ := os.OpenFile(h.file(minutesFile(t0)), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"t":17980,"d":{"sla`) // the cut
	f.Close()
	h2 := testHub(t, dir)
	h2.load(t0.Add(180 * time.Second))
	feed(h2, 180, 301) // minutes 01:03 and 01:04 complete
	h3 := testHub(t, dir)
	h3.load(t0.Add(301 * time.Second))
	var day []float64
	h3.nodes["nas"].day["cpu"].each(func(x float64) { day = append(day, x) })
	if got, want := fmt.Sprint(day[len(day)-5:]), "[50 50 NaN 50 50]"; got != want {
		t.Errorf("minutes 01:00 to 01:04: got %s, want %s", got, want)
	}
}

// Conditions must be measured while the machine is on, not across the night.
func TestTimersForgetAnOfflineMachine(t *testing.T) {
	h := testHub(t, t.TempDir())
	hot := message(5, 1)
	hot.Mem = wire.Mem{Used: 95, Total: 100}
	now := time.Now()
	h.feed("desk", hot, now)
	h.alerts(now) // one second of full memory, then the desktop is switched off
	morning := now.Add(9 * time.Hour)
	h.alerts(morning)
	h.feed("desk", hot, morning)
	if got := levels(h.alerts(morning)); len(got) != 0 {
		t.Errorf("should wait 2 minutes, says at once: %v", got)
	}
}

// Somebody at one address opens page after page: that must not lock out the wall's own screen.
func TestTheScreenAlwaysGetsItsStream(t *testing.T) {
	h := testHub(t, t.TempDir())
	srv := httptest.NewServer(h.routes())
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	open := func() int {
		r, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/stream", nil)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		go io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	for i := range 16 {
		if code := open(); code != 200 {
			t.Fatalf("viewer %d gets %d", i, code)
		}
	}
	if code := open(); code != 503 {
		t.Errorf("one address may open as many as it likes: %d", code)
	}
	h.mu.Lock()
	h.screens[netip.MustParseAddr("127.0.0.1")] = time.Now()
	h.mu.Unlock()
	if code := open(); code != 200 {
		t.Errorf("the screen gets %d", code)
	}
}

// Everything at once, for the race detector.
func TestRace(t *testing.T) {
	h := testHub(t, t.TempDir())
	h.load(time.Now())
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	srv := httptest.NewServer(h.routes())
	defer srv.Close()
	var wg sync.WaitGroup
	loop := func(f func(i int)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ctx.Err() == nil; i++ {
				f(i)
			}
		}()
	}
	go h.run(ctx)
	go h.wan.run(ctx)
	for _, id := range []string{"desk", "web", "nas"} {
		loop(func(i int) {
			m := steady(id, wire.Int(i+1))
			m.Ctr = &wire.Ctr{Running: 1, Ready: i%7 != 0, List: []wire.Container{{Name: fmt.Sprint("c", i%5), Health: []string{"", "unhealthy"}[i%2]}}}
			b, _ := json.Marshal(m)
			r, _ := http.NewRequest("POST", srv.URL+"/api/push", strings.NewReader(string(b)))
			r.Header.Set("Authorization", "Bearer "+h.token)
			if res, err := http.DefaultClient.Do(r); err == nil {
				res.Body.Close()
			}
			time.Sleep(3 * time.Millisecond)
		})
	}
	loop(func(int) {
		c, stop := context.WithTimeout(ctx, 700*time.Millisecond)
		defer stop()
		r, _ := http.NewRequestWithContext(c, "GET", srv.URL+"/api/stream", nil)
		if res, err := http.DefaultClient.Do(r); err == nil {
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	})
	for _, p := range []string{"/api/state", "/api/alive", "/"} {
		loop(func(int) {
			if res, err := http.Get(srv.URL + p); err == nil {
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
			}
			time.Sleep(5 * time.Millisecond)
		})
	}
	loop(func(int) {
		http.Post(srv.URL+"/api/alive", "", nil)
		time.Sleep(9 * time.Millisecond)
	})
	loop(func(int) { h.save(time.Now()); time.Sleep(50 * time.Millisecond) })
	wg.Wait()
}

// A disk without numbers (total 0) is a disk that did not mount. Media Box has been up for hours.
func TestMissingDiskIsReported(t *testing.T) {
	h := testHub(t, t.TempDir())
	m := message(5, 1)
	m.Disks = []wire.Disk{{Name: "System", Used: 40, Total: 100}, {Name: "Storage"}}
	now := time.Now()
	h.feed("nas", m, now)
	got := levels(h.alerts(now))
	t.Logf("alerts: %v", got)
	if len(got) != 1 {
		t.Error("a missing disk is not reported")
	}
}

// One hour on a bad line: how often does the warning at the top of the wall appear and disappear?
func TestInternetAlertDoesNotFlicker(t *testing.T) {
	for _, p := range []float64{0.15, 0.20, 0.25, 0.80, 0.90} {
		h := testHub(t, t.TempDir())
		r := rand.New(rand.NewSource(1))
		now, was, changes := time.Now(), "", 0
		for i := range 3600 {
			ms := 3.0
			if r.Float64() < p {
				ms = math.NaN()
			}
			h.wan.record(ms, .5)
			text := ""
			if a := h.alerts(now.Add(time.Duration(i) * time.Second)); len(a) > 0 {
				text = strings.Join(strings.Fields(a[0].Text)[:4], " ")
			}
			if i > 60 && text != was {
				changes++
			}
			was = text
		}
		if changes > 8 {
			t.Errorf("%.0f%% loss: the warning changed %d times in an hour", p*100, changes)
		}
	}
}
