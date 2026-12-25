package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Without systemd "uninstall" has to end the collector itself. Else it runs on although it is deleted, and the card is back
// on the wall a second later. Nothing else may be ended.
func TestEnd(t *testing.T) {
	if os.Getenv("ONLY_WAIT") != "" { // a copy of this test, see below
		time.Sleep(time.Minute)
		return
	}
	self, _ := os.Executable()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	start := func(name, what string) (string, chan error) {
		program, over := filepath.Join(dir, name), make(chan error, 1)
		if err := copyProgram(self, program); err != nil {
			t.Fatal(err)
		}
		c := exec.Command(program, "-test.run=^TestEnd$", what)
		c.Env = append(os.Environ(), "ONLY_WAIT=1")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Process.Kill() })
		go func() { over <- c.Wait() }()
		return program, over
	}
	ours, over := start("donutwall", "agent")
	_, other := start("donutwall-2", "agent")
	hub, hubOver := start("donutwall-3", "hub") // without Docker the hub may run from the same file
	select {
	case <-over:
		t.Fatal("it does not run")
	case <-time.After(time.Second):
	}
	os.Remove(ours) // perhaps it was already replaced
	end(ours)
	end(hub)
	select {
	case <-over:
	case <-time.After(5 * time.Second):
		t.Error("it is still running")
	}
	select {
	case <-other:
		t.Error("the other one was ended too")
	case <-hubOver:
		t.Error("the hub was ended too")
	case <-time.After(100 * time.Millisecond):
	}
}

// An installation that was never finished has no unit, and systemctl complains about that. It must be possible to remove it
// all the same, with its card on the wall.
func TestUninstallHalfAnInstallation(t *testing.T) {
	at, _, w := tryout(t)
	w.names["nas"] = "Media Box"
	os.WriteFile(filepath.Join(os.Getenv("PATH"), "systemctl"), []byte("#!/bin/sh\nif [ \"$2\" = disable ]; then exit 1; fi\n"), 0o755)
	os.MkdirAll(filepath.Dir(at.config), 0o755)
	os.WriteFile(at.config, []byte(`{"id":"nas","hub":"`+w.url+`","token":"`+token+`"}`), 0o600)
	if err := Uninstall(nil); err != nil || len(w.names) > 0 {
		t.Errorf("%v, on the wall: %v", err, w.names)
	}
}
