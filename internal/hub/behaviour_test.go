package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// What the page, the browsers and the collectors get. The alerts are in alerts_test.go, the files in history_test.go.

// at is so many seconds after 06:00 UTC on an ordinary day, which is 11:30 for the test wall.
func at(sec int) time.Time { return time.Date(2026, 12, 24, 6, 0, sec, 0, time.UTC) }

// says is a message with these fields.
func says(fields string) (m wire.Machine) {
	if err := json.Unmarshal([]byte("{"+fields+"}"), &m); err != nil {
		panic(fields + ": " + err.Error())
	}
	return
}

// tail shows the newest n values of a graph, drawn counts all that are there.
func tail(r *ring, n int) string {
	var v []float64
	r.each(func(x float64) { v = append(v, x) })
	return fmt.Sprint(v[len(v)-n:])
}
func drawn(r *ring) (n int) {
	r.each(func(x float64) {
		if !math.IsNaN(x) {
			n++
		}
	})
	return
}

// get is a browser at home that asks for one thing and is closed as soon as something has come back.
func (h *hub) get(path string, header ...string) *httptest.ResponseRecorder {
	ctx, leave := context.WithCancel(context.Background())
	leave()
	r := httptest.NewRequest("GET", path, nil).WithContext(ctx)
	r.RemoteAddr = "192.168.1.5:40000"
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.routes().ServeHTTP(w, r)
	return w
}

// event is one message of the stream.
type event struct {
	Name        string
	State       state
	Recent, Day map[string]map[string][]*float64
	Minute      map[string]map[string]*float64
}

// watch is a viewer without a browser: the first message, and a function for the next one, which is empty if there is none.
func (h *hub) watch(t *testing.T) (event, func() event) {
	t.Helper()
	c := make(chan []byte, 10000)
	first, err := h.enter(c, netip.Addr{})
	if err != nil {
		t.Fatal(err)
	}
	decode := func(name, data string) event {
		e := event{Name: name}
		if err := json.Unmarshal([]byte(data), &e); err != nil {
			t.Fatalf("%s %.200s: %v", name, data, err)
		}
		return e
	}
	return decode("init", string(first)), func() event {
		select {
		case msg := <-c:
			name, data, _ := strings.Cut(strings.TrimPrefix(string(msg), "event: "), "\ndata: ")
			return decode(name, data)
		default:
			return event{}
		}
	}
}

// compare reports every field in which two JSON objects differ.
func compare(t *testing.T, what string, got map[string]any, want string) {
	t.Helper()
	var w map[string]any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: the test itself is wrong: %v", what, err)
	}
	for k, v := range w {
		if x, there := got[k]; !there || !reflect.DeepEqual(x, v) {
			t.Errorf("%s: %q is %v, want %v", what, k, x, v)
		}
	}
	for k, v := range got {
		if _, known := w[k]; !known {
			t.Errorf("%s: nobody expects %q: %v", what, k, v)
		}
	}
}

