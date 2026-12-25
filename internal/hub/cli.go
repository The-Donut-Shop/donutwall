package hub

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// The commands that are run beside a running hub: health, add, remove.

// local is the address of the hub on this machine.
func local() string {
	host, port, err := net.SplitHostPort(defaultListen())
	if err != nil {
		return "http://127.0.0.1:8110"
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// whole turns what somebody types after -hub, like "192.168.1.10:8110", into an address.
func whole(at string) string {
	if at != "" && !strings.Contains(at, "://") {
		at = "http://" + at
	}
	return strings.TrimRight(at, "/")
}

var client = &http.Client{Timeout: 3 * time.Second}

// Health is the command "donutwall health", for Docker.
func Health(args []string) error {
	fl := flag.NewFlagSet("health", flag.ExitOnError)
	at := fl.String("hub", local(), "hub to check")
	fl.Parse(args)
	res, err := client.Get(whole(*at) + "/api/state")
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New(res.Status)
	}
	return nil
}

// Remove is the command "donutwall remove".
func Remove(args []string) error {
	fl := flag.NewFlagSet("remove", flag.ExitOnError)
	at := fl.String("hub", local(), "the running hub")
	data := fl.String("data", "data", "folder with the token")
	fl.Usage = func() {
		fmt.Fprintln(fl.Output(), "usage: donutwall remove <id>    takes a machine off the wall")
		fl.PrintDefaults()
	}
	fl.Parse(args)
	if fl.NArg() != 1 {
		fl.Usage()
		os.Exit(2)
	}
	token, err := loadToken(*data, false)
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", whole(*at)+"/api/remove?id="+url.QueryEscape(fl.Arg(0)), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if msg, _ := io.ReadAll(io.LimitReader(res.Body, 500)); res.StatusCode != http.StatusNoContent {
		return errors.New(string(bytes.TrimSpace(msg)))
	}
	fmt.Println(fl.Arg(0), "is off the wall")
	return nil
}

// Releases is where the installers and the programs for all systems come from.
const Releases = "https://github.com/The-Donut-Shop/donutwall/releases"

// Add is the command "donutwall add": it prints what to run on the next machine.
func Add(args []string) error {
	fl := flag.NewFlagSet("add", flag.ExitOnError)
	at := fl.String("hub", "", "address of the hub as the other machines see it, e.g. http://192.168.1.10:8110")
	data := fl.String("data", "data", "folder with the token")
	fl.Parse(args)
	token, err := loadToken(*data, false)
	if err != nil {
		return fmt.Errorf("no token yet, start the hub first: %w", err)
	}
	if *at == "" {
		*at = whereabouts(token)
	}
	if *at == "" {
		return errors.New("say how other machines reach this hub, for example\n\n  donutwall add -hub http://192.168.1.10:8110\n\nThe empty wall shows this line with the right address.")
	}
	fmt.Print(instructions(whole(*at), token))
	return nil
}

// whereabouts asks the running hub under which address its collectors reach it. In a container that is the only way to know.
func whereabouts(token string) string {
	req, _ := http.NewRequest("GET", local()+"/api/address", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if res, err := client.Do(req); err == nil {
		defer res.Body.Close()
		if b, _ := io.ReadAll(io.LimitReader(res.Body, 300)); res.StatusCode == 200 && len(b) > 0 {
			return string(b)
		}
	}
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return ""
		}
	}
	conn, err := net.Dial("udp4", "1.1.1.1:9") // sends nothing, only picks the network card
	if err != nil {
		return ""
	}
	defer conn.Close()
	_, port, err := net.SplitHostPort(defaultListen())
	if err != nil {
		port = "8110"
	}
	return "http://" + net.JoinHostPort(conn.LocalAddr().(*net.UDPAddr).IP.String(), port)
}

func instructions(at, token string) string {
	from := Releases + "/latest/download" // not a certain version, so that the same line also updates; old and new get along
	return fmt.Sprintf(`Run this on every machine that you want to see on the wall, also on this one.

Linux:

  curl -fsSL %[1]s/install.sh | sudo sh -s -- -hub %[2]s -token %[3]s

  (Leave out "sudo" if you are root. Without root rights it also works, but then the containers may be missing.)

Windows, in PowerShell:

  & ([scriptblock]::Create((irm %[1]s/install.ps1))) -hub %[2]s -token %[3]s

You can add this at the end of the line:

  -name "Media Server"   what the wall calls it (else its host name)
  -always                for a server: raise an alarm when it is off

Whoever knows the token can put things on your wall, so keep it to yourself.
`, from, at, token)
}
