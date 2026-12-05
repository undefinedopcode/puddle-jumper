# PuddleJumper

A terminal for Linux (Wayland) and macOS, built on
[zeropoint](https://github.com/undefinedopcode/zeropoint) and libghostty: tabs
of split terminal panes, each tab with a live thumbnail in a sidebar.

This is a Go port of PuddleJumper's terminal functionality, at the skeleton
stage. The plan is zeropoint's `docs/puddlejumper-port.md`.

## Building

zeropoint's terminal engine links libghostty, which zeropoint's build
script builds and caches. Set up the environment from the module, then
build with the `ghostty` tag:

```sh
eval "$(bash "$(go list -m -f '{{.Dir}}' github.com/undefinedopcode/zeropoint)/scripts/build.sh" env)"
go build -tags ghostty .
./puddle-jumper
```

To have the desktop list it (and show its icon on its windows), install
its launcher and icon for your user; the launcher runs the binary built
here, so rebuilding needs no reinstall:

```sh
scripts/install-desktop.sh            # --uninstall takes them away
```

Or install it for everyone in `/usr/local`, copying the binary to
`/usr/local/bin/puddle-jumper` (it asks sudo for what it can't write;
rebuild and run it again to update):

```sh
scripts/install-desktop.sh --system   # --system --uninstall takes it away
```

Arch, Debian/Ubuntu and Fedora packages, with repositories to install them
from, are in [packaging/](packaging/README.md).

On a Mac, `scripts/bundle-mac.sh` builds `bin/PuddleJumper.app`, with its
icon, ready for `/Applications`.
The macOS workflow (Actions → macOS → Run workflow) builds the same app
for Apple silicon and keeps it, zipped, as the run's artifact; its file
says how to fetch it without macOS's quarantine.

To work on zeropoint at the same time, add a `go.work` (ignored by git)
pointing at its checkout:

```
go 1.27.4

use (
	.
	../gopu
)
```

## Using it

| Keys | |
| --- | --- |
| Ctrl+Shift+T | new tab, in the current pane's directory |
| Ctrl+Shift+W | close the tab |
| Ctrl+Tab / Ctrl+Shift+Tab | next / previous tab (also Ctrl+PageDown / PageUp) |
| Ctrl+Shift+E | split the pane, the new one to the right |
| Ctrl+Shift+O | split the pane, the new one below |
| Ctrl+Shift+X | close the pane |
| Ctrl+Shift+N / M | next / previous pane |
| Ctrl+Alt+Arrow | move to the pane in that direction |
| Ctrl+Shift+PgDown / PgUp | next / previous workspace |
| Ctrl+Shift+A | command palette: every action, by typing part of its name |
| Ctrl+, | settings |
| Ctrl+= / Ctrl+- / Ctrl+0 | zoom in / out / reset (the font size, saved) |
| Ctrl+Shift+C / V | copy / paste |

Dragging the gap between panes resizes them; a pane's buttons (split,
close) show while the pointer is over it.

Flags: `-font`, `-size`, `-scheme` and `-profile` (by name or ID) override
the settings for one run; `-tabs N` opens several tabs; and a command after
the flags runs in every new pane in place of the profile's shell.
`PUDDLEJUMPER_SHELL` also overrides every profile's shell, as in PuddleJumper.

## Workspaces and sessions

A workspace is a named group of tabs, such as one per project, with a
colour and a folder its new tabs start in. The switcher above the cards
lists them (with New, Edit and Close Workspace); one is shown at a time,
the others' programs still running. A dot marks a tab with output you
haven't seen, and the switcher shows one while another workspace has.
Quitting, or closing a workspace, while programs are running in its
terminals asks first, naming them (Settings → Terminal turns this off).
Right-click a tab's card to rename it, close it or the others, or move it
to another workspace (or a new one).

The workspaces, tabs and split layouts are saved as they change, in
`~/.local/state/puddle-jumper/session.json`, and reopened at the next
start: each pane gets a fresh shell in its directory, with its profile.
(Settings → Terminal turns this off; giving a command or `-tabs` opens just
that.) The format is PuddleJumper's, and the first time, its saved session
is reopened: its local tabs, that is; tmux, Rex and remote desktop tabs come
later.

## Settings and profiles

Settings live in `~/.config/puddle-jumper/settings.json`, written on the
first run. If PuddleJumper's `~/.config/puddlejumper/puddlejumper.conf`
exists then, its appearance, paste, scrollback and window settings and its
profiles are taken from it (profiles keep their IDs). Its workspaces,
servers and saved session aren't yet.

A **profile** overrides some of the global settings for the terminals
opened with it: `scheme`, `font`, `fontSize`, `shell` with `args`, and `dir`
(where its tabs start). Anything it leaves out follows the global
setting, so changing that changes every profile that doesn't override it.
New Tab opens `defaultProfile`; the ▾ beside the sidebar's + opens a tab
with another. A split opens with the same profile, in the same directory,
as the pane it splits.

`scheme` is `System` (built from the desktop's accent), a built-in scheme
(Catppuccin, Dracula, Gruvbox, Nord, Tokyo Night and more), or the name of
a scheme file: Konsole `.colorscheme` files are found in
`~/.local/share/puddle-jumper/color-schemes`, PuddleJumper's and Konsole's
scheme directories and qtermwidget's, and Ghostty themes in
`~/.config/ghostty/themes`.
