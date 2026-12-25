package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

func TestParseStat(t *testing.T) {
	got := parseStat("cpu  100 0 50 800 40 0 10 0 5 0\ncpu0 100 0 50 800 40 0 10 0 5 0\nintr 1 2 3\n")
	if len(got) != 2 || got[0] != [2]uint64{160, 1000} { // guest (5) is part of user and must not count twice; waiting for the disk is idle
		t.Errorf("got %v", got)
	}
}

func TestParseMeminfo(t *testing.T) {
	m, s := parseMeminfo("MemTotal: 1000 kB\nMemFree: 200 kB\nMemAvailable: 600 kB\nBuffers: 50 kB\nCached: 400 kB\nShmem: 30 kB\nSReclaimable: 80 kB\nSwapTotal: 500 kB\nSwapFree: 100 kB\n")
	if m.Total != 1000*1024 || m.Cached != 500*1024 || m.Used != 300*1024 || s.Used != 400*1024 {
		t.Errorf("got %+v %+v", m, s)
	}
}

func TestDefaultIface(t *testing.T) {
	r := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"wlan0\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
		"enp1s0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"enp1s0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n"
	if got := defaultIface(r); got != "enp1s0" {
		t.Errorf("got %q", got)
	}
}

func TestFindDisks(t *testing.T) {
	got := findDisks("/dev/sdb2 / ext4 rw 0 0\n/dev/sdb1 /boot/efi vfat rw 0 0\n/dev/sdc1 /mnt/My\\040Disk ext4 rw 0 0\nmergerfs /mnt/storage fuse.mergerfs rw 0 0\n/dev/loop3 /snap/x squashfs ro 0 0\n/dev/sdb2 /var/lib/docker/x ext4 rw 0 0\ntmpfs /run tmpfs rw 0 0\n")
	if len(got) != 2 || fmt.Sprint(got) != "[{System [/]} {My Disk [/mnt/My Disk]}]" {
		t.Errorf("got %v", got)
	}
}

func TestContainers(t *testing.T) {
	got := runningBoxes([]dockerEntry{
		{ID: "1", Names: []string{"/jellyfin"}, State: "running", Status: "Up 2 hours"},
		{ID: "2", Names: []string{"/photos"}, State: "running", Status: "Up 4 minutes (unhealthy)"},
		{ID: "3", Names: []string{"/slskd"}, State: "running", Status: "Up 5 seconds (health: starting)"},
		{ID: "4", Names: []string{"/stack-postgres.1.abcdefghijklmnopqrstuvwxy"}, State: "running", Status: "Up 13 hours (healthy)"},
		{ID: "5", Names: []string{"/old"}, State: "exited", Status: "Exited (137) 4 weeks ago"},
	})
	want := []dockerBox{{"1", "jellyfin", ""}, {"2", "photos", "unhealthy"}, {"3", "slskd", "starting"}, {"4", "stack-postgres", "healthy"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %v, want %v", got[i], want[i])
		}
	}
}

