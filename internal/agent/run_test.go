package agent

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// fakeHub gives one answer after the other, the last one for ever, and remembers what it was sent.
type fakeHub struct {
	*httptest.Server
	mu    sync.Mutex
	codes []int
	text  string
	asked int
	head  *http.Request
	last  wire.Machine
}

func newFakeHub(t *testing.T, text string, codes ...int) *fakeHub {
	h := &fakeHub{text: text, codes: codes}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.head, h.last = r, wire.Machine{}
		if err := json.NewDecoder(r.Body).Decode(&h.last); err != nil {
			t.Errorf("the hub cannot read the message: %v", err)
		}
		code := h.codes[min(h.asked, len(h.codes)-1)]
		h.asked++
		w.WriteHeader(code)
		io.WriteString(w, h.text)
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *fakeHub) config() Config {
	return Config{ID: "desk", Name: "Desktop", Always: true, Hub: h.URL, Token: "0123456789abcdef"}
}

func needsCollector(t *testing.T) {
	t.Helper()
	if _, err := newCollector(Config{}); err != nil {
		t.Skip(err)
	}
}

// Whoever writes only address and token into agent.json gets the host name as id and name. What is written wins over that.
func TestConfigDefaults(t *testing.T) {
	host, _ := os.Hostname()
	short, _, _ := strings.Cut(host, ".")
	c, err := Parse([]byte("\xef\xbb\xbf" + `{"hub":"http://192.168.1.10:8110//","token":"x"}`))
	if id := wire.MakeID(host); id == "" {
		if err == nil || !strings.Contains(err.Error(), "give it an id") {
			t.Errorf("host name %q: got %+v, %v", host, c, err)
		}
	} else if want := (Config{ID: id, Name: short, Hub: "http://192.168.1.10:8110", Token: "x"}); err != nil || !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, %v, want %+v", c, err, want)
	}
	c, err = Parse([]byte(`{"id":"nas","name":"Media Box","always":true,"hub":"https://192.168.1.10/wall/","token":"x","iface":"eth1","disks":[{"path":"/mnt/a","name":"Films"}]}`))
	want := Config{ID: "nas", Name: "Media Box", Always: true, Hub: "https://192.168.1.10/wall", Token: "x", Iface: "eth1", Disks: []DiskConf{{Path: "/mnt/a", Name: "Films"}}}
	if err != nil || !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, %v, want %+v", c, err, want)
	}
}

// A mistake in agent.json must be named, else nobody finds it.
func TestConfigMistakes(t *testing.T) {
	for in, want := range map[string]string{
		`"hub":"http://192.168.1.10:8110"`:                           "token",
		`"token":"x"`:                                                "like http://",
		`"hub":"192.168.1.10:8110","token":"x"`:                      "like http://",
		`"hub":"ftp://192.168.1.10","token":"x"`:                     "like http://",
		`"hub":"http://","token":"x"`:                                "like http://",
		`"hub":"http://192.168.1.10:8110","token":"x","disk":[]`:     `"disk"`,
		`"hub":"http://192.168.1.10:8110","token":"x","id":"My PC"`:  `"My PC"`,
		`"hub":"http://192.168.1.10:8110","token":"x","always":"no"`: "always",
	} {
		if c, err := Parse([]byte(`{"id":"desk",` + in + `}`)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %+v, %v, should mention %s", in, c, err, want)
		}
	}
}

// Without a usable configuration it must stop and name the file: on Windows this line in the log is all there is to see.
func TestRunWithoutConfiguration(t *testing.T) {
	defer func(w io.Writer, flags int) { log.SetOutput(w); log.SetFlags(flags) }(log.Writer(), log.Flags())
	file := filepath.Join(t.TempDir(), "agent.json")
	for _, text := range []string{"", `{"hub":"http://192.168.1.10:8110"}`} {
		if text != "" {
			os.WriteFile(file, []byte(text), 0o600)
		}
		if err := Run([]string{"-config", file}); err == nil || !strings.Contains(err.Error(), file) {
			t.Errorf("%q: got %v", text, err)
		}
	}
}

// The hub must find the message where it looks for it, and with the token.
func TestPush(t *testing.T) {
	h, cpu := newFakeHub(t, "", 204), 12.5
	cfg := h.config()
	cfg.Hub += "/wall" // behind a reverse proxy
	if err := push(h.Client(), cfg, &wire.Machine{ID: "desk", CPU: &cpu}); err != nil {
		t.Fatal(err)
	}
	if r := h.head; r.Method != "POST" || r.URL.Path != "/wall/api/push" || r.Header.Get("Authorization") != "Bearer 0123456789abcdef" || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("got %s %s %v", r.Method, r.URL, r.Header)
	}
	if h.last.ID != "desk" || h.last.CPU == nil || *h.last.CPU != cpu {
		t.Errorf("got %+v", h.last)
	}
	if newRun() == newRun() {
		t.Error("the hub cannot tell two collectors apart")
	}
}

