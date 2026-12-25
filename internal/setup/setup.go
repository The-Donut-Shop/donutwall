// Package setup installs the collector on this machine so that it starts by itself, and removes it again.
package setup

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/agent"
	"github.com/The-Donut-Shop/donutwall/internal/wire"
)

// target is where things go on this system, and how the collector is started there (setup_linux.go, setup_windows.go).
type target struct {
	program, config string
	other           func() error                // complains about a collector that was installed here in another way
	stop            func() error                // also fine when nothing runs
	start           func() error                // now, and from now on by itself
	remove          func() error                // no longer by itself, and all files
	byHand          string                      // how to start it when this system has nothing that could do it
	hints           func(agent.Config) []string // what the user should know at the end
}

// Tests put a made-up machine in the place of this one.
var (
	system = here
	try    = agent.Try
)

var client = &http.Client{Timeout: 5 * time.Second}

// Install is the command "donutwall install".
func Install(args []string) error {
	fl := flag.NewFlagSet("install", flag.ExitOnError)
	hub := fl.String("hub", "", "address of the hub, e.g. http://192.168.1.10:8110")
	token := fl.String("token", "", "the hub's token, default $DONUTWALL_TOKEN")
	id := fl.String("id", "", "id of this machine: a-z 0-9 - _ (default: its host name)")
	name := fl.String("name", "", "what the wall calls this machine (default: its host name)")
	always := fl.Bool("always", false, "this machine should never be off: raise an alarm when it is")
	fl.Usage = func() {
		fmt.Fprintln(fl.Output(), "usage: donutwall install -hub URL -token TOKEN [options]\n\nWithout -hub and -token an existing installation is updated. \"donutwall add\" on the hub shows the full command.")
		fl.PrintDefaults()
	}
	fl.Parse(args)
	if *token == "" {
		*token = os.Getenv("DONUTWALL_TOKEN") // not as the default above: "-h" would show it
	}
	if fl.NArg() > 0 {
		return fmt.Errorf("what is %q? Put names with spaces in quotes: -name \"Media Server\"", fl.Arg(0))
	}
	t, err := system()
	if err != nil {
		return err
	}
	old, err := os.ReadFile(t.config)
	update := err == nil
	if *hub != "" && *token == "" && !update {
		*token = askToken()
	}
	raw, err := merge(old, map[string]string{"hub": *hub, "token": *token, "id": *id, "name": *name}, *always)
	if err != nil {
		return fmt.Errorf("%s: %w", t.config, err)
	}
	cfg, err := agent.Parse(raw)
	if err != nil {
		if *hub == "" && !update {
			return errors.New("-hub and -token are needed the first time. Run \"donutwall add\" on the hub, it prints the full command")
		}
		if update {
			err = fmt.Errorf("%s: %w", t.config, err)
		}
		return err
	}
	was := cfg // what is installed now
	if update {
		was, _ = agent.Parse(old)
	}
	fl.Visit(func(f *flag.Flag) {
		if f.Name == "always" { // given on the command line, perhaps as -always=false
			cfg.Always = *always
		}
	})
	if raw, err = json.MarshalIndent(cfg, "", "  "); err != nil {
		return err
	}

	if err := t.other(); err != nil {
		return err
	}
	before, err := ask(cfg) // before anything is changed here
	if err != nil {
		return err
	}
	twin := fmt.Errorf("There is already a running machine %q on the wall. If this is another one, give it its own id and name:\n\n  -id %s-2 -name \"Second %s\"", cfg.ID, cfg.ID, cfg.Name)
	if (!update || cfg.ID != was.ID) && before.Online && stillSending(cfg, before) {
		return twin
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if t.byHand != "" && update && before.Online { // nothing here can stop and start it
		if err := errors.Join(copyProgram(self, t.program), replace(t.config, append(raw, '\n'), 0o600)); err != nil {
			return err
		}
		fmt.Printf("Updated. Restart the collector:\n\n  %s\n", t.byHand)
		return nil
	}
	if err := t.stop(); err != nil {
		return err
	}
	fresh := false                  // only our own message has put this machine on the wall
	back := func(err error) error { // nothing runs now
		if update && t.byHand == "" { // the old collector goes on with the old settings
			err = errors.Join(err, t.start())
		} else if fresh { // else the wall soon raises an alarm about a machine that never really was there
			leave(cfg)
		}
		return err
	}
	if err := try(cfg); errors.Is(err, agent.ErrTaken) { // before anything is replaced
		return back(twin)
	} else if err != nil {
		return back(fmt.Errorf("the hub does not take this machine: %w", err))
	}
	fresh = before.LastSeen == 0
	if before, err = ask(cfg); err != nil {
		return back(err)
	}
	if err := copyProgram(self, t.program); err != nil {
		return back(err)
	}
	if err := os.MkdirAll(filepath.Dir(t.config), 0o755); err != nil {
		return back(err)
	}
	if err := replace(t.config, append(raw, '\n'), 0o600); err != nil {
		return back(err)
	}
	if t.byHand != "" {
		fmt.Printf("%s is on the wall, but this system has no systemd that could start its collector. Have this run at every start:\n\n  %s\n", cfg.Name, t.byHand)
		return nil
	}
	if err := t.start(); err != nil {
		if fresh {
			leave(cfg)
		}
		return err
	}
	for range 20 {
		time.Sleep(time.Second)
		if now, err := ask(cfg); err == nil && now.Online && now.LastSeen != before.LastSeen {
			fmt.Printf("Done: %s is on the wall, %s\n", now.Name, cfg.Hub)
			if cfg.ID != was.ID {
				if err := leave(was); err != nil {
					fmt.Printf("The card with the old id %s is still there: %v\n", was.ID, err)
				}
			}
			for _, h := range t.hints(cfg) {
				fmt.Println(h)
			}
			fmt.Printf("To remove it again: %s\n", t.removal())
			return nil
		}
	}
	return fmt.Errorf("it is installed and was started, but the hub hears nothing from it. Look here: %s", logHint)
}

// removal is the command that removes the collector again, ready to be copied.
func (t *target) removal() string {
	if pipe != "" { // PowerShell
		return `& "` + t.program + `" uninstall` + pipe
	}
	if strings.HasPrefix(t.program, "/usr/") {
		return "sudo " + t.program + " uninstall"
	}
	return t.program + " uninstall"
}

// Uninstall is the command "donutwall uninstall".
func Uninstall(args []string) error {
	fl := flag.NewFlagSet("uninstall", flag.ExitOnError)
	fl.Parse(args)
	t, err := system()
	if err != nil {
		return err
	}
	if _, err := os.Stat(t.config); err != nil {
		if err := t.other(); err != nil { // it was installed with sudo, or without
			return err
		}
		return fmt.Errorf("nothing is installed here (no %s)", t.config)
	}
	raw, _ := os.ReadFile(t.config)
	if err := t.stop(); err != nil {
		return err // everything is still there, so that this can be tried again
	}
	left := t.remove()
	cfg, err := agent.Parse(raw)
	if err == nil {
		err = leave(cfg) // also if something is left: the address of the hub is known only now
	}
	switch {
	case left != nil && err != nil:
		return fmt.Errorf("not everything could be removed: %w\nIts card is still on the wall: %w", left, err)
	case left != nil:
		return fmt.Errorf("%s is off the wall, but not everything could be removed: %w", cfg.Name, left)
	case err != nil:
		fmt.Printf("The collector is removed. Its card is still on the wall: %v\n", err)
	default:
		fmt.Printf("The collector is removed, and %s is off the wall.\n", cfg.Name)
	}
	return nil
}

// askToken lets somebody type the token who does not want it in the history of the shell. The input of this program may be
// the install script itself, so it asks the terminal.
func askToken() string {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return ""
	}
	defer tty.Close()
	fmt.Fprint(tty, "Token: ")
	line, _ := bufio.NewReader(tty).ReadString('\n')
	return strings.TrimSpace(line)
}

