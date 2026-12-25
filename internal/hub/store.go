package hub

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// The history survives restarts and power cuts:
//   minutes-<date>.jsonl  one line per minute, appended as it happens (about 400 kB a day and machine), kept for two weeks
//   last.json             the last 15 minutes in full detail, written every 5 minutes and on shutdown
//   machines.json         who is on the wall (members.go)
//   token                 the secret, if DONUTWALL_TOKEN is not set

type minuteLine struct {
	T    int64                          `json:"t"` // start of the minute, unix seconds
	D    map[string]map[string]*float64 `json:"d"`
	Date string                         `json:"date"` // local date the totals below belong to
	Day  map[string][5]int64            `json:"day"`  // received and sent since midnight, the machine's own two counters, and when it told us
}

type snapshot struct {
	T      int64                            `json:"t"`
	Recent map[string]map[string][]*float64 `json:"recent"`
	Pings  []*float64                       `json:"pings"`
	Nodes  map[string]snapshotNode          `json:"nodes"`
}
type snapshotNode struct {
	M     *wire.Machine `json:"m"`
	Seen  int64         `json:"seen"`
	RxTot wire.Int      `json:"rxTot"`
	TxTot wire.Int      `json:"txTot"`
}

const keepDays = 14

func minutesFile(t time.Time) string { return "minutes-" + t.UTC().Format("2006-01-02") + ".jsonl" }

func (h *hub) file(name string) string { return filepath.Join(h.dir, name) }

func (h *hub) write(name string, b []byte) {
	h.files.Lock()
	err := writeFile(h.file(name), b, 0o644)
	h.files.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.saved(name, err)
}

// saved remembers whether a file could be written, for the alerts.
func (h *hub) saved(name string, err error) {
	if err != nil && h.unsaved[name] == nil {
		log.Printf("cannot save the history: %v", err)
	}
	h.unsaved[name] = err
}

// writable makes sure that the history can be saved, now and not only when it is too late.
func writable(dir string) error {
	test := filepath.Join(dir, ".test")
	err := os.MkdirAll(dir, 0o755)
	if err == nil {
		err = os.WriteFile(test, nil, 0o600)
	}
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("%w. The hub runs as user %d: on the server, sudo chown -R %d the folder that is used as %s", err, os.Getuid(), os.Getuid(), dir)
		}
		return err
	}
	return os.Remove(test)
}

// writeFile never leaves a half-written file behind, not even when the power fails.
func writeFile(name string, b []byte, mode os.FileMode) error {
	f, err := os.OpenFile(name+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		os.Remove(name + ".tmp") // the disk is probably full: leave it the space
		return err
	}
	return os.Rename(name+".tmp", name)
}

// line is a minute on its way to its file.
type line struct {
	file string
	text []byte
}

// logMinute leaves the writing to keep: a slow disk must not hold up everybody who wants something from the hub.
func (h *hub) logMinute(at time.Time, d minute) {
	day := map[string][5]int64{}
	for id, n := range h.nodes {
		day[id] = [5]int64{n.rxDay, n.txDay, int64(n.rxTot), int64(n.txTot), n.totAt.Unix()}
	}
	b, err := json.Marshal(map[string]any{"t": at.Unix() / 60 * 60, "d": d, "date": h.day, "day": day})
	if err != nil {
		log.Printf("cannot save this minute: %v", err)
		return
	}
	h.lines = append(h.lines, line{minutesFile(at), append(b, '\n')})
	select {
	case h.waiting <- struct{}{}:
	default: // keep will look anyway
	}
}

