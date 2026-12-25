package hub

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestOwnFiles(t *testing.T) {
	own := fstest.MapFS{"hub.json": {Data: []byte("private")}, "custom.css": {Data: []byte("my look")}, "panels/cpu.js": {Data: []byte("my cpu")}, "panels/extra.js": {Data: []byte("extra")}, "panels/notes.txt": {Data: []byte("private")}}
	built := fstest.MapFS{"index.html": {Data: []byte("page")}, "custom.css": {Data: []byte("empty")}, "panels/cpu.js": {Data: []byte("cpu")}, "panels/storage.js": {Data: []byte("storage")}}
	cfg, _ := parseConfig([]byte(`{"panels":[["cpu","extra"],["storage"]]}`))
	h, err := newHub(cfg, "0123456789abcdef", t.TempDir(), overlay{own, built})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h.routes())
	defer srv.Close()
	for path, want := range map[string]string{
		"/": "page", "/custom.css": "my look", "/panels/cpu.js": "my cpu", "/panels/extra.js": "extra", "/panels/storage.js": "storage",
		"/hub.json": "404", "/panels/notes.txt": "404", "/panels/": "404", "/panels/../hub.json": "404", "/panels/%2e%2e/hub.json": "404", "/data/token": "404",
	} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if got := string(b); want == "404" && res.StatusCode != 404 || want != "404" && got != want {
			t.Errorf("%s: got %d %q, want %q", path, res.StatusCode, got, want)
		}
	}
	was := h.pageVersion()
	own["hub.json"] = &fstest.MapFile{Data: []byte("changed")}
	if h.pageVersion() != was {
		t.Error("hub.json is not part of the page")
	}
	own["custom.css"] = &fstest.MapFile{Data: []byte("my lock")} // same size, no date
	if h.pageVersion() == was {
		t.Error("a changed file was not noticed")
	}
}

func TestOnlyTheTokenRemoves(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{}`)
	h.post(h.token, `{"id":"old"}`)
	h.nodes["old"].seen = time.Now().Add(-time.Hour)
	do := func(token string) int {
		r := httptest.NewRequest("POST", "/api/remove?id=old", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.routes().ServeHTTP(w, r)
		return w.Code
	}
	if do("") != 401 || do("wrong") != 401 || len(h.order) != 1 {
		t.Error("anybody can remove machines")
	}
	if do(h.token) != 204 || len(h.order) != 0 || do(h.token) != 409 {
		t.Error("removing does not work")
	}
}

// The token and the run ids of the collectors are nobody's business.
func TestThePageLearnsNoSecrets(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{}`)
	h.post(h.token, `{"id":"a","run":"SECRETRUN","always":true}`)
	b, err := h.initMessage(time.Now())
	if err != nil || strings.Contains(string(b), h.token) || strings.Contains(string(b), "SECRETRUN") {
		t.Errorf("%v %s", err, b[:200])
	}
	if !h.state(time.Now()).M["a"].Always {
		t.Error("always got lost")
	}
}

func TestInstructions(t *testing.T) {
	got := instructions("http://192.168.1.10:8110", "TOKEN")
	for _, want := range []string{"/releases/latest/download/install.sh", "/releases/latest/download/install.ps1", "-hub http://192.168.1.10:8110 -token TOKEN"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing in:\n%s", want, got)
		}
	}
}

// "donutwall add" tells the next machine to send the token to this address, so nobody without the token may set it.
func TestLearnsItsAddress(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{}`)
	do := func(method, path, host, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"id":"a"}`))
		r.Host, r.RemoteAddr = host, "192.168.1.5:999"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.routes().ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/", "/api/state", "/api/push", "/api/address"} {
		for _, token := range []string{"", "guess"} {
			do("GET", path, "192.168.1.66:8110", token)
			do("POST", path, "192.168.1.66:8110", token)
		}
	}
	if h.address != "" {
		t.Fatalf("a stranger told the hub that it is %s", h.address)
	}
	for _, c := range [][2]string{{"localhost:8110", ""}, {"127.0.0.1:8110", ""}, {"[::1]:8110", ""}, {"evil\"><script>", ""}, {"server.lan:8110", "http://server.lan:8110"}, {"192.168.1.10:8110", "http://192.168.1.10:8110"}, {"127.0.0.1:8110", "http://192.168.1.10:8110"}, {"wall.example.com", "http://192.168.1.10:8110"}, {"192.168.1.20", "http://192.168.1.20"}, {"192.168.1.10:8110", "http://192.168.1.10:8110"}} { // the name without a port came through a proxy, perhaps with https
		do("POST", "/api/push", c[0], h.token)
		if h.address != c[1] {
			t.Errorf("after %s: %q", c[0], h.address)
		}
	}
	if w := do("GET", "/api/address", "x", h.token); w.Body.String() != "http://192.168.1.10:8110" {
		t.Errorf("got %q", w.Body)
	}
}

