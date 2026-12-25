package hub

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

func from(run string, total wire.Int) wire.Machine {
	m := steady("x", total)
	m.Run = run
	return m
}

func TestStrangersJoin(t *testing.T) {
	dir := t.TempDir()
	h := hubWith(t, dir, `{"machines":[{"id":"nas","name":"Media Box","color":"#123456"}]}`)
	now := time.Now().Truncate(time.Second)
	h.tick(now)
	if s := h.state(now); len(s.Order) != 0 || s.Order == nil {
		t.Errorf("a machine that is only listed in hub.json is shown before it has reported: %v", s.Order)
	}
	h.post(h.token, `{"id":"nas"}`)
	if code, msg := h.post(h.token, `{"id":"pi","name":"Kitchen Pi","cpu":7}`); code != 204 {
		t.Fatalf("%d %s", code, msg)
	}
	h.tick(now.Add(time.Second))
	s := h.state(now.Add(time.Second))
	if !reflect.DeepEqual(s.Order, []string{"nas", "pi"}) || s.M["pi"].Name != "Kitchen Pi" || !s.M["pi"].Online || s.M["pi"].Color != palette[0].hex || s.M["nas"].Color != "#123456" {
		t.Errorf("got %v %+v", s.Order, s.M["pi"])
	}
	if code, _ := h.post(h.token, `{"id":"pi","name":"Garage Pi","cpu":7}`); code != 204 || h.nodes["pi"].Name != "Garage Pi" {
		t.Error("a new name is not taken over")
	}
	h.saveMembers()

	// after a restart everybody is still there, also those who are off right now
	h = hubWith(t, dir, `{"machines":[{"id":"nas","name":"Media Box"}]}`)
	if !reflect.DeepEqual(h.order, []string{"nas", "pi"}) || h.nodes["pi"].Name != "Garage Pi" || h.nodes["pi"].Color != palette[0].hex {
		t.Errorf("got %v %+v", h.order, h.nodes["pi"])
	}
	// later it gets an entry of its own, with a colour that somebody else had
	h = hubWith(t, dir, `{"machines":[{"id":"tv","name":"TV","color":"blue"},{"id":"pi","short":"Pi"}]}`)
	if n := h.nodes["pi"]; !reflect.DeepEqual(h.order, []string{"tv", "pi", "nas"}) || n.Name != "Garage Pi" || n.short != "Pi" || n.Color == palette[0].hex {
		t.Errorf("got %v %+v", h.order, n.member)
	}
	h = hubWith(t, dir, `{"join":false,"machines":[{"id":"tv"}]}`)
	if code, msg := h.post(h.token, `{"id":"pi"}`); code != 403 || !strings.Contains(msg, "hub.json") || len(h.order) != 1 {
		t.Errorf("got %d %s, %v", code, msg, h.order)
	}
}

func TestDamagedMemberFile(t *testing.T) {
	for _, text := range []string{"", "{", `[{"id":"a"`, `[{"id":"<b>","color":"#ffffff"},{"id":"ok","name":"ok","color":"red\"onload"}]`, "null", `[{"id":"a","color":"#2ca9e4"},{"id":"a","color":"#2ca9e4"}]`} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "machines.json"), []byte(text), 0o644)
		h := hubWith(t, dir, `{}`)
		if len(h.order) > 1 || len(h.order) != len(h.nodes) {
			t.Errorf("%q: got %v", text, h.order)
		}
		if code, _ := h.post(h.token, `{"id":"new"}`); code != 204 {
			t.Errorf("%q: nobody can join any more", text)
		}
	}
}

