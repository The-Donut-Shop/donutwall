package setup

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/The-Donut-Shop/donutwall/internal/agent"
)

// pretended is a machine that exists only in a test: with the collector "nas" installed and running, and a hub of its own.
type pretended struct {
	*target
	wall map[string]bool // the machines that the wall shows as online, and whether they are really sending
	dies bool            // the collector ends right after it was started
	down bool            // the hub is off
}

func pretend(t *testing.T) *pretended {
	dir := t.TempDir()
	p := &pretended{wall: map[string]bool{"nas": true}}
	sends := func(yes bool) func() error {
		return func() error {
			raw, _ := os.ReadFile(p.config)
			if cfg, err := agent.Parse(raw); err == nil {
				p.wall[cfg.ID] = yes && !p.dies
			}
			return nil
		}
	}
	p.target = &target{program: filepath.Join(dir, "donutwall"), config: filepath.Join(dir, "agent.json"), other: func() error { return nil },
		stop: sends(false), start: sends(true), remove: func() error { return os.Remove(p.config) }, hints: func(agent.Config) []string { return nil }}
	second := int64(0)
	hub := serve(t, func(request, body string) (int, string) {
		switch request, _, _ = strings.Cut(request, " Bearer"); {
		case p.down:
			return 502, ""
		case request == "GET /api/state":
			second++
			state := map[string]shown{}
			for id, sending := range p.wall {
				if state[id] = (shown{id, true, 1}); sending {
					state[id] = shown{id, true, second}
				}
			}
			b, _ := json.Marshal(map[string]any{"m": state})
			return 200, string(b)
		case strings.HasPrefix(request, "POST /api/remove?gone&id="):
			delete(p.wall, strings.TrimPrefix(request, "POST /api/remove?gone&id="))
			return 204, ""
		}
		return 400, "bad data"
	}).Hub
	os.WriteFile(p.config, []byte(`{"id":"nas","hub":"`+hub+`","token":"`+token+`"}`), 0o600)

	system = func() (*target, error) { return p.target, nil }
	try = func(cfg agent.Config) error {
		if p.wall[cfg.ID] {
			return agent.ErrTaken
		}
		p.wall[cfg.ID] = false
		return nil
	}
	client.Transport = &http.Transport{DisableKeepAlives: true} // the clock of synctest stands still while a connection is open
	t.Cleanup(func() { system, try, client.Transport = here, agent.Try, nil })
	t.Setenv("DONUTWALL_TOKEN", "")
	return p
}

// install is "donutwall install" with a clock that jumps, so that all its waiting takes no time.
func install(t *testing.T, args ...string) (err error) {
	synctest.Test(t, func(*testing.T) { err = Install(args) })
	return err
}

// The installer says "Done" only if the hub really hears the collector.
func TestCollectorThatDies(t *testing.T) {
	p := pretend(t)
	if err := install(t); err != nil || !p.wall["nas"] {
		t.Errorf("got %v", err)
	}
	p.dies = true
	if err := install(t); err == nil || !strings.Contains(err.Error(), logHint) {
		t.Errorf("got %v", err)
	}
}

// Two collectors on one machine, one with and one without root rights, would fight for the same place on the wall.
func TestOtherInstallation(t *testing.T) {
	p := pretend(t)
	p.other = func() error { return errors.New("use sudo") }
	p.stop = func() error { t.Error("something was changed"); return nil }
	if err := install(t); err == nil || err.Error() != "use sudo" {
		t.Errorf("got %v", err)
	}
}

// Whatever goes wrong during an update: the collector that was there before must go on, with its old settings.
func TestFailedUpdate(t *testing.T) {
	for name, trouble := range map[string]func(*pretended){
		"the hub refuses the machine":    func(*pretended) { try = func(agent.Config) error { return errors.New("the wall is full") } },
		"the hub is restarted meanwhile": func(p *pretended) { try = func(agent.Config) error { p.down = true; return nil } },
		"the program cannot be written":  func(p *pretended) { p.program = filepath.Join(p.config, "donutwall") }, // a file is not a folder
	} {
		p := pretend(t)
		trouble(p)
		before, _ := os.ReadFile(p.config)
		if err := install(t, "-name", "Media Box"); err == nil {
			t.Errorf("%s: that was not noticed", name)
		}
		if !p.wall["nas"] {
			t.Errorf("%s: no collector is running any more", name)
		}
		if after, _ := os.ReadFile(p.config); string(after) != string(before) {
			t.Errorf("%s: agent.json is now %s", name, after)
		}
	}
}

// If the first installation fails, the machine must not stay on the wall: it would soon be a red alarm that nobody can stop.
// But a machine that was there before, with a history, stays.
func TestFailedInstallation(t *testing.T) {
	for name, trouble := range map[string]func(*pretended){
		"the program cannot be written": func(p *pretended) { p.program = filepath.Join(p.config+".old", "donutwall") },
		"it cannot be started":          func(p *pretended) { p.start = func() error { return errors.New("no systemd") } },
	} {
		for _, known := range []bool{false, true} {
			p := pretend(t)
			raw, _ := os.ReadFile(p.config)
			cfg, _ := agent.Parse(raw)
			os.Rename(p.config, p.config+".old")
			if known {
				p.wall["nas"] = false
			} else {
				delete(p.wall, "nas")
			}
			trouble(p)
			if err := install(t, "-hub", cfg.Hub, "-token", token, "-id", "nas"); err == nil {
				t.Errorf("%s: that was not noticed", name)
			}
			if _, there := p.wall["nas"]; there != known {
				t.Errorf("%s: known to the wall before: %v, and after it: %v", name, known, there)
			}
		}
	}
}

