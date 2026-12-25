package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// What is on the disk: restarts, updates, wrong clocks and damaged files must not cost more than they have to.

// live lets Media Box and the hub run from one second to another. The load of the processor is the number of the minute.
func (h *hub) live(from, to int) {
	for s := from; s < to; s++ {
		h.feed("nas", says(fmt.Sprintf(`"uptime":1e6,"cpu":%d,"net":{"rxTot":%d,"txTot":%d}`, s/60, 1000000+s, 500000+s)), at(s))
		if h.wan != nil {
			h.wan.res[0] = pingResult{3.5, time.Now().Add(time.Hour)} // does not get old, however busy the computer is
		}
		h.tick(at(s))
	}
	h.flush()
}

// same compares pairs of what there is and what there should be.
func same(t *testing.T, when string, pairs map[string][2]string) {
	t.Helper()
	for what, p := range pairs {
		if p[0] != p[1] {
			t.Errorf("%s, %s: got %.300s, want %.300s", when, what, p[0], p[1])
		}
	}
}

// The first version of this program wrote its files like this. Whoever updates must not lose the history.
func TestFilesOfTheFirstVersion(t *testing.T) {
	dir, minutes := t.TempDir(), ""
	for i := range 3 { // 05:57, 05:58 and 05:59
		minutes += fmt.Sprintf("\n"+`{"d":{"desk":{"busy":null,"cpu":null,"gpu":null,"mem":null,"rd":null,"rx":null,"temp":null,"tx":null,"wr":null},"nas":{"busy":3,"cpu":%d,"gpu":null,"mem":25,"rd":1,"rx":4,"temp":41,"tx":5,"wr":2},"wan":{"rtt":3.5}},`+
			`"date":"2026-12-24","day":{"desk":[0,0,0,0,-62135596800],"nas":[%d,60,%d,760,%d]},"t":%d}`+"\n", 10+i, 100+i, 7000+i, at(60*i-120).Unix(), at(60*i-180).Unix())
	}
	os.WriteFile(filepath.Join(dir, "minutes-2026-12-24.jsonl"), []byte(minutes), 0o644)
	os.WriteFile(filepath.Join(dir, "last.json"), []byte(`{"nodes":{"nas":{"m":{"id":"nas","name":"","cpuModel":"Core i5","gpuModel":null,"online":false,"lastSeen":0,"uptime":1000,"cpu":13,"cores":[10,15.5],"mhz":3900,"temp":41,"load":0.5,
		"mem":{"used":25,"cached":25,"total":100},"swap":{"used":0,"total":0},"disks":[{"name":"System","used":40,"total":100,"kind":"ssd"}],"io":{"rd":1,"wr":2,"busy":3},"net":{"rx":4,"tx":5,"link":100,"rxDay":0,"txDay":0,"rxTot":7180,"txTot":880},
		"gpu":null,"psi":{"cpu":0,"io":1,"mem":0},"ctr":{"running":1,"stopped":0,"unhealthy":0,"starting":0,"ready":true,"list":[{"name":"db","cpu":0.5,"mem":1000,"health":"healthy"}]}},"seen":1798092000000,"rxTot":7180,"txTot":880}},
		"pings":[4.5,null,5.5],"recent":{"desk":{"cpu":[null,null,null]},"nas":{"cpu":[12,12,13],"gpu":[null,null,null]},"wan":{"rtt":[1.5,null,2.5]}},"t":1798092000}`), 0o644)
	h := testHub(t, dir)
	h.load(at(2))
	n := h.nodes["nas"]
	same(t, "after the update", map[string][2]string{
		"24 hours of the machine":            {tail(n.day["cpu"], 4), "[NaN 10 11 12]"},
		"24 hours of pings":                  {tail(h.wan.day, 4), "[NaN 3.5 3.5 3.5]"},
		"minutes in which somebody watched":  {tail(h.on, 4), "[NaN 1 1 1]"},
		"15 minutes of the machine":          {tail(n.recent["cpu"], 6), "[NaN 12 12 13 NaN NaN]"},
		"15 minutes of pings":                {tail(h.wan.recent, 6), "[NaN 1.5 NaN 2.5 NaN NaN]"},
		"the last hour for the distribution": {tail(h.wan.hour, 6), "[NaN 4.5 NaN 5.5 NaN NaN]"},
	})
	var got map[string]any
	b, _ := json.Marshal(h.state(at(2)).M["nas"])
	json.Unmarshal(b, &got)
	compare(t, "nas", got, `{"id":"nas","name":"Media Box","short":"Media Box","color":"`+palette[2].hex+`","alt":false,"always":true,"online":true,"lastSeen":1798092000000,"cpuModel":"Core i5","uptime":1000,"cpu":13,"cores":[10,15.5],
		"mhz":3900,"temp":41,"load":0.5,"mem":{"used":25,"cached":25,"total":100},"swap":{"used":0,"total":0},"disks":[{"name":"System","used":40,"total":100,"kind":"ssd"}],"io":{"rd":1,"wr":2,"busy":3},
		"net":{"rx":4,"tx":5,"link":100,"rxDay":102,"txDay":60},"gpu":null,"psi":{"cpu":0,"io":1,"mem":0},"ctr":{"running":1,"stopped":0,"unhealthy":0,"starting":0,"ready":true,"list":[{"name":"db","cpu":0.5,"mem":1000,"health":"healthy"}]}}`)
	h.feed("nas", says(`"net":{"rxTot":7502,"txTot":770}`), at(3))
	if n.rxDay != 602 || n.txDay != 70 {
		t.Errorf("the count for today goes on with %d and %d bytes, want 602 and 70", n.rxDay, n.txDay)
	}
}

