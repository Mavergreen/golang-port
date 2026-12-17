#!/bin/sh
# platform: host-agnostic
# spec: PORT.md, the build chain -- the trust checks that need no Mac, for the lines' build job: the patched tree still carries the 10.9 fix
#       and the compiled-trust hooks (source greps), crypto/x509 and crypto/tls build for each non-darwin GOOS (the overlay's !darwin
#       stubs), and on a non-darwin host ca-certs' consumer table, pinned in tests/trust-cases.pin and fetched with shipyard's
#       fetch_pinned_source.sh, passes through crypto/tls, with the compiled-trust store and x509 tests. What needs darwin is in
#       tests/on-target/run.sh.
#       With neither variable set there is nothing to check: exit 77. One set but naming no built go is a failure (exit 1).
#       usage: sh tests/trust-static.sh            LINE_ROOT=<line checkout> finds the builder's $WORK/go (what make.bash built, patched)
#              TRUST_STATIC_GOROOT=<goroot> sh tests/trust-static.sh      any built, patched Go tree
set -u
here="$(cd "$(dirname "$0")" && pwd)"
goroot="${TRUST_STATIC_GOROOT:-}"
if [ -z "$goroot" ] && [ -n "${LINE_ROOT:-}" ]; then
  PORT_DIR="$(cd "$here/.." && pwd)"; export PORT_DIR
  goroot="$(. "$PORT_DIR/build/env.sh" >/dev/null && printf '%s' "$WORK/go")" || { echo "env.sh failed for $LINE_ROOT" >&2; exit 1; }
fi
# spec: PORT.md, the build chain -- the Go minor decides where the line hooks loadSystemRoots: from the line's UPSTREAM_VERSION when a line is
#       named, else from the tree's own VERSION file. A line whose tree is another minor is a failure, not a guess.
gominor() { sed -n '1{s/^go//;s/^1\.\([0-9][0-9]*\).*$/\1/p;}' "$1" 2>/dev/null; }
treeminor="$(gominor "$goroot/VERSION")"
if [ -n "${LINE_ROOT:-}" ] && [ -z "${TRUST_STATIC_GOROOT:-}" ]; then
  minor="$(gominor "$LINE_ROOT/UPSTREAM_VERSION")"
  [ -n "$minor" ] || { echo "FAIL: cannot read a Go 1.N version from $LINE_ROOT/UPSTREAM_VERSION"; exit 1; }
  [ -z "$treeminor" ] || [ "$treeminor" = "$minor" ] \
    || { echo "FAIL: $LINE_ROOT is Go 1.$minor, but the tree at $goroot says Go 1.$treeminor (its VERSION) -- a stale builder?"; exit 1; }
else
  minor="$treeminor"
fi
[ -n "${TRUST_STATIC_GOROOT:-}" ] || [ -n "${LINE_ROOT:-}" ] || { echo "no toolchain named (set TRUST_STATIC_GOROOT, or LINE_ROOT after build-builder.sh) -- skipping"; exit 77; }
[ -x "$goroot/bin/go" ] || { echo "FAIL: no built go at $goroot/bin/go (run build-builder.sh for LINE_ROOT, or point TRUST_STATIC_GOROOT at a built tree)"; exit 1; }
[ -n "$minor" ] || { echo "FAIL: cannot tell which Go minor $goroot is (no go1.N first line in its VERSION)"; exit 1; }
tmp="$(mktemp -d "${TMPDIR:-/tmp}/trust-static.XXXXXX")" || exit 1
[ -d "$tmp" ] || exit 1
trap 'rm -rf "$tmp"' EXIT
unset CC CXX CGO_ENABLED GOFLAGS GO_EXTLINK_ENABLED GOOS GOARCH GODEBUG SSL_CERT_FILE SSL_CERT_DIR
export GOROOT="$goroot" GOCACHE="$tmp/gocache" GOENV=off GOTOOLCHAIN=local GOPROXY=off
go="$goroot/bin/go"
x509="$goroot/src/crypto/x509"
fail=0 rows=""
bad() { echo "FAIL: $*"; fail=1; }

# spec: PORT.md, the build chain -- OS X 10.9's SecTrustEvaluate faults when the policies argument is a CFArray, so systemVerify hands the SSL
#       policy to SecTrustCreateWithCertificates directly. A Linux job cannot run that path, so the source must say it.
grep -q 'SecTrustCreateWithCertificates(certs, sslPolicy)' "$x509/root_darwin.go" \
  || bad "root_darwin.go no longer passes the SSL policy directly to SecTrustCreateWithCertificates -- 10.9's SecTrustEvaluate faults on a policies CFArray"
# spec: PORT.md, the build chain -- loadSystemRoots hands darwin to ca-certs' compiled trust, where the line's Go minor keeps it: from Go 1.27
#       in root.go, through the one-statement hook of the line's patch 0016; on Go 1.26 in root_darwin.go, through the line's 0013. One
#       place per minor, never "either".
if [ "$minor" -ge 27 ]; then
  grep -q 'compiledTrustPlatformRoots(); handled' "$x509/root.go" \
    || bad "root.go's loadSystemRoots no longer hands darwin to ca-certs' compiled trust (Go 1.$minor: the line's patch 0016)"
