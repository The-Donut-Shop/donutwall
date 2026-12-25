package hub

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// Who is on the wall, and under which name and colour. A machine joins by sending its first message; machines.json
// remembers it, so that names, order and colours survive a restart.

// palette holds the colours for machines: about equally bright on the dark panels, easy to tell apart, and none of them
// near green, amber and red, which mean good, warning and problem.
var palette = []struct{ name, hex string }{
	{"blue", "#2ca9e4"}, {"pink", "#d951a2"}, {"violet", "#8c6ffb"}, {"olive", "#979c0a"},
	{"rose", "#ff96ae"}, {"aqua", "#6fdde3"}, {"brown", "#ac6e5b"}, {"lavender", "#bab4ff"},
}

var hexColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func parseColor(s string) (string, bool) {
	s = strings.ToLower(s)
	for _, p := range palette {
		if s == p.name {
			return p.hex, true
		}
	}
	return s, hexColor.MatchString(s)
}

func colorNames() (out []string) {
	for _, p := range palette {
		out = append(out, p.name)
	}
	return
}

type member struct { // one entry of machines.json
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Alt   bool   `json:"alt,omitempty"` // the colour is taken twice: drawn hollow and dashed
}

type node struct {
	member
	short        string
	conf         *MachineConfig // its entry in hub.json, if it has one
	m            wire.Machine   // last thing it told us
	seen         time.Time
	heard        bool      // since this hub was started
	refused      time.Time // when a second collector with the same id last tried, and since when it does
	refusedSince time.Time
	recent, day  map[string]*ring
	acc          map[string]*mean
	rxTot, txTot wire.Int
	haveTot      bool
	totAt        time.Time // when the machine told us rxTot and txTot
	rxDay, txDay int64
	bad          map[string]time.Time // container -> unhealthy since
	hot          map[string]time.Time // condition -> true since
}

func newNode(m member, conf *MachineConfig) *node {
	n := &node{member: m, conf: conf, acc: map[string]*mean{}, bad: map[string]time.Time{}, hot: map[string]time.Time{}}
	n.m = wire.Machine{Cores: []wire.Num{}, Disks: []wire.Disk{}}
	n.clear()
	return n
}

func (n *node) clear() { // empty graphs
	n.recent, n.day = map[string]*ring{}, map[string]*ring{}
	for _, k := range keys {
		n.recent[k], n.day[k], n.acc[k] = newRing(recentLen), newRing(dayLen), &mean{}
	}
}

// always says whether being off is a problem.
func (n *node) always() bool {
	if n.conf != nil && n.conf.Always != nil {
		return *n.conf.Always
	}
	return n.m.Always != nil && *n.m.Always
}

// every is the time between two messages of this machine. How long it may be silent follows from that: bridge until its
// graph gets a gap, the time in online until it counts as off, missing until that is a problem.
func (n *node) every() time.Duration {
	return time.Duration(math.Max(1, n.m.Every) * float64(time.Second))
}
func (n *node) bridge() time.Duration  { return n.every() + 2*time.Second }
func (n *node) missing() time.Duration { return max(30*time.Second, 4*n.every()) }
func (n *node) again() time.Duration   { return n.every() + 4*time.Second } // a second collector that is still trying
func (n *node) online(now time.Time) bool {
	return !n.seen.IsZero() && now.Sub(n.seen) < max(onlineFor, 3*n.every())
}