// leave tells the hub that this machine is not coming back.
func leave(cfg agent.Config) error {
	req, err := http.NewRequest("POST", cfg.Hub+"/api/remove?gone&id="+cfg.ID, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if msg, _ := io.ReadAll(io.LimitReader(res.Body, 300)); res.StatusCode != http.StatusNoContent {
		return errors.New(wire.Text(string(msg), 200))
	}
	return nil
}

// merge puts what was given on the command line over an existing agent.json, and leaves the rest of it alone.
func merge(old []byte, set map[string]string, always bool) ([]byte, error) {
	m := map[string]any{}
	if len(old) > 0 {
		if err := json.Unmarshal(bytes.TrimPrefix(old, []byte("\xef\xbb\xbf")), &m); err != nil {
			return nil, err
		}
		if m == nil { // the file says "null"
			m = map[string]any{}
		}
	}
	for k, v := range set {
		if v != "" {
			m[k] = v
		}
	}
	if always {
		m["always"] = true
	}
	return json.Marshal(m)
}

type shown struct { // what the hub says about a machine
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	LastSeen int64  `json:"lastSeen"`
}

// stillSending is false for a machine that only counts as online because its collector was removed a moment ago.
func stillSending(cfg agent.Config, before shown) bool {
	time.Sleep(3 * time.Second)
	now, err := ask(cfg)
	return err != nil || now.LastSeen != before.LastSeen
}

// ask checks address and token, and looks how the hub sees this machine.
func ask(cfg agent.Config) (shown, error) {
	req, err := http.NewRequest("POST", cfg.Hub+"/api/push", strings.NewReader("{}")) // not a valid message: only the token is looked at
	if err != nil {
		return shown{}, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	res, err := client.Do(req)
	if err != nil {
		return shown{}, fmt.Errorf(`cannot reach the hub: %w

If the page opens on the hub itself but not from here, a firewall on the hub blocks it. On the hub, one of these helps:
  sudo ufw allow %[2]s/tcp
  sudo firewall-cmd --permanent --add-port=%[2]s/tcp && sudo firewall-cmd --reload`, err, cmp.Or(req.URL.Port(), "8110"))
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusBadRequest:
	case http.StatusUnauthorized:
		return shown{}, errors.New("the hub does not accept this token. Run \"donutwall add\" there to see the right one")
	default:
		return shown{}, fmt.Errorf("%s does not answer like a donutwall hub (%q)", cfg.Hub, res.Status)
	}
	if req, err = http.NewRequest("GET", cfg.Hub+"/api/state", nil); err != nil {
		return shown{}, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token) // without it the hub does not answer strangers from the internet
	if res, err = client.Do(req); err != nil {
		return shown{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return shown{}, fmt.Errorf("the hub answered %d: %s", res.StatusCode, wire.Text(string(msg), 200))
	}
	var s struct {
		M map[string]shown `json:"m"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&s); err != nil {
		return shown{}, fmt.Errorf("%s does not answer like a donutwall hub: %w", cfg.Hub, err)
	}
	m := s.M[cfg.ID]
	m.Name = wire.Text(m.Name, 40)
	return m, nil
}

func copyProgram(from, to string) error {
	a, err := os.Stat(from)
	if err != nil {
		return err
	}
	if b, err := os.Stat(to); err == nil && os.SameFile(a, b) {
		return nil
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return replace(to, b, 0o755)
}

// replace writes a file in one step. It is created in its final folder, so that it gets the right SELinux label.
func replace(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".new"
	os.Remove(tmp)
	err := os.WriteFile(tmp, b, mode)
	if err == nil {
		err = os.Chmod(tmp, mode) // whatever the umask says
	}
	if err == nil {
		for range 20 { // Windows needs a moment to let go of a program that was just ended
			if err = os.Rename(tmp, path); err == nil {
				return nil
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	os.Remove(tmp) // the disk is probably full: leave it the space
	return err
}
