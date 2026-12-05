#!/usr/bin/env bash
# Replaces the assets of the release TAG in the packages repository
# (GH_REPO, written to with GH_TOKEN) with the files in DIR, making the
# release if there's none. Packages go up first, then the indexes that
# name them; then what's no longer in DIR goes. Releases made here are
# never "latest". SOURCE (owner/repo@commit) goes in the release's notes.
#
#   packaging/linux/publish.sh TAG DIR TITLE SOURCE
set -euo pipefail
tag=${1:?usage: publish.sh TAG DIR TITLE SOURCE}
dir=${2:?usage: publish.sh TAG DIR TITLE SOURCE}
title=${3:?usage: publish.sh TAG DIR TITLE SOURCE}
source=${4:?usage: publish.sh TAG DIR TITLE SOURCE}
notes="A package repository for PuddleJumper, rebuilt from $source. See packaging/README.md there."
if gh release view "$tag" >/dev/null 2>&1; then
  gh release edit "$tag" --notes "$notes" >/dev/null
else
  gh release create "$tag" --latest=false --title "$title" --notes "$notes"
fi
shopt -s nullglob
pkgs=("$dir"/*.deb "$dir"/*.rpm "$dir"/*.pkg.tar.zst "$dir"/*.pkg.tar.zst.sig)
(( ${#pkgs[@]} )) && gh release upload "$tag" "${pkgs[@]}" --clobber
gh release upload "$tag" "$dir"/* --clobber
new=$(cd "$dir" && ls)
gh release view "$tag" --json assets --jq '.assets[].name' | while read -r a; do
  grep -qxF "$a" <<<"$new" || gh release delete-asset "$tag" "$a" --yes
done
