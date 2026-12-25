//go:build !windows

package hub

import (
	"os"
	"os/exec"
	"syscall"
)

func ownGroup(*exec.Cmd) {}

// terminate asks a program to stop, like Docker and systemd do.
func terminate(p *os.Process) error { return p.Signal(syscall.SIGTERM) }
