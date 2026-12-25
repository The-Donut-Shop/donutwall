# Helping

Bug reports, ideas and pull requests are welcome. For a bug, say which system it is and add what `docker logs donutwall-hub`
or `donutwall agent -print` shows (see [settings](docs/configuration.md#the-machine-itself-agentjson)). For something larger, open an issue first, so that nobody works for nothing.

## How it is built

```
collector on every machine  --JSON, once a second-->  hub  --events, once a second-->  page in a browser
```

| | |
|---|---|
| `main.go` | the commands, and the page that is built into the program |
| `internal/wire` | the message from a collector to the hub, and what is done with nonsense in it |
| `internal/agent` | the collector, one file per system |
| `internal/setup` | `donutwall install` and `uninstall` |
| `internal/hub` | receiving, history, ping, alerts, names and colours, serving |
| `web/` | the page: plain JavaScript modules, no framework and nothing to build |
| `kiosk/` | the container that draws the page straight on a monitor |
| `tools/` | for development and CI |

[Settings](docs/configuration.md), [message](docs/collectors.md), [panels](docs/panels.md).

## Try it

You need Go 1.26 or newer, and for the page Node and Chrome.

```sh
go run . hub -web web                  # http://127.0.0.1:8110, the page follows when you edit it
go run . agent -print                  # what this machine would send
node tools/serve.js                    # only the page, with made-up machines
```

```sh
go test ./...                          # CI also runs this with -race
npm ci --prefix tools                  # once
node tools/check.js                    # the page with 0 to 16 machines and in every state: errors, cut-off text, load
node tools/shot.js "/?mock=5" a.png    # a picture of it
tools/build.sh                         # the programs for all systems, in build/
CGO_ENABLED=0 GOOS=linux GOARCH=riscv64 go build .      # for a processor that the releases leave out
```

CI also does what the README says on fresh Linux and Windows machines: start the hub, install a collector, look at the page,
remove it.

## What matters here

- **It runs day and night on small computers.** No animations. Measure what a change costs.
- **It must come back by itself** after a power cut, with a wrong clock, a slow disk or without internet.
- **Unknown is not zero.** What was not measured is a dash or a gap.
- **Everything on one screen,** calm and readable from a few steps away, with 1 and with 16 machines.
- **Few dependencies.** Two Go modules, none for the page.
- **Old and new parts work together.** Never change the meaning or type of a field in a message or in a file; add a new one.

## A release

1. `tools/version.sh 1.2.3 --set` writes the version into all files that need it. Commit that.
2. `git tag v1.2.3 && git push origin main v1.2.3`. GitHub builds the programs and images and checks that everybody can
   download them.
