package hub

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// ---------- what the page gets ----------

type state struct {
	Now    int64               `json:"now"`
	Build  string              `json:"build"`
	Wall   wall                `json:"wall"`
	Order  []string            `json:"order"`
	M      map[string]*machine `json:"m"`
	Wan    *wanState           `json:"wan"`
	Alerts []Alert             `json:"alerts"`
}
type wall struct { // the part of hub.json that the page needs
	Title  string     `json:"title"`
	TZ     string     `json:"tz"`
	Panels [][]string `json:"panels"`
	Limits pageLimits `json:"limits"`
}
type pageLimits struct {
	Boot     float64 `json:"boot"` // seconds
	Memory   float64 `json:"memory"`
	CPUTemp  float64 `json:"cpuTemp"`
	GPUTemp  float64 `json:"gpuTemp"`
	DiskWarn float64 `json:"diskWarn"`
	DiskFull float64 `json:"diskFull"`
}

// machine is the last message, completed by what only the hub knows. Its fields win over those of the message.
type machine struct {
	wire.Machine
	Name     string    `json:"name"`
	Short    string    `json:"short"`
	Color    string    `json:"color"`
	Alt      bool      `json:"alt"`
	Always   bool      `json:"always"`
	Online   bool      `json:"online"`
	LastSeen int64     `json:"lastSeen"`
	Net      *netState `json:"net"`
	Run      string    `json:"run,omitempty"` // nobody's business, like the next one
	Gateway  string    `json:"gateway,omitempty"`
}
type netState struct {
	Rx    float64  `json:"rx"`
	Tx    float64  `json:"tx"`
	Link  wire.Int `json:"link"`
	RxDay int64    `json:"rxDay"` // bytes since midnight
	TxDay int64    `json:"txDay"`
}

// maxShown is how many containers of one machine the page gets. The counts are always complete.
const maxShown = 30

func (h *hub) state(now time.Time) *state {
	l := h.cfg.Alerts
	s := &state{Now: now.UnixMilli(), Build: h.build, Order: []string{}, M: map[string]*machine{},
		Wall: wall{Title: h.cfg.Title, TZ: h.cfg.TZ, Panels: h.cfg.Panels, Limits: pageLimits{l.BootMinutes * 60, l.Memory, l.CPUTemp, l.GPUTemp, l.DiskWarn, l.DiskFull}}}
	for _, id := range h.order {
		n := h.nodes[id]
		if n.seen.IsZero() && n.conf != nil {
			continue // listed in hub.json, but it has never reported
		}
		s.Order = append(s.Order, id)
		m := &machine{Machine: n.m, Name: n.Name, Short: n.short, Color: n.Color, Alt: n.Alt, Always: n.always(), Online: n.online(now)}
		m.ID = id
		if !n.seen.IsZero() {
			m.LastSeen = n.seen.UnixMilli()
		}
		if x := n.m.Net; x != nil {
			m.Net = &netState{x.Rx, x.Tx, x.Link, n.rxDay, n.txDay}
		}
		if x := n.m.Ctr; x != nil && len(x.List) > maxShown { // sorted by memory
			c := *x
			c.List, m.Ctr = x.List[:maxShown], &c
		}
		s.M[id] = m
	}
	if h.wan != nil {
		s.Wan = h.wan.state()
	}
	s.Alerts = h.alerts(now)
	return s
}

// initMessage is everything a new viewer needs. With many machines it takes a while to build, so everybody who comes in
// the same second gets the same one. The graphs change only in tick, so nothing is missed.
func (h *hub) initMessage(now time.Time) ([]byte, error) {
	if h.first.body != nil && h.first.at.Equal(h.last) {
		return h.first.body, nil
	}
	b, err := h.buildInit(now)
	if err == nil && !h.last.IsZero() {
		h.first.at, h.first.body = h.last, b
	}
	return b, err
}

func (h *hub) buildInit(now time.Time) ([]byte, error) {
	type graphs map[string]map[string]*ring
	recent, day := graphs{}, graphs{"hub": {"on": h.on}}
	if h.wan != nil {
		recent["wan"], day["wan"] = map[string]*ring{"rtt": h.wan.recent}, map[string]*ring{"rtt": h.wan.day}
	}
	for id, n := range h.nodes {
		recent[id], day[id] = n.recent, n.day
	}
	return json.Marshal(map[string]any{"state": h.state(now), "recent": recent, "day": day})
}

