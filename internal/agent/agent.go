// Package agent is the collector: it reads this machine's own counters and sends them to the hub every second.
//
// One file per operating system implements newCollector (collect_linux.go, collect_windows.go). To support another
// system, add a file for it and take it out of collect_other.go. docs/collectors.md describes the message.
package agent

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// Config is agent.json. Only hub and token are required.
type Config struct {
	ID     string     `json:"id,omitempty"`     // default: the host name
	Name   string     `json:"name,omitempty"`   // what the wall calls this machine; default: the host name
	Always bool       `json:"always,omitempty"` // it should never be off: tell when it is
	Hub    string     `json:"hub"`              // e.g. http://192.168.1.10:8110
	Token  string     `json:"token"`            // must match the hub's
	Iface  string     `json:"iface,omitempty"`  // network card to measure; default: the one that leads to the router
	Disks  []DiskConf `json:"disks,omitempty"`  // default: every real disk
}

type DiskConf struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// Parse reads agent.json and fills in what can be left out.
func Parse(raw []byte) (Config, error) {
	var c Config
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))) // Notepad likes to add these three bytes
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	host, _ := os.Hostname()
	if c.ID == "" {
		if c.ID = wire.MakeID(host); c.ID == "" {
			return c, fmt.Errorf("the host name %q does not tell this machine apart: give it an id", host)
		}
	}
	if c.Name == "" {
		c.Name, _, _ = strings.Cut(host, ".")
	}
	return c, c.Check()
}

func (c *Config) Check() error {
	if err := wire.CheckID(c.ID); err != nil {
		return fmt.Errorf("id %q: %w", c.ID, err)
	}
	c.Hub = strings.TrimRight(c.Hub, "/")
	if u, err := url.Parse(c.Hub); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("hub %q: this should look like http://192.168.1.10:8110", c.Hub)
	}
	if c.Token == "" {
		return errors.New("the token is missing")
	}
	for _, d := range c.Disks {
		if d.Path == "" {
			return fmt.Errorf("disk %q has no path", d.Name)
		}
	}
	return nil
}

type collector interface {
	// sample returns the current stats; dt is the time in seconds since the previous call (0 on the first).
	sample(dt float64) *wire.Machine
}

// Run is the command "donutwall agent".
func Run(args []string) error {
	fl := flag.NewFlagSet("agent", flag.ExitOnError)
	path := fl.String("config", "", "configuration file (default: agent.json in this folder, else the installed one)")
	once := fl.Bool("print", false, "print what would be sent instead of sending it")
	fl.Parse(args)
	if *path == "" {
		*path = "agent.json"
		for _, p := range append([]string{*path}, Places()...) {
			if _, err := os.Stat(p); err == nil {
				*path = p
				break
			}
		}
	}
	if !*once {
		logToFile()
	}
	cfg := Config{}
	raw, err := os.ReadFile(*path)
	if err == nil {
		cfg, err = Parse(raw)
	}
	if *once { // for a look at the raw numbers, also while the real one is running
		if errors.Is(err, fs.ErrNotExist) {
			log.Print("there is no agent.json, so this is what the defaults give")
		} else if err != nil {
			log.SetOutput(os.Stdout) // that is where main prints it: on Windows nothing else can be seen
			return fmt.Errorf("%s: %w", *path, err)
		}
		c, err := newCollector(cfg)
		if err != nil {
			return err
		}
		c.sample(0)
		time.Sleep(time.Second)
		m := c.sample(1)
		m.ID, m.Name, m.Always = cfg.ID, cfg.Name, &cfg.Always
		out, _ := json.MarshalIndent(m, "", "  ")
		fmt.Println(string(out))
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", *path, err)
	}
	release, err := singleInstance()
	if err != nil {
		return err
	}
	defer release()
	c, err := newCollector(cfg)
	if err != nil {
		return err
	}
	loop(c, cfg, time.Tick(time.Second))
	return nil
}

// loop sends a message at every tick. It ends only in tests.
func loop(c collector, cfg Config, ticks <-chan time.Time) {
	run := newRun()
	client := &http.Client{Timeout: 2 * time.Second}
	last, failed := time.Now(), 0
	c.sample(0)
	for range ticks {
		now := time.Now()
		m := c.sample(now.Sub(last).Seconds())
		last = now
		m.ID, m.Name, m.Always, m.Run = cfg.ID, cfg.Name, &cfg.Always, run
		if err := push(client, cfg, m); err != nil {
			if failed++; failed == 5 { // once per outage, and not for a hub that is just being restarted
				log.Printf("cannot reach the hub, will keep trying: %v", err)
			}
		} else {
			if failed >= 5 {
				log.Print("sending again")
			}
			failed = 0
		}
	}
}

func newRun() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Try sends a single message, to hear what the hub thinks of it.
func Try(cfg Config) error {
	c, err := newCollector(cfg)
	if err != nil {
		return err
	}
	c.sample(0)
	time.Sleep(time.Second)
	m := c.sample(1)
	m.ID, m.Name, m.Always, m.Run = cfg.ID, cfg.Name, &cfg.Always, newRun()
	for range 6 {
		// For a few seconds after a collector was stopped its place is still taken.
		if err = push(&http.Client{Timeout: 5 * time.Second}, cfg, m); !errors.Is(err, ErrTaken) {
			break
		}
		time.Sleep(time.Second)
	}
	return err
}

// ErrTaken means that another collector is sending under the same id.
var ErrTaken = errors.New("another machine is already on the wall under this id")

func push(client *http.Client, cfg Config, m *wire.Machine) error {
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", cfg.Hub+"/api/push", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	res.Body.Close()
	if res.StatusCode == http.StatusConflict {
		return ErrTaken
	}
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("the hub answered %d: %s", res.StatusCode, wire.Text(string(msg), 200))
	}
	return nil
}

// ---------- small helpers for the collectors ----------

func ptr(v float64) *float64 { return &v }

func whole(v float64) float64 { return float64(int64(v)) }

// shortCPU turns "Intel(R) Core(TM) i5-8500 CPU @ 3.00GHz" into "Core i5-8500".
func shortCPU(s string) string {
	for _, x := range []string{"(R)", "(TM)", "(tm)", "Intel", "AMD", "CPU", "Processor"} {
		s = strings.ReplaceAll(s, x, " ")
	}
	s, _, _ = strings.Cut(s, "@")
	s, _, _ = strings.Cut(s, " with ") // "Ryzen 5 5600G with Radeon Graphics"
	var out []string
	for _, w := range strings.Fields(s) {
		if !strings.HasSuffix(w, "-Core") {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

func shortGPU(s string) string {
	return strings.TrimSpace(strings.NewReplacer("NVIDIA", "", "GeForce", "").Replace(s))
}

// rate turns an ever-growing counter into units per second. A counter that went backwards was reset.
type rate struct {
	last float64
	ok   bool
	sum  float64 // where the counter started plus everything since: does not jump when another network card takes over
}

func (r *rate) next(v, dt float64) float64 {
	d, ok := v-r.last, r.ok
	r.last, r.ok = v, true
	if !ok && r.sum == 0 {
		r.sum = v
	}
	if !ok || d < 0 || dt <= 0 {
		return 0
	}
	r.sum += d
	return d / dt
}

// swap is for a counter that is now read from somewhere else.
func (r *rate) swap() { r.ok = false }
