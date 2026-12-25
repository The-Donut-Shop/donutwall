package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/The-Donut-Shop/donutwall/internal/agent"
	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// fakeSystemd puts a systemctl and a loginctl into the path that only write down how they are called, and takes everything
// else out of it: the real ones cannot be reached. status is how the collector ended, 226 is "no sandbox possible".
func fakeSystemd(t *testing.T, status string) (calls func() string) {
	t.Helper()
	if !isDir("/run/systemd/system") {
		t.Skip("there is no systemd here")
	}
	dir := t.TempDir()
	list := filepath.Join(dir, "calls")
	for _, name := range []string{"systemctl", "loginctl"} {
		script := "#!/bin/sh\nif [ \"$2\" = show-environment ]; then exit; fi\necho " + name + " \"$@\" >> \"" + list + "\"\nif [ \"$1\" = show ]; then echo " + status + "; fi\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return func() string { // since it was asked the last time
		b, _ := os.ReadFile(list)
		os.Remove(list)
		return strings.ReplaceAll(string(b), service, "SERVICE")
	}
}

// The units as they end up on the disk. A {name} that was not filled in, or a root service with more rights than it needs,
// would be noticed only on somebody's server.
func TestUnits(t *testing.T) {
	const start = "systemctl daemon-reload\nsystemctl enable SERVICE\nsystemctl restart SERVICE\n"
	const show = "systemctl show -p ExecMainStatus --value SERVICE\n"
	root := []string{"CapabilityBoundingSet=", "NoNewPrivileges=yes", "WantedBy=multi-user.target"}
	box := strings.Split(sandbox, "\n")
	for _, c := range []struct {
		name, text, status string
		scope              []string
		has, hasNot        []string
		calls              string
	}{
		{"user", userUnit, "0", []string{"--user"}, []string{"WantedBy=default.target"}, nil, strings.ReplaceAll(start, "systemctl", "systemctl --user") + "loginctl enable-linger\n"},
		{"root", systemUnit, "0", nil, append(root, box...), nil, start + show},
		{"root without a sandbox", systemUnit, "226", nil, root, box, start + show + start},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls, unit := fakeSystemd(t, c.status), filepath.Join(t.TempDir(), "new", service)
			if err := systemd("/opt/wall/donutwall", "/opt/wall/agent.json", unit, c.text, c.scope...).start(); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(unit)
			lines := strings.Split(string(b), "\n")
			for _, want := range append(c.has, "ExecStart=/opt/wall/donutwall agent -config /opt/wall/agent.json", "Restart=always") {
				if !slices.Contains(lines, want) {
					t.Errorf("%s is missing in\n%s", want, b)
				}
			}
			for _, bad := range c.hasNot {
				if slices.Contains(lines, bad) {
					t.Errorf("%s does not belong into\n%s", bad, b)
				}
			}
			if strings.ContainsAny(string(b), "{}") {
				t.Errorf("something was not filled in:\n%s", b)
			}
			if got := calls(); got != c.calls {
				t.Errorf("got\n%s", got)
			}
		})
	}
	if !slices.Contains(box, "ProtectSystem=strict") {
		t.Errorf("the sandbox does not protect the files of the system:\n%s", sandbox)
	}
}

// Uninstalling takes our files and our folder with it, but no folder that belongs to the system or has something else in it.
func TestDeleteAll(t *testing.T) {
	dir := t.TempDir()
	put := func(folder, name string) string {
		os.MkdirAll(filepath.Join(dir, folder), 0o755)
		os.WriteFile(filepath.Join(dir, folder, name), nil, 0o600)
		return filepath.Join(dir, folder, name)
	}
	if err := deleteAll(put("system", service), put("bin", "donutwall"), put("donutwall", "agent.json"), filepath.Join(dir, "donutwall", "never there")); err != nil {
		t.Error(err)
	}
	if got := fmt.Sprint(names(t, dir), names(t, filepath.Join(dir, "bin")), names(t, filepath.Join(dir, "system"))); got != "[bin system] [] []" {
		t.Errorf("left: %s", got)
	}
	put("donutwall", "notes.txt")
	if err := deleteAll(put("donutwall", "donutwall"), put("donutwall", "agent.json")); err != nil {
		t.Error(err)
	}
	if got := fmt.Sprint(names(t, filepath.Join(dir, "donutwall"))); got != "[notes.txt]" {
		t.Errorf("left: %s", got)
	}
	if err := deleteAll(filepath.Dir(put("full", "file"))); err == nil {
		t.Error("what cannot be removed must be reported")
	}
}

// With a strict umask nobody but root could start the program, with a careless one everybody could read the token.
func TestModesDespiteUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0))
	for _, mask := range []int{0, 0o077} {
		syscall.Umask(mask)
		for _, mode := range []os.FileMode{0o755, 0o600} {
			path := filepath.Join(t.TempDir(), "file")
			if err := replace(path, nil, mode); err != nil {
				t.Fatal(err)
			}
			if st, _ := os.Stat(path); st.Mode().Perm() != mode {
				t.Errorf("umask %o: got %v, want %v", mask, st.Mode(), mode)
			}
		}
	}
}

