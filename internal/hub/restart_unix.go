//go:build !windows

package hub

import (
	"os"
	"syscall"
)

// restart starts this program anew in the same process. That works with and without Docker.
func restart() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(exe, os.Args, os.Environ())
}