// A field that is renamed, null instead of a list, or 0 instead of "not measured" breaks the page and everybody's own panels.
func TestOneMachineAsThePageGetsIt(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{"ping":[],"machines":[{"id":"nas","name":"Media Box","short":"Media","color":"#123456","always":true}]}`)
	h.nodes["nas"].rxDay, h.nodes["nas"].txDay = 4000, 500
	before := time.Now().UnixMilli()
	for _, m := range []string{
		`{"id":"nas","name":"Call me this","run":"abc","gateway":"192.168.1.1","every":2,"color":"red","short":"x","alt":true,"online":false,"lastSeen":5,
			"cpuModel":"Core i5","gpuModel":"RTX 3060","uptime":1000,"cpu":12.5,"cores":[10,15.5],"mhz":3900,"temp":41,"load":0.5,"mem":{"used":25,"cached":30,"total":100},"swap":{"used":1,"total":10},
			"disks":[{"name":"System","used":40,"total":100,"kind":"ssd"}],"io":{"rd":1,"wr":2,"busy":3},"net":{"rx":4,"tx":5,"link":1000,"rxDay":1,"rxTot":7000,"txTot":700},
			"gpu":{"pct":6,"memUsed":7,"memTotal":8,"temp":50,"watts":90,"wattsMax":200,"fan":30},"psi":{"cpu":1,"io":2,"mem":3},
			"ctr":{"running":2,"stopped":1,"unhealthy":1,"starting":0,"ready":true,"list":[{"name":"db","cpu":0.5,"mem":1000,"health":"unhealthy","loops":true},{"name":"web"}]}}`,
		`{"id":"guest"}`,
		`{"id":"pi","name":"Kitchen Pi","gpu":{"pct":5},"ctr":{"ready":true}}`,
	} {
		if code, msg := h.post(h.token, m); code != 204 {
			t.Fatalf("%d %s", code, msg)
		}
	}
	h.nodes["pi"].Alt = true // as if eight others had been there before
	var got struct{ M map[string]map[string]any }
	json.Unmarshal(h.get("/api/state").Body.Bytes(), &got)
	for id, want := range map[string]string{
		"nas": `{"id":"nas","name":"Media Box","short":"Media","color":"#123456","alt":false,"always":true,"online":true,"every":2,
			"cpuModel":"Core i5","gpuModel":"RTX 3060","uptime":1000,"cpu":12.5,"cores":[10,15.5],"mhz":3900,"temp":41,"load":0.5,"mem":{"used":25,"cached":30,"total":100},"swap":{"used":1,"total":10},
			"disks":[{"name":"System","used":40,"total":100,"kind":"ssd"}],"io":{"rd":1,"wr":2,"busy":3},"net":{"rx":4,"tx":5,"link":1000,"rxDay":4000,"txDay":500},
			"gpu":{"pct":6,"memUsed":7,"memTotal":8,"temp":50,"watts":90,"wattsMax":200,"fan":30},"psi":{"cpu":1,"io":2,"mem":3},
			"ctr":{"running":2,"stopped":1,"unhealthy":1,"starting":0,"ready":true,"list":[{"name":"db","cpu":0.5,"mem":1000,"health":"unhealthy","loops":true},{"name":"web","cpu":null,"mem":null,"health":""}]}}`,
		"guest": `{"id":"guest","name":"guest","short":"guest","color":"` + palette[0].hex + `","alt":false,"always":false,"online":true,"uptime":0,"cpu":null,"cores":[],"mhz":null,"temp":null,"load":null,
			"mem":{"used":0,"cached":0,"total":0},"swap":{"used":0,"total":0},"disks":[],"io":null,"net":null,"gpu":null,"psi":null,"ctr":null}`,
		"pi": `{"id":"pi","name":"Kitchen Pi","short":"Kitchen Pi","color":"` + palette[1].hex + `","alt":true,"always":false,"online":true,"uptime":0,"cpu":null,"cores":[],"mhz":null,"temp":null,"load":null,
			"mem":{"used":0,"cached":0,"total":0},"swap":{"used":0,"total":0},"disks":[],"io":null,"net":null,"gpu":{"pct":5,"memUsed":0,"memTotal":0,"temp":null,"watts":null,"wattsMax":null,"fan":null},"psi":null,
			"ctr":{"running":0,"stopped":0,"unhealthy":0,"starting":0,"ready":true,"list":[]}}`,
	} {
		m := got.M[id]
		if seen, _ := m["lastSeen"].(float64); int64(seen) < before || int64(seen) > time.Now().UnixMilli() {
			t.Errorf("%s: lastSeen is %v, not the time in milliseconds", id, m["lastSeen"])
		}
		delete(m, "lastSeen")
		compare(t, id, m, want)
	}
}

// The page must also work before the first machine has joined, and it takes the title, the limits and the columns from here.
func TestAnEmptyWallAsThePageGetsIt(t *testing.T) {
	for config, want := range map[string]string{
		`{"title":"My Lab","tz":"Asia/Kolkata","ping":[],"panels":[["cpu"],["storage","network"]],"alerts":{"bootMinutes":10,"memory":91,"cpuTemp":81,"gpuTemp":82,"diskWarn":83,"diskFull":84}}`: `{"order":[],"m":{},"alerts":[],"wan":null,
			"wall":{"title":"My Lab","tz":"Asia/Kolkata","panels":[["cpu"],["storage","network"]],"limits":{"boot":600,"memory":91,"cpuTemp":81,"gpuTemp":82,"diskWarn":83,"diskFull":84}}}`,
		`{"tz":"UTC","ping":["192.168.1.11"]}`: `{"order":[],"m":{},"alerts":[],"wan":{"up":true,"rtt":null,"jitter":0,"loss":0,"router":null,"hist":{"binMs":0.25,"counts":[` + strings.Repeat("0,", 39) + `0]}},
			"wall":{"title":"Donut Wall","tz":"UTC","panels":null,"limits":{"boot":2700,"memory":93,"cpuTemp":85,"gpuTemp":88,"diskWarn":90,"diskFull":95}}}`,
	} {
		h := hubWith(t, t.TempDir(), config)
		var got map[string]any
		json.Unmarshal(h.get("/api/state").Body.Bytes(), &got)
		if now, _ := got["now"].(float64); time.Since(time.UnixMilli(int64(now))).Abs() > time.Minute || got["build"] != h.build || h.build == "" {
			t.Errorf("now is %v, build %v", got["now"], got["build"])
		}
		delete(got, "now")
		delete(got, "build")
		compare(t, config, got, want)
	}
}

// Swapped or wrong values are hard to see in a graph. Here every one has its own number.
func TestGraphKeys(t *testing.T) {
	const most = `"cpu":11,"mem":{"used":30,"total":120},"net":{"rx":55,"tx":66},"io":{"rd":77,"wr":88,"busy":99}`
	for _, c := range []struct{ message, want string }{
		{most + `,"temp":44,"gpu":{"pct":33,"temp":50}`, `{"cpu":11,"mem":25,"gpu":33,"temp":44,"rx":55,"tx":66,"rd":77,"wr":88,"busy":99}`},
		{most + `,"gpu":{"pct":33,"temp":50}`, `{"cpu":11,"mem":25,"gpu":33,"temp":50,"rx":55,"tx":66,"rd":77,"wr":88,"busy":99}`},
		{most + `,"temp":44`, `{"cpu":11,"mem":25,"gpu":null,"temp":44,"rx":55,"tx":66,"rd":77,"wr":88,"busy":99}`},
		{`"gpu":{"pct":0}`, `{"cpu":null,"mem":null,"gpu":0,"temp":null,"rx":null,"tx":null,"rd":null,"wr":null,"busy":null}`},
		{``, `{"cpu":null,"mem":null,"gpu":null,"temp":null,"rx":null,"tx":null,"rd":null,"wr":null,"busy":null}`},
	} {
		h := testHub(t, t.TempDir())
		h.feed("nas", says(c.message), at(59))
		h.tick(at(59))
		first, next := h.watch(t)
		h.tick(at(60))
		later, _ := h.watch(t)
		recent, day, minute := map[string]any{}, map[string]any{}, map[string]any{}
		newest := func(to map[string]any, k string, v *float64) {
			if to[k] = nil; v != nil {
				to[k] = *v
			}
		}
		for k, v := range first.Recent["nas"] {
			newest(recent, k, v[recentLen-1])
		}
		for k, v := range later.Day["nas"] {
			newest(day, k, v[dayLen-1])
		}
		for k, v := range next().Minute["nas"] {
			newest(minute, k, v)
		}
		compare(t, "recent of "+c.message, recent, c.want)
		compare(t, "minute of "+c.message, minute, c.want)
		compare(t, "day of "+c.message, day, c.want)
	}
}

// A viewer gets the history and then every second once. A minute comes exactly when one is over, else the 24 hours run too fast.
func TestHistoryThenEverySecond(t *testing.T) {
	h := testHub(t, t.TempDir())
	h.wan.res[0] = pingResult{3, time.Now().Add(time.Hour)} // an answer that does not get old during this test
	second := func(i int) {
		h.feed("nas", message(float64(i), 1), at(i)) // the load of the processor is the number of the second
		h.tick(at(i))
	}
	for i := range 50 {
		second(i)
	}
	first, next := h.watch(t)
	for _, id := range []string{"desk", "web", "nas"} {
		for _, k := range keys {
			if r, d := len(first.Recent[id][k]), len(first.Day[id][k]); r != 900 || d != 1440 {
				t.Errorf("%s %s: %d seconds and %d minutes", id, k, r, d)
			}
		}
	}
	if r, d, on := len(first.Recent["wan"]["rtt"]), len(first.Day["wan"]["rtt"]), len(first.Day["hub"]["on"]); r != 900 || d != 1440 || on != 1440 {
		t.Errorf("internet: %d seconds, %d minutes, watched %d minutes", r, d, on)
	}
	if v := first.Recent["nas"]["cpu"][899]; v == nil || *v != 49 {
		t.Error("the history does not end with the last second")
	}
	for i := 50; i < 190; i++ {
		second(i)
		e := next()
		if e.Name != "tick" || *e.State.M["nas"].CPU != float64(i) || next().Name != "" {
			t.Fatalf("second %d: got %+v", i, e)
		}
		if (e.Minute != nil) != (i%60 == 0) {
			t.Fatalf("second %d: the minute is %v", i, e.Minute)
		}
		if i%60 == 0 {
			if m := e.Minute; *m["nas"]["cpu"] != float64(i-60)+29.5 || *m["wan"]["rtt"] != 3 || *m["hub"]["on"] != 1 || m["desk"]["cpu"] != nil {
				t.Errorf("second %d: wrong averages of the last minute", i)
			}
		}
	}
}

// Viewers come at any moment. What one gets first and what follows must fit together, also if a second passes just then.
func TestNoSecondIsLostOnArrival(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{"ping":[],"machines":[{"id":"a"}]}`)
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	started, stopped := make(chan bool), make(chan bool)
	go func() {
		defer close(stopped)
		for i := 0; ctx.Err() == nil; i++ { // the seconds pass as fast as they can
			h.mu.Lock()
			h.feed("a", message(float64(i), 1), at(i))
			h.mu.Unlock()
			if h.tick(at(i)); i == 0 {
				close(started)
			}
		}
	}()
	defer func() { stop(); <-stopped }()
	<-started
	for range 40 {
		first, next := h.watch(t)
		e := next()
		for e.Name == "" && ctx.Err() == nil {
			e = next()
		}
		if e.Name != "tick" {
			t.Fatalf("a new viewer gets no seconds, but %q", e.Name)
		}
		if was, is := *first.Recent["a"]["cpu"][recentLen-1], *e.State.M["a"].CPU; is != was+1 {
			t.Errorf("after second %v comes second %v", was, is)
		}
		h.mu.Lock()
		clear(h.conns)
		h.mu.Unlock()
	}
}

