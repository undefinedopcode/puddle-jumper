#!/usr/bin/env bash
# Packages a puddle-jumper binary (packaging/linux/build-binary.sh) as an
# .rpm in OUTDIR/rpm-ARCH and makes OUTDIR a dnf repository
# (packaging/linux/dnf-repo.sh): with GPG_KEY set the package and
# repomd.xml are signed with it.
#
#   packaging/rpm/build.sh BINARY OUTDIR
set -euo pipefail
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(cd "$here/../.." && pwd)
bin=$(realpath "${1:?usage: build.sh BINARY OUTDIR}")
out=$(mkdir -p "${2:?usage: build.sh BINARY OUTDIR}" && cd -- "$2" && pwd)
pkgs=rpm-$(uname -m)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

rpmbuild -bb "$here/puddle-jumper.spec" \
  --define "_topdir $work" \
  --define "pj_binary $bin" \
  --define "pj_root $root" \
  --define "pj_version $("$root/packaging/linux/version.sh")" \
  --define "pj_angle $([[ -f $(dirname "$bin")/angle/libGLESv2_angle.so ]] && echo 1 || echo 0)"
mkdir -p "$out/$pkgs"
rm -f "$out/$pkgs"/*.rpm
cp "$work"/RPMS/*/*.rpm "$out/$pkgs/"
if [[ -n ${GPG_KEY:-} ]]; then
  rpmsign --addsign --define "_gpg_name $GPG_KEY" "$out/$pkgs"/*.rpm
fi
"$root/packaging/linux/dnf-repo.sh" "$out" "$pkgs"
