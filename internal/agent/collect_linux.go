package agent

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// Everything here is read from /proc, /sys and the Docker socket. No root needed.

// Places are where "donutwall install" puts agent.json: for the whole system, and for a single user.
func Places() []string {
	home, _ := os.UserHomeDir()
	return []string{"/etc/donutwall/agent.json", filepath.Join(home, ".local/share/donutwall/agent.json")}
}

func singleInstance() (func(), error) { return func() {}, nil } // systemd sees to that

func logToFile() {} // systemd keeps the log

type linuxCollector struct {
	cfg            Config
	model          string
	iface          string
	temp           string // file with the CPU temperature
	prevCPU        [][2]uint64
	rx, tx, rd, wr rate
	busy           map[string]*rate
	disks          *diskWatch
	guest          bool // in a container with a /proc/meminfo of its own (lxcfs), which sees the ZFS of the machine around it
	docker         *dockerWatch
	dockerAt       time.Time // when we last looked whether there is a Docker
}

func newCollector(cfg Config) (collector, error) {
	c := &linuxCollector{cfg: cfg, iface: cfg.Iface, busy: map[string]*rate{}, temp: findCPUTemp(), guest: strings.Contains(readString("/proc/self/mounts"), " /proc/meminfo ")}
	c.disks = &diskWatch{measure: measureDisk, find: func() []volume {
		if len(cfg.Disks) == 0 {
			return findDisks(readString("/proc/self/mounts"))
		}
		return listed(cfg.Disks)
	}}
	c.model = cpuModel(readString("/proc/cpuinfo"), readString("/proc/device-tree/model"))
	return c, nil
}

func (c *linuxCollector) sample(dt float64) *wire.Machine {
	m := &wire.Machine{CPUModel: c.model}
	m.CPU, m.Cores = c.cpu()
	m.MHz = cpuMHz()
	if v, ok := readFloat(c.temp); ok {
		m.Temp = ptr(wire.Round1(v / 1000))
	}
	if f := strings.Fields(readString("/proc/loadavg")); len(f) > 0 {
		if v, err := strconv.ParseFloat(f[0], 64); err == nil {
			m.Load = &v
		}
	}
	if f := strings.Fields(readString("/proc/uptime")); len(f) > 0 {
		m.Uptime, _ = strconv.ParseFloat(f[0], 64)
	}
	m.Mem, m.Swap = parseMeminfo(readString("/proc/meminfo"))
	if !c.guest {
		cache := min(zfsCache(readString("/proc/spl/kstat/zfs/arcstats")), m.Mem.Used)
		m.Mem.Used, m.Mem.Cached = m.Mem.Used-cache, m.Mem.Cached+cache
	}
	m.Disks = c.disks.sample(time.Now())
	m.IO = c.io(dt)
	m.Net = c.net(dt)
	m.Gateway = defaultGateway(readString("/proc/net/route"))
	m.PSI = pressure()
	if c.docker == nil && time.Since(c.dockerAt) > time.Minute { // it may be installed or started later
		c.docker, c.dockerAt = findDocker(), time.Now()
	}
	if c.docker != nil {
		m.Ctr = c.docker.sample(len(m.Cores))
	}
	return m
}

// ---------- CPU ----------

// cpuModel finds a name for the processor. ARM boards have none in /proc/cpuinfo, but the board has one.
func cpuModel(cpuinfo, board string) string {
	for _, l := range strings.Split(cpuinfo, "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "model name" {
			return shortCPU(v)
		}
	}
	board, _, _ = strings.Cut(strings.Trim(board, "\x00 \n"), " Rev ") // "Raspberry Pi 4 Model B Rev 1.4"
	return board
}

// parseStat returns busy and total ticks for the whole machine (first) and then for every thread.
func parseStat(s string) [][2]uint64 {
	var out [][2]uint64
	for _, l := range strings.Split(s, "\n") {
		if !strings.HasPrefix(l, "cpu") {
			break
		}
		f := strings.Fields(l)[1:]
		var total, idle uint64
		for i := 0; i < len(f) && i < 8; i++ { // user nice system idle iowait irq softirq steal; guest is already in user
			v, _ := strconv.ParseUint(f[i], 10, 64)
			total += v
			if i == 3 || i == 4 {
				idle += v
			}
		}
		out = append(out, [2]uint64{total - idle, total})
	}
	return out
}

func (c *linuxCollector) cpu() (*float64, []wire.Num) {
	now := parseStat(readString("/proc/stat"))
	pct := make([]wire.Num, len(now))
	if len(c.prevCPU) == len(now) {
		for i := range now {
			if d := float64(now[i][1]) - float64(c.prevCPU[i][1]); d > 0 {
				pct[i] = wire.Num(wire.Pct(100 * (float64(now[i][0]) - float64(c.prevCPU[i][0])) / d))
			}
		}
	}
	c.prevCPU = now
	if len(pct) == 0 {
		return nil, []wire.Num{}
	}
	return ptr(wire.Round1(float64(pct[0]))), pct[1:]
}