// Whoever is not happy with an update goes back. Then the first version, with these types, must be able to read what we wrote.
func TestTheFirstVersionCanReadOurFiles(t *testing.T) {
	type machine struct {
		ID, Name, CPUModel string
		GPUModel           *string
		Online             bool
		LastSeen           int64
		Uptime, CPU        float64
		Cores              []float64
		MHz, Temp, Load    *float64
		Mem                struct{ Used, Cached, Total int64 }
		Swap               struct{ Used, Total int64 }
		Disks              []struct {
			Name, Kind  string
			Used, Total int64
		}
		IO  struct{ Rd, Wr, Busy float64 }
		Net struct {
			Rx, Tx       float64
			Link         int
			RxDay, TxDay int64
			RxTot, TxTot uint64
		}
		GPU *struct {
			Pct, Temp, Watts, WattsMax, Fan float64
			MemUsed, MemTotal               int64
		}
		PSI *struct{ CPU, IO, Mem float64 }
		Ctr *struct {
			Running, Stopped, Unhealthy, Starting int
			Ready                                 bool
			List                                  []struct {
				Name, Health string
				CPU          float64
				Mem          int64
				Loops        bool
			}
		}
	}
	var last struct {
		T      int64
		Recent map[string]map[string][]*float64
		Pings  []*float64
		Nodes  map[string]struct {
			M            *machine
			Seen         int64
			RxTot, TxTot uint64
		}
	}
	h := testHub(t, t.TempDir())
	h.live(0, 121)
	h.feed("desk", says(``), at(125)) // nothing was measured
	h.feed("nas", says(`"name":"Media Box","always":true,"every":2,"run":"abc","gateway":"192.168.1.1","gpuModel":"RTX 3060","cpu":7,"cores":[1.5],"net":{"rx":0.5,"link":1000,"rxTot":2000000,"txTot":600000},
		"gpu":{"pct":5},"ctr":{"ready":true,"running":1,"list":[{"name":"db"}]}`), at(125))
	h.save(at(125))
	b, _ := os.ReadFile(h.file("last.json"))
	if err := json.Unmarshal(b, &last); err != nil {
		t.Fatalf("last.json: %v", err)
	}
	if n := last.Nodes["nas"]; last.T != at(120).Unix() || len(last.Pings) != 3600 || len(last.Recent["wan"]["rtt"]) != 900 || len(last.Recent["nas"]["cpu"]) != 900 || *last.Recent["nas"]["cpu"][899] != 2 ||
		n.M.CPU != 7 || *n.M.GPUModel != "RTX 3060" || n.M.Ctr.List[0].Name != "db" || n.Seen != at(125).UnixMilli() || n.RxTot != 2000000 || n.TxTot != 600000 || last.Nodes["desk"].M.Cores == nil {
		t.Errorf("last.json is not what the first version wrote: %+v", last.Nodes)
	}
	b, _ = os.ReadFile(h.file("minutes-2026-12-24.jsonl"))
	lines := strings.Fields(string(b))
	for i, text := range lines {
		var line struct {
			T    int64
			D    map[string]map[string]*float64
			Date string
			Day  map[string][5]int64
		}
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			t.Fatalf("minute %d: %v", i, err)
		}
		if len(line.D) != 4 || *line.D["nas"]["cpu"] != float64(i) || *line.D["wan"]["rtt"] != 3.5 || line.D["desk"]["cpu"] != nil || line.T != at(60*i).Unix() || line.Date != "2026-12-24" ||
			line.Day["nas"] != [5]int64{int64(60*i + 60), int64(60*i + 60), int64(1000060 + 60*i), int64(500060 + 60*i), at(60*i + 60).Unix()} {
			t.Errorf("minute %d is not what the first version wrote: %s", i, text)
		}
	}
	if len(lines) != 2 {
		t.Errorf("%d minutes were written, want 2", len(lines))
	}
}

