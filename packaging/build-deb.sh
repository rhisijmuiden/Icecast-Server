#!/bin/bash
# Build the Debian package for the system this runs on.
# usage: packaging/build-deb.sh [version]      result: dist/icecast-server_<version>_<codename>_<arch>.deb
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:-$(cat VERSION)}
codename=$(. /etc/os-release && echo "$VERSION_CODENAME")
arch=$(dpkg --print-architecture)
date=$(date -R -d "@${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || date +%s)}")

for f in m4/xiph_net.m4 src/common/avl/avl.c; do
  [ -e "$f" ] || { echo "missing $f, run: git submodule update --init" >&2; exit 1; }
done
printf 'icecast-server (%s) unstable; urgency=medium\n\n  * See the release notes on GitHub.\n\n -- RHIS <noreply@rhis.nl>  %s\n' \
  "$version" "$date" > debian/changelog
dpkg-buildpackage -b -us -uc
mkdir -p dist
# GitHub turns "~" in file names into ".", so do that here.
mv "../icecast-server_${version}_${arch}.deb" "dist/icecast-server_${version//\~/.}_${codename}_${arch}.deb"
rm -f "../icecast-server_${version}_${arch}".{buildinfo,changes}
ls -l dist