// memory is a listener for connections that exist only in this program, so that they follow the clock of synctest.
type memory chan net.Conn

func (m memory) Accept() (net.Conn, error) {
	if c, ok := <-m; ok {
		return c, nil
	}
	return nil, net.ErrClosed
}
func (m memory) Close() error   { close(m); return nil }
func (m memory) Addr() net.Addr { return &net.TCPAddr{} }

// The stream must outlive the time limit for requests, else every page reconnects all the time. Who is gone must not keep a place.
func TestAViewersConnection(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) { // in here time is virtual and costs nothing
		h, l := testHub(t, dir), make(memory, 2)
		srv := &http.Server{Handler: h.routes(), ReadTimeout: 15 * time.Second} // like in Run
		go srv.Serve(l)
		defer srv.Close()
		connect := func() net.Conn {
			browser, conn := net.Pipe()
			l <- conn
			go fmt.Fprint(browser, "GET /api/stream HTTP/1.1\r\nHost: wall\r\n\r\n")
			return browser
		}
		viewers := func() int {
			synctest.Wait()
			h.mu.Lock()
			defer h.mu.Unlock()
			return len(h.conns)
		}
		connect() // this one has fallen asleep: it never reads what it gets
		browser := connect()
		if n := viewers(); n != 2 {
			t.Fatalf("%d viewers", n)
		}
		res, err := http.ReadResponse(bufio.NewReader(browser), nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, want := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-store", "X-Accel-Buffering": "no"} { // the last one is for nginx
			if got := res.Header.Get(k); res.StatusCode != 200 || got != want {
				t.Errorf("status %d, %s: %q, want %q", res.StatusCode, k, got, want)
			}
		}
		lines := make(chan string, 100)
		go func() {
			defer close(lines)
			for r := bufio.NewReader(res.Body); ; {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				lines <- line
			}
		}()
		for i, want := range []string{"event: init\n", "event: tick\n", "event: tick\n", "event: tick\n"} {
			if i > 0 {
				time.Sleep(20 * time.Second)
				h.tick(time.Now())
			}
			if name, data, end := <-lines, <-lines, <-lines; name != want || !strings.HasPrefix(data, "data: {") || end != "\n" {
				t.Fatalf("message %d: got %q %.50q %q", i, name, data, end)
			}
		}
		if n := viewers(); n != 1 {
			t.Errorf("the one who sleeps keeps a place: %d viewers", n)
		}
		browser.Close()
		if n := viewers(); n != 0 {
			t.Errorf("the one who left keeps a place: %d viewers", n)
		}
	})
}

