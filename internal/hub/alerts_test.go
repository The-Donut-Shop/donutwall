package hub

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// phase is a time in which a machine always says the same, or nothing at all.
type phase struct {
	seconds int
	says    string
}

// Every alert has to come when it is time and not before, start anew after a break, and must be possible to switch off.
func TestEachAlert(t *testing.T) {
	apps := func(names string, state string) string {
		list := strings.ReplaceAll(names, " ", `",`+state+`},{"name":"`)
		return fmt.Sprintf(`"uptime":1e6,"ctr":{"ready":true,"running":9,"unhealthy":%d,"list":[{"name":"%s",%s}]}`, 1+strings.Count(names, " "), list, state)
	}
	for _, c := range []struct {
		says  string // what is wrong
		after int    // seconds until the wall says so
		want  string
		off   string // what to write into "alerts" of hub.json to get rid of it
	}{
		{`"uptime":2700,"ctr":{"ready":false}`, 120, "warn nas: Docker on Media Box is not answering", ``},
		{`"ctr":{"ready":false}`, 120, "warn nas: Docker on Media Box is not answering", ``}, // no uptime does not mean "just started"
		{`"uptime":2699,"ctr":{"ready":false}`, 0, "info nas: Media Box just started, Docker is still loading", `"bootMinutes":0`},
		{`"uptime":2699,"ctr":{"ready":true,"running":9,"unhealthy":2,"starting":1}`, 0, "info nas: Media Box is still starting: 6 of 9 apps ready", `"bootMinutes":0`},
		{`"uptime":60,"ctr":{"ready":true,"running":2,"unhealthy":1,"starting":2}`, 0, "info nas: Media Box is still starting: 0 of 2 apps ready", `"bootMinutes":0`},
		{`"uptime":60,"ctr":{"ready":true,"running":1,"unhealthy":1,"list":[{"name":"photos","health":"unhealthy"}]}`, 0, "info nas: Media Box is still starting: 0 of 1 apps ready", `"ignoreContainers":["photos"]`},
		{apps("photos", `"health":"unhealthy"`), 180, "warn nas: photos on Media Box is unhealthy", `"ignoreContainers":["photos"]`},
		{apps("photos", `"health":"unhealthy","loops":true`), 180, "warn nas: photos on Media Box keeps restarting", `"ignoreContainers":["ph*"]`},
		{apps("web mail", `"health":"unhealthy"`), 180, "warn nas: 2 apps on Media Box are unhealthy: mail, web", `"ignoreContainers":["*"]`},
		{apps("c b a", `"health":"unhealthy"`), 180, "warn nas: 3 apps on Media Box are unhealthy: a, b, c", `"ignoreContainers":["?"]`},
		{apps("d c b a", `"health":"unhealthy","loops":true`), 180, "warn nas: 4 apps on Media Box are unhealthy: a, b, c ...", `"ignoreContainers":["a","b","c","d"]`},
		{`"mem":{"used":93,"total":100}`, 120, "warn nas: Media Box is almost out of memory (93%)", `"memory":0`},
		{`"temp":85`, 30, "warn nas: Media Box is running hot: 85 °C", `"cpuTemp":0`},
		{`"gpu":{"temp":88}`, 30, "warn nas: The graphics card in Media Box is hot: 88 °C", `"gpuTemp":0`},
		{`"psi":{"io":80}`, 180, "warn nas: The disk in Media Box cannot keep up", ``},
		{`"disks":[{"name":"Films"}]`, 0, "crit nas: Disk Films on Media Box is missing", ``},
		{`"disks":[{"name":"System","used":90,"total":100}]`, 0, "warn nas: Disk System on Media Box is 90% full", `"diskWarn":0`},
		{`"disks":[{"name":"System","used":95,"total":100}]`, 0, "crit nas: Disk System on Media Box is 95% full", `"diskWarn":0,"diskFull":0`},
		{`"disks":[{"name":"System","used":95,"total":100}]`, 0, "crit nas: Disk System on Media Box is 95% full", `"diskFull":0,"diskWarn":96`},
	} {
		// play lets the phases pass, second by second, and returns what the wall says at the end.
		play := func(limits string, phases ...phase) string {
			h := hubWith(t, t.TempDir(), `{"ping":[],"machines":[{"id":"nas","name":"Media Box"}],"alerts":{`+limits+`}}`)
			now := 0
			for _, p := range phases {
				for end := now + p.seconds; now < end; now++ {
					if p.says != "" {
						h.feed("nas", says(p.says), at(now))
					}
					h.alerts(at(now))
				}
			}
			h.feed("nas", says(phases[len(phases)-1].says), at(now))
			return strings.Join(levels(h.alerts(at(now))), "; ")
		}
		if got := play("", phase{c.after, c.says}); got != c.want {
			t.Errorf("%s\ngot  %q\nwant %q", c.says, got, c.want)
		}
		if c.off != "" {
			if got := play(c.off, phase{2 * c.after, c.says}); got != "" {
				t.Errorf("%s: with %s the wall still says %q", c.says, c.off, got)
			}
		}
		if c.after > 0 {
			if got := play("", phase{c.after - 1, c.says}); got != "" {
				t.Errorf("%s: a second too early: %q", c.says, got)
			}
			for _, pause := range []phase{{1, `"uptime":1e6,"ctr":{"ready":true}`}, {60, ""}} { // all is well for a moment; switched off for a minute
				if got := play("", phase{c.after - 1, c.says}, pause, phase{c.after - 1, c.says}); got != "" {
					t.Errorf("%s: the time before %+v is counted too: %q", c.says, pause, got)
				}
			}
		}
	}
}

