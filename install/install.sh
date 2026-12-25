#!/bin/sh
# Puts this machine on a donutwall: downloads the collector for this system, checks it and installs it.
#
#   curl -fsSL https://github.com/The-Donut-Shop/donutwall/releases/latest/download/install.sh | sudo sh -s -- -hub http://192.168.1.10:8110 -token ...
#
# "donutwall add" on the hub prints this line with everything filled in. The options go to "donutwall install".
# Run it again to update: the settings stay, and no options are needed.
set -eu

version=1.0.0 # the release that this script belongs to

fail() {
  echo "$*" >&2
  exit 1
}

get() {
  if command -v curl >/dev/null; then
    curl -fsSL -o "$2" "$1" || fail "Cannot download $1"
  elif command -v wget >/dev/null; then
    wget -qO "$2" "$1" || fail "Cannot download $1"
  else
    fail "This needs curl or wget."
  fi
}

# In a function, so that nothing runs if the download of this script is cut short.
main() {
  [ "$(uname -s)" = Linux ] || fail "This script is for Linux. For Windows there is install.ps1."
  case $(uname -m) in
    x86_64) file=donutwall-linux-amd64 ;;
    aarch64 | arm64) file=donutwall-linux-arm64 ;;
    armv6l | armv7l | armv8l) file=donutwall-linux-arm ;;
    *) fail "There is no build for $(uname -m). CONTRIBUTING.md says how to make one." ;;
  esac
  from=${DONUTWALL_FROM:-https://github.com/The-Donut-Shop/donutwall/releases/download/v$version}
  dir=$(mktemp -d)
  trap 'rm -rf "${dir:?}"' EXIT
  get "$from/$file" "$dir/$file"
  get "$from/SHA256SUMS" "$dir/SHA256SUMS"
  (cd "$dir" && grep "[ *]$file\$" SHA256SUMS | sha256sum -c - >/dev/null 2>&1) || fail "The download is damaged, please try again."
  chmod +x "$dir/$file"
  "$dir/$file" install "$@"
}

main "$@"
