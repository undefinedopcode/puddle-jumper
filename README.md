# PuddleJumper

A terminal for Linux (Wayland) and macOS, built for keeping a lot of work on
the go: tabs of split panes with live thumbnails in a sidebar, workspaces
per project, and sessions that live on, locally or on a server.

![PuddleJumper with a workspace of local and Rex tabs in the sidebar, an editor and two Claude Code sessions in split panes](docs/screenshot.png)

## What it does

- **Tabs and split panes.** Split any pane right or down, drag the gaps
  to resize, and move between panes with the keyboard. Each tab has a live
  thumbnail in the sidebar, so you can see at a glance what's running where.
  Hide the sidebar and the tabs run along the top instead.
- **Workspaces.** Group tabs by project, each workspace with its own colour
  and starting folder. One is shown at a time; the others keep running, and
  a dot tells you when one of them has new output.
- **Picks up where you left off.** Your workspaces, tabs and splits come
  back when you start it again, each pane in its folder. Programs that know
  how (Claude Code does) restart themselves where they were.
- **Knows what your programs are doing.** A program that's waiting for you,
  has finished or has failed in a tab you aren't looking at gets a
  notification, a tinted card in the sidebar, and a place at the front.
  Before you quit or close a workspace, it tells you what's still running.
- **Rex and atlantis sessions.** Connect to a Rex or atlantis server, on
  this computer or another, and its sessions show up as ordinary tabs and
  panes. They outlive the app, survive a dropped connection (PuddleJumper
  reconnects by itself), and can be zoomed, floated and swapped. Copy files
  to and from the server, or just drop them on a pane. Sign-in through ssh
  keys or your company's access proxy is handled in the app.
- **tmux, natively.** Attach to a tmux session, here or over ssh, and its
  windows and panes become real tabs and panes: no tmux status bar, no
  prefix keys.
- **Quick View.** Ctrl+Shift+Y (or Ctrl+Shift+click) on a file a terminal
  mentions shows it: code with its syntax coloured, images, folders,
  Markdown rendered as on the web, even HTML pages
  and PDFs. A `file:12` link opens
  at its line.
- **Web panes.** Open a web page in a pane beside your terminals: docs,
  a dev server, a dashboard.
- **Find and screenshots.** Search a terminal's history, and take a
  screenshot of a terminal, or of a region snapped to whole characters.
- **Make it yours.** Dozens of colour schemes (Catppuccin, Dracula, Gruvbox,
  Nord, Tokyo Night and more), a scheme editor, and Konsole and Ghostty
  themes imported by dropping them in. Profiles give tabs their own shell,
  font, scheme and folder. It follows your desktop's colours, fonts and
  window buttons, or uses its own, in several styles. Every shortcut can be
  changed.

## Installing

### Linux

PuddleJumper needs a Wayland desktop. Packages for Arch Linux, Ubuntu 24.04
and later, Debian 13 and Fedora, with repositories to keep them up to date,
are described in [packaging/](packaging/README.md#arch-linux). On Arch, for
example:

```sh
# Add to /etc/pacman.conf:
#   [puddle-jumper]
#   Server = https://github.com/undefinedopcode/puddle-jumper-packages/releases/download/arch-$arch
curl -fsSL https://github.com/undefinedopcode/puddle-jumper-packages/releases/download/arch-x86_64/puddle-jumper.asc | sudo pacman-key --add -
sudo pacman-key --lsign-key 5C92C7FD64DAB8EFD20667A0F456F750ECB36FB4
sudo pacman -Sy puddle-jumper
```

The package is `puddle-jumper`, so it installs alongside the earlier Qt
PuddleJumper (`puddlejumper`).

### macOS

Build the app yourself with `scripts/bundle-mac.sh`, or take it from the
macOS workflow's latest run: see [Building PuddleJumper](docs/building.md#macos).

### From source

See [Building PuddleJumper](docs/building.md).

## Getting started

- **New tab:** Ctrl+Shift+T, or the **+** in the toolbar. The **▾** beside
  it opens a tab with another profile. File › New Rex Tab… connects to a
  Rex or atlantis server, and the tmux menu attaches to tmux sessions.
- **Split:** Ctrl+Shift+E (to the right) or Ctrl+Shift+O (below). The
  buttons at a pane's top right split and close it too.
- **Everything else:** Ctrl+Shift+A opens the command palette. Type part of
  what you want to do. Ctrl+Shift+? lists every shortcut.
- **Settings:** Ctrl+, (or the gear at the top right).
- **Workspaces:** the switcher at the top of the sidebar makes, edits and
  switches them. Right-click a tab's card to rename it or move it to
  another workspace.

If you used the Qt PuddleJumper, the first run brings over its appearance,
profiles, saved servers and other settings, and reopens its saved tabs.

## Keyboard shortcuts

| Keys | |
| --- | --- |
| Ctrl+Shift+T / Ctrl+Shift+W | new tab / close the tab |
| Ctrl+Tab / Ctrl+Shift+Tab | next / previous tab (also Ctrl+PageDown / PageUp) |
| Ctrl+Shift+E / Ctrl+Shift+O | split the pane right / down |
| Ctrl+Shift+X | close the pane |
| Ctrl+Shift+N / Ctrl+Shift+M | next / previous pane |
| Ctrl+Alt+Arrow | go to the pane in that direction |
| Ctrl+Shift+PageDown / PageUp | next / previous workspace |
| Ctrl+Shift+A | command palette |
| Ctrl+Shift+? | all the shortcuts |
| Ctrl+Shift+B | show or hide the sidebar |
| Ctrl+Alt+F | filter the tabs |
| Ctrl+Shift+F | find in the terminal |
| Ctrl+Shift+Y | Quick View the file under the pointer or selected |
| Ctrl+Shift+S / Ctrl+Shift+P | screenshot a region / the terminal |
| Ctrl+Shift+J | go to the notifications |
| Ctrl+Shift+C / Ctrl+Shift+V | copy / paste |
| Ctrl+= / Ctrl+- / Ctrl+0 | bigger / smaller / reset the text |
| Ctrl+, | settings |
| Ctrl+Shift+Q | quit |

To change one, find its command in the palette (Ctrl+Shift+A), press
Ctrl+Enter and then the new keys.

## Profiles and colour schemes

A **profile** sets things for the tabs opened with it: a shell and its
arguments, a starting folder, a font and size, a colour scheme. Whatever
it leaves out follows your general settings. New Tab uses the default
profile; the ▾ beside **+** picks another. A split opens with the same
profile, in the same folder, as the pane it splits.

A colour scheme can be **System** (made from your desktop's accent), one of
the built-in schemes, or your own: edit one in Settings › Colours, or drop a
Konsole `.colorscheme` or a Ghostty theme on the gallery there. PuddleJumper
also finds the schemes in Konsole's folders and in
`~/.config/ghostty/themes`.

## From the command line

```sh
puddle-jumper [flags] [command…]
```

`-font`, `-size`, `-scheme` and `-profile` (a profile's name or ID)
override the settings for one run, and `-tabs N` opens several tabs. A
command after the flags runs in every new pane in place of the profile's
shell. `PUDDLEJUMPER_SHELL` overrides every profile's shell too.

## Where things are kept

| | |
| --- | --- |
| Settings and profiles | `~/.config/puddle-jumper/settings.json` |
| Your colour schemes | `~/.local/share/puddle-jumper/color-schemes` |
| The saved session | `~/.local/state/puddle-jumper/session.json` |

Settings › Terminal turns off reopening the session, and the question
before closing while programs are running.
