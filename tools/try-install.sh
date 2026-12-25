#!/bin/sh
# Does what the README says, for real: installs, updates and removes the collector with the files from build/, and changes
# the settings of a hub that was started with "docker compose up -d". CI runs this on a machine that is thrown away
# afterwards. Do not run it on a machine that you care about.
# shellcheck disable=SC2024 # the redirections are meant for this script, not for sudo
set -eu
cd "$(dirname "$0")/.."

hub=http://$(hostname -I | cut -d' ' -f1):8110
export DONUTWALL_FROM="file://$PWD/build"

state() { curl -fsS "$hub/api/state"; }
want() { # what it should be, what to look at; the wall may need a few seconds for it
  got=
  for _ in $(seq 15); do
    got=$(state 2>/dev/null | jq -c "$2") || true
    if [ "$got" = "$1" ]; then
      echo "ok: $2 is $1"
      return
    fi
    sleep 1
  done
  echo "expected $1 but got $got for $2"
  state | jq .
  docker logs donutwall-hub
  exit 1
}
say() {
  echo
  echo "=== $*"
}

say "an empty wall, and the hub tells how to go on"
want '[]' .order
if docker exec donutwall-hub donutwall add; then exit 1; fi # it cannot know its address yet
docker exec donutwall-hub donutwall add -hub "$hub" | tee /tmp/add
grep -q -- "-hub $hub -token " /tmp/add
options=$(grep -o -- '-hub .*' /tmp/add | head -1)

say "root: the line from the README"
# shellcheck disable=SC2086 # the options are several words
sudo --preserve-env=DONUTWALL_FROM sh -s -- $options -id server -name "Home Server" -always <install/install.sh
want '["server"]' .order
want '"Home Server"' .m.server.name
want true .m.server.always
want true '.m.server.online and .m.server.cpu != null and .m.server.mem.total > 1e9 and (.m.server.disks | length) > 0 and .m.server.net.rxDay >= 0'
want true '.m.server.ctr.ready and (.m.server.ctr.list | map(.name) | index("donutwall-hub")) != null'
want true '.m.server.ctr.list | map(select(.name == "donutwall-hub"))[0].mem > 1e6'
[ "$(sudo stat -c %a /etc/donutwall/agent.json)" = 600 ]
systemctl show donutwall-agent -p MainPID,CapabilityBoundingSet,ProtectSystem,ExecMainStatus

say "from now on the hub knows its address"
docker exec donutwall-hub donutwall add | grep -q -- "-hub $hub -token "

say "again without options: an update that keeps everything"
sudo --preserve-env=DONUTWALL_FROM sh <install/install.sh
want '["server"]' .order
want '"Home Server"' .m.server.name

say "a second collector for this machine, without root rights, is refused"
# shellcheck disable=SC2086
if sh -s -- $options <install/install.sh; then
  echo "that should not work"
  exit 1
fi

say "a wrong token says so and changes nothing"
if sudo donutwall install -hub "$hub" -token wrong-wrong-wrong >/tmp/wrong 2>&1; then exit 1; fi
grep -i token /tmp/wrong
want true .m.server.online

say "settings: the hub follows by itself, and a mistake does not take the wall down"
echo '{ "title": "My Lab", "machines": [{ "id": "server", "color": "rose" }] }' >config/hub.json
want '"My Lab"' .wall.title
want '"#ff96ae"' .m.server.color
want true .m.server.online
echo '{ "title": "My Lab", }' >config/hub.json
want true '.alerts | map(.text) | any(contains("hub.json is not used: line 1"))'
want true .m.server.online
rm config/hub.json
want false '.alerts | map(.text) | any(contains("hub.json"))'

say "a restart forgets nothing"
sleep 61 # a whole minute goes into the history
docker restart donutwall-hub
want '["server"]' .order
want true .m.server.online
curl -fsSN -m 5 "$hub/api/stream" >/tmp/stream || true
[ "$(grep -m1 '^data: ' /tmp/stream | cut -c7- | jq '.day.server.cpu | map(select(. != null)) | length')" -ge 1 ]

say "remove it"
sudo donutwall uninstall
want '[]' .order
if systemctl cat donutwall-agent >/dev/null 2>&1 || [ -e /etc/donutwall ] || [ -e /usr/local/bin/donutwall ]; then
  echo "something is left"
  exit 1
fi

say "without root rights"
sudo loginctl enable-linger "$(id -un)" # nobody is logged in on a CI machine
sleep 3
# shellcheck disable=SC2086
sh -s -- $options -id desk <install/install.sh
want '["desk"]' .order
want true .m.desk.online
XDG_RUNTIME_DIR=/run/user/$(id -u) systemctl --user is-active donutwall-agent
~/.local/share/donutwall/donutwall uninstall
want '[]' .order

say "the collector from docs/collectors.md, made of a shell and curl"
sed -n '/^# a complete collector/,/^done$/p' docs/collectors.md | sed "s|http://192.168.1.10:8110|$hub|" >/tmp/own.sh
TOKEN=$(echo "$options" | sed 's/.*-token //') timeout 12 sh /tmp/own.sh || true
want '"Router"' .m.router.name
want true '.m.router.mem.total > 1e9 and .m.router.cpu == null'
sleep 16
docker exec donutwall-hub donutwall remove router
want '[]' .order

say "and once more, so that the page has something to show"
# shellcheck disable=SC2086
sudo --preserve-env=DONUTWALL_FROM sh -s -- $options -name "Test Machine" <install/install.sh
want 1 '.order | length'
