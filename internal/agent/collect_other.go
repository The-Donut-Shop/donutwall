//go:build !linux && !windows

package agent

import (
	"errors"
	"runtime"
)

// The hub and the page can be built and run everywhere; only collecting needs code for each system.

func Places() []string { return nil }

func singleInstance() (func(), error) { return func() {}, nil }

func logToFile() {}

func newCollector(Config) (collector, error) {
	return nil, errors.New("there is no collector for " + runtime.GOOS + " yet, see docs/collectors.md")
}
