package wire

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestNumbers(t *testing.T) {
	for in, want := range map[float64]string{0: "0", 3: "3", 3.14: "3.1", 3.95: "4", 0.04: "0", -0.04: "0", -2.5: "-2.5", 99.96: "100", 12345678.9: "12345678.9", math.NaN(): "null", math.Inf(1): "null"} {
		if got := string(AppendNum(nil, in)); got != want {
			t.Errorf("%v: got %s, want %s", in, got, want)
		}
	}
}

func TestIDs(t *testing.T) {
	for in, want := range map[string]string{
		"nas": "nas", "DESKTOP-4F7G2K": "desktop-4f7g2k", "Media Server.local": "media-server", "pi.home.example.com": "pi", "_srv_": "srv", "東京": "", "": "", "wan": "", "localhost.localdomain": "",
		strings.Repeat("a", 31) + "-bcd": strings.Repeat("a", 31),
	} {
		got := MakeID(in)
		if got != want || got != "" && CheckID(got) != nil {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"", "NAS", "a b", "-a", "wan", "hub", "a/b", "é", "a\"b", strings.Repeat("a", 33)} {
		if CheckID(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// Whoever has the token can send anything; the page and the other viewers must not suffer.
func TestCleanCutsNonsense(t *testing.T) {
	var m Machine
	list := strings.TrimSuffix(strings.Repeat(`{"name":"x","cpu":-5,"mem":-1,"health":"<b>"},`, 5000), ",")
	raw := `{"id":"a","gateway":"8.8.8.8","name":"` + strings.Repeat("n", 500) + `\u0000\n\u202e","every":1e9,"uptime":-1,"cpu":1e300,"temp":65261,"mhz":3000,"cores":[` + strings.TrimSuffix(strings.Repeat("200,", 5000), ",") + `],
		"mem":{"used":9e18,"cached":-5,"total":100},"disks":[{"name":"a\tb","used":50,"total":10,"kind":"tape"}],
		"io":{"rd":-1,"wr":1e300,"busy":500},"net":{"rx":1e300,"tx":-1,"link":-5,"rxTot":18446744073709551615},"gpu":{"pct":-1,"temp":1e99,"watts":-3},
		"ctr":{"running":-3,"stopped":999999999,"list":[` + list + `]}}`
	if err := json.Unmarshal([]byte(strings.Replace(raw, "9e18", "9000000000000000000", 1)), &m); err != nil {
		t.Fatal(err)
	}
	if err := m.Clean(); err != nil {
		t.Fatal(err)
	}
	if m.Gateway != "" {
		t.Error("the hub must not ping any address somebody sends")
	}
	if len(m.Name) != 40 || m.Every != 60 || m.Uptime != 0 || *m.CPU != 100 || m.Temp != nil || *m.MHz != 3000 || len(m.Cores) != maxCores || m.Cores[0] != 100 {
		t.Errorf("got name %q every %v uptime %v cpu %v cores %d", m.Name, m.Every, m.Uptime, *m.CPU, len(m.Cores))
	}
	if m.Mem != (Mem{100, 0, 100}) || m.Disks[0] != (Disk{"ab", 10, 10, ""}) {
		t.Errorf("got %+v %+v", m.Mem, m.Disks)
	}
	if m.IO.Rd != 0 || m.IO.Wr != 1e12 || m.IO.Busy != 100 || m.Net.Rx != 1e12 || m.Net.Link != 0 || m.Net.RxTot != maxBytes || m.GPU.Watts != nil {
		t.Errorf("got %+v %+v %+v", m.IO, m.Net, m.GPU)
	}
	if c := m.Ctr; c.Running != maxContainers || c.Stopped != 9999 || len(c.List) != maxContainers || c.List[0].Name != "x" || *c.List[0].CPU != 0 || *c.List[0].Mem != 0 || c.List[0].Health != "" {
		t.Errorf("got %d %d %d %+v", c.Running, c.Stopped, len(c.List), c.List[0])
	}
	if b, err := json.Marshal(m); err != nil || len(b) > 40000 {
		t.Errorf("%d bytes, %v", len(b), err)
	}
	if (&Machine{}).Clean() == nil {
		t.Error("a message without id was accepted")
	}
	empty := Machine{ID: "a"}
	if err := empty.Clean(); err != nil || empty.CPU != nil || empty.IO != nil {
		t.Errorf("what was not measured must stay that way: %+v, %v", empty, err)
	}
}

func TestWholeNumbersMayBeFractions(t *testing.T) {
	var m Mem
	if err := json.Unmarshal([]byte(`{"used":1024.6,"cached":1e9,"total":1e300}`), &m); err != nil || m != (Mem{1025, 1000000000, maxBytes}) {
		t.Errorf("got %+v, %v", m, err)
	}
	if err := json.Unmarshal([]byte(`{"used":"12"}`), &m); err == nil || !strings.Contains(err.Error(), "not a number") {
		t.Errorf("got %v", err)
	}
}

// "Leave out what you do not measure" must also hold for containers: no word about Docker does not mean that it is broken.
func TestShortContainerList(t *testing.T) {
	var m Machine
	if err := json.Unmarshal([]byte(`{"id":"a","ctr":{"list":[{"name":"db","loops":true},{"name":"web","health":"starting"},{"name":"x"}]}}`), &m); err != nil {
		t.Fatal(err)
	}
	m.Clean()
	if c := m.Ctr; !c.Ready || c.Running != 3 || c.Unhealthy != 1 || c.Starting != 1 || c.List[0].Health != "unhealthy" || c.List[2].CPU != nil {
		t.Errorf("got %+v", c)
	}
	m = Machine{}
	if err := json.Unmarshal([]byte(`{"id":"a","ctr":{"ready":false,"running":7,"list":[]}}`), &m); err != nil || m.Ctr.Ready || m.Ctr.Running != 7 {
		t.Errorf("got %+v, %v", m.Ctr, err)
	}
}

// A huge list that is cut must not stay in memory as a whole.
func TestCutListsAreCopied(t *testing.T) {
	m := Machine{ID: "a", Cores: make([]Num, 100000), Disks: make([]Disk, 100000), Ctr: &Ctr{List: make([]Container, 100000)}}
	m.Clean()
	if cap(m.Cores) > 2*maxCores || cap(m.Disks) > 2*maxDisks || cap(m.Ctr.List) > 2*maxContainers {
		t.Errorf("still holds %d, %d, %d", cap(m.Cores), cap(m.Disks), cap(m.Ctr.List))
	}
}
