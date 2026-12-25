// Package hub receives the messages of all machines, keeps 24 hours of history, watches the internet, raises alerts and
// serves the page.
package hub

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // the container has no time zone files

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

const (
	recentLen = 900  // seconds
	dayLen    = 1440 // minutes
	pingLen   = 3600 // seconds, for the ping histogram
	histBins  = 40
	onlineFor = 10 * time.Second
)

var keys = []string{"cpu", "mem", "gpu", "temp", "rx", "tx", "rd", "wr", "busy"}

type hub struct {
	cfg     Config
	tz      *time.Location
	token   string
	dir     string // history files
	page    fs.FS
	mu      sync.Mutex
	parse   sync.Mutex // held while a message is taken apart
	order   []string
	nodes   map[string]*node
	wan     *wan      // nil when nothing is pinged
	on      *ring     // 1 for every minute in which the hub was running and watching the internet
	last    time.Time // last tick
	loaded  time.Time // when the history was read from the files
	early   bool      // the saved history is newer than the clock, so the clock is wrong
	day     string    // date the day totals belong to
	build   string    // changes when the page's files change
	conns   map[chan []byte]netip.Addr
	screens map[netip.Addr]time.Time // when the kiosk browser at this address last said that it is drawing
	dirty   chan struct{}            // machines.json is out of date
	lines   []line                   // minutes that are not on the disk yet
	waiting chan struct{}            // there are some
	files   sync.Mutex               // held while a file is written; taken before mu, never after it
	unsaved map[string]error         // file -> why it could not be written the last time
	problem error                    // what is wrong with hub.json, which is not used then
	changed func() bool              // whether hub.json was edited since we read it
	address string                   // how the collectors reach this hub, as they say in their requests
	wrong   struct {                 // the last collector that came with a wrong token
		from      netip.Addr
		since, at time.Time
	}
	first struct { // what a new viewer gets; built once a second at most
		at   time.Time
		body []byte
	}
}

func defaultListen() string {
	if s := os.Getenv("DONUTWALL_LISTEN"); s != "" {
		return s
	}
	return ":8110"
}

