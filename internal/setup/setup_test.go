package setup

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/agent"
)

const token = "0123456789abcdef"

// serve is a hub that gives the answers of f to requests like "POST /api/push Bearer 0123456789abcdef".
func serve(t *testing.T, f func(request, body string) (int, string)) agent.Config {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		code, text := f(strings.TrimSpace(r.Method+" "+r.RequestURI+" "+r.Header.Get("Authorization")), string(body))
		w.WriteHeader(code)
		io.WriteString(w, text)
	}))
	t.Cleanup(srv.Close)
	return agent.Config{ID: "nas", Name: "Media Box", Hub: srv.URL, Token: token}
}

func gone(t *testing.T) agent.Config { // a hub that is switched off
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	return agent.Config{ID: "nas", Name: "Media Box", Hub: srv.URL, Token: token}
}

func names(t *testing.T, dir string) (out []string) { // what is in a folder
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range list {
		out = append(out, f.Name())
	}
	return
}

// An update must not lose what somebody has written into agent.json, and what is given now must win over it.
func TestMerge(t *testing.T) {
	const old = "\xef\xbb\xbf" + `{"id":"nas","name":"Media Box","always":true,"hub":"http://192.168.1.10:8110","token":"old","iface":"eth1","disks":[{"path":"/mnt/a","name":"Films"}]}`
	was := agent.Config{ID: "nas", Name: "Media Box", Always: true, Hub: "http://192.168.1.10:8110", Token: "old", Iface: "eth1", Disks: []agent.DiskConf{{Path: "/mnt/a", Name: "Films"}}}
	changed := was
	changed.ID, changed.Name, changed.Hub, changed.Token = "web", "Web Server", "http://192.168.1.11:8110", "new"
	for _, c := range []struct {
		name, old string
		set       map[string]string
		always    bool
		want      agent.Config
	}{
		{"nothing given", old, map[string]string{"hub": "", "token": "", "id": "", "name": ""}, false, was},
		{"everything given", old, map[string]string{"hub": "http://192.168.1.11:8110", "token": "new", "id": "web", "name": "Web Server"}, false, changed},
		{"the first time", "", map[string]string{"hub": was.Hub, "token": "old", "id": "nas", "name": "Media Box"}, false, agent.Config{ID: "nas", Name: "Media Box", Hub: was.Hub, Token: "old"}},
		{"never off from now on", `{"id":"nas","name":"Media Box","hub":"http://192.168.1.10:8110","token":"old"}`, nil, true, agent.Config{ID: "nas", Name: "Media Box", Always: true, Hub: was.Hub, Token: "old"}},
	} {
		raw, err := merge([]byte(c.old), c.set, c.always)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got, err := agent.Parse(raw); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, %v", c.name, got, err)
		}
	}
	if raw, err := merge([]byte(`{"id":"nas",`), nil, false); err == nil {
		t.Errorf("a damaged agent.json was accepted: %s", raw)
	}
}

// The hub is asked before anything is changed. If address or token are wrong, the user must hear what to do.
func TestAsk(t *testing.T) {
	const state = `{"now":1,"m":{"nas":{"id":"nas","name":"Media\u0000 Box","online":true,"lastSeen":1766600000000,"cpu":3}}}`
	for _, c := range []struct {
		name  string
		push  int
		state string
		want  string // in the error
	}{
		{"all well", 400, state, ""},
		{"wrong token", 401, state, `"donutwall add"`},
		{"another web server", 404, state, "does not answer like a donutwall hub"},
		{"a login page", 200, state, "does not answer like a donutwall hub"},
		{"half a hub", 400, "<html>", "does not answer like a donutwall hub"},
	} {
		cfg := serve(t, func(request, body string) (int, string) {
			if strings.HasPrefix(request, "GET /api/state") {
				return 200, c.state
			}
			if request != "POST /api/push Bearer "+token || body != "{}" { // anything more could put a machine on the wall
				t.Errorf("got %s %s", request, body)
			}
			return c.push, ""
		})
		got, err := ask(cfg)
		if c.want != "" {
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: got %v", c.name, err)
			}
			continue
		}
		if want := (shown{"Media Box", true, 1766600000000}); err != nil || got != want {
			t.Errorf("%s: got %+v, %v", c.name, got, err)
		}
		cfg.ID = "web"
		if got, err := ask(cfg); err != nil || got != (shown{}) {
			t.Errorf("a machine that is not on the wall: got %+v, %v", got, err)
		}
	}
	if _, err := ask(gone(t)); err == nil || !strings.Contains(err.Error(), "cannot reach the hub") || !strings.Contains(err.Error(), "firewall") {
		t.Errorf("nobody there: got %v", err)
	}
}

