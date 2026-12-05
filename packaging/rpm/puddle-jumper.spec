# PuddleJumper for Fedora and other rpm distributions, from a binary built
# by packaging/linux/build-binary.sh: packaging/rpm/build.sh passes the
# binary (pj_binary), the checkout (pj_root) and the version (pj_version),
# and pj_angle when ANGLE is beside the binary (install-files.sh).
# rpm finds the libraries it links itself.

Name:           puddle-jumper
Version:        %{pj_version}
Release:        1
Summary:        Terminal for local shells, tmux and Rex sessions (Wayland)
License:        Unknown
URL:            https://github.com/undefinedopcode/puddle-jumper
Requires:       fontconfig hicolor-icon-theme
Recommends:     tmux openssh-clients
Suggests:       atlantis

%global debug_package %{nil}
# No %changelog: the version says which commit it is.
%global source_date_epoch_from_changelog 0
# Built already: install-files.sh strips it.
%global __os_install_post %{nil}

%description
PuddleJumper is a terminal built on libghostty: tabs of split panes,
workspaces, and tmux and Rex (atlantis) sessions as tabs and panes. It
needs a Wayland desktop.

%install
%{pj_root}/packaging/linux/install-files.sh %{pj_binary} %{buildroot}

%files
%{_bindir}/puddle-jumper
%{_datadir}/applications/puddle-jumper.desktop
%{_datadir}/icons/hicolor/scalable/apps/puddle-jumper.svg
%if 0%{?pj_angle}
/usr/lib/zeropoint
%endif