func TestWrongTokenIsMentioned(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{"ping":[]}`)
	try := func(at time.Time) []string {
		r := httptest.NewRequest("POST", "/api/push", strings.NewReader("{}"))
		r.RemoteAddr = "192.168.1.23:999"
		r.Header.Set("Authorization", "Bearer old")
		h.routes().ServeHTTP(httptest.NewRecorder(), r)
		return levels(h.alerts(at))
	}
	if got := try(time.Now()); len(got) != 0 {
		t.Errorf("a single mistake is not worth a message: %v", got)
	}
	h.wrong.since = time.Now().Add(-time.Minute)
	if got := try(time.Now()); len(got) != 1 || !strings.Contains(got[0], "192.168.1.23") {
		t.Errorf("got %v", got)
	}
}

func TestListenOnIPv4Only(t *testing.T) {
	for in, want := range map[string]string{":8110": "tcp4", "0.0.0.0:8110": "tcp4", "127.0.0.1:1": "tcp4", "[::]:8110": "tcp", "[::1]:8110": "tcp"} {
		if got := network(in); got != want {
			t.Errorf("%s: got %s", in, got)
		}
	}
	t.Setenv("DONUTWALL_LISTEN", "0.0.0.0:9000")
	if local() != "http://127.0.0.1:9000" {
		t.Errorf("got %s", local())
	}
	t.Setenv("DONUTWALL_LISTEN", "192.168.1.10:9000")
	if local() != "http://192.168.1.10:9000" {
		t.Errorf("got %s", local())
	}
}

func TestStrangersFromTheInternetStayOutside(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{}`)
	get := func(from, path string) int {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = from
		r.Header.Set("X-Forwarded-For", "192.168.1.5")
		w := httptest.NewRecorder()
		h.routes().ServeHTTP(w, r)
		return w.Code
	}
	for _, home := range []string{"192.168.1.5:1", "10.0.0.7:1", "172.20.3.4:1", "127.0.0.1:1", "169.254.3.4:1", "100.101.102.103:1", "[::ffff:192.168.1.5]:1", "[fe80::1]:1"} {
		if code := get(home, "/api/state"); code != 200 {
			t.Errorf("%s gets %d", home, code)
		}
	}
	for _, path := range []string{"/", "/api/state", "/api/stream", "/api/alive", "/panels/cpu.js"} {
		for _, stranger := range []string{"203.0.113.9:1", "100.128.0.1:1", "[::ffff:203.0.113.9]:1"} {
			if code := get(stranger, path); code != 403 {
				t.Errorf("%s gets %d for %s", stranger, code, path)
			}
		}
	}
	// a machine elsewhere that knows the token may report
	r := httptest.NewRequest("POST", "/api/push", strings.NewReader(`{"id":"vps"}`))
	r.RemoteAddr = "203.0.113.9:1"
	r.Header.Set("Authorization", "Bearer "+h.token)
	w := httptest.NewRecorder()
	if h.routes().ServeHTTP(w, r); w.Code != 204 {
		t.Errorf("a machine outside gets %d", w.Code)
	}
	h.cfg.Public = true
	if code := get("203.0.113.9:1", "/api/state"); code != 200 {
		t.Errorf("a public wall answers %d", code)
	}
}

// With many machines the first message is large: it is built once a second, not once per viewer.
func TestFirstMessageIsShared(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{"machines":[{"id":"a"}]}`)
	t0 := time.Now().Truncate(time.Second)
	h.tick(t0)
	x, _ := h.initMessage(t0)
	y, _ := h.initMessage(t0)
	if &x[0] != &y[0] {
		t.Error("built twice in the same second")
	}
	h.feed("a", steady("a", 1), t0)
	h.tick(t0.Add(time.Second))
	if z, _ := h.initMessage(t0.Add(time.Second)); &z[0] == &x[0] {
		t.Error("a new viewer gets old numbers")
	}
}

// The token becomes part of a line that people paste into a shell.
func TestTokenFitsIntoACommand(t *testing.T) {
	for token, good := range map[string]bool{
		"0123456789abcdef": true, "Zm9vYmFyYmF6cXV4+/==": true, "a_b-c.d_e-f.g_h-i": true,
		"correct horse battery staple": false, "MyWall&Home2026!": false, "Zq7$HOME&x;id#9`!w": false, "-0123456789abcdef": false, "~/0123456789abcdef": false, "0123456789abcdé'": false,
	} {
		t.Setenv("DONUTWALL_TOKEN", token)
		if _, err := loadToken(t.TempDir(), false); (err == nil) != good {
			t.Errorf("%q: %v", token, err)
		}
	}
}
