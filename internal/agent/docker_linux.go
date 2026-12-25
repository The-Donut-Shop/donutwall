package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

const dockerSocket = "/var/run/docker.sock"

// dockerWatch asks Docker for names and health every few seconds in the background, because Docker can hang for
// minutes after a reboot, and reads CPU and memory of each container straight from the kernel.
type dockerWatch struct {
	client *http.Client
	known  bool // its program is in the path, so we can see when Docker is removed
	mu     sync.Mutex
	boxes  []dockerBox
	total  int
	at     time.Time // last answer

	usage  map[string]*usage
	starts map[string][]time.Time // restarts seen in the last 10 minutes
	cpuAt  time.Time
	memAt  time.Time
}
type dockerBox struct{ id, name, health string }

type usage struct {
	inode uint64 // identity of the container's cgroup: a new one means that it was restarted
	rate  rate
	cpu   *float64 // percent of the whole machine; nil = the kernel does not say
	mem   *wire.Int
}

func installed() bool { _, err := exec.LookPath("dockerd"); return err == nil }

// findDocker returns nil where there is no Docker, or where this user may not talk to it.
func findDocker() *dockerWatch {
	known := installed()
	conn, err := net.DialTimeout("unix", dockerSocket, time.Second)
	switch {
	case err == nil:
		conn.Close()
	case errors.Is(err, fs.ErrPermission):
		noDocker.Do(func() {
			log.Print("containers are left out: this user may not use Docker, only root and the group docker may")
		})
		return nil
	case !exists(dockerSocket) || !known: // systemd leaves the socket behind when Docker is removed
		return nil
	} // else it is there, but does not answer yet
	w := &dockerWatch{known: known, usage: map[string]*usage{}, starts: map[string][]time.Time{}, client: &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", dockerSocket)
		}},
	}}
	go func() {
		for {
			w.refresh()
			time.Sleep(5 * time.Second)
		}
	}()
	return w
}

var noDocker sync.Once

type dockerEntry struct {
	ID     string `json:"Id"`
	Names  []string
	State  string
	Status string
}

func (w *dockerWatch) refresh() {
	res, err := w.client.Get("http://docker/containers/json?all=1")
	if err != nil {
		return
	}
	defer res.Body.Close()
	var list []dockerEntry
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&list) != nil {
		return
	}
	boxes := runningBoxes(list)
	w.mu.Lock()
	w.boxes, w.total, w.at = boxes, len(list), time.Now()
	w.mu.Unlock()
}

func runningBoxes(list []dockerEntry) []dockerBox {
	var out []dockerBox
	for _, e := range list {
		if e.State != "running" && e.State != "restarting" && e.State != "paused" {
			continue
		}
		b := dockerBox{id: e.ID}
		if len(e.Names) > 0 {
			b.name = cleanName(strings.TrimPrefix(e.Names[0], "/"))
		}
		switch {
		case strings.Contains(e.Status, "(healthy)"):
			b.health = "healthy"
		case strings.Contains(e.Status, "(unhealthy)"), e.State == "restarting":
			b.health = "unhealthy"
		case strings.Contains(e.Status, "(health: starting)"):
			b.health = "starting"
		}
		out = append(out, b)
	}
	return out
}

// cleanName drops the random tail Docker Swarm adds: "postgres.1.abcdefghijkl..." -> "postgres".
func cleanName(s string) string {
	if p := strings.Split(s, "."); len(p) == 3 && len(p[2]) == 25 {
		return p[0]
	}
	return s
}

// ---------- what the kernel knows about a container ----------

var cgroups = "/sys/fs/cgroup" // tests put their own folder here

// cgroupPaths is where a container can be found. Docker uses the first name together with systemd and the second one
// without. Older systems (cgroup v1) have one more folder in between for each kind of number.
func cgroupPaths(kind, id string) []string {
	return []string{
		filepath.Join(cgroups, "system.slice", "docker-"+id+".scope"), filepath.Join(cgroups, "docker", id),
		filepath.Join(cgroups, kind, "system.slice", "docker-"+id+".scope"), filepath.Join(cgroups, kind, "docker", id),
	}
}

func first(paths []string) string {
	for _, p := range paths {
		if exists(p) {
			return p
		}
	}
	return ""
}