// Uninstalling takes the card off the wall. Where that is not possible the hub knows why.
func TestLeave(t *testing.T) {
	code, text := 204, ""
	cfg := serve(t, func(request, _ string) (int, string) {
		if request != "POST /api/remove?gone&id=nas Bearer "+token {
			t.Errorf("got %s", request)
		}
		return code, text
	})
	if err := leave(cfg); err != nil {
		t.Error(err)
	}
	code, text = 409, "\"nas\" is listed in hub.json: delete it there first\n"
	if err := leave(cfg); err == nil || err.Error() != strings.TrimSpace(text) {
		t.Errorf("got %v", err)
	}
	if err := leave(gone(t)); err == nil {
		t.Error("a hub that is off cannot have taken it from the wall")
	}
}

// agent.json holds the token: only its owner may read it, also when the file was open to everybody before.
func TestReplace(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "agent.json"), filepath.Join(t.TempDir(), "link")
	os.WriteFile(path, []byte("a long text from an earlier version"), 0o666)
	os.WriteFile(path+".new", []byte("left behind when the power failed"), 0o444)
	linked := os.Link(path, link) == nil // not every file system can do that
	if err := replace(path, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Errorf("got %q", b)
	}
	if b, _ := os.ReadFile(link); linked && !strings.HasPrefix(string(b), "a long text") {
		t.Errorf("the old file was changed instead of replaced: %q", b)
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("got mode %v", st.Mode())
	}
	// a folder cannot be replaced: that must be reported, and leave nothing behind either
	os.MkdirAll(filepath.Join(dir, "donutwall", "in the way"), 0o755)
	synctest.Test(t, func(t *testing.T) { // replace tries for a while, but the clock jumps here
		if err := replace(filepath.Join(dir, "donutwall"), []byte("new"), 0o755); err == nil {
			t.Error("a folder was replaced by a file")
		}
	})
	if got := fmt.Sprint(names(t, dir)); got != "[agent.json donutwall]" {
		t.Errorf("something is left behind: %s", got)
	}
}

// An update may be started with the installed program itself. It must leave that alone: Windows does not let a running
// program be replaced.
func TestCopyProgram(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "download"), filepath.Join(dir, "a", "b", "donutwall")
	os.WriteFile(from, []byte("program"), 0o600)
	if err := copyProgram(from, to); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(to); runtime.GOOS != "windows" && st.Mode().Perm() != 0o755 {
		t.Errorf("got mode %v", st.Mode())
	}
	old, link := time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC), filepath.Join(dir, "link")
	os.Chtimes(to, old, old)
	same := []string{to}
	if os.Link(to, link) == nil { // not every file system can do that
		same = append(same, link)
	}
	for _, from := range same {
		if err := copyProgram(from, to); err != nil {
			t.Error(err)
		}
		if st, err := os.Stat(to); err != nil || !st.ModTime().Equal(old) {
			t.Errorf("replaced by itself: %v, %v", st, err)
		}
	}
	if b, _ := os.ReadFile(to); string(b) != "program" {
		t.Errorf("got %q", b)
	}
	if err := copyProgram(filepath.Join(dir, "nothing"), to); err == nil {
		t.Error("copied a program that does not exist")
	}
}