// The files change at midnight UTC. That is in the middle of the day for the wall, and must not tear a hole into it.
func TestRestartAfterMidnightUTC(t *testing.T) {
	const midnight = 18 * 3600 // seconds after 06:00
	dir := t.TempDir()
	h := testHub(t, dir)
	h.live(midnight-180, midnight+181)
	h.save(at(midnight + 180))
	for _, name := range []string{"minutes-2026-12-24.jsonl", "minutes-2026-12-25.jsonl"} {
		if b, _ := os.ReadFile(h.file(name)); len(strings.Fields(string(b))) != 3 {
			t.Errorf("%s has %d minutes, want 3", name, len(strings.Fields(string(b))))
		}
	}
	h = testHub(t, dir)
	h.load(at(midnight + 181))
	if got, want := tail(h.nodes["nas"].day["cpu"], 7), "[NaN 1077 1078 1079 1080 1081 1082]"; got != want || h.nodes["nas"].rxDay != 360 {
		t.Errorf("got %s and %d bytes today, want %s and 360", got, h.nodes["nas"].rxDay, want)
	}
}

// At midnight in its own time zone the wall starts a new day, also when it was off just then. Half of the traffic came before it.
func TestRestartAfterMidnight(t *testing.T) {
	const midnight = 12*3600 + 1800 // 18:30 UTC, seconds after 06:00
	dir := t.TempDir()
	h := testHub(t, dir)
	h.live(midnight-180, midnight-59) // the last minute is written a minute before midnight
	h = testHub(t, dir)
	h.load(at(midnight + 60))
	if got := h.nodes["nas"].rxDay; got != 0 {
		t.Errorf("%d bytes of yesterday count for today", got)
	}
	h.feed("nas", says(fmt.Sprintf(`"net":{"rxTot":%d}`, 1000000+midnight-60+1200)), at(midnight+60))
	if got := h.nodes["nas"].rxDay; got != 600 {
		t.Errorf("%d bytes today, want 600", got)
	}
}

// The wall runs over midnight: both directions of the traffic start anew.
func TestTodayBeginsAtMidnight(t *testing.T) {
	const midnight = 12*3600 + 1800 // 18:30 UTC, seconds after 06:00
	h := testHub(t, t.TempDir())
	h.live(midnight-20, midnight)
	before := h.nodes["nas"].txDay
	h.live(midnight, midnight+31)
	if n := h.nodes["nas"]; before != 19 || n.rxDay != 30 || n.txDay != 30 {
		t.Errorf("%d bytes were sent before midnight, %d received and %d sent after it, want 19, 30 and 30", before, n.rxDay, n.txDay)
	}
}

// After some days without the hub its minutes are too old, but last.json still knows the counters. Else everything since the start of the machine is "today".
func TestOnlyLastJSONIsLeft(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	h.live(0, 61)
	h.save(at(60))
	os.Remove(h.file("minutes-2026-12-24.jsonl"))
	h = testHub(t, dir)
	h.load(at(62))
	h.feed("nas", says(`"net":{"rxTot":1000160,"txTot":500110}`), at(62))
	if n := h.nodes["nas"]; n.rxDay != 100 || n.txDay != 50 {
		t.Errorf("%d and %d bytes today, want 100 and 50", n.rxDay, n.txDay)
	}
}

