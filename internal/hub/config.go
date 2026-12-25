package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// maxMachines is what fits on one screen.
const maxMachines = 16

// Config is config/hub.json. Every field is optional; docs/configuration.md describes them.
type Config struct {
	Title    string          `json:"title"`
	TZ       string          `json:"tz"`
	Machines []MachineConfig `json:"machines"`
	Join     bool            `json:"join"`   // machines that are not listed may join
	Panels   [][]string      `json:"panels"` // columns from left to right; empty: the page decides
	Ping     []string        `json:"ping"`   // internet addresses, first one preferred; empty: do not watch the internet
	Router   string          `json:"router"` // "auto", an address, or "" to leave it out
	Public   bool            `json:"public"` // also answer callers from the internet
	Alerts   Limits          `json:"alerts"`
}

// MachineConfig overrides what a machine says about itself, and gives it a fixed place.
type MachineConfig struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Short  string `json:"short"`
	Color  string `json:"color"`
	Always *bool  `json:"always"` // it should never be off: being off is a problem, not a choice
}

// Limits say when something is a problem. 0 switches the alert off.
type Limits struct {
	BootMinutes      float64  `json:"bootMinutes"` // for so long after a start "unhealthy" only means "still loading"
	Memory           float64  `json:"memory"`
	CPUTemp          float64  `json:"cpuTemp"`
	GPUTemp          float64  `json:"gpuTemp"`
	DiskWarn         float64  `json:"diskWarn"`
	DiskFull         float64  `json:"diskFull"`
	PingLoss         float64  `json:"pingLoss"`
	IgnoreContainers []string `json:"ignoreContainers"` // names, * stands for anything
}

var badZone sync.Once // hub.json is read again and again while something is wrong with it

func defaults() Config {
	tz := os.Getenv("TZ")
	if _, err := time.LoadLocation(tz); err != nil || tz == "Local" {
		badZone.Do(func() { log.Printf("TZ=%s is no time zone like Europe/Berlin, using UTC", tz) })
		tz = ""
	}
	return Config{
		Title: "Donut Wall", TZ: tz, Join: true,
		Ping: []string{"1.1.1.1", "8.8.8.8"}, Router: "auto",
		Alerts: Limits{BootMinutes: 45, Memory: 93, CPUTemp: 85, GPUTemp: 88, DiskWarn: 90, DiskFull: 95, PingLoss: 20},
	}
}

// loadConfig always returns something to work with: the wall must not go dark because of a missing comma. The error says
// what is wrong with the file, which is then not used at all.
func loadConfig(file string, page fs.FS) (Config, []byte, error) {
	raw, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		raw, err = nil, nil
	}
	cfg := defaults()
	if err == nil && len(raw) > 0 {
		if cfg, err = parseConfig(raw); err == nil {
			err = cfg.checkPanels(page)
		}
	}
	if err != nil {
		cfg = defaults()
	}
	return cfg, raw, errors.Join(err, cfg.check())
}

func parseConfig(raw []byte) (Config, error) {
	cfg := defaults()
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields() // a typing mistake should not be ignored silently
	if err := d.Decode(&cfg); err != nil {
		at := d.InputOffset()
		var s *json.SyntaxError
		var t *json.UnmarshalTypeError
		if errors.As(err, &s) {
			at = s.Offset
		} else if errors.As(err, &t) {
			at = t.Offset
		}
		return cfg, fmt.Errorf("line %d: %w", 1+bytes.Count(raw[:min(int(at), len(raw))], []byte("\n")), err)
	}
	return cfg, cfg.check()
}

func (c *Config) checkPanels(page fs.FS) error {
	for _, column := range c.Panels {
		for _, p := range column {
			if _, err := fs.Stat(page, "panels/"+p+".js"); err != nil {
				return fmt.Errorf("there is no panel %q", p)
			}
		}
	}
	return nil
}

var panelName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func (c *Config) check() error {
	if c.Title = wire.Text(c.Title, 40); c.Title == "" {
		c.Title = "Donut Wall"
	}
	if c.TZ == "" { // also when the file says ""
		c.TZ = defaults().TZ
	}
	if c.TZ == "" {
		c.TZ = "UTC"
	}
	if _, err := time.LoadLocation(c.TZ); err != nil || c.TZ == "Local" {
		return fmt.Errorf("tz %q: this should look like Europe/Berlin", c.TZ)
	}
	if len(c.Machines) > maxMachines {
		return fmt.Errorf("%d machines, but only %d fit on the screen", len(c.Machines), maxMachines)
	}
	seen := map[string]bool{}
	for i := range c.Machines {
		m := &c.Machines[i]
		if err := wire.CheckID(m.ID); err != nil {
			return fmt.Errorf("machine %q: %w", m.ID, err)
		}
		if seen[m.ID] {
			return fmt.Errorf("machine %q is listed twice", m.ID)
		}
		seen[m.ID] = true
		m.Name, m.Short = wire.Text(m.Name, 40), wire.Text(m.Short, 16)
		if m.Color != "" {
			hex, ok := parseColor(m.Color)
			if !ok {
				return fmt.Errorf("machine %q: color %q is neither like #2ca9e4 nor one of %s", m.ID, m.Color, strings.Join(colorNames(), ", "))
			}
			m.Color = hex
		}
	}
	for _, column := range c.Panels {
		if len(column) < 1 || len(column) > 2 {
			return errors.New("panels: a column has 1 or 2 panels")
		}
		for _, p := range column {
			if !panelName.MatchString(p) {
				return fmt.Errorf("panel %q: a name has only a-z, 0-9 and -", p)
			}
		}
	}
	if len(c.Panels) > 4 {
		return errors.New("panels: at most 4 columns fit")
	}
	for _, p := range c.Ping {
		if net.ParseIP(p).To4() == nil {
			return fmt.Errorf("ping %q: this should be an IPv4 address like 1.1.1.1", p)
		}
	}
	if c.Router != "" && c.Router != "auto" && net.ParseIP(c.Router).To4() == nil {
		return fmt.Errorf(`router %q: this should be "auto", "" or an IPv4 address`, c.Router)
	}
	for _, p := range c.Alerts.IgnoreContainers {
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("ignoreContainers %q: %w", p, err)
		}
	}
	return nil
}
