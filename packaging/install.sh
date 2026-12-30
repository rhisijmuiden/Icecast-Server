#!/bin/sh
# Install the latest release of this Icecast edition on Debian or Ubuntu.
#   curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/Icecast-Server/master/packaging/install.sh | sudo sh
set -eu

main() {
	repo=https://github.com/rhisijmuiden/Icecast-Server/releases/latest/download
	[ "$(id -u)" = 0 ] || { echo "Run this as root, for example with sudo." >&2; exit 1; }
	command -v dpkg >/dev/null || { echo "This installer is for Debian and Ubuntu." >&2; exit 1; }
	codename=$(. /etc/os-release && echo "${VERSION_CODENAME:-}")
	arch=$(dpkg --print-architecture)
	command -v curl >/dev/null || { apt-get update && apt-get install -y curl ca-certificates; }

	dir=$(mktemp -d)
	trap 'rm -rf "$dir"' EXIT
	chmod 755 "$dir"
	cd "$dir"
	curl -fsSL "$repo/SHA256SUMS" -o SHA256SUMS
	file=$(awk '{print $2}' SHA256SUMS | grep "_${codename}_${arch}\.deb\$" || true)
	if [ -z "$file" ]; then
		echo "There is no package for $codename on $arch. Available:" >&2
		awk '{print "  " $2}' SHA256SUMS >&2
		exit 1
	fi
	echo "Downloading $file"
	curl -fsSL "$repo/$file" -o "$file"
	grep " $file\$" SHA256SUMS | sha256sum -c -
	apt-get update
	# Read questions from the terminal, because stdin is this script.
	if [ -r /dev/tty ] && [ -t 1 ]; then
		apt-get install -y "./$file" </dev/tty
	else
		DEBIAN_FRONTEND=noninteractive apt-get install -y "./$file"
	fi
}

main
