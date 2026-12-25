package agent

import "testing"

func TestShortNames(t *testing.T) {
	for in, want := range map[string]string{
		"Intel(R) Core(TM) i5-8500 CPU @ 3.00GHz":         "Core i5-8500",
		"AMD Ryzen 5 3600 6-Core Processor              ": "Ryzen 5 3600",
		"AMD Ryzen 5 5600G with Radeon Graphics":          "Ryzen 5 5600G",
		"12th Gen Intel(R) Core(TM) i5-12500T":            "12th Gen Core i5-12500T",
	} {
		if got := shortCPU(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if g := shortGPU("NVIDIA GeForce RTX 4070"); g != "RTX 4070" {
		t.Errorf("got %q", g)
	}
}

func TestRate(t *testing.T) {
	var r rate
	if r.next(100, 1) != 0 || r.next(150, 2) != 25 || r.next(10, 1) != 0 || r.next(30, 1) != 20 {
		t.Error("rate is wrong at the start, in the middle or after a reset")
	}
	r = rate{}
	for _, v := range []float64{1000, 1500} { // from the cable
		r.next(v, 1)
	}
	r.swap()
	for _, v := range []float64{90000, 90100} { // to the wireless card
		r.next(v, 1)
	}
	r.swap()
	for _, v := range []float64{1500, 1600} { // and back
		r.next(v, 1)
	}
	if r.sum != 1700 {
		t.Errorf("the total jumped to %v", r.sum)
	}
}

func TestParseConfig(t *testing.T) {
	c, err := Parse([]byte("\xef\xbb\xbf{\"hub\":\"http://192.168.1.10:8110/\",\"token\":\"x\"}"))
	if err != nil || c.ID == "" || c.Name == "" || c.Hub != "http://192.168.1.10:8110" {
		t.Errorf("got %+v, %v", c, err)
	}
	for _, bad := range []string{`{}`, `{"hub":"192.168.1.10:8110","token":"x"}`, `{"hub":"http://a:1"}`, `{"hub":"http://a:1","token":"x","id":"My PC"}`, `{"hub":"http://a:1","token":"x","disk":[]}`, `{`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}