// Old files in the memory of the browser, scripts in the name of a machine: only these headers keep them away, on every answer.
func TestHeaders(t *testing.T) {
	h := testHub(t, t.TempDir())
	h.page.(fstest.MapFS)["panels/cpu.js"].ModTime = at(0)
	for _, path := range []string{"/", "/panels/cpu.js", "/api/state", "/api/stream", "/api/alive", "/nothing"} {
		for _, since := range []string{"", "Fri, 01 Jan 2100 00:00:00 GMT"} { // the second one is a browser that has the file already
			w := h.get(path, "If-Modified-Since", since)
			if got := w.Header().Get("Cache-Control"); got != "no-store" && w.Code < 400 {
				t.Errorf("%s: Cache-Control is %q", path, got)
			}
			policy := map[string]string{}
			for _, rule := range strings.Split(w.Header().Get("Content-Security-Policy"), ";") {
				name, sources, _ := strings.Cut(strings.TrimSpace(rule), " ")
				policy[name] = sources
			}
			if policy["default-src"] != "'self'" || policy["script-src"] != "'self'" || policy["object-src"] != "'none'" || policy["base-uri"] != "'none'" {
				t.Errorf("%s: scripts from elsewhere would run: %v", path, policy)
			}
			if a, b := w.Header().Get("X-Content-Type-Options"), w.Header().Get("Referrer-Policy"); a != "nosniff" || b != "no-referrer" {
				t.Errorf("%s: got %q and %q", path, a, b)
			}
		}
	}
	if got := h.get("/api/state").Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("the state is %q", got)
	}
}

