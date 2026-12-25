package agent

import (
	"errors"
	"io"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// Everything here comes from documented Windows interfaces that an ordinary user may call. No admin rights needed.

var (
	ntdll        = windows.NewLazySystemDLL("ntdll.dll")
	ntQuerySys   = ntdll.NewProc("NtQuerySystemInformation")
	kernel32     = windows.NewLazySystemDLL("kernel32.dll")
	globalMem    = kernel32.NewProc("GlobalMemoryStatusEx")
	tickCount64  = kernel32.NewProc("GetTickCount64")
	pdhDLL       = windows.NewLazySystemDLL("pdh.dll")
	pdhOpen      = pdhDLL.NewProc("PdhOpenQueryW")
	pdhAdd       = pdhDLL.NewProc("PdhAddEnglishCounterW") // English names work on every language of Windows
	pdhCollect   = pdhDLL.NewProc("PdhCollectQueryData")
	pdhValueProc = pdhDLL.NewProc("PdhGetFormattedCounterValue")
	pdhArrayProc = pdhDLL.NewProc("PdhGetFormattedCounterArrayW")
)

// Places are where "donutwall install" puts agent.json.
func Places() []string {
	return []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "DonutWall", "agent.json")}
}

func singleInstance() (func(), error) {
	name, _ := windows.UTF16PtrFromString(`Local\DonutWallAgent`)
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return nil, errors.New("the collector is already running")
	}
	if err != nil {
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}

// logToFile sends the log to agent.log beside the program, because there is no console window.
func logToFile() {
	if exe, err := os.Executable(); err == nil {
		log.SetFlags(log.LstdFlags) // nobody else adds the time here
		// The file first: MultiWriter stops at the first error, and without a window writing to Stderr is one.
		log.SetOutput(io.MultiWriter(logFile(filepath.Join(filepath.Dir(exe), "agent.log")), os.Stderr))
	}
}

// logFile starts over when it reaches 256 kB.
type logFile string

func (path logFile) Write(line []byte) (int, error) {
	mode := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if st, err := os.Stat(string(path)); err == nil && st.Size() > 256<<10 {
		mode = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(string(path), mode, 0o600)
	if err != nil {
		return len(line), nil // in a folder like C:\Program Files: the console still shows it
	}
	defer f.Close()
	return f.Write(line)
}

type windowsCollector struct {
	cfg      Config
	model    string
	prevCPU  []cpuPerf
	pdh      *pdhQuery
	gpu      *nvidia
	gpuRetry time.Time
	ifIndex  uint32
	ifAt     time.Time
	rx, tx   rate
	disks    *diskWatch
}

func newCollector(cfg Config) (collector, error) {
	c := &windowsCollector{cfg: cfg, pdh: openPDH(), gpu: openNvidia()}
	c.disks = &diskWatch{find: findDrives, measure: measureDrive}
	if len(cfg.Disks) > 0 {
		c.disks.find = func() []volume { return listed(cfg.Disks) }
		c.disks.measure = func(v volume) (wire.Disk, bool) { // a disk that was asked for and does not answer is missing
			d, _ := measureDrive(v)
			return d, true
		}
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); err == nil {
		s, _, _ := k.GetStringValue("ProcessorNameString")
		c.model = shortCPU(s)
		k.Close()
	}
	return c, nil
}

func (c *windowsCollector) sample(dt float64) *wire.Machine {
	m := &wire.Machine{CPUModel: c.model}
	m.CPU, m.Cores = c.cpu()
	r, _, _ := tickCount64.Call()
	m.Uptime = float64(uint64(r) / 1000)
	c.pdh.collect()
	if v, ok := c.pdh.value(c.pdh.speed); ok && c.pdh.baseMHz > 0 {
		m.MHz = ptr(whole(v / 100 * c.pdh.baseMHz))
	}
	m.Mem, m.Swap = c.memory()
	m.IO = c.pdh.io()
	m.Disks = c.disks.sample(time.Now())
	m.Net = c.net(dt)
	if c.gpu == nil && time.Since(c.gpuRetry) > time.Minute { // the driver may have been updated
		c.gpu, c.gpuRetry = openNvidia(), time.Now()
	}
	if c.gpu != nil {
		if m.GPU = c.gpu.sample(); m.GPU == nil {
			c.gpu, c.gpuRetry = nil, time.Now()
		} else {
			m.GPUModel = c.gpu.name
		}
	}
	return m
}

// ---------- CPU ----------

type cpuPerf struct { // SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION; kernel time includes idle time
	idle, kernel, user, dpc, interrupt int64
	interrupts                         uint32
	_                                  uint32
}

func (c *windowsCollector) cpu() (*float64, []wire.Num) {
	buf := make([]cpuPerf, 64)
	var n uint32
	if r, _, _ := ntQuerySys.Call(8, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))*unsafe.Sizeof(buf[0]), uintptr(unsafe.Pointer(&n))); r != 0 {
		return nil, []wire.Num{}
	}
	now := buf[:n/uint32(unsafe.Sizeof(buf[0]))]
	pct := make([]wire.Num, len(now))
	var busy, total float64
	if len(c.prevCPU) == len(now) {
		for i := range now {
			t := float64(now[i].kernel + now[i].user - c.prevCPU[i].kernel - c.prevCPU[i].user)
			b := t - float64(now[i].idle-c.prevCPU[i].idle)
			busy, total = busy+b, total+t
			if t > 0 {
				pct[i] = wire.Num(wire.Pct(100 * b / t))
			}
		}
	}
	c.prevCPU = now
	if total <= 0 {
		return ptr(0), pct
	}
	return ptr(wire.Round1(wire.Pct(100 * busy / total))), pct
}

