# Collectors

A collector is anything that sends a small JSON message to the hub about once a second. The one that belongs to donutwall
runs on Linux and Windows. For a router, a NAS, a phone or a weather station you can write your own in any language.

## The message

```
POST http://<hub>:8110/api/push
Authorization: Bearer <token>

{ "id": "router", "name": "Router", "cpu": 12.5 }
```

This is a complete message: the machine appears on the wall. Only `id` is required. **Leave out what you do not measure.**
The wall then shows a dash or nothing. A 0 is shown as a 0.

The hub answers `204` if all is well. `400` says what is wrong with the message, `401` means a wrong token, `403` that this
machine may not join, and `409` that another machine is already sending under this id. Fields that the hub does not know
are ignored.

```sh
# a complete collector for a machine that has a shell, curl and nothing else
while true; do
  free -b | awk '/^Mem/ { printf "{\"id\": \"router\", \"name\": \"Router\", \"every\": 5, \"mem\": {\"used\": %s, \"total\": %s}}", $3, $2 }' |
    curl -s -m 4 http://192.168.1.10:8110/api/push -H "Authorization: Bearer $TOKEN" -d @-
  sleep 5
done
```

| field | |
|---|---|
| `id` | 1 to 32 characters out of `a-z 0-9 - _`, beginning with a letter or digit; not `wan` or `hub` |
| `name` | what the wall calls it, at most 40 characters. `hub.json` wins |
| `every` | seconds between two messages, if not 1, at most 60. The hub is that much more patient |
| `always` | `true`: raise an alarm when it is off. `hub.json` wins |
| `run` | any text that is different after every start. With it the hub notices two machines with the same id |
| `gateway` | address of the router this machine uses, so that the hub can watch it |
| `uptime` | seconds |
| `cpuModel`, `gpuModel` | short names |
| `cpu` | percent, 0 to 100 |
| `cores` | the same for every thread: `[12, 3, 55, 8]` |
| `mhz`, `temp`, `load` | clock, °C of the processor, load average |
| `mem` | `{ "used", "cached", "total" }` in bytes; `used` without the file cache |
| `swap` | `{ "used", "total" }` in bytes |
| `disks` | `[{ "name", "used", "total", "kind" }]` in bytes, kind `ssd` or `hdd`. `total` is needed: without it, or with 0, the wall says that this disk is missing |
| `io` | all disks together: `{ "rd", "wr", "busy" }` in bytes per second; busy = percent of the time the busiest one worked |
| `net` | `{ "rx", "tx", "link", "rxTot", "txTot" }`: bytes per second, Mbit/s of the cable, and the bytes since the machine started, from which the hub makes "today". Without the last two it adds up the speed |
| `gpu` | `{ "pct", "memUsed", "memTotal", "temp", "watts", "wattsMax", "fan" }` |
| `psi` | `{ "cpu", "io", "mem" }`: percent of the last 10 seconds in which work stood still waiting for this (Linux: `/proc/pressure`) |
| `ctr` | containers: `{ "running", "stopped", "unhealthy", "starting", "ready", "list" }`; the list alone is enough. `ready: false` = Docker does not answer. Each in the list: `{ "name", "cpu", "mem", "health", "loops" }`, cpu in percent of the whole machine, health `healthy`, `unhealthy`, `starting` or empty, `loops: true` = it keeps being restarted |

A message may have up to 256 kB. The hub takes at most 32 disks and 300 containers per machine.

## Without systemd

`donutwall install` writes a systemd service. Where there is none, it puts the program and its settings in place, checks
that the hub takes the machine, and prints the line that starts the collector. Have the system run that line at every
start, in the background:

- Alpine: write it into `/etc/local.d/donutwall.start` with ` &` at its end, make the file executable, and
  `rc-update add local`.
- Synology: a triggered task "Boot-up" in the Task Scheduler.

Unraid keeps its system folders in memory, and on TrueNAS they cannot be written. There, take the program from the
[releases](https://github.com/The-Donut-Shop/donutwall/releases), put it on a disk and make it executable
(`chmod +x donutwall-linux-amd64`). Put an `agent.json`

```json
{ "id": "tower", "name": "Tower", "hub": "http://192.168.1.10:8110", "token": "..." }
```

beside it. Have this run at every start, on Unraid with the plugin User Scripts, on TrueNAS under Init/Shutdown Scripts. It
needs the full paths:

```sh
/mnt/user/appdata/donutwall/donutwall-linux-amd64 agent -config /mnt/user/appdata/donutwall/agent.json &
```

## Another operating system for the built-in collector

`internal/agent/collect_linux.go` and `collect_windows.go` each have a type with the method `sample`, which returns the
message above as a Go struct, and four small functions: `newCollector`, `singleInstance`, `logToFile` and `Places`. Write a
third file with these for macOS or FreeBSD, and take the system out of the first line of `collect_other.go`. An installer
for it would go into `internal/setup` in the same way.

Rules that have proved themselves: no administrator rights, no other program started every second, and "I do not know" is
`nil` and never 0.
