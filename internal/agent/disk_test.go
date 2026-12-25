package agent

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// A network folder whose server was switched off does not answer for minutes, or never. That must hold up neither the other
// disks nor the message, must not start more and more questions, and after a while the disk counts as missing.
func TestDiskThatDoesNotAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		asked, stuck := map[string]int{}, make(chan bool)
		all := []DiskConf{{"/", "System"}, {"/mnt/films", ""}}
		d := &diskWatch{find: func() []volume { return listed(all) }, measure: func(v volume) (wire.Disk, bool) {
			mu.Lock() // the disks are asked at the same time
			asked[v.name]++
			n := asked[v.name]
			mu.Unlock()
			if v.name == "/mnt/films" && n == 2 {
				<-stuck
			}
			return wire.Disk{Name: v.name, Used: wire.Int(n), Total: 100}, true
		}}
		start := time.Now()
		at := func(second int, want string) {
			t.Helper()
			time.Sleep(time.Until(start.Add(time.Duration(second) * time.Second)))
			d.sample(time.Now())
			synctest.Wait() // for those who answer
			var got []string
			for _, x := range d.sample(time.Now()) {
				got = append(got, fmt.Sprint(x.Name, " ", x.Used, "/", x.Total))
			}
			if s := strings.Join(got, ", "); s != want {
				t.Errorf("second %d: got %q, want %q", second, s, want)
			}
		}
		at(0, "System 1/100, /mnt/films 1/100")
		at(5, "System 1/100, /mnt/films 1/100")
		at(10, "System 2/100, /mnt/films 1/100")
		at(29, "System 3/100, /mnt/films 1/100")
		at(31, "System 3/100, /mnt/films 0/0")
		at(300, "System 4/100, /mnt/films 0/0")
		stuck <- true
		at(301, "System 4/100, /mnt/films 2/100")
		at(310, "System 5/100, /mnt/films 3/100")
		all = all[:1]
		at(320, "System 6/100")
	})
}

// Without a path Windows would show the numbers of the drive it is started from under the wrong name.
func TestDiskWithoutPath(t *testing.T) {
	c, err := Parse([]byte(`{"id":"desk","hub":"http://192.168.1.10:8110","token":"x","disks":[{"name":"Films"}]}`))
	if err == nil || !strings.Contains(err.Error(), `"Films"`) {
		t.Errorf("got %+v, %v", c, err)
	}
}