func TestSixteenColoursAndNoMore(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{}`)
	seen := map[string]bool{}
	for i := range maxMachines {
		id := fmt.Sprint("m", i)
		if code, msg := h.post(h.token, `{"id":"`+id+`"}`); code != 204 {
			t.Fatalf("machine %d: %d %s", i, code, msg)
		}
		n := h.nodes[id]
		seen[fmt.Sprint(n.Color, n.Alt)] = true
		if n.Alt != (i >= len(palette)) {
			t.Errorf("machine %d: alt %v", i, n.Alt)
		}
	}
	if len(seen) != maxMachines {
		t.Errorf("only %d different looks", len(seen))
	}
	if code, msg := h.post(h.token, `{"id":"onemore"}`); code != 403 || !strings.Contains(msg, "16") {
		t.Errorf("got %d %s", code, msg)
	}
	// one leaves: the others keep their colours, the next one gets the free one
	was := h.nodes["m5"].Color
	if err := h.remove("m2", false, time.Now()); err == nil {
		t.Error("a machine that is still sending was removed")
	}
	if err := h.remove("m2", false, time.Now().Add(time.Minute)); err != nil {
		t.Error(err)
	}
	h.post(h.token, `{"id":"onemore"}`)
	if h.nodes["m5"].Color != was || h.nodes["onemore"].Color != palette[2].hex || h.nodes["onemore"].Alt || h.order[15] != "onemore" {
		t.Errorf("got %+v", h.nodes["onemore"].member)
	}
}

func TestRemove(t *testing.T) {
	h := testHub(t, t.TempDir())
	now := time.Now()
	if err := h.remove("web", true, now); err == nil || !strings.Contains(err.Error(), "hub.json") {
		t.Errorf("got %v", err)
	}
	if err := h.remove("nobody", true, now); err == nil {
		t.Error("removed a machine that does not exist")
	}
}

// Two machines with the same id (a cloned disk, two "raspberrypi"): the first keeps its place and its totals.
func TestTwins(t *testing.T) {
	h := testHub(t, t.TempDir())
	n, t0 := h.nodes["nas"], time.Now()
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	refused := 0
	for s := range 20 {
		if h.accept(n, from("first", wire.Int(1000+s)), at(s*1000)) != nil {
			t.Fatal("the first one must stay")
		}
		if h.accept(n, from("second", 900*GB+wire.Int(s)), at(s*1000+400)) != nil {
			refused++
		}
	}
	if refused != 20 || n.rxDay != 19 {
		t.Errorf("refused %d times, %d bytes today", refused, n.rxDay)
	}
	if got := levels(h.alerts(at(19500))); len(got) != 1 || !strings.Contains(got[0], "Two machines") {
		t.Errorf("got %v", got)
	}
	// the first one goes away: the second one gets the place, and the warning ends
	for s := 20; s < 40; s++ {
		h.accept(n, from("second", 900*GB+wire.Int(s)), at(s*1000+400))
	}
	if n.m.Run != "second" || len(h.alerts(at(39500))) != 0 {
		t.Errorf("run %q, alerts %v", n.m.Run, levels(h.alerts(at(39500))))
	}
}

// A collector that is restarted gets a new run id. That must cost no more than a few seconds and raise no warning.
func TestRestartedCollector(t *testing.T) {
	h := testHub(t, t.TempDir())
	n, t0 := h.nodes["nas"], time.Now()
	lost := 0
	for s := range 60 {
		run := "before"
		if s >= 30 {
			run = "after"
		}
		now := t0.Add(time.Duration(s) * time.Second)
		if h.accept(n, from(run, wire.Int(1000+s)), now) != nil {
			lost++
		}
		if a := h.alerts(now); len(a) > 0 {
			t.Fatalf("after %d s: %v", s, levels(a))
		}
	}
	if lost > 2 || n.m.Run != "after" || n.rxDay != 59 {
		t.Errorf("%d messages lost, run %q, %d bytes today", lost, n.m.Run, n.rxDay)
	}
}

// A device that reports only every 20 seconds is online in between, and its graph has no holes.
func TestSlowReporter(t *testing.T) {
	h := testHub(t, t.TempDir())
	n, t0 := h.nodes["nas"], time.Now()
	m := steady("nas", 5)
	m.Every = 20
	h.accept(n, m, t0)
	if !n.online(t0.Add(50*time.Second)) || n.online(t0.Add(61*time.Second)) {
		t.Error("online is judged by the wrong clock")
	}
	if a, b := n.values(t0.Add(21*time.Second)), n.values(t0.Add(23*time.Second)); a["cpu"] != 10 || b["cpu"] == 10 {
		t.Errorf("the graph shows %v and then %v", a["cpu"], b["cpu"])
	}
	if a := h.alerts(t0.Add(79 * time.Second)); len(a) != 0 {
		t.Errorf("too early: %v", levels(a))
	}
	if a := h.alerts(t0.Add(81 * time.Second)); len(a) != 1 {
		t.Errorf("too late: %v", levels(a))
	}
}

func TestShortNames(t *testing.T) {
	for _, c := range [][2]string{
		{"PC|Studio North|Studio South", "PC|North|South"},
		{"Media Server|Backup Server|Laptop", "Media|Backup|Laptop"},
		{"Node 1|Node 2|Node 3", "Node 1|Node 2|Node 3"},
		{"Living Room Pi", "Living Room Pi"},
		{"Raspberry Pi 4|Raspberry Pi 5", "Pi 4|Pi 5"},
		{"proxmox-node-01|proxmox-node-02|nas", "node-01|node-02|nas"},
		{"ubuntu-server|Ubuntu_desktop", "server|desktop"},
		{"Media Server|Media Player|Backup Server", "Server|Player|Backup"},
		{"Application Server|Application Server", "Application Server|Application Server"},
		{"Proxmox East|Office East|Proxmox West", "East|Office|West"},
		{"", ""},
	} {
		if got := strings.Join(shortNames(strings.Split(c[0], "|")), "|"); got != c[1] {
			t.Errorf("%s: got %s, want %s", c[0], got, c[1])
		}
	}
}

func TestConfig(t *testing.T) {
	t.Setenv("TZ", "")
	cfg, err := parseConfig([]byte(`{}`))
	if err != nil || cfg.TZ != "UTC" || !cfg.Join || cfg.Router != "auto" || cfg.Alerts.DiskFull != 95 || len(cfg.Ping) != 2 {
		t.Errorf("got %+v, %v", cfg, err)
	}
	t.Setenv("TZ", "Europe/Berlin")
	cfg, err = parseConfig([]byte("\xef\xbb\xbf" + `{"alerts":{"memory":80},"ping":[],"router":""}`))
	if err != nil || cfg.TZ != "Europe/Berlin" || cfg.Alerts.Memory != 80 || cfg.Alerts.DiskFull != 95 || len(cfg.Ping) != 0 || cfg.Router != "" {
		t.Errorf("got %+v, %v", cfg, err)
	}
	for in, want := range map[string]string{
		"{\n\"titel\":\"x\"}":                        "line 2",
		"{\n\n\"title\":\"x\",\n}":                   "line 4",
		`{"title":5}`:                                "title",
		`{"tz":"Moon"}`:                              "Europe/Berlin",
		`{"machines":[{"id":"My NAS"}]}`:             "My NAS",
		`{"machines":[{"id":"a"},{"id":"a"}]}`:       "twice",
		`{"machines":[{"id":"a","color":"red;x"}]}`:  "violet",
		`{"ping":["one.one.one.one"]}`:               "IPv4",
		`{"router":"fritz.box"}`:                     "router",
		`{"panels":[["../hub"]]}`:                    "panel",
		`{"panels":[["a"],["b"],["c"],["d"],["e"]]}`: "4 columns",
		`{"panels":[["a","b","c"]]}`:                 "1 or 2",
		`{"alerts":{"ignoreContainers":["["]}}`:      "ignoreContainers",
		`{"machines":[` + strings.TrimSuffix(strings.Repeat(`{"id":"a"},`, 17), ",") + `]}`: "17 machines",
	} {
		if _, err := parseConfig([]byte(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, should mention %q", in, err, want)
		}
	}
	// A mistake in the file must not take the wall down.
	file, page := filepath.Join(t.TempDir(), "hub.json"), fstest.MapFS{"panels/cpu.js": {}}
	for text, want := range map[string]string{`{"title":"My Lab","panels":[["cpu","nonsense"]]}`: "nonsense", `{"title":"My Lab",}`: "line 1", `{"title":"My Lab","tz":"Moon"}`: "Moon"} {
		os.WriteFile(file, []byte(text), 0o644)
		cfg, _, err := loadConfig(file, page)
		if err == nil || !strings.Contains(err.Error(), want) || cfg.Title != "Donut Wall" || !cfg.Join || cfg.TZ != "Europe/Berlin" {
			t.Errorf("%s: got %+v, %v", text, cfg, err)
		}
	}
	os.WriteFile(file, []byte(`{"title":"My Lab","panels":[["cpu"]]}`), 0o644)
	if cfg, _, err := loadConfig(file, page); err != nil || cfg.Title != "My Lab" {
		t.Errorf("got %+v, %v", cfg, err)
	}
	if cfg, _, err := loadConfig(file+"x", page); err != nil || cfg.Title != "Donut Wall" {
		t.Errorf("without a file: got %+v, %v", cfg, err)
	}
}

func TestIgnoredContainers(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{"machines":[{"id":"nas"}],"alerts":{"ignoreContainers":["test-*"]}}`)
	m := steady("nas", 1)
	m.Ctr = &wire.Ctr{Running: 2, Unhealthy: 2, Ready: true, List: []wire.Container{{Name: "test-7", Health: "unhealthy"}, {Name: "db", Health: "unhealthy"}}}
	h.feed("nas", m, time.Now())
	if c := h.nodes["nas"].m.Ctr; c.Unhealthy != 1 || c.List[0].Health != "" || c.List[1].Health != "unhealthy" {
		t.Errorf("got %+v", c)
	}
}