// Just below every limit, for hours: a wall that cries wolf is not looked at any more.
func TestAlmostTooMuchIsNoAlert(t *testing.T) {
	h := testHub(t, t.TempDir())
	for s := 0; s < 4*3600; s += 5 {
		h.feed("nas", says(`"uptime":1e6,"temp":84.9,"mem":{"used":929,"total":1000},"gpu":{"temp":87.9},"psi":{"io":79.9,"cpu":100,"mem":100},"disks":[{"name":"System","used":899,"total":1000}],
			"ctr":{"ready":true,"running":3,"stopped":2,"starting":1,"list":[{"name":"a","health":"starting"},{"name":"b","health":"healthy"},{"name":"c"}]}`), at(s))
		if got := levels(h.alerts(at(s))); len(got) > 0 {
			t.Fatalf("after %d s: %v", s, got)
		}
	}
}

// While a server starts, its disk is busy and some of its apps are ill. That is normal, but only for 45 minutes.
func TestStartingIsNoProblem(t *testing.T) {
	h := testHub(t, t.TempDir())
	for s := 1; s <= 2700; s++ {
		h.feed("nas", says(fmt.Sprintf(`"uptime":%d,"psi":{"io":100},"ctr":{"ready":true,"running":3,"unhealthy":1,"list":[{"name":"photos","health":"unhealthy"}]}`, s)), at(s))
		h.feed("web", says(fmt.Sprintf(`"uptime":%d,"ctr":{"ready":true,"list":[{"name":"mail","health":"unhealthy"}]}`, s)), at(s)) // does not count its apps
		want := "info nas: Media Box is still starting: 2 of 3 apps ready"
		if s == 2700 {
			want = "warn web: mail on Web Server is unhealthy; warn nas: photos on Media Box is unhealthy; warn nas: The disk in Media Box cannot keep up"
		}
		if got := strings.Join(levels(h.alerts(at(s))), "; "); got != want {
			t.Fatalf("after %d s: got %q, want %q", s, got, want)
		}
	}
}

// Off after 10 seconds, a problem after 30, and the time in the text is that of the wall, not that of the server.
func TestSilentServer(t *testing.T) {
	h := testHub(t, t.TempDir())
	h.feed("web", message(5, 1), at(0))
	for _, c := range []struct {
		after  time.Duration
		online bool
		want   string
	}{
		{9999 * time.Millisecond, true, ""}, {10 * time.Second, false, ""}, {29999 * time.Millisecond, false, ""},
		{30 * time.Second, false, "crit web: Web Server has not answered since 11:30"},
		{20 * time.Hour, false, "crit web: Web Server has not answered since 11:30"},
		{21 * time.Hour, false, "crit web: Web Server has not answered since 24 Dec 11:30"},
	} {
		s := h.state(at(0).Add(c.after))
		if got := strings.Join(levels(s.Alerts), "; "); got != c.want || s.M["web"].Online != c.online {
			t.Errorf("after %v: online %v, alerts %q, want %v and %q", c.after, s.M["web"].Online, got, c.online, c.want)
		}
	}
}

