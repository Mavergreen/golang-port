#!/bin/sh
# platform: host-agnostic
# spec: PORT.md, the build chain -- an on-box trust smoke, run by hand against an installed line. Uses Let's Encrypt's PINNED single-root endpoints so the
#       result is immune to CA-hierarchy churn (public sites like letsencrypt.org now
#       dual-root via ISRG Root X2, so distrusting X1 alone no longer blocks them).
#       valid-isrgrootx2.letsencrypt.org  chains ONLY to ISRG Root X2  -> positive
#       valid-isrgrootx1.letsencrypt.org  chains ONLY to ISRG Root X1  -> distrust target
#       Positive is fully automated. The distrust half is semi-manual (toggle ISRG
#       Root X1 -> Never Trust in Keychain Access, which ca-certs compiles into its trust;
#       scripted keychain writes wedge SecurityAgent -- see mavericks-tailscale
#       ws1-keychain-enum-spike).
set -eu
here="$(cd "$(dirname "$0")" && pwd)"
# spec: PORT.md, the build chain -- the line is GO_LINE (126, 127, ...), never a literal here; the toolchain is the line's installed product.
: "${GO_LINE:?set GO_LINE to the line under test (126, 127, ...)}"
PREFIX="/usr/local/mavergreen/go$GO_LINE"
# spec: PORT.md, the build chain -- needs a real 10.9 box over passwordless ssh; without one there is nothing to smoke (exit 77 = SKIP).
[ -n "${MAVERICKS_HOST:-}" ] || { echo "MAVERICKS_HOST unset (no 10.9 box) -- skipping"; exit 77; }

ssh "$MAVERICKS_HOST" "rm -rf /tmp/trust && mkdir -p /tmp/trust"
rsync -a "$here/verify_tls.go" "$MAVERICKS_HOST:/tmp/trust/"

run() { # url
  ssh "$MAVERICKS_HOST" "sh -c '
    unset HTTPS_PROXY HTTP_PROXY ALL_PROXY GODEBUG
    export PATH=$PREFIX/bin:\$PATH GOROOT=$PREFIX GOCACHE=/tmp/gctrust GOPATH=/tmp/gptrust
    cd /tmp/trust && (test -f go.mod || go mod init trust) >/dev/null 2>&1
    go run ./verify_tls.go $1
  '"
}

echo "== positive: valid-isrgrootx2 (must VERIFY) =="
out=$(run "https://valid-isrgrootx2.letsencrypt.org/")
echo "$out"
case "$out" in *"VERIFIED"*) ;; *) echo "FAIL: positive trust broken" >&2; exit 1;; esac

echo "== positive: valid-isrgrootx1 with X1 TRUSTED (must VERIFY) =="
out=$(run "https://valid-isrgrootx1.letsencrypt.org/")
echo "$out"
case "$out" in
  *"VERIFIED"*) echo "OK (X1 trusted -> verified)";;
  *"REJECTED"*) echo "NOTE: X1 is currently distrusted on the box -> this is the negative case";;
esac

cat <<'EOF'

-- Distrust acceptance (semi-manual) --
Go trusts ca-certs' compiled trust (/usr/local/mavergreen/ca-certs/var/trust), which ca-certs
recompiles from the keychains when a trust setting changes; nothing here reads SSL_CERT_*.
1. Keychain Access -> System keychain -> ISRG Root X1 -> Trust ->
   "When using this certificate: Never Trust" (authenticate as admin).
2. Wait about a second for ca-certs to recompile, then re-run: valid-isrgrootx1 must flip to
   REJECTED, and the error must say the certificate is denied ("certificate is denied by
   ca-certs' compiled trust"). A plain "unknown authority" means the deny did not reach Go.
3. Restore: set ISRG Root X1 back to "Use System Defaults", wait about a second, and re-run:
   VERIFIED again.

-- User trust domain (semi-manual; issue #9) --
4. ( cd <the line>/tests/trust/capture && go run . untrusted-root.badssl.com ) | awk '/BEGIN/{n++} n==2' > /tmp/badssl-root.pem
   Keychain Access -> File -> Import Items -> /tmp/badssl-root.pem into the "login" keychain.
   Get Info -> Trust -> "When using this certificate: Always Trust". Wait about a second.
   Expect: go run verify_tls.go https://untrusted-root.badssl.com/ VERIFIED.
5. Same certificate -> "Never Trust"; wait about a second. Expect REJECTED ... denied.
6. Restore: delete the BadSSL certificate from the "login" keychain.
EOF
