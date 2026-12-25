# One web page, full screen on the monitor, drawn straight through the graphics chip. The machine needs no desktop.
FROM debian:trixie-slim
LABEL org.opencontainers.image.source="https://github.com/The-Donut-Shop/donutwall" \
      org.opencontainers.image.description="Shows a donutwall on the monitor of a server without a desktop"
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      cage seatd chromium libgl1-mesa-dri libegl1 libgles2 grim curl ca-certificates tini fonts-dejavu-core \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --uid 1000 kiosk
COPY start.sh browser.sh /usr/local/bin/
RUN chmod 755 /usr/local/bin/start.sh /usr/local/bin/browser.sh
ENTRYPOINT ["tini", "--", "/usr/local/bin/start.sh"]
