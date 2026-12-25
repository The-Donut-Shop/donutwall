package setup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/The-Donut-Shop/donutwall/internal/agent"
)

const (
	autostart = `Software\Microsoft\Windows\CurrentVersion\Run`
	entry     = "DonutWall"
)

// This program has no window of its own, so PowerShell waits for it and shows what it prints only at the end of a pipe.
const pipe = " | Out-Host"

var logHint = `%LOCALAPPDATA%\DonutWall\agent.log`

// here installs for the current user, without admin rights: the collector starts when this user logs in.
func here() (*target, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return nil, errors.New("%LOCALAPPDATA% is not set")
	}
	dir := filepath.Join(base, "DonutWall")
	t := &target{program: filepath.Join(dir, "donutwall-agent.exe"), config: filepath.Join(dir, "agent.json"),
		other: func() error { return nil },
		hints: func(agent.Config) []string {
			return []string{"It starts whenever you log in to Windows. While nobody is logged in, the wall shows this machine as off."}
		}}
	t.stop = func() error {
		// ends every collector, but not this program, which can have the same name
		out, err := exec.Command("taskkill", "/F", "/IM", filepath.Base(t.program), "/FI", fmt.Sprintf("PID ne %d", os.Getpid())).CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 128 { // there was none
			return nil
		}
		if err != nil {
			return fmt.Errorf("cannot end the running collector: %w %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	t.start = func() error {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, autostart, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		if err := k.SetStringValue(entry, fmt.Sprintf(`"%s" agent -config "%s"`, t.program, t.config)); err != nil {
			return err
		}
		cmd := exec.Command(t.program, "agent", "-config", t.config)
		cmd.Dir = dir // else nobody can delete the folder in which the installer was started
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	t.remove = func() error {
		if k, err := registry.OpenKey(registry.CURRENT_USER, autostart, registry.SET_VALUE); err == nil {
			defer k.Close()
			if err := k.DeleteValue(entry); err != nil && !errors.Is(err, registry.ErrNotExist) {
				return err
			}
		}
		for _, f := range []string{t.config, filepath.Join(dir, "agent.log")} {
			if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if os.Remove(t.program) != nil { // Windows does not let a running program delete itself
			fmt.Println("What is left can be deleted: " + dir)
			return nil
		}
		os.Remove(dir)
		return nil
	}
	return t, nil
}
