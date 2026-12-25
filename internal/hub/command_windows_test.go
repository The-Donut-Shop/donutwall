package hub

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// ownGroup keeps a stop of this program away from the others that run in the same console.
func ownGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// terminate asks a program to stop, like Ctrl+Break does.
func terminate(p *os.Process) error {
	if ok, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent").Call(syscall.CTRL_BREAK_EVENT, uintptr(p.Pid)); ok == 0 {
		return err
	}
	return nil
}

// Windows cannot replace a running program. The hub says that once and goes on, instead of trying again every five seconds.
func TestCannotRestartItself(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) { // in here time is virtual and costs nothing
		h, asked := testHub(t, dir), 0
		h.changed = func() bool { asked++; return true }
		time.Sleep(300 * time.Millisecond)
		go h.run(t.Context())
		go h.keep(t.Context())
		_, next := h.watch(t)
		time.Sleep(30 * time.Second)
		seconds := 0
		for e := next(); e.Name != ""; e = next() {
			seconds++
		}
		synctest.Wait()
		if asked != 1 || seconds != 30 {
			t.Errorf("tried %d times, %d of 30 seconds went on", asked, seconds)
		}
	})
}
