# Settings

There are two places, both optional and both yours: `git pull` never touches them.

- **`.env`** is for what Docker needs: time zone, port, screen, token, data folder. [`.env.example`](../.env.example)
  explains every line. After a change: `docker compose up -d`.
- **`config/`** is for the wall: `hub.json`, `custom.css` and your own panels. The wall follows within seconds after you
  save a file.

## config/hub.json

`cp config/hub.example.json config/hub.json` gives you a file with all settings at their defaults. You can delete what you
do not change. A mistake does not take the wall down: it goes on with the defaults and says at the top what is wrong.

```json
{
  "title": "My Lab",
  "machines": [
    { "id": "nas", "name": "Media Server", "color": "violet", "always": true },
    { "id": "desk", "name": "My Desktop" }
  ],
  "panels": [["cpu"], ["storage", "memory"], ["network"], ["internet", "containers"]],
  "alerts": { "diskWarn": 85, "ignoreContainers": ["test-*"] }
}
```

| | |
|---|---|
| `title` | what stands at the top left |
| `tz` | time zone for the clock and for "today", like `Europe/Berlin`; default: `TZ` in `.env` |
| `machines` | order, names and colours, see below |
| `join` | `false`: only the machines listed here may be on the wall |
| `panels` | which panels, see below |
| `ping` | internet addresses to ping once a second; the second one is used when the first does not answer. `[]`: do not watch the internet |
| `router` | `"auto"`: the router that your machines use. Or its address, or `""` to leave it out |
| `public` | `true`: also answer callers from the internet. Read [what to know about safety](../README.md#what-to-know-about-safety) first |
| `alerts` | when something is a problem, see below |

### Machines

A machine does not have to be listed. Whoever has the token gets a place, in the order of joining, with its host name and
the next free colour, and keeps them. An entry gives it a fixed place before all others and overrides what it says about itself:

| | |
|---|---|
| `id` | the one its collector uses; the wall's address with `/api/state` at the end shows them all |
| `name` | what the wall calls it |
| `short` | for tables and legends; default: worked out from the names, so that "Media Server" and "Game Server" become "Media" and "Game" |
| `color` | `blue`, `pink`, `violet`, `olive`, `rose`, `aqua`, `brown`, `lavender`, or any other like `#2ca9e4` |
| `always` | `true`: it should never be off, and the wall raises an alarm when it is. `false`: being off is fine |

The eight colours were chosen to stay apart from each other, also for colour-blind eyes, and from green, amber and red,
which mean good, warning and problem. From the ninth machine on they are used a second time, with a hollow square.

### Panels

A list of columns from left to right, at most four. Each has one panel, or two on top of each other. Without this setting
you get `[["cpu"], ["storage"], ["network"], ["internet", "containers"]]`, and `memory` in the place of `containers` if no
machine runs Docker.

There are `cpu`, `storage`, `network`, `internet`, `containers`, `memory`, `graphics` and `temperature`.
[Write your own](panels.md), or replace one of these with your version of it.

### Alerts

A limit of 0 switches that alert off.

| | default | |
|---|---|---|
| `memory` | 93 | percent, for 2 minutes |
| `cpuTemp`, `gpuTemp` | 85, 88 | °C, for 30 seconds |
| `diskWarn`, `diskFull` | 90, 95 | percent, for a warning and for a red alarm |
| `pingLoss` | 20 | percent of the pings of the last minute |
| `bootMinutes` | 45 | for so long after a start "unhealthy" containers count as "still loading". A slow disk with many containers needs that |
| `ignoreContainers` | none | names of containers whose health does not matter; `*` stands for anything |

There are also alerts without a limit: the internet or the router does not answer, a machine with `always` is silent for 30
seconds, a container has been unhealthy or restarting again and again for 3 minutes, Docker does not answer, a disk cannot
keep up, a disk from the list in `agent.json` is missing, two machines use the same id, the hub cannot save its history.

## config/custom.css

Is loaded after [`web/style.css`](../web/style.css). The colours are variables, so a few lines go a long way:

```css
:root { --page: #000; --panel: #111; --edge: #222; }
```

## The machine itself: agent.json

The installer writes it and never changes what you add. It is in `/etc/donutwall/`, without root rights in
`~/.local/share/donutwall/`, on Windows in `%LOCALAPPDATA%\DonutWall\`. Restart the collector after a change:
`sudo systemctl restart donutwall-agent`, `systemctl --user restart donutwall-agent`, or log in to Windows again.

| | |
|---|---|
| `hub`, `token` | where to send the stats |
| `id`, `name`, `always` | as above; what `hub.json` says wins |
| `disks` | `[{ "path": "/", "name": "System" }, { "path": "/mnt/films", "name": "Films" }]`: which disks to show. Default: every real disk and ZFS pool that is mounted. A disk that is listed here and not mounted raises an alarm |
| `iface` | the network card to measure, like `enp1s0`. Default: the one that leads to the router |

To see what a machine sends, and whether `agent.json` has a mistake:

```sh
sudo /usr/local/bin/donutwall agent -print                                   # Linux
~/.local/share/donutwall/donutwall agent -print                              # Linux, if it was installed without sudo
& "$env:LOCALAPPDATA\DonutWall\donutwall-agent.exe" agent -print | Out-Host  # Windows, in PowerShell
```

Its log is in `journalctl -u donutwall-agent` (with `--user` if it was installed without `sudo`), on Windows in `agent.log`
beside `agent.json`.

## If something does not work

**The wall opens on the hub, but not on other machines.** A firewall blocks the port. On the hub, one of these helps:
`sudo ufw allow 8110/tcp`, or `sudo firewall-cmd --permanent --add-port=8110/tcp && sudo firewall-cmd --reload`.

**"This server may not ping".** Docker allows it, but not rootless Docker, Podman and some virtual machines. Set
`"ping": []`, and the wall no longer watches the internet. If the hub runs without Docker, this allows it for good:
`echo 'net.ipv4.ping_group_range = 0 2147483647' | sudo tee /etc/sysctl.d/90-ping.conf && sudo sysctl --system`.

**The containers of a machine are missing.** Its collector was installed without `sudo`, and this user may not use Docker.
[Remove it](../README.md#every-day) and install it with `sudo`.

**Containers without memory.** Raspberry Pi OS does not count it. Add `cgroup_enable=memory` to the line in
`/boot/firmware/cmdline.txt` and restart.

**A disk is missing in the list.** Only real disks are found by themselves. Write network folders and pools like mergerfs
under `disks` in `agent.json`, together with all other disks that you want to see: this list takes the place of the
automatic one.

**The screen stays dark.** `docker logs donutwall-screen` says why. The machine must not run a desktop: that one holds the
monitor. With a desktop, open the wall in its browser instead.

**"A collector at ... has a wrong token".** The hub was set up anew and has another token now. Run `donutwall add` on it and
use the new line on that machine.

**The hub moves to another server.** Copy the folder with `.env` and `config/`, and put `DONUTWALL_TOKEN=` with the old token
into `.env`: it is in the lines that `donutwall add` prints. The history, and the order and colours of machines that are not
in `hub.json`, are in the Docker volume: `docker compose cp hub:/data ./data` on the old server gets them, and
`DONUTWALL_DATA=./data` in `.env` uses that folder on the new one. If the address of the hub changes, run the install line
with the new address on every machine.
