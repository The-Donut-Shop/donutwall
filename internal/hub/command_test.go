package hub

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// The commands "hub", "health" and "remove", the way they are used from outside.

// TestMain makes the test program itself a hub when it is called like one: only a whole program can be stopped and restarted.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "hub" {
		if info, err := os.Stdin.Stat(); err == nil && info.Mode()&os.ModeNamedPipe != 0 {
			go func() { io.Copy(io.Discard, os.Stdin); os.Exit(1) }() // the test has crashed: do not stay behind
		}
		if err := Run(os.Args[2:], fstest.MapFS{"index.html": {Data: []byte("built in")}}); err != nil {
			log.Fatal(err)
		}
		return
	}
	m.Run()
}

// program is a hub in a process of its own.
type program struct {
	t            *testing.T
	address, log string
	args         []string
	cmd          *exec.Cmd
}

func newProgram(t *testing.T, args ...string) *program {
	l, err := net.Listen("tcp4", "127.0.0.1:0") // only to find a port that is free
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	address := l.Addr().String()
	return &program{t: t, address: address, log: filepath.Join(t.TempDir(), "log"), args: append([]string{"hub", "-listen", address}, args...)}
}

func (p *program) start(more ...string) {
	p.t.Helper()
	log, err := os.OpenFile(p.log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		p.t.Fatal(err)
	}
	defer log.Close()
	c := exec.Command(os.Args[0], append(p.args, more...)...)
	c.Env = append(os.Environ(), "DONUTWALL_TOKEN=", "TZ=", "ZONEINFO=", "GOROOT=nowhere") // like in a container, which has no files with time zones
	c.Stdout, c.Stderr = log, log
	ownGroup(c)
	if _, err := c.StdinPipe(); err != nil { // it closes when this program ends, however that happens
		p.t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	p.cmd = c
	p.until("start", func() bool { return p.state().Build != "" })
}

func (p *program) stop() {
	p.t.Helper()
	if err := terminate(p.cmd.Process); err != nil {
		p.t.Skipf("programs cannot be stopped here: %v", err)
	}
	late := time.AfterFunc(10*time.Second, func() { p.cmd.Process.Kill() })
	if err := p.cmd.Wait(); err != nil || !late.Stop() {
		p.t.Fatalf("the hub does not stop cleanly: %v, it said:%s", err, p.said())
	}
}

// until waits for something that takes a moment.
func (p *program) until(what string, ok func() bool) {
	p.t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			p.t.Fatalf("%s: nothing happens. The hub said:%s", what, p.said())
		}
	}
}

func (p *program) said() string {
	b, _ := os.ReadFile(p.log)
	return "\n" + string(b)
}

func (p *program) get(path string) string {
	res, err := client.Get("http://" + p.address + path)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func (p *program) state() (s state) {
	json.Unmarshal([]byte(p.get("/api/state")), &s)
	return
}

// ticks waits for the next second on the stream.
func (p *program) ticks() bool {
	res, err := client.Get("http://" + p.address + "/api/stream")
	if err != nil {
		return false
	}
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	lines.Buffer(nil, 1<<22)
	for lines.Scan() {
		if lines.Text() == "event: tick" {
			return true
		}
	}
	return false
}

// Better no hub at all than one that anybody can write to, or one that will have forgotten everything tomorrow.
func TestRefusesToStart(t *testing.T) {
	short, locked, file := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "file")
	os.WriteFile(filepath.Join(short, "token"), []byte("abc\n"), 0o600)
	os.Mkdir(filepath.Join(locked, ".test"), 0o755) // stands in for a folder without write permission, which means nothing to root
	os.WriteFile(file, nil, 0o600)
	const good = "0123456789abcdef"
	for _, c := range []struct{ name, token, data, want string }{
		{"a short token", "only-15-letters", t.TempDir(), "16 characters"},
		{"a short token in the file", "", short, "16 characters"},
		{"a data folder that is a file", good, file, "file"},
		{"a data folder that cannot be created", good, filepath.Join(file, "data"), "file"},
		{"a data folder that cannot be written", good, locked, ".test"},
	} {
		t.Setenv("DONUTWALL_TOKEN", c.token)
		end := make(chan error, 1)
		go func() {
			end <- Run([]string{"-config", filepath.Join(short, "hub.json"), "-data", c.data, "-listen", "127.0.0.1:0"}, fstest.MapFS{})
		}()
		select {
		case err := <-end:
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: got %v", c.name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the hub starts all the same", c.name)
		}
	}
}