// A full disk or a power cut can leave anything in the files. The hub must start, and use what is still good.
func TestDamagedHistory(t *testing.T) {
	for _, text := range []string{"", "{", "null", "[]", `"x"`, "{}", `{"t":"yesterday"}`, `{"t":1e300}`, `{"t":-1}`, `{"recent":{"nas":{"cpu":["x"]}}}`, `{"recent":{"nas":{"cpu":null,"color":[1]},"wan":{"cpu":[1]}}}`,
		`{"nodes":{"nas":null}}`, `{"nodes":{"nas":{"m":null,"seen":5}}}`, `{"nodes":{"nas":{"m":{"cpu":1e9,"temp":1e9,"cores":[],"disks":[]},"seen":1798092120000}}}`, strings.Repeat("\x00", 5000)} {
		dir := t.TempDir()
		h := testHub(t, dir)
		h.live(0, 121)
		f, _ := os.OpenFile(h.file("minutes-2026-12-24.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
		f.WriteString("\x00\x00\n{}\nnull\n[1]\n" + `{"t":"x"}` + "\n" + `{"d":{"nas":5}}` + "\n" + `{"t":1798092060,"d":{"nas":{"cpu":"x"}}}` + "\n")
		f.Close()
		os.WriteFile(h.file("last.json"), []byte(text), 0o644)
		h = testHub(t, dir)
		h.load(at(122))
		n := h.nodes["nas"]
		if got := tail(n.day["cpu"], 3); got != "[NaN 0 1]" || n.rxDay != 120 {
			t.Errorf("%.40q: the minutes are %s, %d bytes today", text, got, n.rxDay)
		}
		if m := h.state(at(122)).M["nas"]; m != nil && (m.Temp != nil || m.CPU != nil && *m.CPU > 100) {
			t.Errorf("%.40q: the page gets impossible numbers: %+v", text, m)
		}
		if h.live(122, 181); !h.state(at(181)).M["nas"].Online || tail(n.recent["cpu"], 1) != "[3]" {
			t.Errorf("%.40q: the wall does not go on", text)
		}
	}
}

// Somebody has taken a machine out of hub.json. Its old lines are there for two more weeks, and nobody must stumble over them.
func TestHistoryOfUnknownMachines(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	h.live(0, 121)
	h.save(at(121))
	h = hubWith(t, dir, `{"ping":[],"machines":[{"id":"desk"}]}`)
	h.load(at(122))
	h.tick(at(122))
	if first, _ := h.watch(t); len(first.Day) != 2 || len(first.Recent) != 1 || first.Day["desk"] == nil || first.Recent["desk"] == nil {
		t.Errorf("history of %d machines and the internet, want only desk and hub", len(first.Day))
	}
}

// "Down for 3 hours today" may only count minutes in which somebody was looking, before and after a restart.
func TestWhenTheInternetWasWatched(t *testing.T) {
	for _, c := range []struct {
		config  string
		blocked bool
		want    string
	}{
		{testConfig, false, "[NaN 1 1]"},
		{testConfig, true, "[NaN NaN NaN]"}, // this system does not let us ping
		{`{"ping":[],"machines":[{"id":"nas"}]}`, false, "[NaN NaN NaN]"},
	} {
		dir := t.TempDir()
		h := hubWith(t, dir, c.config)
		if h.wan != nil {
			h.wan.blocked = c.blocked
		}
		h.live(0, 121)
		if got := tail(h.on, 3); got != c.want {
			t.Errorf("blocked %v, %.20s: got %s, want %s", c.blocked, c.config, got, c.want)
		}
		h = hubWith(t, dir, c.config)
		if h.load(at(122)); tail(h.on, 3) != c.want {
			t.Errorf("blocked %v, %.20s: got %s after a restart, want %s", c.blocked, c.config, tail(h.on, 3), c.want)
		}
	}
}

// The server slept for five minutes, or was too busy. Every graph has to show that as a gap, or all that is older moves to a wrong time.
func TestTheHubStoodStill(t *testing.T) {
	h := testHub(t, t.TempDir())
	h.live(0, 90)
	h.live(390, 392)
	n, gap := h.nodes["nas"], strings.Repeat("NaN ", 300)
	same(t, "after five minutes", map[string][2]string{
		"15 minutes of the machine":          {tail(n.recent["cpu"], 303), "[1 " + gap + "6 6]"},
		"15 minutes of pings":                {tail(h.wan.recent, 303), "[3.5 " + gap + "3.5 3.5]"},
		"the last hour for the distribution": {tail(h.wan.hour, 303), "[3.5 " + gap + "3.5 3.5]"},
		"24 hours of the machine":            {tail(n.day["cpu"], 7), "[NaN 0 1 NaN NaN NaN NaN]"},
		"24 hours of pings":                  {tail(h.wan.day, 7), "[NaN 3.5 3.5 NaN NaN NaN NaN]"},
		"minutes in which somebody watched":  {tail(h.on, 7), "[NaN 1 1 NaN NaN NaN NaN]"},
	})
	h = testHub(t, t.TempDir())
	h.live(0, 90)
	h.live(91, 181)
	same(t, "after one lost second", map[string][2]string{
		"15 minutes of the machine": {tail(h.nodes["nas"].recent["cpu"], 92), "[1 NaN" + strings.Repeat(" 1", 29) + strings.Repeat(" 2", 60) + " 3]"},
		"24 hours of the machine":   {tail(h.nodes["nas"].day["cpu"], 4), "[NaN 0 1 2]"},
	})
}

// Time sync moves the clock back by a second or two. No second may be drawn twice, and no minute be replaced by the rest of it.
func TestClockSetBackALittle(t *testing.T) {
	for moment, back := range map[int]int{90: 2, 120: 2, 121: 2, 100: 9} { // within a minute, and just when the second minute has been written
		dir := t.TempDir()
		h := testHub(t, dir)
		_, next := h.watch(t)
		h.live(0, moment+1)
		h.live(moment-back, 181)
		seconds, minutes := 0, 0
		for e := next(); e.Name != ""; e = next() {
			if seconds++; e.Minute != nil {
				minutes++
			}
		}
		n, when := h.nodes["nas"], fmt.Sprintf("%d s back from second %d", back, moment)
		if seconds != 181 || minutes != 3 || drawn(n.recent["cpu"]) != 181 || tail(n.day["cpu"], 4) != "[NaN 0 1 2]" {
			t.Errorf("%s: the page got %d seconds and %d minutes, %d seconds are in the graph, minutes %s", when, seconds, minutes, drawn(n.recent["cpu"]), tail(n.day["cpu"], 4))
		}
		h = testHub(t, dir)
		h.load(at(182))
		same(t, when+" and after a restart", map[string][2]string{"minutes": {tail(h.nodes["nas"].day["cpu"], 4), "[NaN 0 1 2]"}, "watched": {tail(h.on, 4), "[NaN 1 1 1]"}})
	}
}

// The clock was hours ahead after a power cut and is corrected now. What was drawn at the wrong time has to go, also on open pages.
func TestClockSetBackALot(t *testing.T) {
	for before, want := range map[int]struct { // seconds of history from before the power cut
		pings   int
		day, on string
	}{
		0:   {2, "[NaN NaN NaN NaN NaN]", "[NaN NaN NaN NaN NaN]"},
		121: {123, "[NaN 0 1 NaN NaN]", "[NaN 1 1 NaN NaN]"},
	} {
		dir := t.TempDir()
		h := testHub(t, dir)
		if before > 0 {
			h.live(0, before)
			h.save(at(before))
			h = testHub(t, dir)
		}
		const ahead = 330 * 60
		h.load(at(ahead))
		h.live(ahead, ahead+61)
		h.feed("desk", message(5, 1), at(ahead+61))
		h.live(ahead+61, ahead+62)
		h.nodes["desk"].seen = at(100) // it was switched off long ago, whatever the clock says
		_, next := h.watch(t)
		h.live(240, 242)
		if e := next(); e.Name != "reload" {
			t.Errorf("%d s of history: open pages still show the old graphs, they got %q", before, e.Name)
		}
		same(t, fmt.Sprint(before, " s of history"), map[string][2]string{
			"15 minutes of the machine":          {tail(h.nodes["nas"].recent["cpu"], 1), "[4]"},
			"15 minutes of one that is off now":  {fmt.Sprint(drawn(h.nodes["desk"].recent["cpu"])), "0"},
			"15 minutes of pings":                {fmt.Sprint(drawn(h.wan.recent), tail(h.wan.recent, 3)), fmt.Sprint(want.pings, "[NaN 3.5 3.5]")},
			"the last hour for the distribution": {fmt.Sprint(drawn(h.wan.hour)), fmt.Sprint(want.pings)},
			"24 hours of the machine":            {tail(h.nodes["nas"].day["cpu"], 5), want.day},
			"minutes in which somebody watched":  {tail(h.on, 5), want.on},
		})
		if first, _ := h.watch(t); *first.Recent["nas"]["cpu"][899] != 4 {
			t.Errorf("%d s of history: new viewers get the old graphs", before)
		}
	}
}

// The clock was ahead when that was saved. The machine has been off for long, but would be "on" until the clock has caught up.
func TestSeenInTheFuture(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	h.live(0, 2)
	h.feed("nas", message(5, 1), at(5*3600))
	h.save(at(1))
	h = testHub(t, dir)
	h.load(at(60))
	if m := h.state(at(71)).M["nas"]; m.Online || m.LastSeen != at(60).UnixMilli() {
		t.Errorf("online %v, last seen %v", m.Online, time.UnixMilli(m.LastSeen).UTC())
	}
}

// The clock is behind after a power cut. What was saved "in the future" must not be drawn as if it had just happened.
func TestFilesFromTheFuture(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	h.live(0, 121)
	h.save(at(121))
	h = testHub(t, dir)
	h.load(at(-1200))
	if n := h.nodes["nas"]; drawn(n.recent["cpu"]) != 0 || drawn(n.day["cpu"]) != 0 || drawn(h.wan.recent) != 0 || drawn(h.on) != 0 || n.online(at(-1200)) {
		t.Errorf("20 minutes before: %d seconds, %d minutes, %d pings, %d watched, online %v", drawn(n.recent["cpu"]), drawn(n.day["cpu"]), drawn(h.wan.recent), drawn(h.on), n.online(at(-1200)))
	}
}

// Hub and collector are often updated together. The new collector is not a second machine with the same id.
func TestHubAndCollectorRestarted(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	h.feed("nas", from("before", 1000), at(0))
	h.tick(at(0))
	h.save(at(0))
	h = testHub(t, dir)
	h.load(at(1))
	if err := h.accept(h.nodes["nas"], from("after", 1100), at(1)); err != nil || h.nodes["nas"].rxDay != 100 {
		t.Errorf("got %v, %d bytes today", err, h.nodes["nas"].rxDay)
	}
}

// Stopped in its first second, the hub has drawn nothing yet. What the machines have told it in that time has to be saved all the same.
func TestMessagesOfTheFirstSecond(t *testing.T) {
	dir := t.TempDir()
	h := testHub(t, dir)
	h.load(at(0))
	h.feed("nas", message(7, 1), at(0))
	h.save(at(0))
	h = testHub(t, dir)
	h.load(at(1))
	if m := h.nodes["nas"].m; m.CPU == nil || *m.CPU != 7 {
		t.Errorf("after a restart the last message is %+v", m)
	}
}

// Two weeks are kept. Nothing else in the folder may be touched, least of all the token.
func TestOldFilesAreDeleted(t *testing.T) {
	h := testHub(t, t.TempDir())
	h.tick(at(0))
	for _, name := range []string{"last.json", "machines.json", "minutes-2020-01-01.jsonl.gz", "minutes-2025-12-24.jsonl", "minutes-2026-12-09.jsonl", "minutes-2026-12-10.jsonl", "minutes-2026-12-24.jsonl", "minutes.txt", "notes-2020-01-01.jsonl", "token"} {
		os.WriteFile(h.file(name), nil, 0o600)
	}
	h.save(at(0))
	var left []string
	files, _ := os.ReadDir(h.dir)
	for _, f := range files {
		left = append(left, f.Name())
	}
	if got, want := strings.Join(left, " "), "last.json machines.json minutes-2020-01-01.jsonl.gz minutes-2026-12-10.jsonl minutes-2026-12-24.jsonl minutes.txt notes-2020-01-01.jsonl token"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A power cut comes without a warning. It must not cost more than the last five minutes of detail.
func TestSavedEveryFiveMinutes(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) { // in here time is virtual and costs nothing
		h := testHub(t, dir)
		go h.keep(t.Context())
		for range 2 {
			h.tick(time.Now())
			time.Sleep(5 * time.Minute)
			synctest.Wait()
			if err := os.Remove(h.file("last.json")); err != nil {
				t.Error(err)
			}
		}
	})
}

// Names and colours belong to the machines and stay for ever, also of those that are off. A typing mistake in hub.json is no machine.
func TestMembersAreWrittenDown(t *testing.T) {
	dir := t.TempDir()
	member := func(id, name string, color int) string {
		return fmt.Sprintf(`{"id":"%s","name":"%s","color":"%s"}`, id, name, palette[color].hex)
	}
	nas, guest := member("nas", "Media Box", 1), member("guest", "Kitchen Pi", 2)
	synctest.Test(t, func(t *testing.T) {
		h := hubWith(t, dir, `{"ping":[],"machines":[{"id":"nass"},{"id":"nas","name":"Media Box"}]}`)
		go h.keep(t.Context())
		for _, c := range []struct{ id, name, want string }{
			{"guest", "Pi", member("guest", "Pi", 2)},
			{"guest", "Kitchen Pi", guest}, // it has got another name
			{"nas", "", nas + "," + guest},
			{"old", "Old Laptop", nas + "," + guest + "," + member("old", "Old Laptop", 3)},
			{"old", "gone", nas + "," + guest},
		} {
			if c.name == "gone" {
				h.mu.Lock()
				h.remove(c.id, true, time.Now())
				h.mu.Unlock()
			} else {
				h.post(h.token, `{"id":"`+c.id+`","name":"`+c.name+`"}`)
			}
			synctest.Wait()
			b, _ := os.ReadFile(h.file("machines.json"))
			var got bytes.Buffer
			if json.Compact(&got, b); got.String() != "["+c.want+"]" {
				t.Errorf("after %s %q\ngot  %s\nwant [%s]", c.id, c.name, got.String(), c.want)
			}
		}
		if got := h.nodes["guest"].short; got != "Kitchen Pi" {
			t.Errorf("in tables the new name is %q", got)
		}
	})
	h := hubWith(t, dir, `{"ping":[],"machines":[{"id":"tv"},{"id":"nas"}]}`) // the order has changed, there is a new one, and the others are off
	var got struct {
		Order []string
		M     map[string]map[string]any
	}
	b, _ := json.Marshal(h.state(at(0)))
	json.Unmarshal(b, &got)
	if len(got.Order) != 1 {
		t.Errorf("on the wall are %v, want only the guest", got.Order)
	}
	compare(t, "guest", got.M["guest"], `{"id":"guest","name":"Kitchen Pi","short":"Kitchen Pi","color":"`+palette[2].hex+`","alt":false,"always":false,"online":false,"lastSeen":0,"uptime":0,"cpu":null,"cores":[],"mhz":null,"temp":null,"load":null,
		"mem":{"used":0,"cached":0,"total":0},"swap":{"used":0,"total":0},"disks":[],"io":null,"net":null,"gpu":null,"psi":null,"ctr":null}`)
	if tv, nas := h.nodes["tv"], h.nodes["nas"]; nas.Name != "Media Box" || nas.Color != palette[1].hex || tv.Name != "tv" || tv.Color != palette[0].hex {
		t.Errorf("after a restart: %+v and %+v", nas.member, tv.member)
	}
}

// Sixteen machines need every colour twice. After a restart each one must look as before, and a new one in hub.json makes no seventeenth place.
func TestLooksStayTheSame(t *testing.T) {
	dir := t.TempDir()
	h := hubWith(t, dir, `{"ping":[]}`)
	for i := range maxMachines {
		h.post(h.token, fmt.Sprintf(`{"id":"m%d"}`, i))
	}
	h.saveMembers()
	again := hubWith(t, dir, `{"ping":[]}`)
	for id, n := range h.nodes {
		if m := again.nodes[id]; m == nil || m.member != n.member {
			t.Errorf("%s was %+v and is %+v", id, n.member, m)
		}
	}
	again = hubWith(t, dir, `{"ping":[],"machines":[{"id":"new"}]}`)
	looks := map[string]bool{}
	for _, n := range again.nodes {
		looks[fmt.Sprint(n.Color, n.Alt)] = true
	}
	if len(again.order) != maxMachines || len(looks) != maxMachines || again.order[0] != "new" {
		t.Errorf("%d machines with %d looks: %v", len(again.order), len(looks), again.order)
	}
}

// A damaged machines.json is put aside, because somebody may want to repair it.
func TestDamagedMembersAreKept(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "machines.json"), []byte(`[{"id":"nas",`), 0o644)
	h := hubWith(t, dir, `{"ping":[]}`)
	h.saveMembers()
	if b, _ := os.ReadFile(h.file("machines.json.bad")); string(b) != `[{"id":"nas",` {
		t.Errorf("got %q", b)
	}
}
