package agent

import (
	"sync"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// volume is one line of the list of disks. A ZFS pool consists of many file systems that are mounted separately.
type volume struct {
	name  string
	paths []string
}

// listed are the disks from agent.json.
func listed(conf []DiskConf) (out []volume) {
	for _, d := range conf {
		if d.Name == "" {
			d.Name = d.Path
		}
		out = append(out, volume{d.Name, []string{d.Path}})
	}
	return
}

// diskWatch measures them every few seconds, each by itself and beside everything else: a sleeping disk needs seconds to
// answer, and a network folder whose server was switched off needs minutes or never does.
type diskWatch struct {
	find    func() []volume                // which disks there are; has to be quick
	measure func(volume) (wire.Disk, bool) // may be slow; false: there is nothing to show

	mu     sync.Mutex
	all    []*disk
	looked time.Time
}

type disk struct {
	volume
	last  *wire.Disk // what was measured last; nil: nothing to show
	asked time.Time  // when a measurement was started that has not ended yet
}

const (
	diskEvery    = 10 * time.Second
	diskPatience = 20 * time.Second // whoever has not answered by then is missing
)

// sample never waits.
func (d *diskWatch) sample(now time.Time) []wire.Disk {
	d.mu.Lock()
	defer d.mu.Unlock()
	if now.Sub(d.looked) >= diskEvery {
		d.looked = now
		d.look(now)
	}
	out := []wire.Disk{}
	for _, x := range d.all {
		if !x.asked.IsZero() && now.Sub(x.asked) > diskPatience {
			out = append(out, wire.Disk{Name: x.name}) // total 0: it should be there and is not
		} else if x.last != nil {
			out = append(out, *x.last)
		}
	}
	return out
}

func (d *diskWatch) look(now time.Time) {
	known := map[string]*disk{}
	for _, x := range d.all {
		known[x.name+"\n"+x.paths[0]] = x
	}
	d.all = nil
	for _, v := range d.find() {
		x := known[v.name+"\n"+v.paths[0]]
		if x == nil {
			x = &disk{}
		}
		x.volume = v
		d.all = append(d.all, x)
		if x.asked.IsZero() { // else it is still busy with the last question
			x.asked = now
			go d.ask(x, v)
		}
	}
}

func (d *diskWatch) ask(x *disk, v volume) {
	got, ok := d.measure(v)
	d.mu.Lock()
	defer d.mu.Unlock()
	x.asked, x.last = time.Time{}, nil
	if ok {
		x.last = &got
	}
}
