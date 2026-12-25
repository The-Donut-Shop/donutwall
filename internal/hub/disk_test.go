package hub

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// When the disk is full or broken the wall goes on, says so, and stops saying so when files can be written again.
func TestHistoryCannotBeSaved(t *testing.T) {
	dir := t.TempDir()
	h := hubWith(t, dir, `{"ping":[],"machines":[{"id":"nas"}]}`)
	said := func() string {
		out := ""
		for _, a := range h.alerts(h.last) {
			out += a.Level + ": " + a.Text + "\n"
		}
		return out
	}
	h.live(0, 61)
	if got := said(); got != "" {
		t.Errorf("all is well, but: %s", got)
	}
	minutes, last := filepath.Join(dir, minutesFile(at(0))), filepath.Join(dir, "last.json.tmp")
	os.Remove(minutes)
	for _, stands := range []string{minutes, last} { // a folder in the way of the file
		if err := os.Mkdir(stands, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h.live(61, 121)
	if got := said(); !strings.HasPrefix(got, "warn: The hub cannot save its history: ") || strings.Contains(got, dir) || strings.Count(got, "\n") != 1 {
		t.Errorf("a minute was not saved: %q", got)
	}
	h.save(at(121))
	os.Remove(minutes)
	h.live(121, 181)
	if got := said(); !strings.Contains(got, "cannot save") {
		t.Errorf("the last minutes were not saved: %q", got)
	}
	os.Remove(last)
	h.save(at(181))
	if got := said(); got != "" {
		t.Errorf("all is well again, but: %s", got)
	}
}

// Who is on the wall is written only when that changes. If it did not work just then, it has to be tried again.
func TestMembersAreTriedAgain(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		h := hubWith(t, dir, `{"ping":[]}`)
		ctx, stop := context.WithCancel(t.Context())
		defer func() { stop(); synctest.Wait() }()
		blocked := filepath.Join(dir, "machines.json.tmp")
		os.Mkdir(blocked, 0o755)
		go h.keep(ctx)
		h.mu.Lock()
		h.join(&wire.Machine{ID: "nas"})
		h.mu.Unlock()
		says := func() string {
			synctest.Wait()
			h.mu.Lock()
			defer h.mu.Unlock()
			return fmt.Sprint(levels(h.alerts(time.Now())))
		}
		time.Sleep(time.Second)
		if got := says(); !strings.Contains(got, "cannot save") {
			t.Errorf("nobody is told: %s", got)
		}
		os.Remove(blocked)
		time.Sleep(5 * time.Minute)
		if got := says(); got != "[]" {
			t.Errorf("there is room again, but the wall says %s", got)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "machines.json")); !strings.Contains(string(b), `"nas"`) {
			t.Errorf("machines.json: %s", b)
		}
	})
}

// A disk can take many seconds for one line. Meanwhile the minutes wait, and nobody who asks the hub has to wait with them.
func TestMinutesWaitForTheDisk(t *testing.T) {
	const config = `{"ping":[],"machines":[{"id":"nas"}]}`
	dir := t.TempDir()
	h := hubWith(t, dir, config)
	h.files.Lock() // something else is being written
	written := make(chan bool)
	go func() { h.flush(); close(written) }()
	for s := range 181 {
		h.feed("nas", says(fmt.Sprintf(`"cpu":%d,"net":{"rxTot":%d}`, s/60, 1000+s)), at(s))
		h.tick(at(s))
	}
	h.mu.Lock()
	h.reload(at(181)) // the clock was corrected just now: the graphs are read again
	h.mu.Unlock()
	if n := h.nodes["nas"]; tail(n.day["cpu"], 4) != "[NaN 0 1 2]" || n.rxDay != 180 {
		t.Errorf("the minutes that wait are not used: %s, %d bytes today", tail(n.day["cpu"], 4), n.rxDay)
	}
	h.files.Unlock()
	<-written
	h.flush()
	h.flush() // must not write anything twice
	b, _ := os.ReadFile(filepath.Join(dir, minutesFile(at(0))))
	if n := strings.Count(string(b), `"t":`); n != 3 {
		t.Errorf("%d minutes in the file, want 3:\n%s", n, b)
	}
	h = hubWith(t, dir, config)
	if h.load(at(182)); tail(h.nodes["nas"].day["cpu"], 4) != "[NaN 0 1 2]" {
		t.Errorf("after a restart: %s", tail(h.nodes["nas"].day["cpu"], 4))
	}
}

// After a power cut the hub has to come back also with a full disk. A folder without history is another matter: that is a
// mistake in the installation, or a disk that is not there yet.
func TestStartsWithAFullDisk(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, ".test"), 0o755) // in the way of the file with which the hub tries it out
	os.WriteFile(filepath.Join(dir, "token"), []byte("0123456789abcdef\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "machines.json"), []byte(`[{"id":"nas","name":"Media Box","color":"#2ca9e4"}]`), 0o644)
	p := newProgram(t, "-config", filepath.Join(dir, "hub.json"), "-data", dir)
	p.start()
	s := p.state()
	if s.M["nas"] == nil || s.M["nas"].Name != "Media Box" {
		t.Errorf("got %+v", s.M)
	}
	if len(s.Alerts) == 0 || !strings.Contains(s.Alerts[0].Text+s.Alerts[len(s.Alerts)-1].Text, "cannot save its history") {
		t.Errorf("nobody is told: %v", s.Alerts)
	}
}
