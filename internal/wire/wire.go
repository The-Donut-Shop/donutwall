// Package wire is the message that a collector sends to the hub. docs/collectors.md describes every field.
package wire

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Machine is one message. Everything except ID is optional: what is missing was not measured, and the wall leaves it
// out instead of showing a zero.
type Machine struct {
	ID       string   `json:"id"`
	Name     string   `json:"name,omitempty"`    // what the wall calls it; hub.json wins
	Always   *bool    `json:"always,omitempty"`  // being off is a problem, not a choice; hub.json wins
	Every    float64  `json:"every,omitempty"`   // seconds between two messages, if not 1
	Run      string   `json:"run,omitempty"`     // random for every start of a collector: tells two machines with one id apart
	Gateway  string   `json:"gateway,omitempty"` // the router this machine uses, so that the hub can watch it
	CPUModel string   `json:"cpuModel,omitempty"`
	GPUModel string   `json:"gpuModel,omitempty"`
	Uptime   float64  `json:"uptime"`
	CPU      *float64 `json:"cpu"`
	Cores    []Num    `json:"cores"`
	MHz      *float64 `json:"mhz"`
	Temp     *float64 `json:"temp"`
	Load     *float64 `json:"load"`
	Mem      Mem      `json:"mem"`
	Swap     Swap     `json:"swap"`
	Disks    []Disk   `json:"disks"`
	IO       *IO      `json:"io"`
	Net      *Net     `json:"net"`
	GPU      *GPU     `json:"gpu"`
	PSI      *PSI     `json:"psi"`
	Ctr      *Ctr     `json:"ctr"`
}

type Mem struct { // bytes; Total 0 = not measured
	Used   Int `json:"used"` // without the file cache
	Cached Int `json:"cached"`
	Total  Int `json:"total"`
}
type Swap struct {
	Used  Int `json:"used"`
	Total Int `json:"total"`
}
type Disk struct {
	Name  string `json:"name"`
	Used  Int    `json:"used"`
	Total Int    `json:"total"` // 0 = this disk should be there and is not
	Kind  string `json:"kind"`  // ssd, hdd or empty
}
type IO struct { // all disks together, bytes per second
	Rd   float64 `json:"rd"`
	Wr   float64 `json:"wr"`
	Busy float64 `json:"busy"` // percent of the time the busiest disk was working
}
type Net struct { // bytes per second
	Rx    float64 `json:"rx"`
	Tx    float64 `json:"tx"`
	Link  Int     `json:"link"`            // Mbit/s
	RxTot Int     `json:"rxTot,omitempty"` // counters since the machine started; the hub turns them into the day totals
	TxTot Int     `json:"txTot,omitempty"`
}
type GPU struct {
	Pct      float64  `json:"pct"`
	MemUsed  Int      `json:"memUsed"`
	MemTotal Int      `json:"memTotal"`
	Temp     *float64 `json:"temp"`
	Watts    *float64 `json:"watts"`
	WattsMax *float64 `json:"wattsMax"`
	Fan      *float64 `json:"fan"`
}
type PSI struct { // percent of the last 10 s in which work stood still, waiting for this
	CPU float64 `json:"cpu"`
	IO  float64 `json:"io"`
	Mem float64 `json:"mem"`
}
type Ctr struct { // Docker
	Running   Int         `json:"running"`
	Stopped   Int         `json:"stopped"`
	Unhealthy Int         `json:"unhealthy"`
	Starting  Int         `json:"starting"`
	Ready     bool        `json:"ready"` // false while Docker itself does not answer (it can need minutes after a reboot)
	List      []Container `json:"list"`  // the running ones
}

// UnmarshalJSON takes Docker for running if a collector does not say anything about it.
func (c *Ctr) UnmarshalJSON(b []byte) error {
	type plain Ctr
	x := plain{Ready: true}
	if err := json.Unmarshal(b, &x); err != nil {
		return err
	}
	*c = Ctr(x)
	return nil
}

