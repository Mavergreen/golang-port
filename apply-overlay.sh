#!/bin/sh
# platform: host-agnostic
# usage: sh apply-overlay.sh <goroot>
set -eu

die() { code=$1; shift; echo "apply-overlay.sh: $*" >&2; exit "$code"; }

[ $# -eq 1 ] || die 2 "usage: sh apply-overlay.sh <goroot>"
goroot=$1
[ -f "$goroot/src/crypto/x509/root.go" ] \
  || die 2 "goroot '$goroot' has no src/crypto/x509/root.go -- not a Go source tree"

here=$(cd "$(dirname "$0")" && pwd)
ovl=$here/overlay
[ -d "$ovl" ] || die 1 "no overlay directory at $ovl"
files=$(cd "$ovl" && find . -type f ! -name '._*' ! -name .DS_Store | sed 's#^\./##' | sort)
[ -n "$files" ] || die 1 "overlay at $ovl holds no files; nothing was copied"

for f in $files; do
  if [ -e "$goroot/$f" ]; then
    die 1 "$goroot/$f already exists: upstream now ships a file of that name, so the overlay must be reworked; nothing was copied"
  fi
done

for f in $files; do
  mkdir -p "$(dirname "$goroot/$f")"
  cp -p "$ovl/$f" "$goroot/$f"
  # spec: PORT.md, the build chain -- every overlay file is source or testdata: 0644 whatever mode the port arrived with (a git archive
  #       unpacked as root keeps 0664), so the shipped tree's modes are the same on every host
  chmod 644 "$goroot/$f"
done

echo "golang-port: overlay applied to $goroot" >&2
