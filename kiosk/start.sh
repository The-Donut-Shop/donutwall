#!/bin/sh
# seatd (root) hands the graphics card to cage, a compositor that shows exactly one full-screen window.
# cage and the browser run as an ordinary user.
set -eu
if ! ls /dev/dri/card* >/dev/null 2>&1; then
  echo "There is no graphics card here (/dev/dri/card*), so there is nothing to draw on." >&2
  sleep 60   # Docker starts this again and again
  exit 1
fi
export XDG_RUNTIME_DIR=/run/kiosk
export LIBSEAT_BACKEND=seatd SEATD_VTBOUND=0      # do not touch the server's text consoles
export WLR_LIBINPUT_NO_DEVICES=1                  # no mouse or keyboard is expected
mkdir -p "$XDG_RUNTIME_DIR" && chown kiosk "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR"
rm -f /run/seatd.sock
seatd -u kiosk -l error &
for _ in $(seq 50); do [ -S /run/seatd.sock ] && break; sleep 0.1; done
groups=$(stat -c %g /dev/dri/* 2>/dev/null | grep -vx 0 | sort -u | paste -sd,)   # the host's video and render groups
exec setpriv --reuid=kiosk --regid=kiosk --groups="${groups:-1000}" -- \
  env HOME=/home/kiosk cage -d -- /usr/local/bin/browser.sh