func cpuMHz() *float64 {
	files, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq")
	var sum float64
	n := 0
	for _, f := range files {
		if v, ok := readFloat(f); ok {
			sum, n = sum+v/1000, n+1
		}
	}
	if n == 0 {
		return nil
	}
	return ptr(whole(sum / float64(n)))
}

func findCPUTemp() string {
	dirs, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, want := range []string{"coretemp", "k10temp", "zenpower", "cpu_thermal"} {
		for _, d := range dirs {
			if strings.TrimSpace(readString(d+"/name")) == want {
				return d + "/temp1_input" // the whole package, not a single core
			}
		}
	}
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
	for _, want := range []string{"x86_pkg_temp", "cpu"} { // "cpu-thermal", "cpu_thermal", "cpu-0-0-thermal" on ARM boards
		for _, z := range zones {
			if strings.HasPrefix(readString(z+"/type"), want) {
				return z + "/temp"
			}
		}
	}
	return ""
}

// ---------- memory ----------

// parseMeminfo splits memory the way "free" does: used + cached + free = total.
func parseMeminfo(s string) (wire.Mem, wire.Swap) {
	v := map[string]wire.Int{}
	for _, l := range strings.Split(s, "\n") {
		if k, rest, ok := strings.Cut(l, ":"); ok {
			if f := strings.Fields(rest); len(f) > 0 {
				n, _ := strconv.ParseInt(f[0], 10, 64)
				v[k] = wire.Int(n * 1024)
			}
		}
	}
	cached := v["Buffers"] + v["Cached"] + v["SReclaimable"] - v["Shmem"]
	return wire.Mem{Used: max(0, v["MemTotal"]-v["MemFree"]-cached), Cached: cached, Total: v["MemTotal"]},
		wire.Swap{Used: v["SwapTotal"] - v["SwapFree"], Total: v["SwapTotal"]}
}

// zfsCache is what the file cache of ZFS would give back if somebody needed the memory. Linux counts it as used.
func zfsCache(arcstats string) wire.Int {
	v := map[string]wire.Int{}
	for _, l := range strings.Split(arcstats, "\n") {
		if f := strings.Fields(l); len(f) == 3 { // name, type, value
			n, _ := strconv.ParseInt(f[2], 10, 64)
			v[f[0]] = wire.Int(n)
		}
	}
	return max(0, v["size"]-v["c_min"])
}

func pressure() *wire.PSI {
	get := func(kind string) (float64, bool) {
		_, rest, _ := strings.Cut(readString("/proc/pressure/"+kind), "avg10=")
		f := strings.Fields(rest)
		if len(f) == 0 {
			return 0, false
		}
		v, err := strconv.ParseFloat(f[0], 64)
		return v, err == nil
	}
	var p wire.PSI
	var ok bool
	if p.IO, ok = get("io"); !ok {
		return nil // not every kernel has this
	}
	p.CPU, _ = get("cpu")
	p.Mem, _ = get("memory")
	return &p
}

// ---------- disks ----------

// measureDisk returns total 0 if the disk is missing, and false if there is nothing to say about it.
func measureDisk(v volume) (wire.Disk, bool) {
	var used, free int64
	measured, missing := 0, 0
	for _, p := range v.paths {
		var st syscall.Statfs_t
		there, err := mounted(p)
		if err == nil && there {
			err = syscall.Statfs(p, &st)
		}
		switch {
		case errors.Is(err, fs.ErrPermission) || err == nil && there && st.Blocks == 0:
			// not allowed to look at it, or nothing to measure: that does not mean that it is missing
		case err != nil || !there:
			missing++
		default:
			measured++
			used += int64(st.Blocks-st.Bfree) * int64(st.Bsize)
			free = max(free, int64(st.Bavail)*int64(st.Bsize)) // like df: without the part reserved for root
		}
	}
	if measured > 0 {
		return wire.Disk{Name: v.name, Used: wire.Int(used), Total: wire.Int(used + free), Kind: diskKind(v.paths[0])}, true
	}
	return wire.Disk{Name: v.name}, missing > 0
}

// mounted is false for the empty folder that is left when a disk did not mount: it would give the numbers of "/".
func mounted(path string) (bool, error) {
	if path == "/" {
		return true, nil
	}
	var here, root syscall.Stat_t
	if err := errors.Join(syscall.Stat(path, &here), syscall.Stat("/", &root)); err != nil {
		return false, err
	}
	return here.Dev != root.Dev, nil
}

func findDisks(mounts string) []volume {
	seen := map[string]bool{}
	pool := map[string]int{} // ZFS pool -> its place in out
	var out []volume
	for _, l := range strings.Split(mounts, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || strings.HasPrefix(f[1], "/boot") || strings.HasPrefix(f[1], "/var/lib/docker/") {
			continue
		}
		path := unescape(f[1])
		name := filepath.Base(path)
		if path == "/" {
			name = "System"
		}
		switch f[2] {
		case "ext4", "ext3", "xfs", "btrfs", "f2fs", "ntfs", "ntfs3", "fuseblk", "exfat":
			if strings.HasPrefix(f[0], "/dev/") && !strings.HasPrefix(f[0], "/dev/loop") && !seen[f[0]] {
				seen[f[0]] = true
				out = append(out, volume{name, []string{path}})
			}
		case "zfs":
			if seen[f[0]] { // mounted in a second place
				continue
			}
			seen[f[0]] = true
			p, _, _ := strings.Cut(f[0], "/")
			i, ok := pool[p]
			if !ok {
				i = len(out)
				pool[p] = i
				out = append(out, volume{name: p})
			}
			out[i].paths = append(out[i].paths, path)
			if path == "/" {
				out[i].name = name
			}
		}
	}
	return out
}

