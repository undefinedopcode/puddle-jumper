#!/usr/bin/env bash
# Installs a built puddle-jumper binary and what the desktop needs to list
# it (its launcher and icon) under DESTDIR, as /usr: the same files for the
# Arch, Debian and Fedora packages. ANGLE (WebGL), if build-binary.sh
# fetched it beside the binary, goes in /usr/lib/zeropoint, where
# zeropoint looks for it.
#
#   packaging/linux/install-files.sh BINARY DESTDIR
set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
bin=${1:?usage: install-files.sh BINARY DESTDIR}
dest=${2:?usage: install-files.sh BINARY DESTDIR}
install -Dm755 "$bin" "$dest/usr/bin/puddle-jumper"
strip "$dest/usr/bin/puddle-jumper"
install -Dm644 "$root/data/puddle-jumper.desktop" "$dest/usr/share/applications/puddle-jumper.desktop"
install -Dm644 "$root/icons/app/puddle-jumper.svg" "$dest/usr/share/icons/hicolor/scalable/apps/puddle-jumper.svg"
angle=$(dirname -- "$bin")/angle
if [[ -f $angle/libGLESv2_angle.so ]]; then
  install -Dm755 -t "$dest/usr/lib/zeropoint" "$angle/libEGL_angle.so" "$angle/libGLESv2_angle.so"
  install -Dm644 -t "$dest/usr/lib/zeropoint" "$angle/LICENSE.angle"
fi