type Container struct {
	Name   string   `json:"name"`
	CPU    *float64 `json:"cpu"` // percent of the whole machine
	Mem    *Int     `json:"mem"`
	Health string   `json:"health"`          // healthy, unhealthy, starting or empty
	Loops  bool     `json:"loops,omitempty"` // it keeps dying and being restarted; Health is "unhealthy" then
}

// ---------- checking a message ----------

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// CheckID says what is wrong with a machine's id, if anything.
func CheckID(id string) error {
	if !idPattern.MatchString(id) {
		return errors.New("an id has 1 to 32 characters out of a-z 0-9 - _ and starts with a letter or digit")
	}
	if id == "wan" || id == "hub" {
		return errors.New(`the ids "wan" and "hub" are taken by the wall itself`)
	}
	return nil
}

// MakeID turns a host name into an id: "Media Server.local" becomes "media-server". Empty if the name is no use for that.
func MakeID(host string) string {
	host, _, _ = strings.Cut(strings.ToLower(host), ".")
	id := strings.Trim(regexp.MustCompile(`[^a-z0-9_]+`).ReplaceAllString(host, "-"), "-_")
	if len(id) > 32 {
		id = strings.TrimRight(id[:32], "-_")
	}
	if CheckID(id) != nil || id == "localhost" {
		return ""
	}
	return id
}

// How much of a message is kept. Anybody with the token can send anything, and every viewer gets it.
const (
	maxCores, maxDisks, maxContainers = 512, 32, 300
	maxBytes                          = 1<<53 - 1 // the largest whole number that JavaScript can count to
)

// Clean checks a message from outside and cuts it to a sane size.
func (m *Machine) Clean() error {
	if err := CheckID(m.ID); err != nil {
		return err
	}
	m.Name, m.CPUModel, m.GPUModel, m.Run = Text(m.Name, 40), Text(m.CPUModel, 60), Text(m.GPUModel, 60), Text(m.Run, 32)
	if a, err := netip.ParseAddr(m.Gateway); err != nil || !a.Is4() || !a.IsPrivate() && !a.IsLinkLocalUnicast() { // the hub is going to ping it
		m.Gateway = ""
	}
	m.Every = between(m.Every, 0, 60)
	m.Uptime = between(m.Uptime, 0, 1e10)
	pct(m.CPU)
	m.Temp, m.MHz, m.Load = sane(m.Temp, -40, 150), sane(m.MHz, 1, 20000), sane(m.Load, 0, 1e5)
	m.Cores = slices.Clone(m.Cores[:min(maxCores, len(m.Cores))]) // a copy: the rest of a huge list must not stay in memory
	for i := range m.Cores {
		pct((*float64)(&m.Cores[i]))
	}
	whole(maxBytes, &m.Mem.Total, &m.Mem.Used, &m.Mem.Cached, &m.Swap.Total, &m.Swap.Used)
	m.Mem.Used, m.Swap.Used = min(m.Mem.Used, m.Mem.Total), min(m.Swap.Used, m.Swap.Total)
	m.Mem.Cached = min(m.Mem.Cached, m.Mem.Total-m.Mem.Used)
	m.Disks = slices.Clone(m.Disks[:min(maxDisks, len(m.Disks))])
	for i := range m.Disks {
		d := &m.Disks[i]
		d.Name = Text(d.Name, 24)
		whole(maxBytes, &d.Total, &d.Used)
		d.Used = min(d.Used, d.Total)
		if d.Kind != "ssd" && d.Kind != "hdd" {
			d.Kind = ""
		}
	}
	if x := m.IO; x != nil {
		x.Rd, x.Wr = between(x.Rd, 0, 1e12), between(x.Wr, 0, 1e12)
		pct(&x.Busy)
	}
	if x := m.Net; x != nil {
		x.Rx, x.Tx = between(x.Rx, 0, 1e12), between(x.Tx, 0, 1e12)
		whole(1e6, &x.Link)
		whole(maxBytes, &x.RxTot, &x.TxTot)
	}
	if x := m.GPU; x != nil {
		pct(&x.Pct)
		pct(x.Fan)
		whole(maxBytes, &x.MemTotal, &x.MemUsed)
		x.MemUsed = min(x.MemUsed, x.MemTotal)
		x.Temp, x.Watts, x.WattsMax = sane(x.Temp, -40, 150), sane(x.Watts, 0, 5000), sane(x.WattsMax, 1, 5000)
	}
	if x := m.PSI; x != nil {
		pct(&x.CPU)
		pct(&x.IO)
		pct(&x.Mem)
	}
	if x := m.Ctr; x != nil {
		whole(9999, &x.Running, &x.Stopped, &x.Unhealthy, &x.Starting)
		SortContainers(x.List)
		x.List = slices.Clone(x.List[:min(maxContainers, len(x.List))])
		var sick, waiting Int
		for i := range x.List {
			c := &x.List[i]
			c.Name = Text(c.Name, 80)
			pct(c.CPU)
			if c.Mem != nil {
				whole(maxBytes, c.Mem)
			}
			if c.Loops {
				c.Health = "unhealthy"
			}
			switch c.Health {
			case "unhealthy":
				sick++
			case "starting":
				waiting++
			case "healthy":
			default:
				c.Health = ""
			}
		}
		// The numbers may be left out; the list says the same.
		x.Running, x.Unhealthy, x.Starting = max(x.Running, Int(len(x.List))), max(x.Unhealthy, sick), max(x.Starting, waiting)
	}
	return nil
}