// Run is the command "donutwall hub". web holds the page that is built into the program.
func Run(args []string, web fs.FS) error {
	fl := flag.NewFlagSet("hub", flag.ExitOnError)
	file := fl.String("config", "config/hub.json", "configuration file; its folder may also hold panels/*.js and custom.css")
	listen := fl.String("listen", defaultListen(), "address to serve on; IPv4 only, unless it is an IPv6 address like [::]:8110, and then callers from the internet are not refused")
	data := fl.String("data", "data", "folder for the history")
	dir := fl.String("web", "", "folder with the page, instead of the one built into the program")
	fl.Parse(args)

	if *dir != "" {
		web = os.DirFS(*dir)
	}
	page := overlay{own: os.DirFS(filepath.Dir(*file)), built: web}
	cfg, raw, problem := loadConfig(*file, page)
	if problem != nil {
		log.Printf("%s is not used: %v", *file, problem)
	}
	full := writable(*data)
	if full != nil {
		if _, err := os.Stat(filepath.Join(*data, "machines.json")); err != nil {
			return full // a new hub, or not the right folder
		} // else the disk is full or damaged: a wall that forgets everything is better than none
	}
	token, err := loadToken(*data, full == nil)
	if err != nil {
		return err
	}
	h, err := newHub(cfg, token, *data, page)
	if err != nil {
		return err
	}
	h.problem = problem
	h.saved("minutes", full)
	h.changed = func() bool {
		if problem != nil { // perhaps it was a panel that is there now
			if _, _, err := loadConfig(*file, page); err == nil {
				return true
			}
		}
		now, _ := os.ReadFile(*file)
		return !bytes.Equal(now, raw)
	}
	h.load(time.Now())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if h.wan != nil {
		go h.wan.run(ctx)
	}
	go h.run(ctx)
	go h.keep(ctx)

	srv := &http.Server{Handler: h.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10}
	go func() {
		<-ctx.Done()
		h.save(time.Now())
		h.saveMembers()
		c, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		srv.Shutdown(c)
		srv.Close()
	}()
	ln, err := net.Listen(network(*listen), *listen)
	if err != nil {
		return err
	}
	log.Printf("serving on %s, %d machines so far", *listen, len(h.order))
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// network keeps the wall to IPv4 unless asked otherwise: at home that stays behind the router, while IPv6 addresses can
// often be reached from the internet.
func network(listen string) string {
	if host, _, err := net.SplitHostPort(listen); err == nil && strings.Contains(host, ":") {
		return "tcp"
	}
	return "tcp4"
}

func newHub(cfg Config, token, dir string, page fs.FS) (*hub, error) {
	tz, err := time.LoadLocation(cfg.TZ)
	if err != nil {
		return nil, err
	}
	h := &hub{cfg: cfg, tz: tz, token: token, dir: dir, page: page, nodes: map[string]*node{}, on: newRing(dayLen), conns: map[chan []byte]netip.Addr{}, screens: map[netip.Addr]time.Time{}, dirty: make(chan struct{}, 1), waiting: make(chan struct{}, 1), unsaved: map[string]error{}}
	if len(cfg.Ping) > 0 {
		h.wan = newWan(cfg)
	}
	h.gather()
	h.build = h.pageVersion()
	return h, nil
}

// ---------- graphs ----------

// ring holds the newest len(v) values; NaN means no data.
type ring struct {
	v    []float32
	next int
}

func newRing(n int) *ring {
	r := &ring{v: make([]float32, n)}
	for i := range r.v {
		r.v[i] = float32(math.NaN())
	}
	return r
}
func (r *ring) push(x float64) { r.v[r.next] = float32(x); r.next = (r.next + 1) % len(r.v) }
func (r *ring) skip(n int) {
	for range min(n, len(r.v)) {
		r.push(math.NaN())
	}
}
func (r *ring) each(f func(float64)) { // oldest first
	for i := range r.v {
		f(float64(r.v[(r.next+i)%len(r.v)]))
	}
}
func (r *ring) MarshalJSON() ([]byte, error) {
	b := []byte{'['}
	r.each(func(x float64) {
		if len(b) > 1 {
			b = append(b, ',')
		}
		b = wire.AppendNum(b, x)
	})
	return append(b, ']'), nil
}

type mean struct {
	sum float64
	n   int
}

func (m *mean) add(x float64) {
	if !math.IsNaN(x) {
		m.sum, m.n = m.sum+x, m.n+1
	}
}
func (m *mean) take() float64 {
	v := math.NaN()
	if m.n > 0 {
		v = m.sum / float64(m.n)
	}
	*m = mean{}
	return v
}

// ---------- a message arrives ----------

// errTwins is what a second collector with an id that is in use gets to hear.
var errTwins = errors.New("another collector is reporting under this id: give this machine its own \"id\" in agent.json")

func (h *hub) accept(n *node, m wire.Machine, now time.Time) error {
	if n.heard && m.Run != n.m.Run && now.Sub(n.seen) < n.bridge() {
		// Either the collector was restarted, then the old one falls silent and the new one gets the place in a moment,
		// or two machines have the same id. Mixing them up would give nonsense, so the first one keeps the place.
		if now.Sub(n.refused) > n.again() {
			n.refusedSince = now
		}
		n.refused = now
		return errTwins
	}
	if m.Cores == nil {
		m.Cores = []wire.Num{}
	}
	if m.Disks == nil {
		m.Disks = []wire.Disk{}
	}
	if c := m.Ctr; c != nil {
		if c.List == nil {
			c.List = []wire.Container{}
		}
		for i := range c.List {
			if x := &c.List[i]; x.Health == "unhealthy" && h.ignored(x.Name) {
				x.Health, x.Loops = "", false
				c.Unhealthy = max(0, c.Unhealthy-1)
			}
		}
	}
	if m.Name != "" && m.Name != n.Name && (n.conf == nil || n.conf.Name == "") {
		n.Name = m.Name
		h.rename()
	}
	if m.Net != nil && m.Net.RxTot > 0 {
		if n.haveTot { // a counter that went backwards means the machine restarted: count from zero
			wall := now.Round(0) // the time on the clock: the other one, for durations, stands still while a computer sleeps
			passed := math.Max(1, wall.Sub(n.totAt).Seconds())
			share := 1.0 // after a long silence only the part since midnight belongs to today
			y, mo, d := now.In(h.tz).Date()
			if midnight := time.Date(y, mo, d, 0, 0, 0, 0, h.tz); n.totAt.Before(midnight) {
				share = wall.Sub(midnight).Seconds() / passed
			}
			most := 12.5e9 * passed // 100 Gbit/s; more than that is a mistake
			add := func(day *int64, was, is wire.Int) {
				if is < was {
					if m.Run != n.m.Run && m.Uptime > passed { // it was on all the time: only the collector was started again and counts differently
						return
					}
					was = 0
				}
				if got := float64(is - was); got < most {
					*day += int64(got * share)
				}
			}
			add(&n.rxDay, n.rxTot, m.Net.RxTot)
			add(&n.txDay, n.txTot, m.Net.TxTot)
		}
		n.rxTot, n.txTot, n.haveTot, n.totAt = m.Net.RxTot, m.Net.TxTot, true, now.Round(0)
	} else if since := now.Sub(n.seen); m.Net != nil && !n.haveTot && n.heard && since < n.bridge() { // it has no counters: add up what it says
		n.rxDay += int64(m.Net.Rx * since.Seconds())
		n.txDay += int64(m.Net.Tx * since.Seconds())
	}
	n.m, n.seen = m, now
	if !n.heard {
		n.heard = true
		h.remember() // it has a place on the wall from now on
	}
	return nil
}

// values are what goes into the graphs for one second.
func (n *node) values(now time.Time) map[string]float64 {
	nan := math.NaN()
	v := map[string]float64{}
	for _, k := range keys {
		v[k] = nan
	}
	if n.seen.IsZero() || now.Sub(n.seen) > n.bridge() { // one lost message is not a gap
		return v
	}
	m := &n.m
	if m.CPU != nil {
		v["cpu"] = *m.CPU
	}
	if m.Net != nil {
		v["rx"], v["tx"] = m.Net.Rx, m.Net.Tx
	}
	if m.IO != nil {
		v["rd"], v["wr"], v["busy"] = m.IO.Rd, m.IO.Wr, m.IO.Busy
	}
	if m.Mem.Total > 0 {
		v["mem"] = 100 * float64(m.Mem.Used) / float64(m.Mem.Total)
	}
	if m.GPU != nil {
		v["gpu"] = m.GPU.Pct
		if m.GPU.Temp != nil {
			v["temp"] = *m.GPU.Temp
		}
	}
	if m.Temp != nil {
		v["temp"] = *m.Temp
	}
	return v
}

// ---------- once a second ----------

// run draws a second into the graphs at every full second, and does nothing else: whatever can take a while is in keep.
func (h *hub) run(ctx context.Context) {
	for {
		wait := time.Until(time.Now().Truncate(time.Second).Add(time.Second))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			h.tick(time.Now())
		}
	}
}