// On a real machine: the parts must add up and be in range.
func TestThisMachine(t *testing.T) {
	c, err := newCollector(Config{ID: "x", Hub: "http://127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	c.sample(0)
	time.Sleep(time.Second)
	m := c.sample(1)
	if m.CPU == nil || *m.CPU < 0 || *m.CPU > 100 || len(m.Cores) == 0 || m.CPUModel == "" || m.Uptime <= 0 {
		t.Errorf("CPU: %+v", m)
	}
	if m.Mem.Total <= 0 || m.Mem.Used <= 0 || m.Mem.Used+m.Mem.Cached > m.Mem.Total {
		t.Errorf("memory: %+v", m.Mem)
	}
	if len(m.Disks) == 0 || m.Disks[0].Used <= 0 || m.Disks[0].Used > m.Disks[0].Total {
		t.Errorf("disks: %+v", m.Disks)
	}
}

func TestCPUModel(t *testing.T) {
	for _, c := range [][3]string{
		{"processor\t: 0\nmodel name\t: Intel(R) Celeron(R) N5105 @ 2.00GHz\n", "", "Celeron N5105"},
		{"processor\t: 0\nBogoMIPS\t: 108.00\nCPU part\t: 0xd08\n", "Raspberry Pi 4 Model B Rev 1.4\x00", "Raspberry Pi 4 Model B"},
		{"", "", ""},
	} {
		if got := cpuModel(c[0], c[1]); got != c[2] {
			t.Errorf("got %q, want %q", got, c[2])
		}
	}
}

func TestDefaultGateway(t *testing.T) {
	r := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"wlan0\t00000000\t0201A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
		"enp1s0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"enp1s0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n"
	if got := defaultGateway(r); got != "192.168.1.1" {
		t.Errorf("got %q", got)
	}
	if got := defaultGateway(""); got != "" {
		t.Errorf("got %q", got)
	}
}

// ZFS keeps its file cache where Linux counts it as used: half of the memory of a storage server would look taken.
func TestCacheOfZFS(t *testing.T) {
	stats := "13 1 0x01 147 39984 5265283061 3166467853912\nname                            type data\nhits                            4    63391044\nc_min                           4    1000\nc_max                           4    9000\nsize                            4    7500\ncompressed_size                 4    5000\n"
	if got := zfsCache(stats); got != 6500 {
		t.Errorf("got %d", got)
	}
	if got := zfsCache(strings.Replace(stats, "7500", "400", 1)); got != 0 {
		t.Errorf("less than it always keeps: got %d", got)
	}
	if got := zfsCache(""); got != 0 {
		t.Errorf("without ZFS: got %d", got)
	}
}

// A ZFS pool is one disk, however many file systems it has and wherever else they are mounted.
func TestFindPools(t *testing.T) {
	got := findDisks("rpool/ROOT/pve-1 / zfs rw 0 0\nrpool /rpool zfs rw 0 0\ntank /tank zfs rw 0 0\ntank/films /tank/films zfs rw 0 0\nrpool/docker/abc /var/lib/docker/zfs/graph/abc zfs rw 0 0\n/dev/sdc1 /mnt/usb ext4 rw 0 0\ntank/films /srv/share zfs rw 0 0\n")
	if want := "[{System [/ /rpool]} {tank [/tank /tank/films]} {usb [/mnt/usb]}]"; fmt.Sprint(got) != want {
		t.Errorf("got  %v\nwant %s", got, want)
	}
}

func TestDisksThatCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	if got, ok := measureDisk(volume{"System", []string{"/"}}); !ok || got.Name != "System" || got.Total <= 0 {
		t.Errorf("got %+v", got)
	}
	if got, ok := measureDisk(volume{"Films", []string{filepath.Join(dir, "gone")}}); !ok || got != (wire.Disk{Name: "Films"}) {
		t.Errorf("a missing disk: got %+v, %v", got, ok)
	}
	if os.Geteuid() == 0 {
		t.Skip("root may look everywhere")
	}
	locked := filepath.Join(dir, "locked")
	os.MkdirAll(filepath.Join(locked, "disk"), 0o755)
	os.Chmod(locked, 0)
	defer os.Chmod(locked, 0o755)
	if got, ok := measureDisk(volume{"Private", []string{filepath.Join(locked, "disk")}}); ok {
		t.Errorf("not allowed is not missing: %+v", got)
	}
}

// The numbers of containers, in all the places where Linux may keep them.
func TestContainerNumbers(t *testing.T) {
	defer func() { cgroups = "/sys/fs/cgroup" }()
	id := strings.Repeat("ab", 32)
	for name, files := range map[string]map[string]string{
		"systemd":     {"system.slice/docker-" + id + ".scope/cpu.stat": "usage_usec 5000000\nuser_usec 1\n", "system.slice/docker-" + id + ".scope/memory.current": "1000\n", "system.slice/docker-" + id + ".scope/memory.stat": "anon 5\ninactive_file 300\n"},
		"no systemd":  {"docker/" + id + "/cpu.stat": "usage_usec 5000000\n", "docker/" + id + "/memory.current": "700\n"},
		"cgroup v1":   {"cpuacct/docker/" + id + "/cpuacct.usage": "5000000000\n", "memory/docker/" + id + "/memory.usage_in_bytes": "1000\n", "memory/docker/" + id + "/memory.stat": "inactive_file 1\ntotal_inactive_file 300\n"},
		"no memory":   {"system.slice/docker-" + id + ".scope/cpu.stat": "usage_usec 5000000\n"}, // Raspberry Pi OS
		"nothing yet": {},
	} {
		cgroups = t.TempDir()
		for f, text := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(cgroups, f)), 0o755)
			os.WriteFile(filepath.Join(cgroups, f), []byte(text), 0o644)
		}
		w := &dockerWatch{usage: map[string]*usage{}, starts: map[string][]time.Time{}}
		now := time.Now()
		w.measure([]dockerBox{{id: id}}, 4, now)
		for f, text := range files {
			os.WriteFile(filepath.Join(cgroups, f), []byte(strings.Replace(text, "5000000", "7000000", 1)), 0o644) // 2 seconds of work
		}
		w.measure([]dockerBox{{id: id}}, 4, now.Add(5*time.Second+time.Millisecond))
		u := w.usage[id]
		if known := name != "nothing yet"; known != (u.cpu != nil) || known && (*u.cpu < 9.9 || *u.cpu > 10.1) { // of 4 threads for 5 seconds
			t.Errorf("%s: processor %v", name, u.cpu)
		}
		if known := name != "nothing yet" && name != "no memory"; known != (u.mem != nil) || known && *u.mem != 700 {
			t.Errorf("%s: memory %v", name, u.mem)
		}
		w.measure(nil, 4, now.Add(8*time.Second))
		if len(w.usage) != 0 {
			t.Errorf("%s: a container that is gone is still remembered", name)
		}
	}
}