// Two machines with one id: the warning comes when that has lasted for ten seconds, and goes when one of them has given up.
func TestTwinWarning(t *testing.T) {
	h := testHub(t, t.TempDir())
	for s := range 60 {
		h.feed("nas", from("first", 1), at(s))
		if s >= 10 && s < 30 {
			h.accept(h.nodes["nas"], from("second", 1), at(s))
		}
		if got, want := strings.Join(levels(h.alerts(at(s))), "; "), s > 20 && s < 34; (got == "warn nas: Two machines call themselves Media Box (id nas)") != want || !want && got != "" {
			t.Errorf("second %d: %q", s, got)
		}
	}
}

// A desktop may be off, a server may not. The machine itself says which of them it is, and hub.json wins.
func TestWhoMayBeOff(t *testing.T) {
	for _, c := range []struct {
		conf, says string
		want       int
	}{
		{``, ``, 0}, {``, `"always":false`, 0}, {``, `"always":true`, 1},
		{`,"always":true`, ``, 1}, {`,"always":true`, `"always":false`, 1}, {`,"always":false`, `"always":true`, 0},
	} {
		h := hubWith(t, t.TempDir(), `{"ping":[],"machines":[{"id":"nas"`+c.conf+`}]}`)
		h.feed("nas", says(c.says), at(0))
		if s := h.state(at(60)); len(s.Alerts) != c.want || s.M["nas"].Always != (c.want == 1) {
			t.Errorf("hub.json %q, machine %q: always is %v, %d alerts", c.conf, c.says, s.M["nas"].Always, len(s.Alerts))
		}
	}
}

// The page shows only the first few alerts, so the worst ones must be among them.
func TestMostSeriousFirst(t *testing.T) {
	h := testHub(t, t.TempDir())
	h.feed("desk", says(`"uptime":60,"ctr":{"ready":false}`), at(0))
	h.feed("web", says(`"disks":[{"name":"System","used":91,"total":100}]`), at(0))
	h.feed("nas", says(`"disks":[{"name":"System","used":99,"total":100}]`), at(0))
	for i := range 60 {
		h.wan.record([]float64{3, math.NaN()}[i%2], .5)
	}
	want := "crit nas: Disk System on Media Box is 99% full|warn wan: The internet is dropping 50% of pings|warn web: Disk System on Web Server is 91% full|info desk: Desktop just started, Docker is still loading"
	if got := strings.Join(levels(h.alerts(at(0))), "|"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A few lost pings are normal. But when the internet is gone, nobody should have to find out alone whether it is only the router.
func TestInternetAlerts(t *testing.T) {
	for _, c := range []struct {
		limits, pings string // one letter per second: . is an answer, r is one only from the router, x is none
		want          string
	}{
		{``, "." + strings.Repeat("r", 9), ""},
		{``, "." + strings.Repeat("r", 10), "crit wan: The internet is down"},
		{``, "." + strings.Repeat("x", 10), "crit wan: The router is not answering"},
		{``, strings.Repeat("x", 10), "crit wan: The internet is down"}, // there are routers that never answer
		{``, ".r" + strings.Repeat("x", 9), "crit wan: The internet is down"},
		{``, strings.Repeat("r", 10) + "....", "crit wan: The internet is down"}, // the first answer does not mean that it works again
		{``, strings.Repeat("r", 10) + ".....", ""},
		{``, strings.Repeat("....r", 12), "warn wan: The internet is dropping 20% of pings"},
		{``, strings.Repeat("....r", 12) + strings.Repeat(".", 45), "warn wan: The internet is dropping 5% of pings"}, // slower to go than to come
		{``, strings.Repeat("....r", 12) + strings.Repeat(".", 50), ""},
		{``, "." + strings.Repeat("....r", 6), ""}, // 19 %
		{``, strings.Repeat(".....r", 10), ""},
		{``, strings.Repeat("r.", 30) + strings.Repeat(".", 58), ""}, // only the last minute counts
		{``, strings.Repeat("r.", 14) + "r", ""},                     // 29 seconds say nothing
		{``, strings.Repeat("r.", 15), "warn wan: The internet is dropping 50% of pings"},
		{`"pingLoss":0`, strings.Repeat("r.", 60), ""},
		{`"pingLoss":60`, strings.Repeat("r.", 60), ""},
	} {
		h := hubWith(t, t.TempDir(), `{"ping":["192.168.1.11"],"router":"192.168.1.1","alerts":{`+c.limits+`}}`)
		for _, p := range c.pings {
			ms := map[rune][2]float64{'.': {3, .5}, 'r': {math.NaN(), .5}, 'x': {math.NaN(), math.NaN()}}[p]
			h.wan.record(ms[0], ms[1])
		}
		if got := strings.Join(levels(h.alerts(at(0))), "; "); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.limits, c.pings, got, c.want)
		}
	}
}