// SortContainers puts those that need the most memory first, or the most CPU where the memory is not known.
func SortContainers(list []Container) {
	size := func(c Container) (float64, float64) {
		m, p := -1.0, -1.0
		if c.Mem != nil {
			m = float64(*c.Mem)
		}
		if c.CPU != nil {
			p = *c.CPU
		}
		return m, p
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, x := size(list[i])
		b, y := size(list[j])
		return a > b || a == b && x > y
	})
}

// Text drops line breaks and other control characters and cuts s to at most n characters.
func Text(s string, n int) string {
	r := []rune(strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == unicode.ReplacementChar {
			return -1
		}
		return c
	}, s)))
	return strings.TrimSpace(string(r[:min(n, len(r))]))
}

func between(v, lo, hi float64) float64 {
	if !(v > lo) { // also catches NaN
		return lo
	}
	return math.Min(v, hi)
}

// sane drops a reading that cannot be true, like the 65261 degrees of a broken sensor.
func sane(p *float64, lo, hi float64) *float64 {
	if p == nil || !(*p >= lo && *p <= hi) {
		return nil
	}
	return p
}

func pct(p *float64) {
	if p != nil {
		*p = between(*p, 0, 100)
	}
}

func whole(hi Int, all ...*Int) {
	for _, p := range all {
		*p = max(0, min(*p, hi))
	}
}

// ---------- numbers ----------

// Int is a whole number that also takes "1024.0" or "1e9": in many languages a number of bytes easily becomes a fraction.
type Int int64

func (i *Int) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	f, err := strconv.ParseFloat(string(b), 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return fmt.Errorf("%.20s is not a number", b)
	}
	*i = Int(math.Round(between(f, -maxBytes, maxBytes)))
	return nil
}

// Num is a float that is written with at most one decimal, to keep the messages small. NaN is written as null.
type Num float64

func (n Num) MarshalJSON() ([]byte, error) { return AppendNum(nil, float64(n)), nil }

func AppendNum(b []byte, v float64) []byte {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return append(b, "null"...)
	}
	v = math.Round(v*10) / 10
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.AppendInt(b, int64(v), 10)
	}
	return strconv.AppendFloat(b, v, 'f', 1, 64)
}

func Round1(v float64) float64 { return math.Round(v*10) / 10 }
func Round2(v float64) float64 { return math.Round(v*100) / 100 }

// Pct keeps a percentage between 0 and 100.
func Pct(v float64) float64 { return between(v, 0, 100) }