// ---------- memory ----------

func (c *windowsCollector) memory() (wire.Mem, wire.Swap) {
	var s struct {
		length, load                                     uint32
		totalPhys, availPhys, totalPage, availPage       uint64
		totalVirtual, availVirtual, availExtendedVirtual uint64
	}
	s.length = uint32(unsafe.Sizeof(s))
	if r, _, _ := globalMem.Call(uintptr(unsafe.Pointer(&s))); r == 0 {
		return wire.Mem{}, wire.Swap{}
	}
	m := wire.Mem{Used: wire.Int(s.totalPhys - s.availPhys), Total: wire.Int(s.totalPhys)}
	if free, ok := c.pdh.value(c.pdh.freeMem); ok {
		m.Cached = wire.Int(max(0, float64(s.availPhys)-free)) // "Available" minus really empty = standby cache
	}
	w := wire.Swap{Total: max(0, wire.Int(s.totalPage)-wire.Int(s.totalPhys))}
	if pct, ok := c.pdh.value(c.pdh.pagefile); ok {
		w.Used = wire.Int(pct / 100 * float64(w.Total))
	}
	return m, w
}

// ---------- performance counters ----------

type pdhQuery struct {
	h                                      uintptr
	speed, freeMem, pagefile, rd, wr, idle uintptr
	baseMHz                                float64
	collected                              int
}

func openPDH() *pdhQuery {
	q := &pdhQuery{}
	if r, _, _ := pdhOpen.Call(0, 0, uintptr(unsafe.Pointer(&q.h))); r != 0 {
		log.Printf("performance counters are not available (0x%x)", r)
		return q
	}
	for path, c := range map[string]*uintptr{
		`\Processor Information(_Total)\% Processor Performance`: &q.speed,
		`\Memory\Free & Zero Page List Bytes`:                    &q.freeMem,
		`\Paging File(_Total)\% Usage`:                           &q.pagefile,
		`\PhysicalDisk(_Total)\Disk Read Bytes/sec`:              &q.rd,
		`\PhysicalDisk(_Total)\Disk Write Bytes/sec`:             &q.wr,
		`\PhysicalDisk(*)\% Idle Time`:                           &q.idle,
	} {
		p, _ := windows.UTF16PtrFromString(path)
		if r, _, _ := pdhAdd.Call(q.h, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(c))); r != 0 {
			log.Printf("no counter %s (0x%x)", path, r)
			*c = 0
		}
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); err == nil {
		v, _, _ := k.GetIntegerValue("~MHz")
		q.baseMHz = float64(v)
		k.Close()
	}
	return q
}

