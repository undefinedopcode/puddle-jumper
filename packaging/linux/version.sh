#!/usr/bin/env bash
# The package version, for pacman, dpkg and rpm alike: the app's version
# (appVersion in about.go), the commits on this branch and the commit,
# 0.1.0.r175.gabcdef0. So every build from a newer commit is a newer
# package. (No "+" or "~": GitHub renames release assets with them.)
set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
v=$(sed -n 's/^const appVersion = "\([0-9.]*\)"$/\1/p' "$root/about.go")
[[ -n $v ]] || { echo "version.sh: no appVersion in about.go" >&2; exit 1; }
echo "$v.r$(git -C "$root" rev-list --count HEAD).g$(git -C "$root" rev-parse --short=7 HEAD)"
