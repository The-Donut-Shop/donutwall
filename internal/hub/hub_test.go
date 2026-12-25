package hub

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

const testConfig = `{"tz":"Asia/Kolkata","ping":["1.1.1.1"],"router":"192.168.1.1","machines":[
	{"id":"desk","name":"Desktop"},{"id":"web","name":"Web Server","always":true},{"id":"nas","name":"Media Box","always":true}]}`

func testHub(t *testing.T, dir string) *hub { return hubWith(t, dir, testConfig) }

func hubWith(t *testing.T, dir, config string) *hub {
	t.Helper()
	cfg, err := parseConfig([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHub(cfg, "0123456789abcdef", dir, fstest.MapFS{"index.html": {Data: []byte("hello")}, "panels/cpu.js": {Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *hub) feed(id string, m wire.Machine, at time.Time) {
	if err := h.accept(h.nodes[id], m, at); err != nil {
		panic(err)
	}
}

func message(cpu float64, rxTot wire.Int) wire.Machine {
	return wire.Machine{CPU: &cpu, Uptime: 1e6, Mem: wire.Mem{Used: 25, Cached: 25, Total: 100}, Net: &wire.Net{Rx: 10, RxTot: rxTot, TxTot: rxTot / 2}}
}

// send posts a message the way a collector does.
func (h *hub) post(token, body string) (int, string) {
	r := httptest.NewRequest("POST", "/api/push", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.routes().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestPush(t *testing.T) {
	h := testHub(t, t.TempDir())
	for _, c := range []struct {
		token, body string
		want        int
	}{
		{"wrong", `{"id":"desk"}`, 401}, {"", `{"id":"desk"}`, 401}, {h.token, `nonsense`, 400}, {h.token, `{"cpu":3}`, 400}, {h.token, `{"id":"No Spaces"}`, 400},
		{h.token, `{"id":"wan"}`, 400}, {h.token, `{"id":"desk","cpu":12}`, 204}, {h.token, `{"id":"desk","cpu":12,"someday":{"new":true}}`, 204},
		{h.token, `{"id":"desk","name":"` + strings.Repeat("x", maxMessage) + `"}`, 400}, {h.token, `{"id":"desk","cores":[` + strings.Repeat("1,", maxEntries) + `1]}`, 400},
	} {
		if got, _ := h.post(c.token, c.body); got != c.want {
			t.Errorf("%q %.60q: got %d, want %d", c.token, c.body, got, c.want)
		}
	}
	if *h.nodes["desk"].m.CPU != 12 {
		t.Error("the message was not stored")
	}
}

func TestDayTotalsSurviveACounterReset(t *testing.T) {
	h := testHub(t, t.TempDir())
	n, now := h.nodes["desk"], time.Now()
	for _, tot := range []wire.Int{1000, 1500, 200, 300} { // 200: rebooted, or the network card was reset
		h.accept(n, message(1, tot), now)
	}
	if n.rxDay != 500+200+100 {
		t.Errorf("got %d, want 800", n.rxDay)
	}
}

func TestGapsAndMinutes(t *testing.T) {
	h := testHub(t, t.TempDir())
	t0 := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	n := h.nodes["web"]
	for i := range 130 {
		now := t0.Add(time.Duration(i) * time.Second)
		if i < 60 || i >= 100 { // 40 s of silence
			h.accept(n, message(float64(i/60*10+10), wire.Int(i+1)), now)
		}
		h.tick(now)
	}
	var recent, day []float64
	n.recent["cpu"].each(func(x float64) { recent = append(recent, x) })
	n.day["cpu"].each(func(x float64) { day = append(day, x) })
	if got := day[len(day)-2:]; got[0] != 10 || math.Abs(got[1]-(3*10+20*20)/23.) > .01 { // 3 bridged seconds, 37 empty ones, 20 new ones
		t.Errorf("minute averages: got %v", got)
	}
	gaps := 0
	for _, v := range recent[len(recent)-130:] {
		if math.IsNaN(v) {
			gaps++
		}
	}
	if gaps < 36 || gaps > 40 {
		t.Errorf("silence should be a gap: %d empty seconds", gaps)
	}
	if !math.IsNaN(recent[0]) {
		t.Error("time before the start must be empty")
	}
}

func TestHistoryComesBackWithTheOutageAsAGap(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	t0 := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	for i := range 601 { // ten full minutes
		now := t0.Add(time.Duration(i) * time.Second)
		h.feed("nas", message(50, wire.Int(1000+i*100)), now)
		h.wan.record(3, .5)
		h.tick(now)
	}
	h.save(t0.Add(600 * time.Second))
	f, _ := os.OpenFile(h.file(minutesFile(t0)), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"t":17980,"d":{"sla`) // power cut in the middle of a line
	f.Close()

	h2 := testHub(t, dir)
	h2.load(t0.Add(600*time.Second + 5*time.Minute))
	var day, recent []float64
	h2.nodes["nas"].day["cpu"].each(func(x float64) { day = append(day, x) })
	h2.nodes["nas"].recent["cpu"].each(func(x float64) { recent = append(recent, x) })
	for i := range 5 {
		if !math.IsNaN(day[len(day)-1-i]) || day[len(day)-6-i] != 50 {
			t.Fatalf("day history is misplaced: %v", day[len(day)-16:])
		}
	}
	if !math.IsNaN(recent[len(recent)-300]) || recent[len(recent)-302] != 50 {
		t.Errorf("recent history is misplaced: %v", recent[len(recent)-304:len(recent)-298])
	}
	if got, want := h2.nodes["nas"].rxDay, h.nodes["nas"].rxDay; got < want-6000 || got > want {
		t.Errorf("day total: got %d, had %d", got, want)
	}
	if *h2.nodes["nas"].m.CPU != 50 {
		t.Error("last known stats were not restored")
	}
}

func TestDayTotalsRestartAtLocalMidnight(t *testing.T) {
	h := testHub(t, t.TempDir())
	t0 := time.Date(2026, 12, 24, 18, 29, 58, 0, time.UTC) // 23:59:58 in India
	n := h.nodes["desk"]
	h.accept(n, message(1, 100), t0)
	h.accept(n, message(1, 900), t0)
	h.tick(t0)
	if n.rxDay != 800 {
		t.Fatalf("got %d", n.rxDay)
	}
	h.tick(t0.Add(2 * time.Second))
	if n.rxDay != 0 {
		t.Errorf("still %d after midnight", n.rxDay)
	}
}

func levels(a []Alert) (s []string) {
	for _, x := range a {
		s = append(s, x.Level+" "+x.ID+": "+x.Text)
	}
	return
}

func TestAlerts(t *testing.T) {
	now := time.Now()
	sick := func(uptime float64) wire.Machine {
		m := message(5, 1)
		m.Uptime = uptime
		m.Ctr = &wire.Ctr{Running: 3, Unhealthy: 1, Ready: true, List: []wire.Container{{Name: "photos", Health: "unhealthy"}, {Name: "a"}, {Name: "b"}}}
		return m
	}
	for _, c := range []struct {
		name  string
		setup func(h *hub, at time.Time)
		want  string
	}{
		{"all well", func(h *hub, at time.Time) { h.feed("nas", message(5, 1), at) }, ""},
		{"the desktop is off, which is normal", func(h *hub, at time.Time) { h.feed("desk", message(5, 1), at.Add(-time.Hour)) }, ""},
		{"a server is off", func(h *hub, at time.Time) { h.feed("web", message(5, 1), at.Add(-time.Hour)) }, "crit web: Web Server has not answered since"},
		{"unhealthy right after a reboot", func(h *hub, at time.Time) { h.feed("nas", sick(600), at) }, "info nas: Media Box is still starting: 2 of 3 apps ready"},
		{"unhealthy for long", func(h *hub, at time.Time) { h.feed("nas", sick(9e5), at) }, "warn nas: photos on Media Box is unhealthy"},
		{"disk full", func(h *hub, at time.Time) {
			m := message(5, 1)
			m.Disks = []wire.Disk{{Name: "System", Used: 96, Total: 100}}
			h.feed("web", m, at)
		}, "crit web: Disk System on Web Server is 96% full"},
		{"internet down", func(h *hub, at time.Time) {
			for range 12 {
				h.wan.record(math.NaN(), .4)
			}
		}, "crit wan: The internet is down"},
		{"router down", func(h *hub, at time.Time) {
			h.wan.record(3, .4) // it does answer, usually
			for range 12 {
				h.wan.record(math.NaN(), math.NaN())
			}
		}, "crit wan: The router is not answering"},
	} {
		h := testHub(t, t.TempDir())
		c.setup(h, now)
		h.alerts(now)
		later := now.Add(4 * time.Minute)
		c.setup(h, later)
		got := strings.Join(levels(h.alerts(later)), "; ")
		if (c.want == "") != (got == "") || !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	h := testHub(t, t.TempDir())
	h.feed("nas", sick(9e5), now)
	if got := h.alerts(now); len(got) != 0 {
		t.Errorf("must wait 3 minutes before it complains, got %v", got)
	}
}

func TestPingHistogram(t *testing.T) {
	h := testHub(t, t.TempDir())
	for _, ms := range []float64{0.1, 2.6, 2.74, 50, math.NaN()} {
		h.wan.record(ms, .5)
	}
	s := h.wan.state()
	if s.Hist.Counts[0] != 1 || s.Hist.Counts[10] != 2 || s.Hist.Counts[39] != 1 || s.Loss != 20 || !s.Up || s.RTT != nil {
		t.Errorf("got %+v", s)
	}
}

// A viewer gets the whole history first and then exactly one update per second, and a stuck one is let go.
func TestStream(t *testing.T) {
	h := testHub(t, t.TempDir())
	t0 := time.Now().Truncate(time.Second)
	h.tick(t0)
	srv := httptest.NewServer(h.routes())
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	r := bufio.NewReaderSize(res.Body, 1<<20)
	next := func() (string, map[string]json.RawMessage) {
		ev, _ := r.ReadString('\n')
		data, _ := r.ReadBytes('\n')
		r.ReadString('\n')
		var v map[string]json.RawMessage
		if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("data: ")), &v); err != nil {
			t.Fatalf("%s: %v", ev, err)
		}
		return strings.TrimSpace(ev), v
	}
	ev, v := next()
	var recent map[string]map[string][]*float64
	json.Unmarshal(v["recent"], &recent)
	if ev != "event: init" || len(recent["desk"]["cpu"]) != recentLen || len(recent["wan"]["rtt"]) != recentLen {
		t.Fatalf("first message is wrong: %s, %d values", ev, len(recent["desk"]["cpu"]))
	}
	h.feed("desk", message(42, 1), t0.Add(time.Second))
	h.feed("nas", message(7, 1), t0.Add(time.Second))
	h.tick(t0.Add(time.Second))
	ev, v = next()
	var s state
	json.Unmarshal(v["state"], &s)
	if ev != "event: tick" || *s.M["desk"].CPU != 42 || s.M["nas"] == nil || s.M["nas"].Disks == nil || s.Alerts == nil {
		t.Fatalf("update is wrong: %s %s", ev, v["state"])
	}
	for i := range 20000 { // nobody reads: must neither block nor pile up
		h.tick(t0.Add(time.Duration(i+2) * time.Second))
		h.mu.Lock()
		gone := len(h.conns) == 0
		h.mu.Unlock()
		if gone {
			return
		}
	}
	t.Error("a stuck viewer was never dropped")
}

func TestSignOfLife(t *testing.T) {
	h := testHub(t, t.TempDir())
	code := func(method, from string) int {
		r := httptest.NewRequest(method, "/api/alive", nil)
		r.RemoteAddr = from + ":40000"
		w := httptest.NewRecorder()
		h.routes().ServeHTTP(w, r)
		return w.Code
	}
	const tv, phone = "192.168.1.20", "192.168.1.57"
	if code("GET", tv) != 503 || code("POST", tv) != 204 || code("GET", tv) != 200 {
		t.Error("the sign of life is not tracked")
	}
	if code("GET", phone) != 503 {
		t.Error("nobody can speak for the screen of another machine")
	}
	h.screens[netip.MustParseAddr(tv)] = time.Now().Add(-time.Minute)
	if code("GET", tv) != 503 {
		t.Error("a silent screen must be reported")
	}
	for i := range 250 {
		code("POST", fmt.Sprintf("192.168.7.%d", i+1))
	}
	if len(h.screens) > maxScreens {
		t.Errorf("%d screens are remembered", len(h.screens))
	}
}