func (q *pdhQuery) collect() {
	if q.h != 0 {
		pdhCollect.Call(q.h)
		q.collected++
	}
}

const pdhDouble = 0x200 | 0x8000 // as float64, and not capped at 100

func (q *pdhQuery) value(c uintptr) (float64, bool) {
	if c == 0 || q.collected < 2 { // rates need two readings
		return 0, false
	}
	var v struct {
		status uint32
		_      uint32
		f      float64
	}
	r, _, _ := pdhValueProc.Call(c, pdhDouble, 0, uintptr(unsafe.Pointer(&v)))
	return v.f, r == 0 && v.status <= 1
}

type pdhItem struct {
	name   *uint16
	status uint32
	_      uint32
	f      float64
}

func (q *pdhQuery) io() *wire.IO {
	rd, ok := q.value(q.rd)
	if !ok {
		return nil
	}
	wr, _ := q.value(q.wr)
	out := &wire.IO{Rd: whole(rd), Wr: whole(wr)}
	if q.idle == 0 || q.collected < 2 {
		return out
	}
	var size, count uint32
	pdhArrayProc.Call(q.idle, pdhDouble, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
	if size == 0 {
		return out
	}
	buf := make([]pdhItem, size/uint32(unsafe.Sizeof(pdhItem{}))+1)
	if r, _, _ := pdhArrayProc.Call(q.idle, pdhDouble, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return out
	}
	for _, it := range buf[:count] {
		if it.status <= 1 && windows.UTF16PtrToString(it.name) != "_Total" {
			out.Busy = max(out.Busy, wire.Round1(wire.Pct(100-it.f)))
		}
	}
	return out
}

// ---------- disks ----------

func findDrives() (out []volume) {
	mask, _ := windows.GetLogicalDrives()
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		name := string(rune('A'+i)) + ":"
		if p, _ := windows.UTF16PtrFromString(name + `\`); windows.GetDriveType(p) == windows.DRIVE_FIXED {
			out = append(out, volume{name, []string{name}})
		}
	}
	return
}

func measureDrive(v volume) (wire.Disk, bool) {
	p, _ := windows.UTF16PtrFromString(v.paths[0] + `\`)
	var avail, total, free uint64
	if windows.GetDiskFreeSpaceEx(p, &avail, &total, &free) != nil || total == 0 {
		return wire.Disk{Name: v.name}, false // locked, or not formatted
	}
	return wire.Disk{Name: v.name, Used: wire.Int(total - free), Total: wire.Int(total), Kind: driveKind(v.paths[0])}, true
}

// driveKind asks the disk whether it has a "seek penalty", i.e. whether it spins.
func driveKind(drive string) string {
	p, _ := windows.UTF16PtrFromString(`\\.\` + drive)
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	query := struct{ property, kind, extra uint32 }{property: 7}
	var answer struct {
		version, size uint32
		spins         byte
		_             [3]byte
	}
	var n uint32
	if windows.DeviceIoControl(h, 0x2D1400, (*byte)(unsafe.Pointer(&query)), uint32(unsafe.Sizeof(query)), (*byte)(unsafe.Pointer(&answer)), uint32(unsafe.Sizeof(answer)), &n, nil) != nil {
		return ""
	}
	if answer.spins != 0 {
		return "hdd"
	}
	return "ssd"
}

// ---------- network ----------

// lanIndex finds the network card that leads to the hub.
func lanIndex(hub, iface string) uint32 {
	if iface != "" {
		if i, err := net.InterfaceByName(iface); err == nil {
			return uint32(i.Index)
		}
	}
	to := "1.1.1.1" // for a hub on this PC, or none: the card that leads to the router
	if u, err := url.Parse(hub); err == nil && u.Hostname() != "" && u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback() {
		to = u.Hostname()
	}
	conn, err := net.Dial("udp4", net.JoinHostPort(to, "9")) // sends nothing, only picks the route
	if err != nil {
		return 0
	}
	defer conn.Close()
	me := conn.LocalAddr().(*net.UDPAddr).IP
	all, _ := net.Interfaces()
	for _, i := range all {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(me) {
				return uint32(i.Index)
			}
		}
	}
	return 0
}

func (c *windowsCollector) net(dt float64) *wire.Net {
	if time.Since(c.ifAt) > 30*time.Second {
		if i := lanIndex(c.cfg.Hub, c.cfg.Iface); i != 0 && i != c.ifIndex {
			c.ifIndex = i
			c.rx.swap()
			c.tx.swap()
		}
		c.ifAt = time.Now()
	}
	row := windows.MibIfRow2{InterfaceIndex: c.ifIndex}
	if c.ifIndex == 0 || windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row) != nil {
		return nil
	}
	link := wire.Int(0)
	if row.ReceiveLinkSpeed < 1<<50 { // unknown is reported as the largest number there is
		link = wire.Int(row.ReceiveLinkSpeed / 1e6)
	}
	rx, tx := c.rx.next(float64(row.InOctets), dt), c.tx.next(float64(row.OutOctets), dt)
	return &wire.Net{Rx: whole(rx), Tx: whole(tx), Link: link, RxTot: wire.Int(c.rx.sum), TxTot: wire.Int(c.tx.sum)}
}

// ---------- NVIDIA graphics card ----------

type nvidia struct {
	h    uintptr
	name string
}

var nvml = windows.NewLazySystemDLL("nvml.dll")

//go:uintptrescapes
func nv(fn string, args ...uintptr) bool {
	p := nvml.NewProc(fn)
	if p.Find() != nil {
		return false
	}
	r, _, _ := p.Call(args...)
	return r == 0
}

func openNvidia() *nvidia {
	if nvml.Load() != nil || !nv("nvmlInit_v2") {
		return nil
	}
	g := &nvidia{}
	if !nv("nvmlDeviceGetHandleByIndex_v2", 0, uintptr(unsafe.Pointer(&g.h))) {
		return nil
	}
	buf := make([]byte, 96)
	if nv("nvmlDeviceGetName", g.h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))) {
		g.name = shortGPU(windows.ByteSliceToString(buf))
	}
	return g
}

func (g *nvidia) sample() *wire.GPU {
	var use struct{ gpu, memory uint32 }
	var mem struct { // version 2 leaves out what the driver reserves, like nvidia-smi
		version                     uint32
		total, reserved, free, used uint64
	}
	mem.version = uint32(unsafe.Sizeof(mem)) | 2<<24
	if !nv("nvmlDeviceGetUtilizationRates", g.h, uintptr(unsafe.Pointer(&use))) || !nv("nvmlDeviceGetMemoryInfo_v2", g.h, uintptr(unsafe.Pointer(&mem))) {
		return nil
	}
	out := &wire.GPU{Pct: float64(use.gpu), MemUsed: wire.Int(mem.used), MemTotal: wire.Int(mem.total)}
	var temp, mw, limit, fan uint32 // not every card tells all of these
	if nv("nvmlDeviceGetTemperature", g.h, 0, uintptr(unsafe.Pointer(&temp))) {
		out.Temp = ptr(float64(temp))
	}
	if nv("nvmlDeviceGetPowerUsage", g.h, uintptr(unsafe.Pointer(&mw))) {
		out.Watts = ptr(wire.Round1(float64(mw) / 1000))
	}
	if nv("nvmlDeviceGetEnforcedPowerLimit", g.h, uintptr(unsafe.Pointer(&limit))) {
		out.WattsMax = ptr(float64(limit / 1000))
	}
	if nv("nvmlDeviceGetFanSpeed", g.h, uintptr(unsafe.Pointer(&fan))) {
		out.Fan = ptr(float64(fan))
	}
	return out
}
