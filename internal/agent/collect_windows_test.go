package agent

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

func loopback(t *testing.T) net.Interface { // the network card that every PC has, with or without a cable
	t.Helper()
	all, err := net.Interfaces()
	for _, i := range all {
		if i.Flags&net.FlagLoopback != 0 {
			return i
		}
	}
	t.Fatalf("no 127.0.0.1 in %v, %v", all, err)
	return net.Interface{}
}

// times asks Windows how long the processors were idle and how much time there was, in another way than the collector does.
func times() (idle, total float64) {
	var i, k, u windows.Filetime // kernel time includes idle time
	kernel32.NewProc("GetSystemTimes").Call(uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u)))
	ticks := func(f windows.Filetime) float64 { return float64(uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime)) }
	return ticks(i), ticks(k) + ticks(u)
}

// On a real machine: everything that Windows offers must be there and in range, and the parts must fit into the whole.
func TestThisMachine(t *testing.T) {
	x, err := newCollector(Config{Iface: loopback(t).Name})
	if err != nil {
		t.Fatal(err)
	}
	c := x.(*windowsCollector)
	idle0, total0 := times()
	start := time.Now()
	c.sample(0)
	data := make([]byte, 8<<20) // some work, so that there is something to measure
	rand.Read(data)             // a compressed drive would hardly write any zeros
	file, err := os.Create(filepath.Join(t.TempDir(), "work"))
	if err != nil {
		t.Fatal(err)
	}
	file.Write(data)
	file.Sync()
	file.Close()
	var work sync.WaitGroup
	for range runtime.NumCPU()/2 + 1 {
		work.Go(func() {
			for begin := time.Now(); time.Since(begin) < 100*time.Millisecond; {
			}
		})
	}
	work.Wait()
	idle1, total1 := times()
	m := c.sample(time.Since(start).Seconds())
	m.ID = "desk"
	if m.MHz != nil && *m.MHz == 0 { // some virtual machines say that, and the hub leaves it out
		m.MHz = nil
	}
	before, _ := json.Marshal(m)
	if want := 100 * (1 - (idle1-idle0)/(total1-total0)); m.CPU == nil || *m.CPU <= 0 || math.Abs(*m.CPU-want) > 5 {
		t.Errorf("the processor was busy for %.0f%% of the time", want)
	}
	if len(m.Cores) < runtime.NumCPU() || m.CPUModel == "" {
		t.Error("the processor is wrong")
	}
	if up := windows.DurationSinceBoot().Seconds(); math.Abs(m.Uptime-up) > 5 {
		t.Errorf("up for %v s, not %v", up, m.Uptime)
	}
	if m.Mem.Total < 1<<28 || m.Mem.Used <= 0 {
		t.Error("the memory is wrong")
	}
	if free, ok := c.pdh.value(c.pdh.freeMem); ok && math.Abs(float64(m.Mem.Total-m.Mem.Used-m.Mem.Cached)-free) > .01*float64(m.Mem.Total) {
		t.Errorf("used, cached and free (%.0f) are not everything", free)
	}
	if c.pdh.rd != 0 && c.pdh.wr != 0 && (m.IO == nil || m.IO.Wr*time.Since(start).Seconds() < float64(len(data)/2)) {
		t.Errorf("a file of %d bytes was written", len(data))
	}
	if m.Net == nil {
		t.Error("the network is not measured")
	}
	found := false
	for _, d := range m.Disks {
		found = found || d.Name == os.Getenv("SystemDrive") && d.Used > 0
	}
	if !found {
		t.Error("the system drive is missing")
	}
	if g := m.GPU; g != nil && (g.MemTotal <= 0 || m.GPUModel == "") {
		t.Error("the graphics card is wrong")
	}
	err = m.Clean() // the hub corrects what cannot be true: more than 100 percent, more used than there is ...
	if after, _ := json.Marshal(m); err != nil || string(after) != string(before) {
		t.Errorf("the hub has to correct this to %s, %v", after, err)
	}
	if t.Failed() {
		t.Logf("%s", before)
	}
}