// Every second goes to every viewer, so there must be an end to them. The wall's own screens find a place all the same, but not all of them.
func TestPlacesForViewers(t *testing.T) {
	h := testHub(t, t.TempDir())
	h.tick(at(0))
	come := func(last byte) bool {
		_, err := h.enter(make(chan []byte), netip.AddrFrom4([4]byte{192, 168, 1, last}))
		return err == nil
	}
	const screen, other = 200, 201
	h.screens[netip.AddrFrom4([4]byte{192, 168, 1, screen})] = time.Now()
	h.screens[netip.AddrFrom4([4]byte{192, 168, 1, other})] = time.Now()
	places := 0
	for range 30 {
		if come(screen) {
			places++
		}
	}
	if places != 20 {
		t.Errorf("one screen has %d places, want 20", places)
	}
	clear(h.conns)
	for i := range 64 {
		if !come(byte(10 + i/16)) {
			t.Fatalf("viewer %d finds no place", i+1)
		}
	}
	if w := h.get("/api/stream"); w.Code != 503 || !strings.Contains(w.Body.String(), "too many") {
		t.Errorf("viewer 65 gets %d %.100q", w.Code, w.Body)
	}
	if !come(screen) || !come(other) {
		t.Error("a screen finds no place beside 64 others")
	}
	if come(screen) || come(202) {
		t.Error("there is no end")
	}
}

// stuck is a browser that takes nothing until the gate is opened.
type stuck struct {
	*httptest.ResponseRecorder
	gate chan bool
}

func (s stuck) Write(b []byte) (int, error) { <-s.gate; return len(b), nil }

// A page that was stuck is cut off, so that it connects again. If it just got nothing more, it would show old numbers for ever.
func TestAStuckViewerIsCutOff(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		h, w, over := testHub(t, dir), stuck{httptest.NewRecorder(), make(chan bool)}, false
		r := httptest.NewRequest("GET", "/api/stream", nil).WithContext(t.Context())
		r.RemoteAddr = "192.168.1.5:40000"
		go func() { h.routes().ServeHTTP(w, r); over = true }()
		synctest.Wait()
		for i := range 20 {
			h.tick(at(i))
		}
		close(w.gate)
		synctest.Wait()
		if !over || len(h.conns) != 0 {
			t.Errorf("the connection is over: %v, viewers: %d", over, len(h.conns))
		}
	})
}

