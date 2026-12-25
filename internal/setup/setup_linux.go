package setup

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/The-Donut-Shop/donutwall/internal/agent"
)

const service = "donutwall-agent.service"

const pipe = "" // see setup_windows.go

var logHint = "journalctl -u donutwall-agent (with --user if it was installed without sudo)"

// here chooses between the whole system (root) and only this user, who needs no rights for it.
func here() (*target, error) {
	const system = "/etc/systemd/system/" + service
	if os.Geteuid() == 0 {
		t := systemd("/usr/local/bin/donutwall", agent.Places()[0], system, systemUnit)
		t.other = func() error {
			for _, home := range []string{"/root", "/home/*"} {
				if found, _ := filepath.Glob(home + "/.config/systemd/user/" + service); len(found) > 0 {
					home = strings.TrimSuffix(found[0], "/.config/systemd/user/"+service)
					return fmt.Errorf("%s already has a collector of its own. As that user, remove it first:\n\n  ~/.local/share/donutwall/donutwall uninstall", home)
				}
			}
			return nil
		}
		return t, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if run := fmt.Sprintf("/run/user/%d", os.Getuid()); isDir(run) { // after "su" it is missing, or still that of the other user
		os.Setenv("XDG_RUNTIME_DIR", run)
	}
	dir := filepath.Join(home, ".local/share/donutwall")
	t := systemd(filepath.Join(dir, "donutwall"), filepath.Join(dir, "agent.json"), filepath.Join(home, ".config/systemd/user", service), userUnit, "--user")
	t.other = func() error {
		if _, err := os.Stat(system); err == nil {
			return errors.New("a collector is already installed for the whole system: use sudo")
		}
		if t.byHand == "" && run("systemctl", "--user", "show-environment") != nil { // after "su", if this user is not logged in otherwise
			return errors.New("systemd does not run for this user now. Log in as this user, or run this once: sudo loginctl enable-linger " + username())
		}
		return nil
	}
	return t, nil
}

func systemd(program, config, unit, text string, scope ...string) *target {
	ctl := func(args ...string) error { return run("systemctl", append(append([]string{}, scope...), args...)...) }
	t := &target{program: program, config: config, hints: func(agent.Config) (out []string) {
		if len(scope) > 0 && !lingers() {
			out = append(out, "Careful: it stops when you log out, until you run this once: sudo loginctl enable-linger "+username())
		}
		if conn, err := net.Dial("unix", "/var/run/docker.sock"); err == nil {
			conn.Close()
		} else if errors.Is(err, fs.ErrPermission) {
			out = append(out, "Containers are left out, because "+username()+" may not use Docker. To see them, uninstall this and install it with sudo.")
		}
		return
	}}
	if !isDir("/run/systemd/system") {
		t.byHand = program + " agent -config " + config
		t.stop = func() error { end(program); return nil }
		t.remove = func() error { return deleteAll(program, config) }
		return t
	}
	t.stop = func() error {
		if _, err := os.Stat(unit); err != nil {
			return nil
		}
		return ctl("stop", service)
	}
	begin := func(sandbox string) error {
		if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
			return err
		}
		if err := replace(unit, []byte(strings.NewReplacer("{program}", program, "{config}", config, "{sandbox}", sandbox).Replace(text)), 0o644); err != nil {
			return err
		}
		return errors.Join(ctl("daemon-reload"), ctl("enable", service), ctl("restart", service))
	}
	t.start = func() error {
		if err := begin(sandbox); err != nil {
			return err
		}
		if len(scope) == 0 {
			time.Sleep(time.Second)
			if out, _ := exec.Command("systemctl", "show", "-p", "ExecMainStatus", "--value", service).Output(); strings.TrimSpace(string(out)) == "226" {
				fmt.Println("This system has no sandbox for services (usual in LXC containers), so the collector runs without one.")
				return begin("")
			}
		} else {
			run("loginctl", "enable-linger") // else it would run only while this user is logged in; hints says when that failed
		}
		return nil
	}
	t.remove = func() error {
		var err error
		if _, e := os.Stat(unit); e == nil { // it is not there if the installation was never finished
			err = ctl("disable", service)
		}
		if e := deleteAll(unit, program, config); e != nil {
			err = errors.Join(err, e)
		}
		return errors.Join(err, ctl("daemon-reload"))
	}
	return t
}

// end ends every collector that runs from this file. Without systemd nobody else can do that. The hub may run from it as well.
func end(program string) {
	all, _ := filepath.Glob("/proc/[0-9]*/exe")
	for _, p := range all {
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(p)))
		args, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "cmdline"))
		if exe, _ := os.Readlink(p); pid != os.Getpid() && strings.TrimSuffix(exe, " (deleted)") == program && bytes.Contains(args, []byte("\x00agent\x00")) {
			syscall.Kill(pid, syscall.SIGTERM)
		}
	}
}

// deleteAll removes files, and the folder that is only ours.
func deleteAll(files ...string) error {
	var all error
	for _, f := range files {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			all = errors.Join(all, err)
		}
		if d := filepath.Dir(f); filepath.Base(d) == "donutwall" {
			os.Remove(d) // stays if there is anything else in it
		}
	}
	return all
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w %s", name, strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

func username() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return "$USER"
}

func lingers() bool {
	_, err := os.Stat("/var/lib/systemd/linger/" + username())
	return err == nil
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

const userUnit = `[Unit]
Description=Donutwall: sends the stats of this machine to the wall

[Service]
ExecStart={program} agent -config {config}
Restart=always
RestartSec=5
Nice=5
MemoryMax=96M

[Install]
WantedBy=default.target
`

// Not possible everywhere, for example not in most LXC containers; then the collector is started without it.
const sandbox = `ProtectSystem=strict
ProtectKernelTunables=yes
ProtectControlGroups=yes
PrivateDevices=yes
PrivateTmp=yes`

// Root, because only root can ask Docker everywhere, but without any of root's special rights, and with nothing to write to.
const systemUnit = `[Unit]
Description=Donutwall: sends the stats of this machine to the wall
Wants=network-online.target
After=network-online.target

[Service]
ExecStart={program} agent -config {config}
Restart=always
RestartSec=5
Nice=5
MemoryMax=96M
CapabilityBoundingSet=
NoNewPrivileges=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
RestrictSUIDSGID=yes
{sandbox}

[Install]
WantedBy=multi-user.target
`