// A drive that is written in agent.json and is gone must be reported as missing. Without a list only built-in drives
// count: a card reader without a card is not a problem.
func TestDrives(t *testing.T) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	system, gone := os.Getenv("SystemDrive"), ""
	for i := range 26 {
		if mask&(1<<i) == 0 {
			gone = string(rune('A'+i)) + ":"
		}
	}
	if gone == "" {
		t.Skip("every letter is taken")
	}
	c, _ := newCollector(Config{Disks: []DiskConf{{gone, "Films"}, {system, "Windows"}}})
	got := settled(t, c.(*windowsCollector).disks, 2)
	if got[0] != (wire.Disk{Name: "Films"}) || got[1].Name != "Windows" {
		t.Fatalf("got %+v", got)
	}
	var total, free uint64
	root, _ := windows.UTF16PtrFromString(system + `\`)
	windows.GetDiskFreeSpaceEx(root, nil, &total, &free)
	if d := got[1]; d.Total != wire.Int(total) || math.Abs(float64(d.Used)-float64(total-free)) > 1<<30 { // others write to it, too
		t.Errorf("got %+v, but %d of %d bytes are free", d, free, total)
	}
	c, _ = newCollector(Config{})
	for _, d := range settled(t, c.(*windowsCollector).disks, 1) {
		root, _ := windows.UTF16PtrFromString(d.Name + `\`)
		if windows.GetDriveType(root) != windows.DRIVE_FIXED || d.Total <= 0 {
			t.Errorf("%+v does not belong here", d)
		}
	}
}

// settled waits until at least n disks have been measured.
func settled(t *testing.T, d *diskWatch, n int) []wire.Disk {
	for range 100 {
		if got := d.sample(time.Now()); len(got) >= n {
			return got
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("after 10 seconds: %+v", d.sample(time.Now()))
	return nil
}

// The card that is measured is the one from agent.json, or the one that leads to the hub. A wrong name in agent.json is no
// reason to measure nothing. And what comes in must not be shown as going out.
func TestNetworkCard(t *testing.T) {
	lo := loopback(t)
	if got := lanIndex("http://192.168.1.10:8110", lo.Name); got != uint32(lo.Index) {
		t.Errorf("asked for %s, got card %d", lo.Name, got)
	}
	all, _ := net.Interfaces()
	for _, i := range all {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || i.Flags&net.FlagUp == 0 || n.IP.To4() == nil || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() {
				continue
			}
			for _, name := range []string{"", "no such card"} {
				if got := lanIndex("http://"+n.IP.String()+":8110", name); got != uint32(i.Index) {
					t.Errorf("%q: got card %d, want %d", name, got, i.Index)
				}
			}
			c, before := windowsCollector{cfg: Config{Iface: i.Name}}, windows.MibIfRow2{InterfaceIndex: uint32(i.Index)}
			after := before
			windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &before)
			m := c.net(0)
			windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &after)
			between := func(v wire.Int, lo, hi uint64) bool { return uint64(v) >= lo && uint64(v) <= hi }
			if m == nil || !between(m.RxTot, before.InOctets, after.InOctets) || !between(m.TxTot, before.OutOctets, after.OutOctets) {
				t.Errorf("card %d: got %+v, want %d in and %d out", i.Index, m, after.InOctets, after.OutOctets)
			}
		}
	}
}

// Nobody looks after the log file, so it must not grow for ever, but the newest line must always be in it.
func TestLogStartsOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	os.WriteFile(path, make([]byte, 256<<10), 0o600)
	for _, c := range []struct {
		line string
		size int64
	}{{"still fits\n", 256<<10 + 11}, {"starts over\n", 12}, {"goes on\n", 20}} {
		fmt.Fprint(logFile(path), c.line)
		if st, err := os.Stat(path); err != nil || st.Size() != c.size {
			t.Fatalf("after %q: %v, %v", c.line, st, err)
		}
	}
	if b, _ := os.ReadFile(path); string(b) != "starts over\ngoes on\n" {
		t.Errorf("got %q", b)
	}
}
