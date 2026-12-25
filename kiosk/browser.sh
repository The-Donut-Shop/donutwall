#!/bin/sh
# Shows the page and keeps an eye on it. When this script ends, the container ends and Docker starts it afresh.
HUB=${DONUTWALL_HUB:-http://127.0.0.1:8110}
HUB=${HUB%/}

waited=0
until curl -fs -o /dev/null -m 3 "$HUB/api/state"; do
  [ $((waited % 60)) = 0 ] && echo "$(date -u +%FT%TZ) waiting for the hub at $HUB"
  waited=$((waited + 1))
  sleep 1
done
rm -rf /tmp/profile
chromium --kiosk --user-data-dir=/tmp/profile --ozone-platform=wayland \
  --no-sandbox --test-type \
  --no-first-run --no-default-browser-check --noerrdialogs --disable-infobars \
  --disable-session-crashed-bubble --hide-crash-restore-bubble --password-store=basic \
  --disable-background-networking --disable-component-update --disable-sync --disable-extensions --disable-breakpad \
  --disable-features=Translate,MediaRouter,OptimizationHints,AutofillServerCommunication,Vulkan \
  --enable-gpu-rasterization --ignore-gpu-blocklist \
  --disable-dev-shm-usage --hide-scrollbars --disk-cache-size=10485760 \
  "$HUB/?screen" 2>/dev/null &
browser=$!

# The page tells the hub that it is drawing. If the hub answers but has heard nothing from this address for a minute and
# a half, the page has crashed or frozen.
bad=0
sleep 45
while kill -0 $browser 2>/dev/null; do
  code=$(curl -s -o /dev/null -m 3 -w '%{http_code}' "$HUB/api/alive")
  # Without a monitor nothing is drawn, and that is no reason to restart.
  if [ "$code" = 503 ] && grep -qsx connected /sys/class/drm/card*-*/status; then bad=$((bad + 1)); else bad=0; fi
  if [ $bad -ge 5 ]; then
    echo "$(date -u +%FT%TZ) the page stopped drawing, restarting the browser"
    kill $browser; sleep 3; kill -9 $browser 2>/dev/null
    (sleep 10; kill -9 $PPID) &   # if cage itself hangs it would never notice: end it too, so that Docker starts afresh
    break
  fi
  sleep 10
done
echo "$(date -u +%FT%TZ) browser ended"
