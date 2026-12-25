package hub

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
)

type Alert struct {
	Level string `json:"level"` // info, warn, crit
	ID    string `json:"id"`    // machine, or "wan"
	Text  string `json:"text"`
}

// lasting reports whether cond has been true without a break for at least d.
func (n *node) lasting(key string, cond bool, d time.Duration, now time.Time) bool {
	if !cond {
		delete(n.hot, key)
		return false
	}
	if n.hot[key].IsZero() {
		n.hot[key] = now
	}
	return now.Sub(n.hot[key]) >= d
}

func (h *hub) ignored(container string) bool {
	for _, p := range h.cfg.Alerts.IgnoreContainers {
		if ok, _ := path.Match(p, container); ok {
			return true
		}
	}
	return false
}

// alerts lists what is wrong right now, most serious first.
func (h *hub) alerts(now time.Time) []Alert {
	out := []Alert{}
	add := func(level, id, format string, a ...any) {
		out = append(out, Alert{level, id, fmt.Sprintf(format, a...)})
	}
	if h.problem != nil {
		add("crit", "hub", "hub.json is not used: %v", h.problem)
	}
	for _, name := range []string{"minutes", "last.json", "machines.json"} {
		if err := h.unsaved[name]; err != nil {
			var short *fs.PathError
			if errors.As(err, &short) {
				err = short.Err // "no space left on device"
			}
			add("warn", "hub", "The hub cannot save its history: %v", err)
			break
		}
	}
	if x := h.wrong; now.Sub(x.at) < 10*time.Second && x.at.Sub(x.since) > 10*time.Second {
		add("info", "hub", "A collector at %s has a wrong token", x.from)
	}
	if w := h.wan; w != nil {
		switch {
		case !w.able():
			add("info", "wan", "This server may not ping, so the internet is not watched")
		case w.down && w.routerAnswers && w.routerDownFor >= 10:
			add("crit", "wan", "The router is not answering")
		case w.down:
			add("crit", "wan", "The internet is down")
		case w.lossy:
			add("warn", "wan", "The internet is dropping %.0f%% of pings", w.loss())
		}
	}
	for _, id := range h.order {
		h.check(h.nodes[id], now, func(level, format string, a ...any) { add(level, id, format, a...) })
	}
	// Most serious first, and the first alert of every machine before the second one of any: the page shows only a few.
	rank, turn, had := map[string]int{"crit": 0, "warn": 1, "info": 2}, make([]int, len(out)), map[string]int{}
	order := make([]int, len(out))
	for i, a := range out {
		order[i], turn[i] = i, had[a.Level+a.ID]
		had[a.Level+a.ID]++
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := order[i], order[j]
		return rank[out[a].Level]*100+turn[a] < rank[out[b].Level]*100+turn[b]
	})
	sorted := make([]Alert, len(out))
	for i, k := range order {
		sorted[i] = out[k]
	}
	return sorted
}

// some names the first three of a list.
func some(names []string) string {
	s := strings.Join(names[:min(3, len(names))], ", ")
	if len(names) > 3 {
		s += " ..."
	}
	return s
}