// cpuTime is how many microseconds of processor time a container has used so far.
func cpuTime(dir string) (float64, bool) {
	if v, ok := field(readString(dir+"/cpu.stat"), "usage_usec"); ok {
		return v, true
	}
	v, ok := readFloat(dir + "/cpuacct.usage") // v1, in nanoseconds
	return v / 1000, ok
}

// memoryUse leaves out the file cache, like "docker stats" does.
func memoryUse(dir string) (float64, bool) {
	stat := readString(dir + "/memory.stat")
	if v, ok := readFloat(dir + "/memory.current"); ok {
		cache, _ := field(stat, "inactive_file")
		return max(0, v-cache), true
	}
	v, ok := readFloat(dir + "/memory.usage_in_bytes") // v1
	cache, _ := field(stat, "total_inactive_file")
	return max(0, v-cache), ok
}

// field finds "name 123" in a file with one value per line.
func field(text, name string) (float64, bool) {
	for _, l := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(l, " "); ok && k == name {
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			return f, err == nil
		}
	}
	return 0, false
}

func (w *dockerWatch) sample(threads int) *wire.Ctr {
	w.mu.Lock()
	boxes, total, at := w.boxes, w.total, w.at
	w.mu.Unlock()
	if time.Since(at) > time.Minute { // Docker itself is not answering; the kernel still knows how many run
		if w.known && !installed() { // it was removed; a socket that is gone may only mean that it was stopped
			return nil
		}
		n := 0
		for _, p := range cgroupPaths("memory", strings.Repeat("[0-9a-f]", 64)) {
			dirs, _ := filepath.Glob(p)
			n = max(n, len(dirs))
		}
		return &wire.Ctr{Running: wire.Int(n), List: []wire.Container{}}
	}
	w.measure(boxes, threads, time.Now())
	c := &wire.Ctr{Running: wire.Int(len(boxes)), Stopped: wire.Int(total - len(boxes)), Ready: true, List: make([]wire.Container, 0, len(boxes))}
	for _, b := range boxes {
		loops := len(w.starts[b.id]) >= 3 // it dies again and again; in between Docker calls it "running"
		if loops {
			b.health = "unhealthy"
		}
		switch b.health {
		case "unhealthy":
			c.Unhealthy++
		case "starting":
			c.Starting++
		}
		u := w.usage[b.id]
		c.List = append(c.List, wire.Container{Name: b.name, CPU: u.cpu, Mem: u.mem, Health: b.health, Loops: loops})
	}
	wire.SortContainers(c.List)
	return c
}

func (w *dockerWatch) measure(boxes []dockerBox, threads int, now time.Time) {
	alive := map[string]bool{}
	for _, b := range boxes {
		alive[b.id] = true
		if w.usage[b.id] == nil {
			w.usage[b.id] = &usage{}
		}
	}
	if d := now.Sub(w.cpuAt).Seconds(); d > 1.9 {
		for id, u := range w.usage {
			dir := first(cgroupPaths("cpuacct", id))
			if n := inode(dir); n != 0 && n != u.inode {
				if u.inode != 0 {
					w.starts[id] = append(w.starts[id], now)
					u.rate = rate{} // its counters began again
				}
				u.inode = n
			}
			u.cpu = nil
			if us, ok := cpuTime(dir); ok {
				u.cpu = ptr(wire.Round2(wire.Pct(u.rate.next(us, d) / 1e4 / float64(max(1, threads))))) // share of the whole machine
			}
		}
		for id, s := range w.starts {
			for len(s) > 0 && now.Sub(s[0]) > 10*time.Minute {
				s = s[1:]
			}
			if w.starts[id] = s; len(s) == 0 {
				delete(w.starts, id)
			}
		}
		w.cpuAt = now
	}
	if now.Sub(w.memAt) > 5*time.Second {
		for id, u := range w.usage {
			u.mem = nil
			if v, ok := memoryUse(first(cgroupPaths("memory", id))); ok {
				n := wire.Int(v)
				u.mem = &n
			}
		}
		w.memAt = now
	}
	for id := range w.usage { // one that keeps dying is remembered while it is away
		if !alive[id] && w.starts[id] == nil {
			delete(w.usage, id)
		}
	}
}

func inode(path string) uint64 {
	var st syscall.Stat_t
	if path == "" || syscall.Stat(path, &st) != nil {
		return 0
	}
	return st.Ino
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
