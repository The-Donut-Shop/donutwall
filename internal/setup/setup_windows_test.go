package setup

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/agent"
)

// What stops, starts and removes the collector is not tested here: it would do that to the real one of this PC.

// Everything goes into one folder of this user, because no admin rights are needed for that.
func TestHere(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	got, err := here()
	if err != nil {
		t.Fatal(err)
	}
	if dir := filepath.Join(base, "DonutWall"); got.program != filepath.Join(dir, "donutwall-agent.exe") || got.config != filepath.Join(dir, "agent.json") {
		t.Errorf("got %s and %s", got.program, got.config)
	}
	if err := got.other(); err != nil || got.byHand != "" || len(got.hints(agent.Config{})) == 0 {
		t.Errorf("got %v, %q", err, got.byHand)
	}
	t.Setenv("LOCALAPPDATA", "")
	if got, err := here(); err == nil {
		t.Errorf("without that folder it would go to %s", got.program)
	}
}

// Windows holds on to a program for a moment after it was ended. An update must not fail because of that.
func TestReplaceWaits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "donutwall-agent.exe")
	os.WriteFile(path, []byte("old"), 0o755)
	busy, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) { // the clock jumps here, so this takes no time
		var moment sync.WaitGroup
		moment.Go(func() {
			time.Sleep(time.Second)
			busy.Close()
		})
		if err := replace(path, []byte("new"), 0o755); err != nil {
			t.Error(err)
		}
		moment.Wait()
	})
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Errorf("got %q", b)
	}
}
