#!/bin/sh
# platform: host-agnostic
# spec: PORT.md is the authority on why each carried change exists
# usage: sh tests/port-md-test.sh   (PORT_ROOT=<dir> to check a copy of the port)
set -eu
R="${PORT_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
M="$R/PORT.md"
[ -f "$M" ] || { echo "FAIL: no PORT.md -- every carried change needs its reason tracked"; exit 1; }
fail=0
# spec: PORT.md -- one section per overlay file, and no section for a missing file
for f in $(cd "$R" && find overlay -type f ! -name '._*' ! -name .DS_Store | sort); do
  grep -q "^### $f\$" "$M" || { echo "FAIL: PORT.md has no '### $f' section"; fail=1; }
done
for f in $(sed -n 's|^### \(overlay/.*\)$|\1|p' "$M"); do
  [ -f "$R/$f" ] || { echo "FAIL: PORT.md explains $f, which is not in the overlay"; fail=1; }
done
# spec: PORT.md -- one section per port patch (a line's hook patches are held to PORT.md by that line's own port-md-test)
for f in $(cd "$R" && find patches -type f -name '*.patch' 2>/dev/null | sed 's|^patches/||' | sort); do
  grep -q "^### $f\$" "$M" || { echo "FAIL: PORT.md has no '### $f' section"; fail=1; }
done
# spec: PORT.md -- the reverse: a patch section's body opens with what it is. "Port patch" must name a file in patches/; "Hook" is a line's
#       hook patch (the lines' numbers now overlap the port's, so the number cannot tell them apart) and must not be one of patches/
awk '/^### [0-9][0-9][0-9][0-9]-.*\.patch$/ { name = substr($0, 5); want = 1; next }
     want && NF { print name, $1; want = 0 }' "$M" > "${TMPDIR:-/tmp}/port-md-kinds.$$"
while read -r f kind; do
  case "$kind" in
    Hook*) [ ! -f "$R/patches/$f" ] || { echo "FAIL: PORT.md calls $f a line's hook, but it is in this port's patches/ (open its section 'Port patch.')"; fail=1; } ;;
    Port) [ -f "$R/patches/$f" ] || { echo "FAIL: PORT.md explains port patch $f, which is not in patches/"; fail=1; } ;;
    *) echo "FAIL: PORT.md's section $f opens with '$kind', not 'Hook' or 'Port patch'"; fail=1 ;;
  esac
done < "${TMPDIR:-/tmp}/port-md-kinds.$$"
rm -f "${TMPDIR:-/tmp}/port-md-kinds.$$"
# spec: PORT.md "Build chain" -- one entry per Phase 0 rule, plus the standing rules and known differences
grep -q "^## Build chain\$" "$M" || { echo "FAIL: PORT.md has no '## Build chain' section"; fail=1; }
for h in "-trimpath on every toolchain binary" "Fixed C-toolchain paths" "CC and CC_FOR_TARGET are unset during make.bash" "DWARF is kept: dsymutil and strip come from clang22" "Standing rules and known differences"; do
  grep -qF "### $h" "$M" || { echo "FAIL: PORT.md's Build chain has no '### $h' entry"; fail=1; }
done
# spec: decision 4 -- every carried change in PORT.md has a Reconsider line
awk '
  /^### / { if (name != "") report(); name = $0; has = 0; next }
  /^## / { if (name != "") report(); name = ""; next }
  name != "" && /Reconsider/ { has = 1 }
  END { if (name != "") report(); if (bad) exit 1 }
  function report() { if (!has) { print "FAIL: " name " has no *Reconsider* line -- every carried change says when to reconsider it (spec decision 4)"; bad = 1 } }
' "$M" || fail=1
# spec: PORT.md "Hook ↔ overlay interface" -- each name in its table must still be defined in the overlay: crypto/x509's compiledTrust* and
#       legacySecTrust* (a func or var), and crypto/internal/mavergreentrust's exported names (a func, var, const or type; a method is
#       written mavergreentrust.Type.Method, and its last name is checked)
names=$(awk '
  /^## / { in_iface = ($0 == "## Hook ↔ overlay interface"); next }
  in_iface && /^\|/ { n = split($0, col, "|"); print col[3] }
' "$M" | grep -oE '`[^`]*`' | grep -oE 'compiledTrust[A-Za-z]*|legacySecTrust[A-Za-z]*|mavergreentrust\.[A-Za-z]+(\.[A-Za-z]+)?' | sort -u)
[ -n "$names" ] || { echo "FAIL: PORT.md's interface table names no compiledTrust, legacySecTrust or mavergreentrust identifiers"; fail=1; }
for n in $names; do
  case "$n" in
    mavergreentrust.*)
      m=${n##*.}
      d="$R/overlay/src/crypto/internal/mavergreentrust"
      re="^(func ($m|\\([^)]*\\) $m)\\(|(var|const|type) $m([^A-Za-z0-9_]|\$)|[[:space:]]$m[[:space:]]*(=|[A-Za-z*]))" ;;
    *)
      d="$R/overlay"
      re="^(func $n\\(|var $n([^A-Za-z0-9_]|\$))" ;;
  esac
  if ! find "$d" -name '*.go' ! -name '*_test.go' -exec grep -lE "$re" {} + >/dev/null 2>&1; then
    echo "FAIL: PORT.md's interface table names $n, which the overlay no longer defines -- a line's hook calls it, so renaming it is a major bump (PORT.md)"
    fail=1
  fi
done
[ "$fail" = 0 ] || exit 1
echo "PASS: port-md"
