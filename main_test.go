package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// This test program plays donutwall itself, so that nothing has to be built first.
func TestMain(m *testing.M) {
	if os.Getenv("DONUTWALL_TEST") == "main" {
		main()
		return
	}
	os.Unsetenv("DONUTWALL_TOKEN") // the one of whoever runs this
	os.Exit(m.Run())
}

// donutwall runs a command. Its home is an empty folder, so that it finds nothing of this machine, whatever goes wrong.
func donutwall(t *testing.T, args ...string) (out, errs string, code int) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var a, b strings.Builder
	cmd, home := exec.Command(self, args...), t.TempDir()
	cmd.Dir, cmd.Stdout, cmd.Stderr = home, &a, &b
	cmd.Env = append(os.Environ(), "DONUTWALL_TEST=main", "HOME="+home, "LOCALAPPDATA="+home)
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return a.String(), b.String(), cmd.ProcessState.ExitCode()
}

// Every command and option that the help promises must exist, and explain itself without doing anything.
func TestHelp(t *testing.T) {
	lines := regexp.MustCompile(`(?m)^  donutwall ([a-z]+)(.*)$`).FindAllStringSubmatch(usage, -1)
	if len(lines) < 6 {
		t.Fatalf("found only %q", lines)
	}
	for _, l := range lines {
		_, help, code := donutwall(t, l[1], "-h")
		if first, _, _ := strings.Cut(help, "\n"); code != 0 || !strings.Contains(first, l[1]) {
			t.Errorf("%s: exit code %d, %s", l[1], code, help)
		}
		for _, option := range regexp.MustCompile(` -[a-z]+`).FindAllString(l[2], -1) {
			if !strings.Contains(help, "\n "+option) {
				t.Errorf("%s has no option%s", l[1], option)
			}
		}
	}
}

// Scripts look at the exit code. And of the installer on Windows, which has no window, only the normal output can be seen.
func TestWhereMessagesGo(t *testing.T) {
	for _, c := range []struct {
		args      string
		code      int
		out, errs string
	}{
		{"", 0, "donutwall hub", ""},
		{"--help", 0, "donutwall hub", ""},
		{"nonsense", 2, "", "donutwall hub"},
		{"add", 1, "", "start the hub first"},
		{"install -hub http://127.0.0.1:1 -token x -name Media Box", 1, `"Box"? Put names with spaces in quotes`, ""},
	} {
		out, errs, code := donutwall(t, strings.Fields(c.args)...)
		if code != c.code || !strings.Contains(out, c.out) || !strings.Contains(errs, c.errs) || (c.out == "") != (out == "") || (c.errs == "") != (errs == "") {
			t.Errorf("%q: exit code %d, output %q, errors %q", c.args, code, out, errs)
		}
	}
}

// What "add" tells people to run on their machines must be understood by "install".
func TestAddFitsInstall(t *testing.T) {
	t.Setenv("DONUTWALL_TOKEN", "0123456789abcdef")
	text, errs, code := donutwall(t, "add", "-hub", "http://192.168.1.10:8110/")
	if code != 0 || strings.Count(text, " -hub http://192.168.1.10:8110 -token 0123456789abcdef\n") != 2 { // Linux and Windows
		t.Fatalf("exit code %d, %s%s", code, text, errs)
	}
	_, help, _ := donutwall(t, "install", "-h")
	found := 0
	for _, line := range strings.Split(text, "\n") {
		if i := strings.Index(line, " -hub "); i >= 0 {
			line = line[i:] // without the options of curl
		} else if !strings.HasPrefix(line, "  -") {
			continue
		}
		for _, option := range regexp.MustCompile(` -[a-z]+`).FindAllString(line, -1) {
			if found++; !strings.Contains(help, "\n "+option) {
				t.Errorf("install does not know%s", option)
			}
		}
	}
	if found < 6 {
		t.Errorf("found only %d options in\n%s", found, text)
	}
}

// Scripts and people ask for the version in all of these ways.
func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "-version", "--version", "-v"} {
		if out, _, code := donutwall(t, arg); out != version+"\n" || code != 0 {
			t.Errorf("%s: exit code %d, %q", arg, code, out)
		}
	}
}

// People download these files one by one. An old version in one of them would install an old hub or an old collector.
func TestVersionInOtherFiles(t *testing.T) {
	for file, pattern := range map[string]string{
		"docker-compose.yml":  `image: ghcr\.io/the-donut-shop/donutwall[a-z-]*:(\S+)`,
		"install/install.sh":  `(?m)^version=(\S+)`,
		"install/install.ps1": `(?m)^\$version = '(.*?)'`,
	} {
		t.Run(file, func(t *testing.T) {
			text, err := os.ReadFile(file)
			if errors.Is(err, fs.ErrNotExist) {
				t.Skipf("%s does not exist yet", file)
			}
			found := regexp.MustCompile(pattern).FindAllStringSubmatch(string(text), -1)
			if err != nil || len(found) == 0 {
				t.Errorf("no version found, %v", err)
			}
			for _, f := range found {
				if f[1] != version {
					t.Errorf("this is %s, but there it says %s", version, f[0])
				}
			}
		})
	}
}