// The router gives out other addresses over the months. Screens that are gone must not use up the places of new ones.
func TestOldScreensMakeRoom(t *testing.T) {
	h := testHub(t, t.TempDir())
	for i := range maxScreens {
		h.screens[netip.AddrFrom4([4]byte{192, 168, 1, byte(1 + i)})] = time.Now().Add(-11 * time.Minute)
	}
	r, w := httptest.NewRequest("POST", "/api/alive", nil), httptest.NewRecorder()
	r.RemoteAddr = "192.168.1.200:40000"
	if h.routes().ServeHTTP(w, r); w.Code != 204 || len(h.screens) != 1 {
		t.Errorf("a new screen gets %d, %d are known", w.Code, len(h.screens))
	}
}

// Whoever changes the look or adds a panel wants to see that at once, also on a screen that hangs under the ceiling.
func TestEditedPageIsShown(t *testing.T) {
	own, page, dir := t.TempDir(), t.TempDir(), t.TempDir()
	os.Mkdir(filepath.Join(own, "panels"), 0o755)
	os.WriteFile(filepath.Join(page, "index.html"), []byte("hello"), 0o644)
	synctest.Test(t, func(t *testing.T) { // in here time is virtual and costs nothing
		cfg, _ := parseConfig([]byte(`{"ping":[]}`))
		h, err := newHub(cfg, "0123456789abcdef", dir, overlay{os.DirFS(own), os.DirFS(page)})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
		go h.run(t.Context())
		go h.keep(t.Context())
		time.Sleep(time.Second) // so that no file is written in the moment in which the hub looks
		first, next := h.watch(t)
		build := first.State.Build
		for _, file := range []string{"", own + "/custom.css", own + "/panels/mine.js", page + "/index.html"} {
			want := 0
			if file != "" {
				want = 1
				os.WriteFile(file, []byte("changed"), 0o644)
			}
			reloads, ticks, was := 0, 0, build
			for range 100 {
				h.mu.Lock()
				h.initMessage(time.Now()) // others open the page all the time, and what they get is kept for a second
				h.mu.Unlock()
				time.Sleep(100 * time.Millisecond)
				synctest.Wait()
				for e := next(); e.Name != ""; e = next() {
					if e.Name == "reload" {
						reloads++
						first, _ = h.watch(t) // the page comes again at once
						build = first.State.Build
					} else if ticks++; e.State.Build != build {
						t.Errorf("after a change of %q the page is told build %s, but got %s", filepath.Base(file), e.State.Build, build)
					}
				}
			}
			if reloads != want || (build != was) != (want == 1) || ticks != 10 {
				t.Errorf("after a change of %q: %d reloads, %d of 10 seconds, build %s after %s", filepath.Base(file), reloads, ticks, build, was)
			}
		}
	})
}

// A collector on a bad line sends half a message and then nothing for a while. Nobody else may have to wait for the rest.
func TestSlowSender(t *testing.T) {
	h := testHub(t, t.TempDir())
	body, line := io.Pipe()
	r := httptest.NewRequest("POST", "/api/push", body)
	r.Header.Set("Authorization", "Bearer "+h.token)
	w, slow, others := httptest.NewRecorder(), make(chan bool), make(chan bool)
	go func() { h.routes().ServeHTTP(w, r); close(slow) }()
	line.Write([]byte(`{"id":"desk",`)) // comes back when the hub has read it
	go func() {
		h.post(h.token, `{"id":"nas","cpu":7}`)
		h.get("/api/state")
		h.tick(time.Now())
		close(others)
	}()
	select {
	case <-others:
	case <-time.After(5 * time.Second):
		t.Fatal("everybody waits for the slow one")
	}
	line.Write([]byte(`"cpu":5}`))
	line.Close()
	<-slow
	if w.Code != 204 || *h.nodes["desk"].m.CPU != 5 || *h.nodes["nas"].m.CPU != 7 {
		t.Errorf("the slow one gets %d", w.Code)
	}
}