elif [ "$minor" -eq 26 ]; then
  grep -q 'compiledTrustPlatformRoots()' "$x509/root_darwin.go" \
    || bad "root_darwin.go's loadSystemRoots no longer serves ca-certs' compiled trust (Go 1.$minor: the line's patch 0013)"
else
  bad "no trust-hook contract for Go 1.$minor: add one before a go1$minor line uses this check"
fi
# spec: PORT.md, the build chain -- Verify's veto and broken-store refusal (0010) on every minor; 0010 calls compiledTrustBeginVerify from
#       golang-port 3.0.0, and a line still on 2.0.0's 0010 calls compiledTrustBeforeVerify, which the overlay keeps (PORT.md, the hook table)
grep -qE 'compiledTrust(Begin|Before)Verify' "$x509/verify.go" \
  || bad "verify.go no longer calls compiledTrustBeginVerify (the line's patch 0010)"
# spec: PORT.md, invariant 6 -- crypto/tls's hook sites (the line's tls patch), each found by its file and the call the patch adds, never by
#       the patch's name or number: FILE|CALL|SITE, SITE what a failure names
tlsdir="$goroot/src/crypto/tls"
while IFS='|' read -r f call site; do
  grep -qF -- "$call" "$tlsdir/$f" || bad "$f no longer calls $call at $site (the line's crypto/tls compiled-trust patch)"
done <<'SITES'
common.go|store.CheckLeafForHost(cert.Raw, cert.RawTBSCertificate, opts.DNSName)|anyValidVerifiedChain's cached chains
handshake_client.go|DNSName:     c.config.ServerName,|loadSession's requested identity
handshake_client.go|mavergreentrust.Current().CheckRawForHost(asn1Data, name)|verifyServerCertificate's raw-bytes check
handshake_client.go|mavergreentrust.Current().CheckLeafForHost(certs[0].Raw, certs[0].RawTBSCertificate, name)|verifyServerCertificate's pinned-leaf check
handshake_client.go|mavergreentrust.Current().CheckLeafForHost(session.peerCertificates[0].Raw, session.peerCertificates[0].RawTBSCertificate, c.config.ServerName)|loadSession's pinned-resumption check
handshake_server.go|mavergreentrust.Current().CheckRaw(asn1Data)|processCertsFromClient's raw-bytes check
handshake_server.go|mavergreentrust.Current().CheckLeaf(certs[0].Raw, certs[0].RawTBSCertificate)|processCertsFromClient's pinned-leaf check
handshake_server.go|mavergreentrust.Current().CheckLeaf(sessionState.peerCertificates[0].Raw, sessionState.peerCertificates[0].RawTBSCertificate)|checkForResumption's (TLS 1.2) pinned-resumption check
handshake_server_tls13.go|mavergreentrust.Current().CheckLeaf(sessionState.peerCertificates[0].Raw, sessionState.peerCertificates[0].RawTBSCertificate)|checkForResumption's TLS 1.3 PSK-loop pinned-resumption check
SITES

# spec: PORT.md, the build chain -- every non-darwin GOOS builds crypto/x509 and crypto/tls through the overlay's _other.go stubs
for os in linux windows; do
  GOOS=$os GOARCH=amd64 CGO_ENABLED=0 "$go" build crypto/x509 crypto/tls \
    || bad "crypto/x509 or crypto/tls does not build for GOOS=$os -- the overlay's !darwin stubs (root_compiledtrust_other.go, current_other.go) are missing"
done