// keep writes the files and looks whether somebody has edited some. A slow disk can take seconds for that.
func (h *hub) keep(ctx context.Context) {
	save, check := time.NewTicker(5*time.Minute), time.NewTicker(5*time.Second)
	defer save.Stop()
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-save.C:
			h.save(time.Now())
			h.saveMembers() // once more, if that was not possible the last time
		case <-h.waiting:
			h.flush()
		case <-h.dirty:
			h.saveMembers()
		case <-check.C:
			h.look()
		}
	}
}

// look follows what was edited: for hub.json the hub starts again, for the page's files the page is loaded again. In this
// order, because a page that is told to load while the hub is starting finds nobody.
func (h *hub) look() {
	if h.changed != nil && h.changed() {
		log.Print("hub.json was changed, starting again")
		h.save(time.Now())
		h.saveMembers()
		err := restart()
		log.Printf("cannot do that by itself here, please restart the hub: %v", err)
		h.changed = nil
	}
	v := h.pageVersion()
	h.mu.Lock()
	defer h.mu.Unlock()
	if v != h.build {
		h.build, h.first.body = v, nil
		h.send("reload", []byte("{}"))
	}
}

// minute is what one minute adds to the 24-hour graphs: machine -> key -> average.
type minute map[string]map[string]wire.Num

