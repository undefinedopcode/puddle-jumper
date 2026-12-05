# Linux packages

The workflow **Linux packages** (`.github/workflows/packages.yml`) builds
PuddleJumper for Arch Linux, Debian/Ubuntu and Fedora and publishes them as
package repositories. It runs only when started by hand:
Actions → Linux packages → Run workflow. Each run replaces the packages with
ones built from the chosen commit; started from a branch other than `main`,
or with *publish* unticked, it only builds them (they're kept as the run's
artifacts).

This repository is private, and package managers can't download from a
private repository's releases. So the repositories are the releases of the
public repository
[undefinedopcode/puddle-jumper-packages](https://github.com/undefinedopcode/puddle-jumper-packages).
Your package manager reads a release like any other repository, and
`pacman -Syu`, `apt upgrade` or `dnf upgrade` pick up each run.

| Distribution | Release | Built |
|---|---|---|
| Arch Linux | `arch-x86_64` | on Arch, by `arch/PKGBUILD` |
| Ubuntu 24.04 and later, Debian 13 | `deb` | on Ubuntu 24.04, by `deb/build.sh` |
| Fedora (current) | `repodata` and `rpm-x86_64` | `rpm/build.sh`, same binary as the deb |

The deb and the rpm hold one binary built on Ubuntu 24.04. zeropoint needs
Wayland 1.22 or later to build, which Debian 12 doesn't have, so 24.04 is the
oldest it's built on. The binary needs glibc 2.34 or later and a Wayland
desktop.

All of them are signed with the key `undefinedopcode packages`, fingerprint
`5C92C7FD64DAB8EFD20667A0F456F750ECB36FB4` (the one atlantis's and the Qt
PuddleJumper's repositories use).

The package is `puddle-jumper`, so it installs alongside the Qt app's
`puddlejumper`.

WebGL in web panes needs ANGLE. The packages carry zeropoint's pinned
build of it in `/usr/lib/zeropoint` (about 11 MB), which
`build-binary.sh` downloads from zeropoint's releases and checks against
the SHA-256 in zeropoint's `scripts/angle/pin`. Where there's no build
(aarch64, for now), the package has none, and web pages get no WebGL.
A binary built by hand finds ANGLE once zeropoint's
`scripts/angle/fetch.sh` has put it in `~/.cache/zeropoint/angle`.

## Arch Linux

Add the repository to `/etc/pacman.conf`:

```ini
[puddle-jumper]
Server = https://github.com/undefinedopcode/puddle-jumper-packages/releases/download/arch-$arch
```

Trust its key (once; skip it if you already use atlantis's repository) and
install:

```sh
curl -fsSL https://github.com/undefinedopcode/puddle-jumper-packages/releases/download/arch-x86_64/puddle-jumper.asc | sudo pacman-key --add -
sudo pacman-key --lsign-key 5C92C7FD64DAB8EFD20667A0F456F750ECB36FB4
sudo pacman -Sy puddle-jumper
```

## Ubuntu and Debian

```sh
sudo curl -fsSLo /etc/apt/keyrings/undefinedopcode.asc \
  https://github.com/undefinedopcode/puddle-jumper-packages/releases/download/deb/puddle-jumper.asc
gpg --show-keys /etc/apt/keyrings/undefinedopcode.asc   # check the fingerprint
echo 'deb [signed-by=/etc/apt/keyrings/undefinedopcode.asc] https://github.com/undefinedopcode/puddle-jumper-packages/releases/download/deb ./' \
  | sudo tee /etc/apt/sources.list.d/puddle-jumper.list
sudo apt update && sudo apt install puddle-jumper
```

It's a flat repository (the `./` in the line): the release holds the `.deb`,
`Packages` and the signed `InRelease`, with no folders.

## Fedora

```sh
sudo dnf config-manager addrepo \
  --from-repofile=https://github.com/undefinedopcode/puddle-jumper-packages/releases/download/repodata/puddle-jumper.repo
sudo dnf install puddle-jumper
```

dnf asks to import the key the first time; check that it shows the
fingerprint above. dnf always looks for `BASEURL/repodata/repomd.xml`, and
release assets can't be in folders. So the base is the releases' download
address, the release `repodata` holds the metadata, and the metadata names
the package as `rpm-x86_64/NAME.rpm`, an asset of the release `rpm-x86_64`.

## Building them yourself

```sh
cd packaging/arch && makepkg -si                       # Arch

packaging/linux/build-binary.sh /tmp/puddle-jumper     # the binary (Zig 0.17.x: set ZIG)
packaging/deb/build.sh /tmp/puddle-jumper /tmp/deb     # a .deb and its apt index
packaging/rpm/build.sh /tmp/puddle-jumper /tmp/rpm     # an .rpm and its dnf metadata
```

With `GPG_KEY` set to a key in gpg's keyring, the packages and indexes are
signed. The version is `appVersion` in `about.go`, plus the commit count and
hash (`0.1.0.r175.gabcdef0`, from `linux/version.sh`), so every newer commit
is a newer package.

## Setting it up (maintainers)

In this repository's Settings → Secrets and variables → Actions:

- **Secret `PACKAGES_TOKEN`:** a fine-grained personal access token whose
  only repository is the packages repository, with *Contents: Read and
  write*. The workflow publishes with it.
- **Secret `ARCH_SIGNING_KEY`:** the armored private signing key, the same
  one atlantis's repository has. Without it the packages are unsigned, and
  the install steps above fail on the missing key.
- **Variable `PACKAGES_REPO`** (optional): another packages repository than
  `undefinedopcode/puddle-jumper-packages`. If you change it, change the
  addresses above and in `rpm/puddle-jumper.repo` too.

The packages repository needs at least one commit (a README will do),
because a release has to tag something.
