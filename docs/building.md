# Building PuddleJumper

PuddleJumper is written in Go on
[zeropoint](https://github.com/undefinedopcode/zeropoint), whose terminal
engine links libghostty. zeropoint's build script builds and caches it. Set
up the environment from the module, then build with the `ghostty` tag:

```sh
eval "$(bash "$(go list -m -f '{{.Dir}}' github.com/undefinedopcode/zeropoint)/scripts/build.sh" env)"
go build -tags ghostty .
./puddle-jumper
```

## Installing what you built

To have the desktop list it (and show its icon on its windows), install
its launcher and icon for your user. The launcher runs the binary built
here, so rebuilding needs no reinstall:

```sh
scripts/install-desktop.sh            # --uninstall takes them away
```

Or install it for everyone in `/usr/local`, copying the binary to
`/usr/local/bin/puddle-jumper`. It asks sudo for what it can't write;
rebuild and run it again to update:

```sh
scripts/install-desktop.sh --system   # --system --uninstall takes it away
```

## Packages

Arch, Debian/Ubuntu and Fedora packages, and the repositories they're
installed from, are built by a workflow: see
[packaging/](../packaging/README.md).

## macOS

`scripts/bundle-mac.sh` builds `bin/PuddleJumper.app`, with its icon, ready
for `/Applications`. The macOS workflow (Actions → macOS → Run workflow)
builds the same app for Apple silicon and keeps it, zipped, as the run's
artifact; its file says how to fetch it without macOS's quarantine.

## Working on zeropoint at the same time

Add a `go.work` (ignored by git) pointing at zeropoint's checkout:

```
go 1.27.4

use (
	.
	../gopu
)
```

Release builds pin the zeropoint version in `go.mod`, so build them with
`GOWORK=off`.
