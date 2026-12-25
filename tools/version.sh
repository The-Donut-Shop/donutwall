#!/bin/sh
# The version of a release stands in a few files that people download separately. This checks that they agree:
#   tools/version.sh 1.2.3
# and this changes all of them:
#   tools/version.sh 1.2.3 --set
set -eu
cd "$(dirname "$0")/.."
new=$1
echo "$new" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || { echo "$new is not a version like 1.2.3" >&2; exit 1; }
if [ "${2:-}" = --set ]; then
  sed -i "s/^const version = \".*\"/const version = \"$new\"/" main.go
  sed -i "s|\(ghcr.io/the-donut-shop/donutwall[a-z-]*\):[0-9.]*|\1:$new|" docker-compose.yml
  sed -i "s/^version=[0-9.]*/version=$new/" install/install.sh
  sed -i "s/^\$version = '[0-9.]*'/\$version = '$new'/" install/install.ps1
fi
wrong=0
check() { # file, number of places, text
  [ "$(grep -cF "$3" "$1")" = "$2" ] || { echo "$1 does not say $3" >&2; wrong=1; }
}
check main.go 1 "const version = \"$new\""
check docker-compose.yml 1 "ghcr.io/the-donut-shop/donutwall:$new"
check docker-compose.yml 1 "ghcr.io/the-donut-shop/donutwall-screen:$new"
check install/install.sh 1 "version=$new "
check install/install.ps1 1 "\$version = '$new'"
exit $wrong