// gather puts the machines of hub.json and those that joined earlier on the wall.
func (h *hub) gather() {
	var known []member
	if raw, err := os.ReadFile(h.file("machines.json")); err == nil {
		if err := json.Unmarshal(raw, &known); err != nil {
			log.Printf("machines.json is damaged, starting a new one: %v", err)
			known = nil
			os.Rename(h.file("machines.json"), h.file("machines.json.bad"))
		}
	}
	was := map[string]member{}
	for _, m := range known {
		if wire.CheckID(m.ID) == nil && hexColor.MatchString(m.Color) {
			was[m.ID] = m
		}
	}
	for i := range h.cfg.Machines {
		c := &h.cfg.Machines[i]
		m := member{ID: c.ID, Name: c.Name, Color: c.Color}
		if m.Name == "" {
			m.Name = was[c.ID].Name
		}
		h.nodes[c.ID] = newNode(m, c)
		h.order = append(h.order, c.ID)
	}
	for _, m := range known {
		if _, ok := was[m.ID]; ok && h.nodes[m.ID] == nil && h.cfg.Join && len(h.order) < maxMachines {
			h.nodes[m.ID] = newNode(member{ID: m.ID, Name: wire.Text(m.Name, 40)}, nil)
			h.order = append(h.order, m.ID)
		}
	}
	for _, id := range h.order { // colours: hub.json first, then what a machine had before, then a free one
		if n, m := h.nodes[id], was[id]; n.Color == "" && m.Color != "" && !h.taken(m.Color, m.Alt) {
			n.Color, n.Alt = m.Color, m.Alt
		}
	}
	for _, id := range h.order {
		if n := h.nodes[id]; n.Color == "" {
			n.Color, n.Alt = h.freeColor()
		}
	}
	h.rename()
}

func (h *hub) taken(color string, alt bool) bool {
	for _, n := range h.nodes {
		if n.Color == color && n.Alt == alt {
			return true
		}
	}
	return false
}

func (h *hub) freeColor() (string, bool) {
	for _, alt := range []bool{false, true} {
		for _, p := range palette {
			if !h.taken(p.hex, alt) {
				return p.hex, alt
			}
		}
	}
	return palette[0].hex, true
}

// join gives a machine that is not on the wall yet its place.
func (h *hub) join(m *wire.Machine) (*node, error) {
	if !h.cfg.Join {
		return nil, fmt.Errorf("%q is not listed in hub.json, and \"join\" is switched off there", m.ID)
	}
	if len(h.order) >= maxMachines {
		return nil, fmt.Errorf("the wall is full: it has room for %d machines", maxMachines)
	}
	n := newNode(member{ID: m.ID, Name: m.Name}, nil)
	n.Color, n.Alt = h.freeColor()
	h.nodes[m.ID], h.order = n, append(h.order, m.ID)
	h.rename()
	log.Printf("%s (%s) joined the wall", n.Name, n.ID)
	return n, nil
}

// remove takes a machine off the wall.
func (h *hub) remove(id string, gone bool, now time.Time) error {
	n := h.nodes[id]
	switch {
	case n == nil:
		return fmt.Errorf("there is no machine %q, only %s", id, strings.Join(h.order, ", "))
	case n.conf != nil:
		return fmt.Errorf("%q is listed in hub.json: delete it there first", id)
	case n.online(now) && !gone && h.cfg.Join: // with "join" switched off it cannot come back
		return fmt.Errorf("%q is still sending and would be back in a second: run \"donutwall uninstall\" on it first", id)
	}
	delete(h.nodes, id)
	for i, x := range h.order {
		if x == id {
			h.order = append(h.order[:i:i], h.order[i+1:]...)
			break
		}
	}
	h.rename()
	log.Printf("%s (%s) was removed", n.Name, id)
	return nil
}

// remember has machines.json written soon.
func (h *hub) remember() {
	select {
	case h.dirty <- struct{}{}:
	default: // that is about to happen anyway
	}
}

func (h *hub) saveMembers() {
	h.mu.Lock()
	list := []member{}
	for _, id := range h.order {
		if n := h.nodes[id]; n.conf == nil || !n.seen.IsZero() { // a mistyped id in hub.json must not stay for ever
			list = append(list, n.member)
		}
	}
	h.mu.Unlock()
	b, _ := json.MarshalIndent(list, "", "  ")
	h.write("machines.json", append(b, '\n'))
}

// rename works out what to call the machines in tables and legends. It is called whenever anything about them changes.
func (h *hub) rename() {
	h.remember()
	names := make([]string, len(h.order))
	for i, id := range h.order {
		if n := h.nodes[id]; n.Name == "" {
			n.Name = id
		}
		names[i] = h.nodes[id].Name
	}
	for i, s := range shortNames(names) {
		n := h.nodes[h.order[i]]
		if n.short = s; n.conf != nil && n.conf.Short != "" {
			n.short = n.conf.Short
		}
	}
}