// Where pinging is not allowed the wall must not claim that the internet is down.
func TestPingNotAllowed(t *testing.T) {
	h := testHub(t, t.TempDir())
	h.wan.blocked = true
	t0 := time.Now().Truncate(time.Second)
	for i := range 30 {
		h.tick(t0.Add(time.Duration(i) * time.Second))
	}
	if got := levels(h.alerts(t0.Add(30 * time.Second))); len(got) != 1 || !strings.HasPrefix(got[0], "info wan") {
		t.Errorf("got %v", got)
	}
	if h.state(t0).Wan != nil {
		t.Error("the page is told numbers that do not exist")
	}
	h = hubWith(t, t.TempDir(), `{"ping":[]}`)
	h.tick(t0)
	h.tick(t0.Add(time.Minute))
	h.save(t0)
	if h.wan != nil || h.state(t0).Wan != nil || len(h.alerts(t0)) != 0 {
		t.Error("the internet is watched although it should not be")
	}
}

func TestToken(t *testing.T) {
	t.Setenv("DONUTWALL_TOKEN", "")
	dir := t.TempDir()
	if _, err := loadToken(dir, false); err == nil {
		t.Error("there is no token yet")
	}
	a, err := loadToken(dir, true)
	b, err2 := loadToken(dir, false)
	if err != nil || err2 != nil || a != b || len(a) < 32 {
		t.Errorf("got %q %v, %q %v", a, err, b, err2)
	}
	t.Setenv("DONUTWALL_TOKEN", "short")
	if _, err := loadToken(dir, true); err == nil {
		t.Error("a short token was accepted")
	}
	t.Setenv("DONUTWALL_TOKEN", "0123456789abcdef")
	if a, _ := loadToken(dir, true); a != "0123456789abcdef" {
		t.Errorf("got %q", a)
	}
}