// Only 204 means that the message was taken. Everything else must say what the hub said, in one short line for the log.
func TestPushIsRefused(t *testing.T) {
	for _, c := range []struct {
		code       int
		text, want string
	}{
		{200, "<h1>Welcome to your router</h1>", "the hub answered 200: <h1>Welcome"},
		{400, "bad data: unexpected EOF\n", "the hub answered 400: bad data: unexpected EOF"},
		{401, "wrong token\n", "the hub answered 401: wrong token"},
		{403, "the wall is full\n", "the hub answered 403: the wall is full"},
		{500, "", "the hub answered 500"},
		{502, strings.Repeat("x", 10000), "the hub answered 502: xxx"},
		{502, strings.Repeat("Bad\r\n\x00\x1b[31m\u202eé\xff ", 10000), "the hub answered 502: Bad[31mé Bad"},
	} {
		h := newFakeHub(t, c.text, c.code)
		err := push(h.Client(), h.config(), &wire.Machine{ID: "desk"})
		if err == nil || errors.Is(err, ErrTaken) || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%d: got %v", c.code, err)
			continue
		}
		if s := err.Error(); len([]rune(s)) > 230 || !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
			t.Errorf("%d: this does not belong into a log: %q", c.code, s)
		}
	}
	h := newFakeHub(t, "another collector is reporting under this id", 409)
	if err := push(h.Client(), h.config(), &wire.Machine{ID: "desk"}); !errors.Is(err, ErrTaken) {
		t.Errorf("409: got %v", err)
	}
	h.Close()
	if err := push(h.Client(), h.config(), &wire.Machine{ID: "desk"}); err == nil || errors.Is(err, ErrTaken) {
		t.Errorf("nobody there: got %v", err)
	}
}

// Right after a collector was stopped its place is still taken for a few seconds: that is no reason to give up. A place
// that stays taken and a wrong token are.
func TestTry(t *testing.T) {
	t.Parallel()
	needsCollector(t)
	for _, c := range []struct {
		name     string
		codes    []int
		min, max int // how often the hub is asked
		ok       func(error) bool
	}{
		{"free", []int{204}, 1, 1, func(err error) bool { return err == nil }},
		{"free after four seconds", []int{409, 409, 409, 409, 204}, 5, 5, func(err error) bool { return err == nil }},
		{"taken for good", []int{409}, 5, 10, func(err error) bool { return errors.Is(err, ErrTaken) }},
		{"wrong token", []int{401}, 1, 1, func(err error) bool { return err != nil && !errors.Is(err, ErrTaken) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newFakeHub(t, "", c.codes...)
			err := Try(h.config())
			h.mu.Lock()
			defer h.mu.Unlock()
			if !c.ok(err) || h.asked < c.min || h.asked > c.max {
				t.Errorf("asked %d times: %v", h.asked, err)
			}
			if m := h.last; m.ID != "desk" || m.Name != "Desktop" || m.Always == nil || !*m.Always || m.Run == "" || m.CPU == nil || m.Mem.Total == 0 {
				t.Errorf("this is not a complete message: %+v", m)
			}
		})
	}
}

// "agent -print" is for looking: it also works beside the running collector, and it neither sends anything nor starts a log
// file. A mistake in the configuration must come up here, because this is where people look for it.
func TestPrint(t *testing.T) {
	t.Parallel()
	needsCollector(t)
	h, dir := newFakeHub(t, "", 204), t.TempDir()
	config := filepath.Join(dir, "agent.json")
	os.WriteFile(config, []byte(`{"hub":"`+h.URL+`","token":"0123456789abcdef","id":"nas"}`), 0o600)
	mistake := filepath.Join(dir, "mistake.json")
	os.WriteFile(mistake, []byte(`{"disk":[]}`), 0o600)
	if err := Run([]string{"-print", "-config", mistake}); err == nil || !strings.Contains(err.Error(), "mistake.json") {
		t.Errorf("a mistake in the configuration: %v", err)
	}
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	stdout, writer, start := os.Stdout, log.Writer(), time.Now()
	os.Stdout = out
	err = Run([]string{"-print", "-config", config})
	os.Stdout = stdout
	out.Close()
	if time.Since(start) < time.Second {
		t.Error("percentages need two readings with some time in between")
	}
	if err != nil || h.asked > 0 || log.Writer() != writer {
		t.Errorf("%v, sent %d messages, the log goes to %T", err, h.asked, log.Writer())
	}
	var m wire.Machine
	b, _ := os.ReadFile(out.Name())
	if err := json.Unmarshal(b, &m); err != nil || m.ID != "nas" || m.CPU == nil || m.Mem.Total == 0 || m.Uptime == 0 {
		t.Errorf("%v: %s", err, b)
	}
}