// People write their own collectors. Whoever makes a mistake has to hear what it is, and half of a message must not be taken.
func TestAWrongMessageIsExplained(t *testing.T) {
	h := testHub(t, t.TempDir())
	for message, want := range map[string]string{
		`{"id":"nas","cpu":"much"}`: "cpu", `{"id":"nas","disks":{"name":"System"}}`: "disks", `{"id":"nas","net":{"rxTot":"many"}}`: "not a number",
		`{"id":"My NAS"}`: "a-z", `{"id":"hub"}`: "taken", `{"id":"nas"`: "unexpected", ``: "EOF",
	} {
		if code, msg := h.post(h.token, message); code != 400 || !strings.Contains(msg, want) || h.nodes["nas"].heard {
			t.Errorf("%s: got %d %s, want 400 and something with %q", message, code, msg, want)
		}
	}
}

// The second of two machines with one id has to hear why it is not on the wall, or its owner will look for the mistake for hours.
func TestTheSecondTwinIsTold(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) { // in here no time passes between two lines, however busy the computer is
		h := testHub(t, dir)
		h.post(h.token, `{"id":"nas","run":"first","cpu":1}`)
		if code, msg := h.post(h.token, `{"id":"nas","run":"second","cpu":2}`); code != 409 || !strings.Contains(msg, "another collector") || *h.nodes["nas"].m.CPU != 1 {
			t.Errorf("got %d %s", code, msg)
		}
	})
}

