#!/bin/sh
# Installs PuddleJumper's launcher and icon, so desktops (Plasma, GNOME)
# show it in their menus and match its windows to them (by its app ID,
# puddle-jumper):
#
#   scripts/install-desktop.sh [--system] [--uninstall] [binary]
#
# By default it installs for this user, in ~/.local, and the launcher runs
# binary (default: the one built here, ./puddle-jumper) where it is:
# rebuilding it needs no reinstall.
#
# With --system it installs for everyone, in /usr/local: binary is copied
# to /usr/local/bin/puddle-jumper, which the launcher runs, so the checkout
# can go; rebuild and run it again to update. It asks sudo for what it
# can't write itself.
#
# PREFIX overrides either's place. --uninstall takes them away again (with
# --system, the copied binary too).
set -eu
cd "$(dirname "$0")/.."
system= uninstall= arg=
for a in "$@"; do
	case $a in
	--system) system=1 ;;
	--uninstall) uninstall=1 ;;
	-*) echo "install-desktop: unknown option $a" >&2; exit 2 ;;
	*) arg=$a ;;
	esac
done
if [ -n "$system" ]; then
	prefix=${PREFIX:-/usr/local}
else
	prefix=${PREFIX:-$HOME/.local}
fi
apps=$prefix/share/applications
icons=$prefix/share/icons/hicolor/scalable/apps
installed=$prefix/bin/puddle-jumper

# as runs a command, through sudo when prefix isn't ours to write.
as() { "$@"; }
probe=$prefix
while [ ! -e "$probe" ]; do probe=$(dirname "$probe"); done
if [ ! -w "$probe" ] || { [ -e "$apps" ] && [ ! -w "$apps" ]; }; then
	as() { sudo "$@"; }
fi

if [ -n "$uninstall" ]; then
	as rm -f "$apps/puddle-jumper.desktop" "$icons/puddle-jumper.svg"
	[ -z "$system" ] || as rm -f "$installed"
	done="removed from $prefix"
else
	bin=$(realpath "${arg:-puddle-jumper}")
	[ -x "$bin" ] || { echo "install-desktop: no binary at $bin (build it first)" >&2; exit 1; }
	if [ -n "$system" ]; then
		as install -Dm755 "$bin" "$installed"
		bin=$installed
	fi
	desktop=$(mktemp)
	trap 'rm -f "$desktop"' EXIT
	sed "s|^Exec=.*|Exec=\"$bin\"|" data/puddle-jumper.desktop > "$desktop"
	as install -Dm644 "$desktop" "$apps/puddle-jumper.desktop"
	as install -Dm644 icons/app/puddle-jumper.svg "$icons/puddle-jumper.svg"
	done="installed $apps/puddle-jumper.desktop, running $bin"
fi
command -v update-desktop-database >/dev/null && as update-desktop-database -q "$apps" || true
command -v gtk-update-icon-cache >/dev/null && as gtk-update-icon-cache -q -t "$prefix/share/icons/hicolor" 2>/dev/null || true
# The menu cache is the user's own, so not through sudo.
command -v kbuildsycoca6 >/dev/null && kbuildsycoca6 >/dev/null 2>&1 || true
echo "$done"