# spec: PORT.md, the build chain -- the compiled-trust store, veto and table run on any host, so a non-darwin host runs them against ca-certs'
#       pinned consumer table. On a darwin host tests/on-target/run.sh is the gate, against the installed ca-certs' table.
if [ "$("$go" env GOHOSTOS)" != darwin ]; then
  # spec: PORT.md, the build chain -- tests/trust-cases.pin is REPO DIGEST SHA256 DIR: DIR is the table's directory inside the repo
  #       (tests/trust-cases before ca-certs 3.135.0-mavericks.5, trust-cases/ from it), read, never guessed or searched for.
  #       TRUST_CASES_PIN names another pin file (tests/trust-static-test.sh).
  pin="${TRUST_CASES_PIN:-$here/trust-cases.pin}"
  pin_repo="" pin_digest="" pin_sha="" pin_dir=""
  read -r pin_repo pin_digest pin_sha pin_dir < "$pin" || bad "cannot read $pin"
  if [ -z "${SHIPYARD_SCRIPTS:-}" ]; then
    # shellcheck disable=SC1091
    . "$here/../build/msc.sh" >/dev/null 2>&1 || true
  fi
  table=""
  if [ -z "$pin_dir" ]; then
    bad "$pin names no table directory (its fourth field): REPO DIGEST SHA256 DIR"
  elif [ ! -f "${SHIPYARD_SCRIPTS:-/nonexistent}/fetch_pinned_source.sh" ]; then
    bad "no fetch_pinned_source.sh in shipyard's scripts (${SHIPYARD_SCRIPTS:-unset}): install shipyard, or set SHIPYARD_SCRIPTS"
  elif ! sh "$SHIPYARD_SCRIPTS/fetch_pinned_source.sh" "$pin_repo" "$pin_digest" "$pin_sha" "$tmp/cases"; then
    bad "could not fetch ca-certs' trust-cases table at tests/trust-cases.pin ($pin_repo $pin_digest)"
  else
    # platform: fetch_pinned_source.sh extracts the tarball's one top-level directory (<name>-<digest>) as DEST itself
    table="$tmp/cases/$pin_dir"
    [ -d "$table/consumer" ] || { bad "the fetched ca-certs tree has no consumer/ in $pin_dir (the directory tests/trust-cases.pin names)"; table=""; }
  fi
  if [ -n "$table" ]; then
    nrows="$(find "$table/consumer" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d ' ')"
    # spec: PORT.md, the build chain -- runpkg <var> <package> <args>: one package's tests on the host, transcript in <var>
    runpkg() {
      _v=$1; _p=$2; shift 2
      _o="$(CGO_ENABLED=0 "$go" test "$_p" "$@" 2>&1)" || { printf '%s\n' "$_o" | tail -40; bad "go test $_p failed"; }
      printf '%s\n' "$_o" | grep -q '^ok[[:space:]]' || bad "go test $_p did not report ok"
      eval "$_v=\"\$_o\""
    }
    runpkg out_store crypto/internal/mavergreentrust -count=1 -v
    runpkg out_x509 crypto/x509 -run 'CompiledTrust|DenyProbe|Fallback' -count=1 -v
    runpkg out_tls crypto/tls -run CompiledTrust -count=1 -v -args -trustcases="$table"
    all="$(printf '%s\n%s\n%s\n' "$out_store" "$out_x509" "$out_tls")"
    failed="$(printf '%s\n' "$all" | grep -E '^[[:space:]]*--- FAIL: ' || true)"
    [ -z "$failed" ] || bad "a test failed on the host: $failed"
    # spec: PORT.md, the build chain -- no CompiledTrust test may skip, unless that test itself printed the darwin-only reason (the store serves
    #       the system roots only on darwin). A test's own output is what go test -v prints after its === RUN, === CONT or === NAME line and
    #       before another such line, so a skip is matched to its reason by the test's name, not by the line above its SKIP line.
    unexcused() {
      awk -v why='the store serves the system roots only on darwin' '
        /^=== (RUN|CONT|NAME|PAUSE) / { cur = $3; next }
        /^[[:space:]]*--- (PASS|FAIL|SKIP): / {
          if ($2 == "SKIP:" && $3 ~ /^TestCompiledTrust/ && !($3 in excused)) printf " %s", $3
          next
        }
        cur != "" && index($0, why) { excused[cur] = 1 }
      '
    }
    skipped="$(printf '%s\n' "$all" | unexcused)"
    [ -z "$skipped" ] || bad "CompiledTrust tests skipped on the host:$skipped"
    n="$(printf '%s\n' "$out_x509" | grep -c '^--- PASS: TestCompiledTrust' || true)"
    [ "$n" -ge 13 ] || bad "expected >=13 CompiledTrust tests to pass in crypto/x509, saw $n -- did -run match nothing?"
    for t in TestDenyProbeNeverAccepts TestDenyProbeIgnoresUnrelatedServerCert TestDenyProbeTerminatesOnCycle TestDenyProbeDepthCap; do
      printf '%s\n' "$out_x509" | grep -q "^--- PASS: $t " || bad "$t did not pass on the host"
    done
    for t in TestFallback TestFallbackPanic; do
      printf '%s\n' "$out_x509" | grep -q "^--- PASS: $t " || bad "upstream $t did not pass on the host"
    done
    n="$(printf '%s\n' "$out_tls" | grep -c '^--- PASS: TestCompiledTrust' || true)"
    [ "$n" -ge 9 ] || bad "expected >=9 CompiledTrust tests to pass in crypto/tls, saw $n -- did -run match nothing?"
    if printf '%s\n' "$out_tls" | grep -q '^--- PASS: TestCompiledTrustTable '; then
      rows="$(printf '%s\n' "$out_tls" | grep -c '^[[:space:]]*--- PASS: TestCompiledTrustTable/' || true)"
      [ "$rows" = "$nrows" ] || bad "TestCompiledTrustTable passed $rows rows, but the table has $nrows"
    else
      bad "TestCompiledTrustTable did not pass"
    fi
  fi
fi

[ "$fail" = 0 ] || exit 1
[ -z "$rows" ] || rows=" (TestCompiledTrustTable: $rows rows of $nrows in the pinned table)"
echo "PASS: trust-static$rows"
