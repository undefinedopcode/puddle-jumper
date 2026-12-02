#!/bin/sh
# Builds PuddleJumper for macOS and wraps it in PuddleJumper.app, with its
# icon and version (zeropoint's bundler; ad hoc signed):
#
#   scripts/bundle-mac.sh [out-dir]    (default: bin)
set -eu
cd "$(dirname "$0")/.."
out=${1:-bin}
GOWORK=off go mod download github.com/undefinedopcode/zeropoint
zp=$(GOWORK=off go list -m -f '{{.Dir}}' github.com/undefinedopcode/zeropoint)
[ -n "$zp" ] || { echo "bundle-mac: zeropoint's module isn't to be found" >&2; exit 1; }
eval "$(bash "$zp/scripts/build.sh" env)"
version=$(sed -n 's/^const appVersion = "\(.*\)"/\1/p' about.go)
mkdir -p "$out"
GOWORK=off go build -tags ghostty -o "$out/puddle-jumper" .
GOWORK=off go run github.com/undefinedopcode/zeropoint/cmd/zeropoint-bundle \
	-name PuddleJumper -id dev.undefinedopcode.puddle-jumper -version "$version" \
	-icon icons/app/puddle-jumper-1024.png -o "$out/PuddleJumper.app" "$out/puddle-jumper"
