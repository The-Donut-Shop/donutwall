// Donutwall shows live stats of all your machines on one always-on screen.
//
//	donutwall hub        receives the stats, keeps 24 hours of history and serves the page
//	donutwall agent      collects this machine's stats and sends them to the hub every second
//	donutwall install    installs the agent on this machine, so that it starts by itself
//	donutwall add        run beside the hub: how to put the next machine on the wall
package main

import (
	"embed"
	"fmt"
	"io/fs"
	"log"
	"os"

	"github.com/The-Donut-Shop/donutwall/internal/agent"
	"github.com/The-Donut-Shop/donutwall/internal/hub"
	"github.com/The-Donut-Shop/donutwall/internal/setup"
)

//go:embed web
var embedded embed.FS

// Version is also in docker-compose.yml and is the name of the release. CI checks that they agree.
const version = "1.0.0"

const usage = `Donutwall %s

  donutwall hub          serve the wall
  donutwall add          show how to put the next machine on the wall     (run it where the hub runs)
  donutwall remove ID    take a machine off the wall                      (run it where the hub runs)

  donutwall install      collect the stats of this machine from now on
  donutwall uninstall    stop that and remove everything
  donutwall agent        collect in the foreground; with -print only show the numbers

"donutwall COMMAND -h" lists the options of a command.
`

func main() {
	log.SetFlags(0) // systemd and Docker add the time
	cmd, args := "", []string{}
	if len(os.Args) > 1 {
		cmd, args = os.Args[1], os.Args[2:]
	}
	page, err := fs.Sub(embedded, "web")
	if err != nil {
		log.Fatal(err)
	}
	switch cmd {
	case "hub":
		err = hub.Run(args, page)
	case "health":
		err = hub.Health(args)
	case "add":
		err = hub.Add(args)
	case "remove":
		err = hub.Remove(args)
	case "agent":
		err = agent.Run(args)
	case "install":
		err = setup.Install(args)
	case "uninstall":
		err = setup.Uninstall(args)
	case "version", "-version", "--version", "-v":
		fmt.Println(version)
	case "", "help", "-h", "-help", "--help":
		fmt.Printf(usage, version)
	default:
		fmt.Fprintf(os.Stderr, usage, version)
		os.Exit(2)
	}
	if err != nil {
		if cmd == "install" || cmd == "uninstall" { // on Windows only this can be seen
			fmt.Println(err)
		} else {
			log.Print(err)
		}
		os.Exit(1)
	}
}
