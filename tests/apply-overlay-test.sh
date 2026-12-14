#!/bin/sh
# platform: host-agnostic
here=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d "${TMPDIR:-/tmp}/apply-overlay-test.XXXXXX") || exit 1
[ -d "$t" ] || exit 1
trap 'rm -rf "$t"' EXIT
x=src/crypto/x509

fail() { echo "FAIL: $*"; exit 1; }

mkgo() { mkdir -p "$1/$x" && : > "$1/$x/root.go"; }

# spec: tests/apply-overlay-test.sh -- expect_exit <want> <name> <must-match> -- args; output left in $t/out
expect_exit() {
  want=$1; name=$2; match=$3; shift 3
  rc=0
  sh "$here/apply-overlay.sh" "$@" >"$t/out" 2>&1 || rc=$?
  [ "$rc" = "$want" ] || fail "$name: exit $rc, want $want: $(cat "$t/out")"
  grep -q -- "$match" "$t/out" || fail "$name: message lacks '$match': $(cat "$t/out")"
}

# spec: tests/apply-overlay-test.sh -- the overlay's files: ca-certs' compiled-trust store, crypto/x509's hooks and legacy SecTrust, crypto/tls's tests
(cd "$here/overlay" && find src -type f ! -name '._*' ! -name .DS_Store | sort) > "$t/want"
test "$(wc -l < "$t/want" | tr -d ' ')" = 14 || fail "overlay should hold exactly fourteen files, has: $(cat "$t/want")"
if grep -rl '@SSLDIR@' "$here/overlay" >/dev/null; then fail "an overlay file still carries @SSLDIR@: $(grep -rl '@SSLDIR@' "$here/overlay")"; fi
if ls "$here"/overlay/$x/root_keychainunion* >/dev/null 2>&1; then fail "the keychain union is retired, but the overlay still has $(ls "$here"/overlay/$x/root_keychainunion*)"; fi

mkgo "$t/go"
expect_exit 0 "happy run" "overlay applied" "$t/go"
while read -r f; do
  [ -f "$t/go/$f" ] || fail "overlay file $f was not copied"
  cmp -s "$here/overlay/$f" "$t/go/$f" || fail "$f differs from overlay/ (the overlay is copied verbatim)"
done < "$t/want"
(cd "$t/go" && find src -type f ! -path src/crypto/x509/root.go | sort) > "$t/got"
cmp -s "$t/want" "$t/got" || fail "copied files differ from overlay. want: $(cat "$t/want") got: $(cat "$t/got")"

mkgo "$t/g2"
expect_exit 2 "missing argument" "usage" 
expect_exit 2 "the retired ssldir argument" "usage" "$t/g2" /x/etc/openssl
mkdir -p "$t/notgo"
expect_exit 2 "not a Go tree" "root.go" "$t/notgo"

mkgo "$t/g3"
last=$(tail -1 "$t/want")
mkdir -p "$(dirname "$t/g3/$last")"
: > "$t/g3/$last"
expect_exit 1 "collision" "$t/g3/$last" "$t/g3"
grep -q 'upstream now ships a file of that name' "$t/out" || fail "collision message lacks the upstream explanation"
while read -r o; do
  [ "$o" = "$last" ] && continue
  [ ! -e "$t/g3/$o" ] || fail "collision: $o was copied before the refusal"
done < "$t/want"

mkdir -p "$t/port"
cp "$here/apply-overlay.sh" "$t/port/"
mkdir -p "$t/port/overlay"
mkgo "$t/g4"
rc=0
sh "$t/port/apply-overlay.sh" "$t/g4" >"$t/out" 2>&1 || rc=$?
[ "$rc" = 1 ] || fail "empty overlay: exit $rc, want 1"
grep -q 'holds no files' "$t/out" || fail "empty overlay: message lacks 'holds no files': $(cat "$t/out")"

# spec: apply-overlay.sh -- the copies are 0644 whatever the port's own files are (a git archive unpacked as root keeps 0664)
mkdir -p "$t/port2"
cp "$here/apply-overlay.sh" "$t/port2/"
cp -R "$here/overlay" "$t/port2/overlay"
find "$t/port2/overlay" -type f -exec chmod 666 {} +
mkgo "$t/g5"
(umask 000 && sh "$t/port2/apply-overlay.sh" "$t/g5") >"$t/out" 2>&1 || fail "mode run: $(cat "$t/out")"
w="$(cd "$t/g5" && find src -type f ! -path src/crypto/x509/root.go \( -perm -020 -o -perm -002 -o -perm -100 \) | sed -n 1p)"
[ -z "$w" ] || fail "$w kept a group or world write or an execute bit; overlay files are 0644"
n="$(cd "$t/g5" && find src -type f ! -path src/crypto/x509/root.go -perm -644 | wc -l | tr -d ' ')"
[ "$n" = 14 ] || fail "want all fourteen overlay files at least 0644, $n are"

echo "PASS: apply-overlay.sh copies verbatim and refuses safely"