func (h *hub) sendTick(now time.Time, done minute) {
	body, err := json.Marshal(struct {
		State  *state `json:"state"`
		Minute minute `json:"minute"`
	}{h.state(now), done})
	if err != nil {
		log.Printf("cannot build the update: %v", err)
		return
	}
	h.send("tick", body)
}

func (h *hub) send(event string, data []byte) {
	msg := []byte("event: " + event + "\ndata: " + string(data) + "\n\n")
	for c := range h.conns {
		select {
		case c <- msg:
		default: // this viewer is stuck; drop it, its page will reconnect
			delete(h.conns, c)
			close(c)
		}
	}
}

// ---------- addresses ----------

const maxMessage, maxEntries = 256 << 10, 10000

func (h *hub) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/push", h.guarded(h.handlePush))
	mux.HandleFunc("POST /api/remove", h.guarded(h.handleRemove))
	mux.HandleFunc("GET /api/address", h.guarded(h.handleAddress))
	mux.HandleFunc("GET /api/stream", h.athome(h.handleStream))
	mux.HandleFunc("GET /api/state", h.athome(h.handleState))
	mux.HandleFunc("POST /api/alive", h.athome(h.handleAlive))
	mux.HandleFunc("GET /api/alive", h.athome(h.handleAlive))
	files := http.FileServerFS(h.page)
	mux.HandleFunc("GET /", h.athome(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && strings.HasSuffix(r.URL.Path, "/") { // no lists of files
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store") // else an older file put back is answered with "304 not modified"
		files.ServeHTTP(w, r)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		// Only the page's own programs run, whatever a machine calls itself. Panels may fetch data and pictures from elsewhere.
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src * data: blob:; connect-src *; object-src 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}

// caller is the address a request comes from. A reverse proxy is the caller: what it writes into headers is not looked at.
func caller(r *http.Request) netip.Addr {
	a, _ := netip.ParseAddrPort(r.RemoteAddr)
	return a.Addr().Unmap()
}

var tailscale = netip.MustParsePrefix("100.64.0.0/10")

// athome keeps strangers out: the wall has no login, and it says a lot about a home, for example when somebody is there.
func (h *hub) athome(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := caller(r)
		if !h.cfg.Public && !h.knows(r) && a.Is4() && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !tailscale.Contains(a) {
			http.Error(w, "This wall answers only inside its own network. To change that, set \"public\": true in hub.json.", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// knows says whether a request carries the token.
func (h *hub) knows(r *http.Request) bool {
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(got), []byte(h.token)) == 1
}

// guarded lets only those in who know the token.
func (h *hub) guarded(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(h.token)) != 1 {
			if got != "" && r.URL.Path == "/api/push" { // perhaps a collector that still has the token of an earlier hub
				h.mu.Lock()
				x, from, now := &h.wrong, caller(r), time.Now()
				if now.Sub(x.at) > 10*time.Second { // if there are several, the first one is named until it stops
					x.from, x.since = from, now
				}
				if x.from == from {
					x.at = now
				}
				h.mu.Unlock()
			}
			http.Error(w, "wrong token", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (h *hub) handlePush(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessage))
	if err != nil {
		http.Error(w, "bad data: "+err.Error(), http.StatusBadRequest)
		return
	}
	if bytes.Count(raw, []byte(",")) > maxEntries { // "{}," has 3 bytes here and takes 56 in memory
		http.Error(w, "bad data: too many entries", http.StatusBadRequest)
		return
	}
	var m wire.Machine
	h.parse.Lock() // one after the other: a message can need 50 times its size while it is taken apart
	if err = json.NewDecoder(bytes.NewReader(raw)).Decode(&m); err == nil {
		err = m.Clean()
	}
	h.parse.Unlock()
	if err != nil {
		http.Error(w, "bad data: "+err.Error(), http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.learn(r.Host)
	n := h.nodes[m.ID]
	if n == nil {
		var err error
		if n, err = h.join(&m); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
	}
	if err := h.accept(n, m, time.Now()); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *hub) handleRemove(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	q := r.URL.Query() // "gone": the machine itself says goodbye
	if err := h.remove(q.Get("id"), q.Has("gone"), time.Now()); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// learn remembers under which address the collectors reach this hub: in a container it cannot know that by itself. Only
// those who know the token are asked, because "donutwall add" tells the next machine to send the token to this address.
func (h *hub) learn(host string) {
	name, _, noPort := net.SplitHostPort(host)
	if noPort != nil {
		name = host
	}
	ip, noIP := netip.ParseAddr(name)
	if noPort != nil && noIP != nil {
		return // a name without a port: a reverse proxy stands in front, and nothing says whether it is http or https
	}
	if name != "localhost" && address.MatchString(host) && (noIP != nil || !ip.IsLoopback()) {
		h.address = "http://" + host
	}
}

var address = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]+)?$`)

func (h *hub) handleAddress(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fmt.Fprint(w, h.address)
}

func (h *hub) handleState(w http.ResponseWriter, _ *http.Request) {
	b, err := func() ([]byte, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return json.Marshal(h.state(time.Now()))
	}()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

// enter registers a new viewer and returns its first message, both under one lock, so that no second is missed or doubled.
func (h *hub) enter(c chan []byte, from netip.Addr) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	same := 0
	for _, a := range h.conns {
		if a == from {
			same++
		}
	}
	each := 16
	_, screen := h.screens[from]
	if screen { // others may come from its address too, for example through a reverse proxy
		each = 20
	}
	if same >= each || len(h.conns) >= 64 && !(screen && same == 0) { // the first stream of a screen always finds a place
		return nil, errors.New("too many viewers")
	}
	first, err := h.initMessage(time.Now())
	if err == nil {
		h.conns[c] = from
	}
	return first, err
}

func (h *hub) handleStream(w http.ResponseWriter, r *http.Request) {
	c, from := make(chan []byte, 10), caller(r)
	first, err := h.enter(c, from)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer func() {
		h.mu.Lock()
		if _, ok := h.conns[c]; ok {
			delete(h.conns, c)
			close(c)
		}
		h.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{}) // this connection stays open
	write := func(parts ...[]byte) bool {
		rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		for _, b := range parts {
			if _, err := w.Write(b); err != nil {
				return false
			}
		}
		return rc.Flush() == nil
	}
	if !write([]byte("event: init\ndata: "), first, []byte("\n\n")) { // first is shared by all viewers, so it is not copied
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case b, ok := <-c:
			if !ok || !write(b) {
				return
			}
		}
	}
}

// ---------- the screens ----------

// A kiosk browser opens the page with ?screen and says every few seconds that it is still drawing. kiosk/browser.sh,
// which runs beside it and so has the same address, asks for that and restarts a browser that has gone silent.

const maxScreens = 64

func (h *hub) handleAlive(w http.ResponseWriter, r *http.Request) {
	from, now := caller(r), time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.Method == http.MethodGet {
		if ago := now.Sub(h.screens[from]); ago < 45*time.Second {
			fmt.Fprintf(w, "drawing, last seen %.0f s ago\n", ago.Seconds())
			return
		}
		http.Error(w, "the screen at this address is not drawing", http.StatusServiceUnavailable)
		return
	}
	for a, t := range h.screens {
		if now.Sub(t) > 10*time.Minute {
			delete(h.screens, a)
		}
	}
	if _, known := h.screens[from]; !known && len(h.screens) >= maxScreens {
		http.Error(w, "too many screens", http.StatusServiceUnavailable)
		return
	}
	h.screens[from] = now
	w.WriteHeader(http.StatusNoContent)
}

// ---------- the page's files ----------

// overlay serves the page that is built in, plus the user's own files from the folder of hub.json: panels/*.js add or
// replace panels, custom.css changes the look. Nothing else in that folder can be read from outside.
type overlay struct{ own, built fs.FS }

func ownFile(name string) bool {
	dir, file := path.Split(name)
	return name == "custom.css" || dir == "panels/" && path.Ext(file) == ".js"
}

func (o overlay) Open(name string) (fs.File, error) {
	if ownFile(name) {
		if f, err := o.own.Open(name); err == nil {
			return f, nil
		}
	}
	return o.built.Open(name)
}

// pageVersion is a fingerprint of everything the page consists of.
func (h *hub) pageVersion() string {
	s := sha256.New()
	add := func(files fs.FS, p string) {
		if b, err := fs.ReadFile(files, p); err == nil {
			fmt.Fprintln(s, p, len(b))
			s.Write(b)
		}
	}
	built := h.page
	if o, ok := h.page.(overlay); ok {
		built = o.built
		add(o.own, "custom.css") // nothing else beside hub.json is looked at: that can be any folder
		mine, _ := fs.Glob(o.own, "panels/*.js")
		for _, p := range mine {
			add(o.own, p)
		}
	}
	fs.WalkDir(built, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipDir
		}
		if !d.IsDir() {
			add(built, p)
		}
		return nil
	})
	return hex.EncodeToString(s.Sum(nil))[:12]
}