func (h *hub) tick(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sec := now.Truncate(time.Second)
	var done minute
	if !h.last.IsZero() {
		step := sec.Sub(h.last)
		if step <= 0 && step > -10*time.Second {
			return // same second twice, or the clock was corrected a little
		}
		if sec.Unix()/60 != h.last.Unix()/60 { // first of all, so that this minute stays in its place
			done = h.closeMinute(h.last)
		}
		if step < 0 || h.early && step > time.Minute { // the clock was wrong until now: put the history where it belongs
			h.reload(now)
		} else if gap := int(step/time.Second) - 1; gap > 0 {
			h.skip(h.last, sec, gap)
		}
	}
	h.last = sec
	if d := now.In(h.tz).Format("2006-01-02"); d != h.day {
		if h.day != "" {
			for _, n := range h.nodes {
				n.rxDay, n.txDay = 0, 0
			}
		}
		h.day = d
	}
	for _, n := range h.nodes {
		for k, v := range n.values(now) {
			n.recent[k].push(v)
			n.acc[k].add(v)
		}
	}
	if h.wan != nil {
		h.wan.useRouter(h.gateway(now))
		h.wan.tick()
	}
	if len(h.conns) > 0 {
		h.sendTick(now, done)
	}
}

// gateway is the router that most machines use.
func (h *hub) gateway(now time.Time) string {
	votes, best := map[string]int{}, ""
	for _, id := range h.order {
		if n := h.nodes[id]; n.m.Gateway != "" && n.online(now) {
			if votes[n.m.Gateway]++; votes[n.m.Gateway] > votes[best] {
				best = n.m.Gateway
			}
		}
	}
	return best
}

// reload empties the graphs and fills them again from the files.
func (h *hub) reload(now time.Time) {
	for _, n := range h.nodes {
		n.clear()
	}
	h.on = newRing(dayLen)
	if h.wan != nil {
		h.wan.clear()
	}
	h.first.body = nil
	h.read(now)
	h.send("reload", []byte("{}")) // open pages still have the misplaced graphs
}

// skip fills the graphs with "no data" for time in which the hub itself was not running.
func (h *hub) skip(from, to time.Time, seconds int) {
	minutes := max(0, int(to.Unix()/60-from.Unix()/60-1))
	for _, n := range h.nodes {
		for _, k := range keys {
			n.recent[k].skip(seconds)
			n.day[k].skip(minutes)
		}
	}
	h.on.skip(minutes)
	if h.wan != nil {
		h.wan.skip(seconds, minutes)
	}
}

func (h *hub) closeMinute(at time.Time) minute {
	out, on := minute{}, math.NaN()
	if h.wan != nil {
		rtt := h.wan.closeMinute()
		if h.wan.able() {
			out["wan"], on = map[string]wire.Num{"rtt": wire.Num(rtt)}, 1
		}
	}
	for id, n := range h.nodes {
		out[id] = map[string]wire.Num{}
		for _, k := range keys {
			v := n.acc[k].take()
			n.day[k].push(v)
			out[id][k] = wire.Num(v)
		}
	}
	h.logMinute(at, out)
	h.on.push(on)
	out["hub"] = map[string]wire.Num{"on": wire.Num(on)}
	return out
}