// What was noted about one router, or while pinging was not allowed, must not be held against the next one or the internet.
func TestInternetAlertsAfterAChange(t *testing.T) {
	const config = `{"ping":["192.168.1.11"],"machines":[{"id":"nas"}]}`
	h := hubWith(t, t.TempDir(), config)
	h.feed("nas", says(`"gateway":"192.168.1.1"`), at(0))
	h.tick(at(0))
	h.wan.record(3, .5)
	h.feed("nas", says(`"gateway":"192.168.1.254"`), at(1)) // a new router, and this one does not answer pings
	h.tick(at(1))
	for range 10 {
		h.wan.record(math.NaN(), math.NaN())
	}
	if got := strings.Join(levels(h.alerts(at(1))), "; "); got != "crit wan: The internet is down" {
		t.Errorf("the new router gets the blame: %q", got)
	}
	h = hubWith(t, t.TempDir(), config)
	h.wan.blocked = true
	for i := range 30 {
		h.tick(at(i))
	}
	h.wan.blocked = false // somebody has read the advice in the docs
	if h.tick(at(30)); len(h.alerts(at(30))) != 0 {
		t.Errorf("the time in which nobody could ping counts as an outage: %v", levels(h.alerts(at(30))))
	}
}

// The second address is there for the time when the first one has a problem. An answer that is older than 3 seconds is none.
func TestWhichPingCounts(t *testing.T) {
	none := math.NaN()
	for _, c := range []struct {
		name        string
		ms          [3]float64 // first address, second address, router
		age         [3]int     // seconds
		rtt, router float64
	}{
		{"all answer", [3]float64{3, 5, .4}, [3]int{}, 3, .4},
		{"the first one does not", [3]float64{none, 5, .4}, [3]int{}, 5, .4},
		{"only the router does", [3]float64{none, none, .4}, [3]int{}, none, .4},
		{"the first one hangs", [3]float64{3, 5, .4}, [3]int{3, 0, 0}, 5, .4},
		{"everything hangs", [3]float64{3, 5, .4}, [3]int{3, 3, 3}, none, none},
		{"a little late", [3]float64{3, 5, .4}, [3]int{2, 2, 2}, 3, .4},
	} {
		dir := t.TempDir()
		synctest.Test(t, func(t *testing.T) { // in here no time passes between two lines, however busy the computer is
			h := hubWith(t, dir, `{"ping":["192.168.1.11","192.168.1.12"],"router":"192.168.1.1"}`)
			for i, ms := range c.ms {
				h.wan.res[i] = pingResult{ms, time.Now().Add(-time.Duration(c.age[i]) * time.Second)}
			}
			h.tick(at(0))
			if got, want := tail(h.wan.recent, 1), fmt.Sprint([]float64{c.rtt}); got != want || fmt.Sprint(h.wan.routerRTT) != fmt.Sprint(c.router) {
				t.Errorf("%s: got %s and %v from the router, want %s and %v", c.name, got, h.wan.routerRTT, want, c.router)
			}
		})
	}
}

