#!/bin/sh
# Builds the program for all systems into build/, as it is released.
set -eu
cd "$(dirname "$0")/.."
mkdir -p build

one() { # file, system, processor, more linker flags
  echo "$1"
  CGO_ENABLED=0 GOOS=$2 GOARCH=$3 GOARM=6 go build -trimpath -ldflags "-s -w ${4:-}" -o "build/$1" .
}
one donutwall-linux-amd64 linux amd64
one donutwall-linux-arm64 linux arm64
one donutwall-linux-arm linux arm # ARMv6: every Raspberry Pi
one donutwall-windows-amd64.exe windows amd64 -H=windowsgui # without a console window

cp install/install.sh install/install.ps1 build/
cd build
sha256sum donutwall-linux-amd64 donutwall-linux-arm64 donutwall-linux-arm donutwall-windows-amd64.exe >SHA256SUMS
