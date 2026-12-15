#!/bin/sh
# platform: host-agnostic
# spec: PORT.md, the build chain -- fixed C-toolchain paths. Every prefix is derived from the line (/usr/local/mavergreen/go${GO_LINE}),
#       so this asserts the derived VALUES for the line(s) it checks, not the spelling of any source line; and that no
#       file of the line or port still names a prefix the family has left. Two modes: LINE_ROOT set -- check that line's own files
#       (a line runs this from the port's tarball, which has no fixtures and no git); otherwise the port's own run, over
#       tests/fixtures/line-* and the port's tracked files.
set -eu
here="$(cd "$(dirname "$0")" && pwd)"
PORT_DIR="$(cd "$here/.." && pwd)"
export PORT_DIR
fail=0
n=0
if [ -n "${LINE_ROOT:-}" ]; then
  lines="$LINE_ROOT"
else
  lines=""
  for fx in "$here"/fixtures/line-*; do [ -d "$fx" ] && lines="$lines $fx"; done
fi
for fx in $lines; do
  n=$((n + 1))
  out="$(LINE_ROOT="$fx" sh -c '. "$PORT_DIR/build/env.sh" && printf "%s\n%s\n%s\n%s\n" "$GO_LINE" "$PREFIX" "$CROSS_PREFIX" "${CA_DIR:-}"')" \
    || { echo "FAIL: env.sh does not source for $fx"; fail=1; continue; }
  line="$(printf '%s\n' "$out" | sed -n 1p)"
  prefix="$(printf '%s\n' "$out" | sed -n 2p)"
  cross="$(printf '%s\n' "$out" | sed -n 3p)"
  ca="$(printf '%s\n' "$out" | sed -n 4p)"
  [ "$prefix" = "/usr/local/mavergreen/go$line" ] \
    || { echo "FAIL: line $line: PREFIX is '$prefix', expected the product tree /usr/local/mavergreen/go$line"; fail=1; }
  [ "$cross" = "/usr/local/mavergreen/go$line-cross" ] \
    || { echo "FAIL: line $line: CROSS_PREFIX is '$cross', expected /usr/local/mavergreen/go$line-cross"; fail=1; }
  # spec: PORT.md, the build chain -- CA_DIR, the pkg's old bundle directory, is gone from golang-port 2.1.0: no bundle is a trust input. Until
  #       env.sh stops deriving it, a value it still derives stays inside the native tree.
  [ -z "$ca" ] || [ "$ca" = "/usr/local/mavergreen/go$line/etc/openssl" ] \
    || { echo "FAIL: line $line: CA_DIR is gone from golang-port 2.1.0 (no bundle is a trust input), and while env.sh still derives it, it must stay inside the native tree: got '$ca'"; fail=1; }
done
[ "$n" -gt 0 ] || { echo "FAIL: no tests/fixtures/line-* to derive prefixes from"; exit 1; }

# spec: PORT.md, the build chain -- the old prefixes: /usr/local/mavericks-go (before the family rename) and /usr/local/go1NN (before products had trees of their own)
# spec: PORT.md, the build chain -- the files to scan: in LINE_ROOT mode, the line's own text files (no git needed); in the port's own run, its tracked
#       files (git ls-files) when git is there, else the same directories by find.
old='/usr/local/mavericks-go|/usr/local/go1[0-9][0-9]'
if [ -n "${LINE_ROOT:-}" ]; then
  cd "$LINE_ROOT"
  files="$(find . -path ./.git -prune -o -type f ! -name '._*' ! -name .DS_Store -print | sed 's|^\./||' | LC_ALL=C sort)"
else
  cd "$PORT_DIR"
  if command -v git >/dev/null 2>&1 && git rev-parse --git-dir >/dev/null 2>&1; then
    files="$(git ls-files build CMakeLists.txt .github resources updater overlay PORT.md INGREDIENTS.md 'release-notes/*.md')"
  else
    files="$(find build CMakeLists.txt .github resources updater overlay PORT.md INGREDIENTS.md release-notes -type f ! -name '._*' ! -name .DS_Store 2>/dev/null | LC_ALL=C sort)"
  fi
fi
old_ifs=$IFS; IFS='
'
for f in $files; do
  if grep -En "$old" "$f" >/dev/null 2>&1; then
    echo "FAIL: an old prefix is still named in $f:"; grep -En "$old" "$f"; fail=1
  fi
done
IFS=$old_ifs
[ "$fail" = 0 ] || exit 1
echo "prefix-check OK"
