package main

import (
	"strings"
	"testing"
)

// The token is a secret. Whoever asks for help on the hub, perhaps for a bug report, must not get it on the screen.
func TestHelpKeepsTheSecret(t *testing.T) {
	t.Setenv("DONUTWALL_TOKEN", "0123456789abcdef")
	if _, help, _ := donutwall(t, "install", "-h"); help == "" || strings.Contains(help, "0123456789abcdef") {
		t.Errorf("got %s", help)
	}
}
