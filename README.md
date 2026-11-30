# PuddleJumper

A terminal for Linux (Wayland), built on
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
| Ctrl+Alt+Arrow | move to the pane in that direction |
| Ctrl+Shift+C / V | copy / paste |

Dragging the gap between panes resizes them; a pane's buttons (split,
close) show while the pointer is over it.

Flags: `-font`, `-size`, `-scheme` and `-profile` (by name or ID) override
the settings for one run; `-tabs N` opens several tabs; and a command after
the flags runs in every new pane in place of the profile's shell.
`PUDDLEJUMPER_SHELL` also overrides every profile's shell, as in PuddleJumper.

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
