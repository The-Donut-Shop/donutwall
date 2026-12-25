package agent

import (
	"bytes"
	"io"
	"log"
	"slices"
	"testing"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

type idle struct{} // a collector without anything to measure

func (idle) sample(float64) *wire.Machine { return &wire.Machine{} }

// The log must show every outage once, with the reason, and when it was over, but not a hub that is just being restarted.
func TestOneLinePerOutage(t *testing.T) {
	defer func(w io.Writer, flags int) { log.SetOutput(w); log.SetFlags(flags) }(log.Writer(), log.Flags())
	var text bytes.Buffer
	log.SetOutput(&text)
	log.SetFlags(0)
	h := newFakeHub(t, "wrong token")
	for _, c := range []struct{ code, times int }{{204, 2}, {401, 4}, {204, 1}, {401, 50}, {204, 2}, {401, 4}, {204, 1}, {409, 5}, {204, 1}} {
		h.codes = append(h.codes, slices.Repeat([]int{c.code}, c.times)...)
	}
	ticks, done := make(chan time.Time), make(chan bool)
	go func() { loop(idle{}, h.config(), ticks); close(done) }()
	for range h.codes {
		ticks <- time.Now()
	}
	close(ticks)
	<-done
	want := "cannot reach the hub, will keep trying: the hub answered 401: wrong token\nsending again\n" +
		"cannot reach the hub, will keep trying: another machine is already on the wall under this id\nsending again\n"
	if got := text.String(); got != want {
		t.Errorf("got:\n%s", got)
	}
	if m := h.last; h.asked != len(h.codes) || m.ID != "desk" || m.Name != "Desktop" || m.Always == nil || !*m.Always || m.Run == "" {
		t.Errorf("sent %d of %d messages, the last one was %+v", h.asked, len(h.codes), m)
	}
}