// flush writes the minutes that are waiting.
func (h *hub) flush() {
	h.files.Lock()
	defer h.files.Unlock()
	h.mu.Lock()
	lines := h.lines
	h.mu.Unlock()
	if len(lines) == 0 {
		return
	}
	var all error
	for _, l := range lines {
		f, err := os.OpenFile(h.file(l.file), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			_, err = f.Write(append([]byte("\n"), l.text...)) // on a new line even if a power cut left half of one
			err = errors.Join(err, f.Close())
		}
		all = errors.Join(all, err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append([]line(nil), h.lines[len(lines):]...) // a new list, so that the old texts can go
	h.saved("minutes", all)
}

func (h *hub) save(now time.Time) {
	h.flush()
	h.mu.Lock()
	last := h.last
	if last.IsZero() { // stopped in its first second: the graphs are as they were when they were loaded
		last = h.loaded
	}
	if last.IsZero() {
		h.mu.Unlock()
		return
	}
	recent := map[string]map[string]*ring{}
	nodes := map[string]any{}
	var pings *ring
	if h.wan != nil {
		recent["wan"], pings = map[string]*ring{"rtt": h.wan.recent}, h.wan.hour
	}
	for id, n := range h.nodes {
		recent[id] = n.recent
		if !n.seen.IsZero() {
			nodes[id] = snapshotNode{&n.m, n.seen.UnixMilli(), n.rxTot, n.txTot}
		}
	}
	b, err := json.Marshal(map[string]any{"t": last.Unix(), "recent": recent, "pings": pings, "nodes": nodes})
	h.mu.Unlock()
	if err != nil {
		log.Printf("cannot save the last minutes: %v", err)
	} else {
		h.write("last.json", b)
	}
	all, _ := os.ReadDir(h.dir)
	for _, f := range all {
		if ok, _ := filepath.Match("minutes-*.jsonl", f.Name()); ok && f.Name() < minutesFile(now.AddDate(0, 0, -keepDays)) {
			os.Remove(h.file(f.Name()))
		}
	}
}

func (h *hub) load(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.read(now)
	h.loaded = now
}

func (h *hub) read(now time.Time) {
	// 24 hours of minutes: put each saved minute where it belongs, so that downtime shows as a gap
	this := now.Unix() / 60
	grid := map[string]map[string][]float64{}
	put := func(id, k string, i int, v float64) {
		if grid[id] == nil {
			grid[id] = map[string][]float64{}
		}
		if grid[id][k] == nil {
			grid[id][k] = make([]float64, dayLen)
			for j := range grid[id][k] {
				grid[id][k][j] = math.NaN()
			}
		}
		grid[id][k][i] = v
	}
	today := now.In(h.tz).Format("2006-01-02")
	take := func(raw []byte) {
		var l minuteLine
		if json.Unmarshal(raw, &l) != nil {
			return // the last line can be cut short by a power cut
		}
		if i := dayLen - int(this-l.T/60); i >= 0 && i < dayLen {
			if l.D["wan"] != nil {
				put("hub", "on", i, 1)
			}
			for id, vals := range l.D {
				for k, v := range vals {
					if v != nil {
						put(id, k, i, *v)
					}
				}
			}
		}
		for id, d := range l.Day { // totals and counters always come from the same moment
			n := h.nodes[id]
			if n == nil {
				continue
			}
			if d[2] > 0 {
				n.rxTot, n.txTot, n.totAt, n.haveTot = wire.Int(d[2]), wire.Int(d[3]), time.Unix(d[4], 0), true
			}
			if l.Date == today {
				h.day, n.rxDay, n.txDay = today, d[0], d[1]
			}
		}
	}
	for _, t := range []time.Time{now.Add(-24 * time.Hour), now} {
		f, err := os.Open(h.file(minutesFile(t)))
		if err != nil {
			continue
		}
		s := bufio.NewScanner(f)
		s.Buffer(nil, 1<<20)
		for s.Scan() {
			take(s.Bytes())
		}
		f.Close()
	}
	for _, l := range h.lines { // not on the disk yet
		take(l.text)
	}
	for id, vals := range grid {
		for k, v := range vals {
			if r := h.dayRing(id, k); r != nil {
				for _, x := range v {
					r.push(x)
				}
			}
		}
	}

	// the last minutes in detail
	var s snapshot
	b, err := os.ReadFile(h.file("last.json"))
	if err != nil || json.Unmarshal(b, &s) != nil {
		return
	}
	away := int(now.Unix() - s.T)
	if h.early = away < -5; away < 0 {
		return
	}
	fill := func(r *ring, vals []*float64) {
		if r == nil {
			return
		}
		for _, v := range vals {
			if v == nil {
				r.push(math.NaN())
			} else {
				r.push(*v)
			}
		}
		r.skip(away)
	}
	for id, vals := range s.Recent {
		for k, v := range vals {
			if n := h.nodes[id]; n != nil {
				fill(n.recent[k], v)
			} else if id == "wan" && h.wan != nil {
				fill(h.wan.recent, v)
			}
		}
	}
	if h.wan != nil {
		fill(h.wan.hour, s.Pings)
	}
	for id, sn := range s.Nodes {
		if n := h.nodes[id]; n != nil && sn.M != nil && !n.heard { // what it has said since is newer
			if sn.M.ID = id; sn.M.Clean() != nil {
				continue
			}
			n.m, n.seen = *sn.M, time.UnixMilli(sn.Seen)
			if n.seen.After(now) { // the clock was ahead when that was written
				n.seen = now
			}
			if !n.haveTot { // no minute was saved since yesterday
				n.rxTot, n.txTot, n.totAt, n.haveTot = sn.RxTot, sn.TxTot, n.seen, sn.RxTot > 0
			}
		}
	}
}

func (h *hub) dayRing(id, k string) *ring {
	switch n := h.nodes[id]; {
	case n != nil:
		return n.day[k]
	case id == "hub":
		return h.on
	case id == "wan" && h.wan != nil && k == "rtt":
		return h.wan.day
	}
	return nil
}

var goodToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+/=-]{15,}$`)

// loadToken returns the secret that collectors must know: DONUTWALL_TOKEN, or the one in the data folder, which is made
// up on the first start.
func loadToken(dir string, create bool) (string, error) {
	if t := os.Getenv("DONUTWALL_TOKEN"); t != "" {
		if !goodToken.MatchString(t) { // it becomes part of a command line
			return "", errors.New("DONUTWALL_TOKEN must have at least 16 characters, only letters, digits and . _ + / = -")
		}
		return t, nil
	}
	file := filepath.Join(dir, "token")
	raw, err := os.ReadFile(file)
	if t := strings.TrimSpace(string(raw)); err == nil && len(t) >= 16 {
		return t, nil
	}
	if err == nil {
		return "", fmt.Errorf("%s must have at least 16 characters", file)
	}
	if !errors.Is(err, fs.ErrNotExist) || !create {
		return "", err
	}
	b := make([]byte, 24)
	rand.Read(b)
	t := hex.EncodeToString(b)
	return t, writeFile(file, []byte(t+"\n"), 0o600)
}
