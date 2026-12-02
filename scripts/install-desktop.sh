#!/bin/sh
# Installs PuddleJumper's launcher and icon for this user, so desktops
# (Plasma, GNOME) show it in their menus and match its windows to them
# (by its app ID, puddle-jumper):
#
#   scripts/install-desktop.sh [binary]
#
# The launcher runs binary (default: the one built here, ./puddle-jumper),
# where it is: rebuilding it needs no reinstall. PREFIX defaults to
# ~/.local; run with --uninstall to take them away again.
set -eu
cd "$(dirname "$0")/.."
prefix=${PREFIX:-$HOME/.local}
apps=$prefix/share/applications
icons=$prefix/share/icons/hicolor/scalable/apps
if [ "${1:-}" = --uninstall ]; then
	rm -f "$apps/puddle-jumper.desktop" "$icons/puddle-jumper.svg"
	done="removed from $prefix"
else
	bin=$(realpath "${1:-puddle-jumper}")
	[ -x "$bin" ] || { echo "install-desktop: no binary at $bin (build it first)" >&2; exit 1; }
	mkdir -p "$apps" "$icons"
	cp icons/app/puddle-jumper.svg "$icons/puddle-jumper.svg"
	sed "s|^Exec=.*|Exec=\"$bin\"|" data/puddle-jumper.desktop > "$apps/puddle-jumper.desktop"
	done="installed $apps/puddle-jumper.desktop, running $bin"
fi
command -v update-desktop-database >/dev/null && update-desktop-database -q "$apps" || true
command -v gtk-update-icon-cache >/dev/null && gtk-update-icon-cache -q -t "$prefix/share/icons/hicolor" 2>/dev/null || true
command -v kbuildsycoca6 >/dev/null && kbuildsycoca6 >/dev/null 2>&1 || true
echo "$done"