// A container that is started again and again looks healthy to Docker most of the time.
func TestCrashLoop(t *testing.T) {
	defer func() { cgroups = "/sys/fs/cgroup" }()
	cgroups = t.TempDir()
	id := strings.Repeat("cd", 32)
	dir := filepath.Join(cgroups, "docker", id)
	w := &dockerWatch{usage: map[string]*usage{}, starts: map[string][]time.Time{}, boxes: []dockerBox{{id: id, name: "app"}}, total: 1}
	now := time.Now().Add(-10 * time.Second)
	for i := range 5 {
		os.MkdirAll(dir, 0o755)
		w.at = time.Now()
		w.measure(w.boxes, 4, now.Add(time.Duration(i)*2*time.Second))
		w.cpuAt = time.Now() // sample must not measure again
		if loops := w.sample(4).List[0].Loops; loops != (i >= 3) {
			t.Errorf("start %d: loops %v", i+1, loops)
		}
		w.cpuAt = now.Add(time.Duration(i) * 2 * time.Second)
		os.Rename(dir, dir+fmt.Sprint(i)) // the next one gets another inode
	}
}

// Docker that does not answer is a problem. Docker that was removed is none.
func TestDockerThatIsGone(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	os.WriteFile(filepath.Join(dir, "dockerd"), nil, 0o700)
	w := &dockerWatch{known: installed(), at: time.Now().Add(-2 * time.Minute)}
	if got := w.sample(4); got == nil || got.Ready {
		t.Errorf("it does not answer: got %+v", got)
	}
	os.Remove(filepath.Join(dir, "dockerd"))
	if got := w.sample(4); got != nil {
		t.Errorf("it was removed: got %+v", got)
	}
}
