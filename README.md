# donutwall

Live stats of all your machines on one screen, made for the monitor that hangs on the wall or stands beside your server.

![A donutwall with three machines](docs/img/wall-3.png)

- **One screen, no scrolling.** 1 to 16 machines; the layout adapts by itself ([one](docs/img/wall-1.png), [six](docs/img/wall-6.png), [twelve](docs/img/wall-12.png)).
- **Add a machine with one command.** It appears on the wall a few seconds later. Linux (also Raspberry Pi) and Windows.
- **Tells you when something is wrong:** the internet or a server is down, a container is unhealthy or keeps restarting, a disk is nearly full, something runs hot.
- **Small.** The hub is one program with about 10 MB of memory and no database. A collector needs about 1% of a processor core.
- **Made to be changed:** [names, colours, panels and alarm limits](docs/configuration.md) in one file, [your own panels](docs/panels.md) in a few lines of JavaScript, and [anything that can send JSON](docs/collectors.md) can be a machine.

Just a look, without installing anything: `docker run --rm -p 8110:8110 ghcr.io/the-donut-shop/donutwall`, then open
<http://localhost:8110/?mock>. That page shows made-up machines.

## Start

**1. The hub.** It runs on a Linux machine that is always on, with [Docker Engine](https://docs.docker.com/engine/install/).
Give this machine a fixed address in your router, because all others will send their stats there.

```sh
git clone https://github.com/The-Donut-Shop/donutwall && cd donutwall
echo "TZ=$(timedatectl show -p Timezone --value)" > .env
docker compose up -d
```

Open `http://<address of this machine>:8110`. The wall is still empty, and shows the command for the next step.

**2. The machines.** On the hub, run

```sh
docker exec donutwall-hub donutwall add -hub http://<address of this machine>:8110
```

It prints one line for Linux and one for Windows. Run it on every machine you want to see, also on the hub itself.
For a server, add `-always` at the end: only then does the wall raise an alarm when it is off.

**3. The screen.** Any browser from mid-2023 or later will do (Chrome or Edge 111, Firefox 113, Safari 16.2), in full
screen (F11). If the monitor is plugged into a server without a desktop:

```sh
echo COMPOSE_PROFILES=screen >> .env && docker compose up -d
```

That draws straight on the monitor and brings the picture back by itself after a crash or a power cut.
`docker stop donutwall-screen` gives you the text console back.

For a monitor on another machine than the hub, a Raspberry Pi behind the TV for example, clone the repository there and run

```sh
echo DONUTWALL_HUB=http://192.168.1.10:8110 > .env && docker compose up -d screen
```

## Every day

| | |
|---|---|
| Change names, colours, panels, limits | `cp config/hub.example.json config/hub.json` and edit it; the wall follows within seconds. [All settings](docs/configuration.md) |
| Update the hub and the screen | `git pull && docker compose up -d`. On a machine that has only the screen: `git pull && docker compose up -d screen` |
| Update a collector | run the install line again; it needs no options now |
| A machine is gone for good | on the hub: `docker exec donutwall-hub donutwall remove <id>` |
| Something is wrong with the hub | `docker logs donutwall-hub` |

Everything of yours is in `.env`, `config/` and the Docker volume `donutwall_data`; `git pull` never touches it.

To remove a collector, run on its machine

```sh
sudo /usr/local/bin/donutwall uninstall          # Linux
~/.local/share/donutwall/donutwall uninstall     # Linux, if it was installed without sudo
```
```powershell
& "$env:LOCALAPPDATA\DonutWall\donutwall-agent.exe" uninstall | Out-Host     # Windows
```

and to remove the hub and the screen, after all collectors, `docker compose --profile screen down --rmi all -v`.

## What to know about safety

Donutwall has no login and no encryption. Everyone who can reach port 8110 sees the names of your machines, disks and
containers and when each machine was on. Keep it inside a network you trust: do not forward the port, and use a VPN to look
at it from outside. As a safety net the hub refuses callers from the internet, but that works only over IPv4, and not in
rootless Docker, which hides where a caller comes from.

All collectors share one token, which travels in clear text. Whoever gets it can put false numbers on the wall and take
machines off it, but cannot read files or run anything on your machines.

On a machine with Docker the collector asks the Docker socket for the list of containers. Access to that socket is as good
as root rights. If that is too much, install the collector without `sudo` as a user who may not use Docker: everything
but the containers is still shown.

## Limits

- Graphics cards: NVIDIA on Windows. Nothing on Linux yet.
- Windows: no temperature of the processor, no containers, and the PC is on the wall only while somebody is logged in.
- There is no collector for macOS and no installer for systems without systemd (Unraid, Synology, Alpine), but the
  [program itself runs there](docs/collectors.md#without-systemd).
- The wall shows the last 24 hours. The hub keeps its files for two weeks and nothing longer.

[How to help, build and test](CONTRIBUTING.md) · [MIT licence](LICENSE), with parts of [other projects](THIRD-PARTY.txt)
