#!/bin/sh

set -eu

version=${1:-}
output=${2:-dist}
go_command=${GO:-go}

if ! printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$'; then
	echo "version must use a tag such as v0.1.0" >&2
	exit 1
fi
if [ -e "$output" ]; then
	echo "$output already exists; remove it before building a release" >&2
	exit 1
fi

mkdir -p "$output"
release_version=${version#v}

cleanup() {
	for architecture in arm64 amd64; do
		rm -rf "$output/arag_${release_version}_darwin_${architecture}"
	done
}
trap cleanup EXIT HUP INT TERM

for architecture in arm64 amd64; do
	package="arag_${release_version}_darwin_${architecture}"
	package_directory="$output/$package"
	archive="$output/$package.tar.gz"

	mkdir -p "$package_directory"
	CGO_ENABLED=0 GOOS=darwin GOARCH="$architecture" "$go_command" build \
		-trimpath \
		-ldflags "-s -w -X main.version=$version" \
		-o "$package_directory/arag" \
		./cmd/arag
	cp README.md CONTRIBUTING.md LICENSE SECURITY.md "$package_directory/"
	cp -R docs "$package_directory/"
	tar -C "$output" -czf "$archive" "$package"
done

(
	cd "$output"
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum arag_*.tar.gz > checksums.txt
	else
		shasum -a 256 arag_*.tar.gz > checksums.txt
	fi
)