// A collector that knows only the speed and no counters still gets a total for today.
func TestTodayWithoutCounters(t *testing.T) {
	h := testHub(t, t.TempDir())
	t0 := time.Now()
	for s := range 61 {
		h.feed("nas", wire.Machine{Net: &wire.Net{Rx: 1000, Tx: 10}}, t0.Add(time.Duration(s)*time.Second))
	}
	h.feed("nas", wire.Machine{Net: &wire.Net{Rx: 1000, Tx: 10}}, t0.Add(time.Hour)) // nobody knows what was in between
	if n := h.nodes["nas"]; n.rxDay != 60000 || n.txDay != 600 {
		t.Errorf("got %d down and %d up", n.rxDay, n.txDay)
	}
}

// hub.json names a panel whose file comes a moment later, or was misspelt: that must heal by itself.
func TestPanelComesLater(t *testing.T) {
	page := fstest.MapFS{"panels/cpu.js": {}}
	file := filepath.Join(t.TempDir(), "hub.json")
	os.WriteFile(file, []byte(`{"panels":[["cpu","load"]]}`), 0o644)
	if _, _, err := loadConfig(file, page); err == nil {
		t.Fatal("the panel does not exist yet")
	}
	page["panels/load.js"] = &fstest.MapFile{}
	if cfg, _, err := loadConfig(file, page); err != nil || len(cfg.Panels) != 1 {
		t.Errorf("got %v, %v", cfg.Panels, err)
	}
}
