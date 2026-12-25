package hub

import (
	"context"
	"errors"
	"log"
	"math"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// wan pings the internet and the router once a second. Unprivileged ICMP sockets, so no root needed.
type wan struct {
	targets []string // internet addresses, first one preferred, then the router ("auto" or "" possible)
	mu      sync.Mutex
	res     []pingResult
	router  string // the router's address, once it is known
	blocked bool   // this system does not let us ping

	// below: only touched under hub.mu
	recent, day, hour *ring
	acc               mean
	lost              []bool // last 60 seconds
	rtt, routerRTT    float64
	downFor           int // seconds without any answer from the internet
	routerDownFor     int
	routerAnswers     bool // it has answered at least once: many routers never do, and are not to blame then
	upFor             int  // seconds of answers in a row
	down, lossy       bool // what the alerts say: slower to switch off than on, so that they do not flicker
	maxLoss           float64
	bin               int // which of binWidths the histogram uses
}
type pingResult struct {
	ms float64 // NaN = no answer
	at time.Time
}
type wanState struct {
	Up     bool     `json:"up"`
	RTT    *float64 `json:"rtt"`
	Jitter float64  `json:"jitter"`
	Loss   float64  `json:"loss"`
	Router *float64 `json:"router"`
	Hist   wanHist  `json:"hist"`
}
type wanHist struct {
	BinMs  float64 `json:"binMs"`
	Counts []int   `json:"counts"`
}

func newWan(cfg Config) *wan {
	w := &wan{targets: append(append([]string{}, cfg.Ping...), cfg.Router), rtt: math.NaN(), routerRTT: math.NaN(), maxLoss: cfg.Alerts.PingLoss}
	if cfg.Router != "auto" {
		w.router = cfg.Router
	}
	w.res = make([]pingResult, len(w.targets))
	w.clear()
	return w
}

func (w *wan) clear() {
	w.recent, w.day, w.hour, w.acc = newRing(recentLen), newRing(dayLen), newRing(pingLen), mean{}
}

func (w *wan) run(ctx context.Context) {
	for i, t := range w.targets {
		if t != "" {
			go w.pingLoop(ctx, i, t)
		}
	}
}

func (w *wan) pingLoop(ctx context.Context, i int, target string) {
	var conn *icmp.PacketConn
	defer func() {
		if conn != nil {
			conn.Close()
		}
	}()
	for seq := 1; ctx.Err() == nil; seq++ {
		start := time.Now()
		if w.targets[i] == "auto" {
			w.mu.Lock()
			target = w.router
			w.mu.Unlock()
		}
		ms := math.NaN()
		if conn == nil {
			var err error
			conn, err = icmp.ListenPacket("udp4", "0.0.0.0")
			w.mu.Lock()
			if was := w.blocked; err != nil && !was {
				log.Printf("cannot ping: %v. The internet is not watched. What helps is in docs/configuration.md, under \"If something does not work\"", err)
			}
			w.blocked = err != nil
			w.mu.Unlock()
			if err != nil {
				conn = nil
			}
		}
		if ip := net.ParseIP(target); conn != nil && ip != nil {
			var err error
			if ms, err = ping(conn, &net.UDPAddr{IP: ip}, seq&0xffff); err != nil {
				conn.Close() // the network changed under us; start over with a fresh socket
				conn = nil
			}
		}
		w.mu.Lock()
		w.res[i] = pingResult{ms, time.Now()}
		w.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-time.After(time.Second - time.Since(start)):
		}
	}
}

// ping returns the round trip in ms, or NaN if nothing came back within 0.9 s. An error means the socket is unusable.
func ping(conn net.PacketConn, addr net.Addr, seq int) (float64, error) {
	msg, _ := (&icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: seq, Data: []byte("donutwall")}}).Marshal(nil)
	start := time.Now()
	conn.SetDeadline(start.Add(900 * time.Millisecond))
	if _, err := conn.WriteTo(msg, addr); err != nil {
		return math.NaN(), err
	}
	buf := make([]byte, 1500)
	for {
		n, _, err := conn.ReadFrom(buf)
		took := time.Since(start)
		if err != nil {
			var e net.Error
			if errors.As(err, &e) && e.Timeout() {
				return math.NaN(), nil
			}
			return math.NaN(), err
		}
		m, err := icmp.ParseMessage(1, buf[:n])
		if err != nil || m.Type != ipv4.ICMPTypeEchoReply {
			continue
		}
		if e, ok := m.Body.(*icmp.Echo); ok && e.Seq == seq { // an older, late answer is not this one
			return float64(took.Microseconds()) / 1000, nil
		}
	}
}

