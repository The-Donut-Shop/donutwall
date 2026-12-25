package agent

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Started at login the program has no window, and then writing to Stderr is an error. The log file must be written all the
// same, with the time of every line. And where it cannot be written, for example in C:\Program Files, the console must work.
func TestLogWithoutAWindow(t *testing.T) {
	exe, _ := os.Executable()
	path := filepath.Join(filepath.Dir(exe), "agent.log")
	os.Remove(path)
	defer func(f *os.File, w io.Writer, flags int) {
		os.Stderr = f
		log.SetOutput(w)
		log.SetFlags(flags)
		os.Remove(path)
	}(os.Stderr, log.Writer(), log.Flags())
	os.Stderr = os.NewFile(0, "nothing") // what Windows gives to such a program
	log.SetFlags(0)                      // as main does
	logToFile()
	log.Print("sending again")
	if b, err := os.ReadFile(path); !regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d sending again\n$`).Match(b) {
		t.Errorf("got %q, %v", b, err)
	}
	if n, err := logFile(filepath.Join(path, "a file is not a folder")).Write([]byte("x")); n != 1 || err != nil {
		t.Errorf("MultiWriter stops here: %d, %v", n, err)
	}
}

// With a hub on the same PC the card to measure is still the one that leads to the router. Inside the PC nothing is counted.
func TestHubOnThisPC(t *testing.T) {
	router := lanIndex("http://1.1.1.1", "")
	for _, hub := range []string{"http://127.0.0.1:8110", "http://localhost:8110", ""} { // none: "agent -print"
		if got := lanIndex(hub, ""); got != router {
			t.Errorf("%q: got card %d, want %d", hub, got, router)
		}
	}
}
