#!/usr/bin/env bash
# Packages a puddle-jumper binary (packaging/linux/build-binary.sh) as a
# .deb in OUTDIR and makes OUTDIR a flat apt repository
# (packaging/linux/apt-repo.sh), signed with GPG_KEY if it's set. The
# libraries it needs are worked out by dpkg-shlibdeps, so they must be
# installed where this runs; CI packages on Ubuntu 24.04, and the package
# then installs on it and anything newer (Ubuntu 26.04, Debian 13).
#
#   packaging/deb/build.sh BINARY OUTDIR
set -euo pipefail
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(cd "$here/../.." && pwd)
bin=$(realpath "${1:?usage: build.sh BINARY OUTDIR}")
out=$(mkdir -p "${2:?usage: build.sh BINARY OUTDIR}" && cd -- "$2" && pwd)
version=$("$root/packaging/linux/version.sh")
arch=$(dpkg --print-architecture)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
pkg=$work/debian/puddle-jumper   # where dpkg-shlibdeps expects it

"$root/packaging/linux/install-files.sh" "$bin" "$pkg"

mkdir -p "$work/debian" "$pkg/DEBIAN"   # shlibdeps finds the root by DEBIAN
printf 'Source: puddle-jumper\n\nPackage: puddle-jumper\nArchitecture: any\n' > "$work/debian/control"
shlibs=$(cd "$work" && dpkg-shlibdeps -O -e "debian/puddle-jumper/usr/bin/puddle-jumper" | sed -n 's/^shlibs:Depends=//p')

cat > "$pkg/DEBIAN/control" <<CONTROL
Package: puddle-jumper
Version: $version
Architecture: $arch
Maintainer: undefinedopcode <undefinedopcode@users.noreply.github.com>
Installed-Size: $(du -sk --exclude=DEBIAN "$pkg" | cut -f1)
Depends: $shlibs, fontconfig, hicolor-icon-theme
Recommends: tmux, openssh-client
Suggests: atlantis
Section: x11
Priority: optional
Homepage: https://github.com/undefinedopcode/puddle-jumper
Description: Terminal for local shells, tmux and Rex sessions (Wayland)
 PuddleJumper is a terminal built on libghostty: tabs of split panes,
 workspaces, and tmux and Rex (atlantis) sessions as tabs and panes.
 It needs a Wayland desktop.
CONTROL
dpkg-deb --root-owner-group -Zxz --build "$pkg" "$out/puddle-jumper_${version}_${arch}.deb"
"$root/packaging/linux/apt-repo.sh" "$out" PuddleJumper