// Without the token nobody can put a machine on the wall, take one off, or learn where collectors send the token to.
func TestWhatNeedsTheToken(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{"ping":[]}`)
	for _, id := range []string{"a", "b", "c", "d"} {
		h.post(h.token, `{"id":"`+id+`"}`)
	}
	for _, c := range []struct {
		request, token string
		want           int
	}{
		{"POST /api/push", "", 401}, {"POST /api/remove?id=b&gone", "", 401}, {"GET /api/address", "", 401},
		{"POST /api/push", "wrong", 401}, {"POST /api/remove?id=b&gone", "wrong", 401}, {"GET /api/address", "wrong", 401},
		{"POST /api/remove?id=b", h.token, 409}, // it would be back in a second
		{"POST /api/remove?id=b&gone", h.token, 204}, {"GET /api/address", h.token, 200},
	} {
		method, path, _ := strings.Cut(c.request, " ")
		r, w := httptest.NewRequest(method, path, strings.NewReader(`{"id":"e"}`)), httptest.NewRecorder()
		r.Header.Set("Authorization", "Bearer "+c.token)
		if h.routes().ServeHTTP(w, r); w.Code != c.want {
			t.Errorf("%s with the token %q: got %d, want %d", c.request, c.token, w.Code, c.want)
		}
	}
	if got := strings.Join(h.order, " "); got != "a c d" {
		t.Errorf("on the wall are %s, want a c d", got)
	}
	r := httptest.NewRequest("POST", "/api/push", strings.NewReader(`{"id":"a"}`))
	r.Host = "$(reboot):8110"
	r.Header.Set("Authorization", "Bearer "+h.token)
	if h.routes().ServeHTTP(httptest.NewRecorder(), r); h.address != "" { // people paste it into a shell
		t.Errorf("the hub believes to be %s", h.address)
	}
}

// Collectors that still have the token of an earlier hub try for ever, and only the wall can tell somebody. One after the other is enough.
func TestAnOldTokenIsMentioned(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		h := hubWith(t, dir, `{"ping":[]}`)
		try := func(from string) {
			r := httptest.NewRequest("POST", "/api/push", strings.NewReader(`{"id":"nas"}`))
			r.RemoteAddr = from + ":40000"
			r.Header.Set("Authorization", "Bearer the-one-of-an-earlier-hub")
			h.routes().ServeHTTP(httptest.NewRecorder(), r)
		}
		for second := range 80 {
			if second < 20 {
				try("192.168.1.21")
			}
			if second < 60 {
				try("192.168.1.22")
			}
			want := ""
			if second > 10 && second < 29 {
				want = "info hub: A collector at 192.168.1.21 has a wrong token"
			} else if second > 40 && second < 69 { // the first one has been silent for ten seconds, and the other one goes on for ten more
				want = "info hub: A collector at 192.168.1.22 has a wrong token"
			}
			if got := strings.Join(levels(h.alerts(time.Now())), "; "); got != want {
				t.Errorf("second %d: got %q, want %q", second, got, want)
			}
			time.Sleep(time.Second)
		}
	})
}

// "Today" comes from counters that can be missing for a moment, or be silent for an hour and then tell a lot at once.
func TestTrafficOfToday(t *testing.T) {
	h := testHub(t, t.TempDir())
	for _, c := range []struct {
		sec    int
		says   string
		rx, tx int64
	}{
		{0, `"net":{"rxTot":100000,"txTot":10000}`, 0, 0},
		{1, `"net":{"rx":5}`, 0, 0},
		{2, `"uptime":5`, 0, 0},
		{3, `"net":{"rxTot":100500,"txTot":10050}`, 500, 50},
		{3603, `"net":{"rxTot":100000100500,"txTot":1000010050}`, 100*GB + 500, GB + 50},
	} {
		h.feed("nas", says(c.says), at(c.sec))
		if n := h.nodes["nas"]; n.rxDay != c.rx || n.txDay != c.tx {
			t.Errorf("after %s: %d and %d bytes today, want %d and %d", c.says, n.rxDay, n.txDay, c.rx, c.tx)
		}
	}
	for sec := range 3 { // this one has no counters and reports every five seconds
		h.feed("desk", says(`"every":5,"net":{"rx":100,"tx":10}`), at(5*sec))
	}
	if n := h.nodes["desk"]; n.rxDay != 1000 || n.txDay != 100 {
		t.Errorf("without counters: %d and %d bytes today, want 1000 and 100", n.rxDay, n.txDay)
	}
}

// A machine can run hundreds of containers. The page gets the largest ones, but the numbers count all of them.
func TestManyContainers(t *testing.T) {
	h := testHub(t, t.TempDir())
	var list []string
	for i := range 50 {
		list = append(list, fmt.Sprintf(`{"name":"app%d","mem":%d}`, i, 1000+i))
	}
	h.post(h.token, `{"id":"nas","ctr":{"ready":true,"running":50,"list":[`+strings.Join(list, ",")+`]}}`)
	c := h.state(time.Now()).M["nas"].Ctr
	if len(c.List) != 30 || c.List[0].Name != "app49" || c.List[29].Name != "app20" || c.Running != 50 {
		t.Errorf("got %d of %d, from %s", len(c.List), c.Running, c.List[0].Name)
	}
	if n := len(h.nodes["nas"].m.Ctr.List); n != 50 {
		t.Errorf("the hub itself forgets all but %d, so it cannot watch the others", n)
	}
}

// Whatever somebody writes into hub.json or TZ has to fit on the screen, and must not keep the hub from starting.
func TestSettingsAreMadeToFit(t *testing.T) {
	t.Setenv("TZ", "No/Such_Place")
	long, machines := strings.Repeat("x", 99), []string{}
	for i := range maxMachines {
		machines = append(machines, fmt.Sprintf(`{"id":"m%d","name":"%s","short":"%s","color":"%s"}`, i, long, long, []string{"Pink", "#ABCDEF"}[i%2]))
	}
	cfg, err := parseConfig([]byte(`{"title":"` + long + `","panels":[["a"],["b","c"],["d"],["e"]],"machines":[` + strings.Join(machines, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	if m := cfg.Machines[15]; len(cfg.Title) != 40 || len(m.Name) != 40 || len(m.Short) != 16 || m.Color != "#abcdef" || cfg.Machines[0].Color != palette[1].hex || cfg.TZ != "UTC" {
		t.Errorf("title %q, time zone %q, machines %+v", cfg.Title, cfg.TZ, cfg.Machines)
	}
	t.Setenv("TZ", "Europe/Berlin")
	if cfg, err := parseConfig([]byte(`{"title":" ","tz":""}`)); err != nil || cfg.Title != "Donut Wall" || cfg.TZ != "Europe/Berlin" {
		t.Errorf("empty settings: title %q, time zone %q, %v", cfg.Title, cfg.TZ, err)
	}
	if _, err := parseConfig([]byte("{\n\"title\": \"x\",\n\"join\": \"no\"\n}")); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("a wrong value in line 3: %v", err)
	}
}