// From nothing to a wall with one command, then an edited hub.json, a stop and new starts: nobody has to help, and nothing gets lost.
func TestTheLifeOfAHub(t *testing.T) {
	dir := t.TempDir()
	data, config := filepath.Join(dir, "new", "data"), filepath.Join(dir, "config", "hub.json") // neither of them is there yet
	p := newProgram(t, "-config", config, "-data", data)
	push := func(message string) {
		t.Helper()
		token, _ := os.ReadFile(filepath.Join(data, "token"))
		r, _ := http.NewRequest("POST", "http://"+p.address+"/api/push", strings.NewReader(message))
		r.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		if res.Body.Close(); res.StatusCode != 204 {
			t.Fatal(res.Status)
		}
	}
	p.start()
	ticks := make(chan bool, 1)
	go func() { ticks <- p.ticks() }()
	if s := p.state(); s.Wall.Title != "Donut Wall" {
		t.Errorf("without hub.json: %+v", s.Wall)
	}
	if runtime.GOOS == "windows" { // there ordinary programs may not ping, and that is how we see that it tries to
		p.until("watching the internet", func() bool { return strings.Contains(p.said(), "cannot ping") && p.state().Wan == nil })
	}
	if info, err := os.Stat(filepath.Join(data, "token")); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("anybody can read the token: %v, %v", info, err)
	}
	push(`{"id":"nas","name":"Media Box","cpu":1}`)
	p.until("a new member is written down at once", func() bool {
		b, _ := os.ReadFile(filepath.Join(data, "machines.json"))
		return strings.Contains(string(b), "Media Box")
	})
	os.Mkdir(filepath.Dir(config), 0o755)
	os.WriteFile(config, []byte(`{"title":"My Lab","tz":"Asia/Kolkata","ping":[]}`), 0o644)

	t.Parallel() // the hub looks at its file only every five seconds, and the other tests need not wait for that
	p.until("an edited hub.json", func() bool { return strings.Contains(p.said(), "hub.json was changed") })
	p.until("saving before the restart", func() bool { _, err := os.Stat(filepath.Join(data, "last.json")); return err == nil })
	if runtime.GOOS == "windows" { // where a program cannot replace itself
		p.stop()
		p.start()
	}
	p.until("a restart", func() bool { return p.state().Wall.Title == "My Lab" })
	if s := p.state(); s.M["nas"] == nil || s.M["nas"].Name != "Media Box" || *s.M["nas"].CPU != 1 || s.Wall.TZ != "Asia/Kolkata" || len(s.Alerts) != 0 {
		t.Errorf("after the restart: %+v, alerts %v", s.M["nas"], s.Alerts)
	}
	if !<-ticks {
		t.Error("the clock on the wall stands still")
	}

	push(`{"id":"nas","cpu":2}`)
	p.stop()
	files, _ := os.ReadDir(data)
	for _, f := range files {
		if name := f.Name(); name != "token" && name != "last.json" && name != "machines.json" && !strings.HasPrefix(name, "minutes-") {
			t.Errorf("%s was left behind", name)
		}
	}

	web := filepath.Join(dir, "web")
	os.Mkdir(web, 0o755)
	os.WriteFile(filepath.Join(web, "index.html"), []byte("under development"), 0o644)
	os.WriteFile(filepath.Join(dir, "config", "custom.css"), []byte("my look"), 0o644)
	os.WriteFile(config, []byte(`{"title":"My Lab",}`), 0o644) // with a mistake: the wall works without this file and says so
	p.start("-web", web)
	s := p.state()
	if m := s.M["nas"]; m == nil || *m.CPU != 2 || time.Since(time.UnixMilli(m.LastSeen)) > time.Minute {
		t.Errorf("the last seconds before the stop are lost: %+v", m)
	}
	if s.Wall.Title != "Donut Wall" || len(s.Alerts) == 0 || !strings.Contains(s.Alerts[0].Text, "hub.json is not used: line 1") {
		t.Errorf("a mistake in hub.json: %+v, alerts %v", s.Wall, s.Alerts)
	}
	if page, look := p.get("/"), p.get("/custom.css"); page != "under development" || look != "my look" {
		t.Errorf("got the page %q and the look %q", page, look)
	}
}

// Nobody has touched hub.json, so the hub must not start again, least of all every five seconds. Notepad puts three odd bytes in front.
func TestUntouchedConfig(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "hub.json"), []byte("\xef\xbb\xbf"+`{"title":"My Lab","ping":[]}`), 0o644)
	p := newProgram(t, "-config", filepath.Join(dir, "hub.json"), "-data", dir)
	p.start()
	begin := time.Now()
	t.Parallel() // the other tests run meanwhile
	p.until("six seconds", func() bool { return time.Since(begin) > 6*time.Second })
	if p.state().Wall.Title != "My Lab" || strings.Contains(p.said(), "changed") {
		t.Errorf("the title is %q, the hub said:\n%s", p.state().Wall.Title, p.said())
	}
}

// Docker asks "donutwall health" and restarts a hub that is ill, so the answer has to be right.
func TestHealth(t *testing.T) {
	h := testHub(t, t.TempDir())
	ill := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ill {
			w.WriteHeader(500)
		}
		h.routes().ServeHTTP(w, r)
	}))
	defer srv.Close()
	for _, address := range []string{srv.URL, srv.URL + "/", strings.TrimPrefix(srv.URL, "http://")} {
		if err := Health([]string{"-hub", address}); err != nil {
			t.Errorf("a healthy hub at %s: %v", address, err)
		}
	}
	ill = true
	if err := Health([]string{"-hub", srv.URL}); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("a hub that only answers with errors: %v", err)
	}
	srv.Close()
	if Health([]string{"-hub", srv.URL}) == nil {
		t.Error("a hub that does not answer is not healthy")
	}
}

// "donutwall remove" takes the token from the data folder, and has to pass on what the hub says if that does not work.
func TestRemoveCommand(t *testing.T) {
	t.Setenv("DONUTWALL_TOKEN", "")
	dir := t.TempDir()
	h := hubWith(t, dir, `{"ping":[]}`)
	srv := httptest.NewServer(h.routes())
	defer srv.Close()
	h.post(h.token, `{"id":"old"}`)
	for _, c := range []struct {
		when string
		do   func()
		want string // in the error message
	}{
		{"there is no token", func() {}, "token"},
		{"the machine is on", func() { os.WriteFile(filepath.Join(dir, "token"), []byte(h.token+"\n"), 0o600) }, "still sending"},
		{"the machine is off", func() { h.nodes["old"].seen = time.Now().Add(-time.Hour) }, ""},
		{"there is no such machine", func() {}, "no machine"},
	} {
		c.do()
		if err := Remove([]string{"-hub", srv.URL, "-data", dir, "old"}); (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v", c.when, err)
		}
	}
	if len(h.order) != 0 {
		t.Errorf("still there: %v", h.order)
	}
}