// wall is a hub with room for every machine, except one with the id "full".
type wall struct {
	url    string
	names  map[string]string // the machines on it, all of them are sending
	second int
}

// tryout is a user with an empty home folder, a made-up systemd and a wall of his own.
func tryout(t *testing.T) (at *target, calls func() string, w *wall) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("as root this would install the collector for real")
	}
	calls, w = fakeSystemd(t, "0"), &wall{names: map[string]string{}}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DONUTWALL_TOKEN", "")
	at, err := here()
	if err != nil {
		t.Fatal(err)
	}
	if err := at.other(); err != nil {
		t.Skip(err)
	}
	w.url = serve(t, func(request, body string) (int, string) {
		var m wire.Machine
		json.Unmarshal([]byte(body), &m)
		path, ok := strings.CutSuffix(request, " Bearer "+token)
		switch {
		case path == "GET /api/state":
			w.second++
			state := map[string]shown{}
			for id, name := range w.names {
				state[id] = shown{name, true, int64(w.second)}
			}
			b, _ := json.Marshal(map[string]any{"m": state})
			return 200, string(b)
		case !ok:
			return 401, "wrong token"
		case path == "POST /api/push" && m.Clean() != nil:
			return 400, "bad data"
		case path == "POST /api/push" && m.ID == "full":
			return 403, "the wall is full"
		case path == "POST /api/push":
			w.names[m.ID] = m.Name
		case strings.HasPrefix(path, "POST /api/remove?gone&id="):
			delete(w.names, strings.TrimPrefix(path, "POST /api/remove?gone&id="))
		}
		return 204, ""
	}).Hub
	return at, calls, w
}

// The whole way of an ordinary user: install, change something, uninstall.
func TestInstallAndUninstall(t *testing.T) {
	at, calls, w := tryout(t)
	if err := Install([]string{"-hub", w.url + "/", "-token", token, "-id", "nas", "-name", "Media Box"}); err != nil {
		t.Fatal(err)
	}
	if got := calls(); strings.Contains(got, "stop") || !strings.Contains(got, "systemctl --user restart SERVICE\n") || w.names["nas"] != "Media Box" {
		t.Errorf("on the wall: %v, got\n%s", w.names, got)
	}
	unit := filepath.Join(os.Getenv("HOME"), ".config/systemd/user", service)
	for path, mode := range map[string]os.FileMode{at.program: 0o755, at.config: 0o600, unit: 0o644} {
		if st, err := os.Stat(path); err != nil || st.Size() == 0 || st.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v", path, st, err)
		}
	}

	if err := Install([]string{"-name", "Films", "-always"}); err != nil {
		t.Fatal(err)
	}
	if got := calls(); !strings.HasPrefix(got, "systemctl --user stop SERVICE\n") || !strings.Contains(got, "systemctl --user restart SERVICE\n") {
		t.Errorf("got\n%s", got)
	}
	raw, _ := os.ReadFile(at.config)
	if cfg, err := agent.Parse(raw); err != nil || cfg.ID != "nas" || cfg.Name != "Films" || !cfg.Always || cfg.Hub != w.url || cfg.Token != token {
		t.Errorf("got %s, %v", raw, err)
	}

	if err := Uninstall(nil); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got != "systemctl --user stop SERVICE\nsystemctl --user disable SERVICE\nsystemctl --user daemon-reload\n" || len(w.names) > 0 {
		t.Errorf("on the wall: %v, got\n%s", w.names, got)
	}
	if left := append(names(t, filepath.Dir(filepath.Dir(at.program))), names(t, filepath.Dir(unit))...); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
	if err := Uninstall(nil); err == nil || !strings.Contains(err.Error(), "nothing is installed") {
		t.Errorf("got %v", err)
	}
}

// What speaks against this machine must come up before anything is changed on it, and with a hint what to do.
func TestNothingIsChangedInVain(t *testing.T) {
	_, calls, w := tryout(t)
	w.names["nas"] = "Media Box"
	for _, c := range []struct{ hub, token, id, want string }{
		{w.url, token, "nas", "-id nas-2"},
		{w.url, "wrong", "web", "token"},
		{w.url, token, "Web Server", "a-z 0-9"},
		{gone(t).Hub, token, "web", "cannot reach the hub"},
		{w.url, token, "full", "the wall is full"},
		{"", "", "", "donutwall add"},
	} {
		err := Install([]string{"-hub", c.hub, "-token", c.token, "-id", c.id})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: got %v", c, err)
		}
	}
	if left, got := names(t, os.Getenv("HOME")), calls(); len(left) > 0 || got != "" || len(w.names) != 1 {
		t.Errorf("left: %v, on the wall: %v, got\n%s", left, w.names, got)
	}
}