// What the internet panel shows, with the field names the page uses.
func TestInternetAsThePageGetsIt(t *testing.T) {
	const counts = `"hist":{"binMs":0.25,"counts":[0,0,0,0,0,0,0,0,0,0,0,0,%d,0,0,0,%d,0,0,0,%d,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,%d]}`
	for _, c := range []struct {
		pings []float64 // 0 is no answer
		want  string
	}{
		{[]float64{3, 5, 4, 99}, `{"up":true,"rtt":99,"jitter":32.67,"loss":0,"router":0.46,` + fmt.Sprintf(counts, 1, 1, 1, 1) + `}`},
		{[]float64{3, 0, 5, 4}, `{"up":true,"rtt":4,"jitter":1,"loss":25,"router":0.46,` + fmt.Sprintf(counts, 1, 1, 1, 0) + `}`}, // a jump over a gap is no jitter
		{[]float64{3, 0, 0, 0, 0}, `{"up":true,"rtt":null,"jitter":0,"loss":80,"router":0.46,` + fmt.Sprintf(counts, 1, 0, 0, 0) + `}`},
		{[]float64{3, 0, 0, 0, 0, 0}, `{"up":false,"rtt":null,"jitter":0,"loss":83.3,"router":0.46,` + fmt.Sprintf(counts, 1, 0, 0, 0) + `}`},
		{[]float64{3, 0, 0, 0, 0, 0, 3}, `{"up":true,"rtt":3,"jitter":0,"loss":71.4,"router":0.46,` + fmt.Sprintf(counts, 2, 0, 0, 0) + `}`},
	} {
		h := testHub(t, t.TempDir())
		for i := range 100 { // long ago the line was bad: that is over
			h.wan.recent.push(float64(i % 2 * 50))
		}
		h.wan.recent.skip(60)
		for _, ms := range c.pings {
			if ms == 0 {
				ms = math.NaN()
			}
			h.wan.record(ms, .456)
		}
		var got struct{ Wan map[string]any }
		json.Unmarshal(h.get("/api/state").Body.Bytes(), &got)
		compare(t, fmt.Sprint(c.pings), got.Wan, c.want)
	}
}

// After an hour over a satellite the cable works again: the histogram must come back to narrow bars, or all pings are in the first one.
func TestHistogramFollowsTheLine(t *testing.T) {
	h := testHub(t, t.TempDir())
	for _, c := range [][2]float64{{3, .25}, {620, 25}, {3, .25}} {
		for range 3600 {
			h.wan.record(c[0], .5)
		}
		if got := h.wan.state().Hist.BinMs; got != c[1] {
			t.Errorf("after an hour with %v ms a bar is %v ms wide, want %v", c[0], got, c[1])
		}
	}
}

// Nobody has to say which router there is: it is the one that most machines use right now. What hub.json says wins.
func TestWhichRouterIsWatched(t *testing.T) {
	const one, other, fixed = "192.168.1.1", "192.168.1.254", "192.168.1.99"
	for setting, want := range map[string][7]string{
		``:                         {"", one, one, other, other, one, one},
		`,"router":"auto"`:         {"", one, one, other, other, one, one},
		`,"router":"192.168.1.99"`: {fixed, fixed, fixed, fixed, fixed, fixed, fixed},
		`,"router":""`:             {},
	} {
		h := hubWith(t, t.TempDir(), `{"ping":["192.168.1.11"],"machines":[{"id":"a"},{"id":"b"},{"id":"c"},{"id":"d"}]`+setting+`}`)
		for minute, say := range []map[string]string{
			{"d": ""},
			{"a": one},
			{"a": one, "b": other}, // the first one on the wall decides, so that it does not change all the time
			{"a": one, "b": other, "c": other, "d": ""},
			{"b": other, "c": other},
			{"a": one}, // the others are off by now
			{},
		} {
			for id, gateway := range say {
				h.feed(id, wire.Machine{Gateway: gateway}, at(60*minute))
			}
			if h.tick(at(60 * minute)); h.wan.router != want[minute] {
				t.Errorf("%s: after minute %d the router is %q, want %q", setting, minute, h.wan.router, want[minute])
			}
		}
	}
}