// unescape undoes how /proc/mounts writes spaces and the like: "/mnt/My\040Disk".
func unescape(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

// diskKind follows the mount point down to the physical disk and asks whether it spins.
func diskKind(path string) string {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return ""
	}
	dev := uint64(st.Dev)
	major, minor := (dev>>8)&0xfff, (dev&0xff)|((dev>>12)&0xfff00)
	dir, err := filepath.EvalSymlinks(fmt.Sprintf("/sys/dev/block/%d:%d", major, minor))
	if err != nil {
		return ""
	}
	for range 5 { // through LVM, encryption or RAID
		below, _ := filepath.Glob(dir + "/slaves/*")
		if len(below) == 0 {
			break
		}
		if dir, err = filepath.EvalSymlinks(below[0]); err != nil {
			return ""
		}
	}
	for _, d := range []string{dir, filepath.Dir(dir)} { // the disk itself, or the disk that holds this partition
		switch strings.TrimSpace(readString(d + "/queue/rotational")) {
		case "0":
			return "ssd"
		case "1":
			return "hdd"
		}
	}
	return ""
}

func realDisk(name string) bool {
	for _, p := range []string{"loop", "ram", "zram", "dm-", "md", "sr", "fd", "nbd", "zd"} {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	_, err := os.Stat("/sys/block/" + name) // partitions are not listed there
	return err == nil
}

func (c *linuxCollector) io(dt float64) *wire.IO {
	var rd, wr, busiest float64
	n := 0
	for _, l := range readLines("/proc/diskstats") {
		f := strings.Fields(l)
		if len(f) < 13 || !realDisk(f[2]) {
			continue
		}
		n++
		r, _ := strconv.ParseFloat(f[5], 64)
		w, _ := strconv.ParseFloat(f[9], 64)
		ms, _ := strconv.ParseFloat(f[12], 64)
		rd, wr = rd+r*512, wr+w*512
		if c.busy[f[2]] == nil {
			c.busy[f[2]] = &rate{}
		}
		busiest = max(busiest, wire.Pct(c.busy[f[2]].next(ms, dt)/10)) // ms per second -> %
	}
	if n == 0 {
		return nil // a container or a small virtual machine without a disk of its own
	}
	return &wire.IO{Rd: whole(c.rd.next(rd, dt)), Wr: whole(c.wr.next(wr, dt)), Busy: wire.Round1(busiest)}
}

// ---------- network ----------

func defaultIface(routes string) string {
	best, metric := "", int64(1)<<62
	for i, l := range strings.Split(routes, "\n") {
		f := strings.Fields(l)
		if i == 0 || len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		if m, err := strconv.ParseInt(f[6], 10, 64); err == nil && m < metric {
			best, metric = f[0], m
		}
	}
	return best
}

// defaultGateway finds the router in /proc/net/route, where addresses are written backwards in hex.
func defaultGateway(routes string) string {
	best, metric := "", int64(1)<<62
	for _, l := range strings.Split(routes, "\n") {
		f := strings.Fields(l)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		gw, err := strconv.ParseUint(f[2], 16, 32)
		m, err2 := strconv.ParseInt(f[6], 10, 64)
		if err == nil && err2 == nil && gw != 0 && m < metric {
			best, metric = net.IPv4(byte(gw), byte(gw>>8), byte(gw>>16), byte(gw>>24)).String(), m
		}
	}
	return best
}

func (c *linuxCollector) net(dt float64) *wire.Net {
	if c.cfg.Iface == "" {
		if i := defaultIface(readString("/proc/net/route")); i != "" && i != c.iface { // the first time, or cable to wireless
			c.iface = i
			c.rx.swap()
			c.tx.swap()
		}
	}
	d := "/sys/class/net/" + c.iface
	rx, ok := readFloat(d + "/statistics/rx_bytes")
	tx, _ := readFloat(d + "/statistics/tx_bytes")
	if !ok || c.iface == "" {
		return nil
	}
	link, _ := readFloat(d + "/speed") // -1 when the cable is out
	down, up := c.rx.next(rx, dt), c.tx.next(tx, dt)
	return &wire.Net{Rx: whole(down), Tx: whole(up), Link: wire.Int(max(0, link)), RxTot: wire.Int(c.rx.sum), TxTot: wire.Int(c.tx.sum)}
}

// ---------- small helpers ----------

func readString(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func readLines(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	for s := bufio.NewScanner(f); s.Scan(); {
		out = append(out, s.Text())
	}
	return out
}

func readFloat(path string) (float64, bool) {
	if path == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(readString(path)), 64)
	return v, err == nil
}