// A new id must not belong to another machine, and that must come up before anything is stopped. And the card with the old
// id must not stay on the wall.
func TestNewID(t *testing.T) {
	p := pretend(t)
	p.wall["web"] = true
	if err := install(t, "-id", "web"); err == nil || !strings.Contains(err.Error(), "-id web-2") || !p.wall["nas"] {
		t.Errorf("got %v, on the wall: %v", err, p.wall)
	}
	if err := install(t, "-id", "box"); err != nil {
		t.Error(err)
	}
	if _, still := p.wall["nas"]; still || !p.wall["box"] {
		t.Errorf("on the wall: %v", p.wall)
	}
}

// A copied disk has the agent.json of the first machine. Installing it again must say how to get an id of its own.
func TestCopyOfAnotherMachine(t *testing.T) {
	p := pretend(t)
	try = func(agent.Config) error { return agent.ErrTaken }
	if err := install(t); err == nil || !strings.Contains(err.Error(), "-id nas-2") || !p.wall["nas"] {
		t.Errorf("got %v, on the wall: %v", err, p.wall)
	}
}

// Without systemd nobody here can stop and start the collector. While it runs its place on the wall is taken: by itself. And
// if it does not run and the hub refuses it, that must end with a message.
func TestUpdateWithoutSystemd(t *testing.T) {
	p := pretend(t)
	p.byHand, p.start, p.stop = p.program+" agent", nil, func() error { return nil }
	if err := install(t); err != nil {
		t.Errorf("got %v", err)
	}
	delete(p.wall, "nas")
	try = func(agent.Config) error { return errors.New("the wall is full") }
	if err := install(t); err == nil || !strings.Contains(err.Error(), "the wall is full") {
		t.Errorf("got %v", err)
	}
}

// A machine that is listed in hub.json stays on the wall after "uninstall", and for ten seconds as online. Installing it
// again, now with sudo, must not take it for another machine.
func TestInstallRightAfterUninstall(t *testing.T) {
	p := pretend(t)
	raw, _ := os.ReadFile(p.config)
	cfg, _ := agent.Parse(raw)
	os.Remove(p.config)
	p.wall["nas"] = false
	if err := install(t, "-hub", cfg.Hub, "-token", token, "-id", "nas"); err != nil {
		t.Errorf("got %v", err)
	}
}

// When the collector cannot be stopped, everything must stay as it is, so that "uninstall" can be tried again.
func TestUninstallAgain(t *testing.T) {
	p := pretend(t)
	p.stop = func() error { return errors.New("no connection to systemd") }
	p.remove = func() error { t.Error("removed although it is still running"); return nil }
	if err := Uninstall(nil); err == nil {
		t.Error("that was not noticed")
	}
}

// If something cannot be deleted, agent.json with the address of the hub may be gone already: the last moment to take the
// machine off the wall. But that must not sound as if all were well.
func TestUninstallLeavesSomething(t *testing.T) {
	p := pretend(t)
	p.remove = func() error { os.Remove(p.config); return errors.New("read-only file system") }
	if err := Uninstall(nil); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("got %v", err)
	}
	if len(p.wall) != 0 {
		t.Errorf("on the wall: %v", p.wall)
	}
}

// Whoever forgets sudo must not hear that nothing is installed.
func TestUninstallWithoutSudo(t *testing.T) {
	p := pretend(t)
	os.Remove(p.config)
	p.other = func() error { return errors.New("use sudo") }
	if err := Uninstall(nil); err == nil || err.Error() != "use sudo" {
		t.Errorf("got %v", err)
	}
}

// Whatever is in agent.json: it must not crash the installer, and the message must name the file.
func TestStrangeConfiguration(t *testing.T) {
	p := pretend(t)
	for _, text := range []string{`null`, `[]`, `{"hub":"http://192.168.1.10:8110","token":"x","disk":[]}`} {
		os.WriteFile(p.config, []byte(text), 0o600)
		if err := install(t, "-name", "Media Box"); err == nil || !strings.Contains(err.Error(), p.config) {
			t.Errorf("%s: got %v", text, err)
		}
	}
}

// A server outside of the home network may report, but the wall does not answer strangers. So it has to show the token.
func TestAskFromOutside(t *testing.T) {
	for _, knows := range []bool{true, false} { // whether the hub lets those in who know the token
		cfg := serve(t, func(request, _ string) (int, string) {
			switch {
			case strings.HasPrefix(request, "POST /api/push"):
				return 400, "bad data"
			case knows && strings.HasSuffix(request, token):
				return 200, `{"m":{"nas":{"name":"Media Box"}}}`
			}
			return 403, "This wall answers only inside its own network."
		})
		got, err := ask(cfg)
		if knows && (err != nil || got.Name != "Media Box") || !knows && (err == nil || !strings.Contains(err.Error(), "only inside its own network")) {
			t.Errorf("got %+v, %v", got, err)
		}
	}
}

// The advice about the firewall must name the port that this hub uses.
func TestFirewallAdvice(t *testing.T) {
	cfg := gone(t)
	port := cfg.Hub[strings.LastIndex(cfg.Hub, ":")+1:]
	_, err := ask(cfg)
	if words := strings.Fields(err.Error()); !slices.Contains(words, port+"/tcp") || slices.Contains(words, "8110/tcp") {
		t.Errorf("port %s, got %v", port, err)
	}
}

// Whoever installed with -always must be able to take that back.
func TestAlwaysCanBeSwitchedOff(t *testing.T) {
	p := pretend(t)
	for _, c := range []struct {
		arg  string
		want bool
	}{{"-always", true}, {"-name=Films", true}, {"-always=false", false}} {
		if err := install(t, c.arg); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(p.config)
		if cfg, err := agent.Parse(raw); err != nil || cfg.Always != c.want {
			t.Errorf("after %s: %s, %v", c.arg, raw, err)
		}
	}
}
