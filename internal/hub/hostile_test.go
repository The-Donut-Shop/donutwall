package hub

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// People write their own collectors, and a machine with the token can be taken over. Whatever one of them sends: the hub
// must go on, the page must get valid JSON, and the other machines must not notice.
func TestWhateverIsSent(t *testing.T) {
	numbers := []string{"null", "0", "-1", "1e300", "-1e300", "3.7", "1e15", "9007199254740993", "2000000", "55"}
	words := []string{"null", `""`, `"<script>"`, `"\u0000\u202e\ud800"`, `"` + strings.Repeat("W", 3000) + `"`, `"unhealthy"`}
	fields := []string{"id", "name", "always", "every", "run", "cpuModel", "gpuModel", "uptime", "cpu", "cores", "mhz", "temp", "load", "mem", "swap", "disks", "io", "net", "gpu", "psi", "ctr",
		"color", "short", "alt", "online", "lastSeen", "used", "cached", "total", "kind", "rd", "wr", "busy", "rx", "tx", "link", "rxTot", "txTot", "rxDay", "pct", "memUsed", "memTotal", "watts", "fan",
		"running", "stopped", "unhealthy", "starting", "ready", "list", "health", "loops"}
	kinds := map[string]string{"name": "w", "run": "w", "cpuModel": "w", "gpuModel": "w", "kind": "w", "health": "w", "color": "w", "short": "w", "always": "b", "alt": "b", "online": "b", "ready": "b", "loops": "b"}
	inside := map[string][]string{"mem": fields[26:29], "swap": fields[26:29], "io": fields[30:33], "net": fields[33:39], "gpu": fields[39:44], "ctr": fields[44:50]}
	r := rand.New(rand.NewSource(1))
	var object func(names []string) string
	value := func(f string) string { // mostly of the right type: a wrong one is answered with 400
		switch in := inside[f]; {
		case r.Intn(150) == 0:
			return []string{"[]", "{}", "[null]", `"x"`, "true", "1e999"}[r.Intn(6)]
		case in != nil:
			return object(in)
		case f == "cores":
			return "[" + numbers[r.Intn(len(numbers))] + ",5]"
		case f == "disks":
			return "[" + object([]string{"name", "used", "total", "kind"}) + "," + object([]string{"name", "used", "total"}) + "]"
		case f == "list":
			return strings.Replace("["+strings.Repeat(object([]string{"name", "cpu", "mem", "health", "loops"})+",", r.Intn(40))+"]", ",]", "]", 1)
		case kinds[f] == "w":
			return words[r.Intn(len(words))]
		case kinds[f] == "b":
			return []string{"true", "false", "null"}[r.Intn(3)]
		}
		return numbers[r.Intn(len(numbers))]
	}
	object = func(names []string) string {
		var b []string
		for _, n := range names {
			if r.Intn(3) > 0 {
				b = append(b, fmt.Sprintf("%q:%s", n, value(n)))
			}
		}
		return "{" + strings.Join(b, ",") + "}"
	}
	h := testHub(t, t.TempDir())
	t0 := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	taken := 0
	for i := range 2000 {
		b := []string{fmt.Sprintf(`"id":%q`, []string{"desk", "guest", "constructor", "nas"}[r.Intn(4)])}
		for _, f := range fields[1:26] {
			if r.Intn(3) == 0 {
				b = append(b, fmt.Sprintf("%q:%s", f, value(f)))
			}
		}
		code, _ := h.post(h.token, "{"+strings.Join(b, ",")+"}")
		if code == 204 {
			taken++
		} else if code != 400 {
			t.Fatalf("answer %d", code)
		}
		now := t0.Add(time.Duration(i) * time.Second)
		for _, n := range h.nodes { // as if it had come at this moment
			if !n.seen.IsZero() {
				n.seen = now
			}
		}
		h.feed("web", steady("web", wire.Int(1000+i)), now)
		h.tick(now)
		if i%20 > 0 {
			if _, err := json.Marshal(h.state(now)); err != nil {
				t.Fatalf("message %d: %v", i, err)
			}
			continue
		}
		body, err := h.initMessage(now)
		if err == nil {
			var v struct {
				State struct {
					M map[string]struct {
						Color, Name, Short string
						Online             bool
						CPU                *float64
					}
				}
			}
			if err := json.Unmarshal(body, &v); err != nil {
				t.Fatalf("message %d makes invalid JSON: %v", i, err)
			}
			for id, m := range v.State.M {
				if !hexColor.MatchString(m.Color) || m.Name == "" || m.Short == "" || len([]rune(m.Name)) > 40 {
					t.Fatalf("%s: %+v", id, m)
				}
			}
			if m := v.State.M["web"]; !m.Online || m.CPU == nil || *m.CPU != 10 {
				t.Fatalf("the others suffer: %+v", m)
			}
		}
		if err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
	}
	h.save(t0.Add(2000 * time.Second))
	h.saveMembers()
	h2 := testHub(t, h.dir)
	h2.load(t0.Add(2001 * time.Second))
	if _, err := h2.initMessage(t0); err != nil || h2.nodes["guest"] == nil {
		t.Errorf("after a restart: %v, %v", err, h2.order)
	}
	if taken < 1000 {
		t.Errorf("only %d messages were taken: this test tests nothing", taken)
	}
	t.Logf("%d messages taken", taken)
}

func TestEverybodysFirstAlertComesFirst(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{"ping":[],"machines":[{"id":"a","name":"A"},{"id":"b","name":"B"}]}`)
	now := time.Now()
	m := steady("a", 1)
	for i := range 8 {
		m.Disks = append(m.Disks, wire.Disk{Name: fmt.Sprint("bay", i)})
	}
	m.Disks = append(m.Disks, wire.Disk{Name: "x", Used: 97, Total: 100}, wire.Disk{Name: "y", Used: 96, Total: 100}, wire.Disk{Name: "z", Used: 91, Total: 100})
	h.feed("a", m, now)
	m = steady("b", 1)
	m.Disks = []wire.Disk{{Name: "System", Used: 99, Total: 100}}
	h.feed("b", m, now)
	want := "crit a: 8 disks on A are missing: bay0, bay1, bay2 ...|crit b: Disk System on B is 99% full|crit a: 2 disks on A are full: x, y|warn a: Disk z on A is 91% full"
	if got := strings.Join(levels(h.alerts(now)), "|"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A counter that jumps by more than any network can carry is a mistake, not traffic.
func TestImpossibleTraffic(t *testing.T) {
	h := testHub(t, t.TempDir())
	t0 := time.Now()
	h.feed("nas", steady("nas", 1000), t0)
	h.feed("nas", steady("nas", 500*GB), t0.Add(time.Second))
	h.feed("nas", steady("nas", 500*GB+7), t0.Add(2*time.Second))
	if got := h.nodes["nas"].rxDay; got != 7 {
		t.Errorf("got %d bytes today", got)
	}
}