// check looks at one machine.
func (h *hub) check(n *node, now time.Time, add func(level, format string, a ...any)) {
	if n.seen.IsZero() {
		return // never heard from it: not installed yet
	}
	if !n.online(now) {
		if silent := now.Sub(n.seen); n.always() && silent >= n.missing() {
			at := n.seen.In(h.tz)
			format := "15:04"
			if silent > 20*time.Hour {
				format = "2 Jan 15:04"
			}
			add("crit", "%s has not answered since %s", n.Name, at.Format(format))
		}
		clear(n.hot) // everything below is old news, and its clocks start anew when the machine is back
		clear(n.bad)
		return
	}
	if now.Sub(n.refused) < n.again() && now.Sub(n.refusedSince) > 3*n.every()+7*time.Second { // a collector that was only restarted has got its place by then
		add("warn", "Two machines call themselves %s (id %s)", n.Name, n.ID)
	}
	l, m := h.cfg.Alerts, &n.m
	booting := m.Uptime > 0 && m.Uptime < l.BootMinutes*60
	if c := m.Ctr; c != nil {
		var bad []string
		looping := false
		alive := map[string]bool{}
		for _, x := range c.List {
			if x.Health != "unhealthy" {
				continue
			}
			alive[x.Name] = true
			if n.bad[x.Name].IsZero() {
				n.bad[x.Name] = now
			}
			if now.Sub(n.bad[x.Name]) >= 3*time.Minute {
				bad, looping = append(bad, x.Name), x.Loops
			}
		}
		for name := range n.bad {
			if !alive[name] {
				delete(n.bad, name)
			}
		}
		waiting := c.Unhealthy + c.Starting
		switch {
		case !c.Ready && booting:
			add("info", "%s just started, Docker is still loading", n.Name)
		case !c.Ready && n.lasting("docker", true, 2*time.Minute, now):
			add("warn", "Docker on %s is not answering", n.Name)
		case booting && waiting > 0:
			add("info", "%s is still starting: %d of %d apps ready", n.Name, max(0, c.Running-waiting), c.Running)
		case booting:
		case len(bad) == 1 && looping:
			add("warn", "%s on %s keeps restarting", bad[0], n.Name)
		case len(bad) == 1:
			add("warn", "%s on %s is unhealthy", bad[0], n.Name)
		case len(bad) > 1:
			sort.Strings(bad)
			add("warn", "%d apps on %s are unhealthy: %s", len(bad), n.Name, some(bad))
		}
		if c.Ready {
			n.lasting("docker", false, 0, now)
		}
	}
	var missing, full, nearly []string
	share := map[string]float64{}
	for _, d := range m.Disks {
		if d.Total == 0 {
			missing = append(missing, d.Name)
			continue
		}
		p := 100 * float64(d.Used) / float64(d.Total)
		share[d.Name] = p
		if l.DiskFull > 0 && p >= l.DiskFull {
			full = append(full, d.Name)
		} else if l.DiskWarn > 0 && p >= l.DiskWarn {
			nearly = append(nearly, d.Name)
		}
	}
	for _, k := range []struct {
		level, what string
		names       []string
	}{{"crit", "missing", missing}, {"crit", "full", full}, {"warn", "nearly full", nearly}} {
		switch {
		case len(k.names) > 1:
			add(k.level, "%d disks on %s are %s: %s", len(k.names), n.Name, k.what, some(k.names))
		case len(k.names) == 1 && k.what == "missing":
			add(k.level, "Disk %s on %s is missing", k.names[0], n.Name)
		case len(k.names) == 1:
			add(k.level, "Disk %s on %s is %.0f%% full", k.names[0], n.Name, share[k.names[0]])
		}
	}
	mem := 0.0
	if m.Mem.Total > 0 {
		mem = 100 * float64(m.Mem.Used) / float64(m.Mem.Total)
	}
	if n.lasting("mem", l.Memory > 0 && mem >= l.Memory, 2*time.Minute, now) {
		add("warn", "%s is almost out of memory (%.0f%%)", n.Name, mem)
	}
	if t := m.Temp; n.lasting("temp", t != nil && l.CPUTemp > 0 && *t >= l.CPUTemp, 30*time.Second, now) {
		add("warn", "%s is running hot: %.0f °C", n.Name, *t)
	}
	if g := m.GPU; n.lasting("gputemp", g != nil && g.Temp != nil && l.GPUTemp > 0 && *g.Temp >= l.GPUTemp, 30*time.Second, now) {
		add("warn", "The graphics card in %s is hot: %.0f °C", n.Name, *g.Temp)
	}
	if p := m.PSI; n.lasting("io", p != nil && p.IO >= 80, 3*time.Minute, now) && !booting {
		add("warn", "The disk in %s cannot keep up", n.Name)
	}
}
