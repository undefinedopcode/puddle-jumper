# PuddleJumper

A terminal for Linux (Wayland), built on
[zeropoint](https://github.com/undefinedopcode/zeropoint) and libghostty: tabs
of terminal panes, each with a live thumbnail in a sidebar.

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
| Ctrl+Shift+T | new tab, in the current tab's directory |
| Ctrl+Shift+W | close the tab |
| Ctrl+PageDown / PageUp | next / previous tab |
| Ctrl+Shift+C / V | copy / paste |

Flags: `-font`, `-size`, `-scheme` (a built-in scheme, or `System` to follow
the desktop's accent), `-tabs N`, and a command to run instead of your shell.
