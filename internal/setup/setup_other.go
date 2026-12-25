//go:build !linux && !windows

package setup

import (
	"errors"
	"runtime"
)

const pipe = ""

var logHint = "the output of donutwall agent"

func here() (*target, error) {
	return nil, errors.New("there is no collector for " + runtime.GOOS + " yet, see docs/collectors.md")
}
