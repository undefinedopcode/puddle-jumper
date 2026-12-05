#!/usr/bin/env bash
# Builds puddle-jumper (with libghostty-vt, through zeropoint's
# scripts/build.sh) into OUT, from go.mod's versions only (no go.work).
# Needs Go, pkg-config, the Wayland, EGL, GLESv2, xkbcommon, FreeType and
# fontconfig headers, and Zig 0.17.x unless libghostty-vt is built already
# (ZEROPOINT_BUILD_DIR, default ~/.cache/zeropoint, keeps it; ZIG names
# the Zig to use). ANGLE, for WebGL, goes in OUT's directory's angle/:
# zeropoint's pinned build, downloaded and checked by its
# scripts/angle/fetch.sh (none for this architecture: no WebGL).
#
#   packaging/linux/build-binary.sh OUT
set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
out=${1:?usage: build-binary.sh OUT}
cd "$root"
export GOWORK=off
go mod download github.com/undefinedopcode/zeropoint
zp=$(go list -m -f '{{.Dir}}' github.com/undefinedopcode/zeropoint)
eval "$(bash "$zp/scripts/build.sh" env)"
go build -tags ghostty -trimpath -buildmode=pie -o "$out" .
angle=$(dirname -- "$out")/angle
rm -rf "$angle"
if ! sh "$zp/scripts/angle/fetch.sh" "$angle"; then
  rm -rf "$angle"
  echo "build-binary.sh: no ANGLE, so no WebGL" >&2
fi