// tick takes over the newest results. Called once a second under hub.mu.
func (w *wan) tick() {
	w.mu.Lock()
	fresh := func(i int) float64 {
		if r := w.res[i]; time.Since(r.at) < 3*time.Second {
			return r.ms
		}
		return math.NaN()
	}
	last := len(w.targets) - 1
	rtt, router := math.NaN(), fresh(last)
	for i := 0; i < last && math.IsNaN(rtt); i++ {
		rtt = fresh(i)
	}
	blocked := w.blocked
	w.mu.Unlock()
	if blocked { // not our business to say that the internet is down
		w.recent.push(math.NaN())
		w.hour.push(math.NaN())
		return
	}
	w.record(rtt, router)
}

func (w *wan) record(rtt, router float64) {
	w.rtt, w.routerRTT = rtt, router
	w.routerAnswers = w.routerAnswers || !math.IsNaN(router)
	w.recent.push(rtt)
	w.hour.push(rtt)
	w.acc.add(rtt)
	lost := math.IsNaN(rtt)
	w.lost = append(w.lost, lost)
	if len(w.lost) > 60 {
		w.lost = append(w.lost[:0], w.lost[len(w.lost)-60:]...)
	}
	w.downFor, w.routerDownFor, w.upFor = count(w.downFor, lost), count(w.routerDownFor, math.IsNaN(router)), count(w.upFor, !lost)
	w.down = w.downFor >= 10 || w.down && w.upFor < 5
	loss := w.loss()
	w.lossy = w.maxLoss > 0 && len(w.lost) >= 30 && (loss >= w.maxLoss || w.lossy && loss >= w.maxLoss/4)
}

func (w *wan) loss() float64 {
	n := 0
	for _, l := range w.lost {
		if l {
			n++
		}
	}
	return 100 * float64(n) / float64(max(1, len(w.lost)))
}

func count(n int, yes bool) int {
	if yes {
		return n + 1
	}
	return 0
}

// useRouter tells which router to watch, unless hub.json says so.
func (w *wan) useRouter(addr string) {
	if w.targets[len(w.targets)-1] != "auto" || addr == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.router != addr {
		w.router, w.routerAnswers = addr, false
	}
}

// able says whether pinging is possible at all.
func (w *wan) able() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.blocked
}

func (w *wan) skip(seconds, minutes int) {
	w.recent.skip(seconds)
	w.hour.skip(seconds)
	w.day.skip(minutes)
}

func (w *wan) closeMinute() float64 {
	v := w.acc.take()
	w.day.push(v)
	return v
}

// binWidths are how many ms one bar of the histogram may stand for: glass fibre answers in 3 ms, a satellite in 600.
var binWidths = []float64{0.25, 0.5, 1, 2.5, 5, 10, 25, 50}

// histogram counts the pings of the last hour. The bars are just so wide that nearly all of them fit; a few slow ones go
// into the last bar.
func (w *wan) histogram() wanHist {
	all := 0
	beyond := make([]int, len(binWidths)) // how many would not fit
	w.hour.each(func(x float64) {
		if math.IsNaN(x) {
			return
		}
		all++
		for i, width := range binWidths {
			if x >= width*histBins {
				beyond[i]++
			}
		}
	})
	for w.bin < len(binWidths)-1 && beyond[w.bin]*20 > all+40 { // more than 5%, and more than two
		w.bin++
	}
	for w.bin > 0 && beyond[w.bin-1]*50 < all { // back only when it is clear, so that the scale does not jump to and fro
		w.bin--
	}
	h := wanHist{binWidths[w.bin], make([]int, histBins)}
	w.hour.each(func(x float64) {
		if !math.IsNaN(x) {
			h.Counts[min(histBins-1, int(x/h.BinMs))]++
		}
	})
	return h
}

func (w *wan) state() *wanState {
	if !w.able() {
		return nil
	}
	s := &wanState{Up: w.downFor < 5, RTT: opt(w.rtt), Router: opt(w.routerRTT), Loss: wire.Round1(w.loss()), Hist: w.histogram()}
	prev, sum, n, i := math.NaN(), 0.0, 0, 0
	w.recent.each(func(x float64) {
		if i++; i <= recentLen-60 {
			return
		}
		if d := math.Abs(x - prev); !math.IsNaN(d) {
			sum, n = sum+d, n+1
		}
		prev = x
	})
	if n > 0 {
		s.Jitter = wire.Round2(sum / float64(n))
	}
	return s
}

func opt(v float64) *float64 {
	if math.IsNaN(v) {
		return nil
	}
	v = wire.Round2(v)
	return &v
}
