#!/bin/sh
# platform: host-agnostic
# spec: tests/trust-static.sh -- the loadSystemRoots hook is checked where the line's Go minor keeps it, and only there: root.go's
#       `compiledTrustPlatformRoots(); handled` (patch 0016) from Go 1.27, root_darwin.go's `compiledTrustPlatformRoots()` (patch 0013)
#       on Go 1.26; verify.go must call compiledTrustBeginVerify (0010; 2.0.0's compiledTrustBeforeVerify still passes), and crypto/tls
#       must carry every compiled-trust hook site of the line's tls patch, each found by its file and call and each refused by name.
#       On a non-darwin host the table at tests/trust-cases.pin is fetched with shipyard's fetch_pinned_source.sh and the compiled-trust
#       tests run against it: no CompiledTrust test may skip unless that test itself gave the darwin-only reason, TestCompiledTrustTable
#       must pass one subtest per consumer row. Proven with tests/fixtures/line-126 and line-127, a stub go and a stub fetcher.
here=$(cd "$(dirname "$0")/.." && pwd)
# spec: tests/fixtures/line-* are copies of what a line holds and stay out of the tarball, so this test skips there
ls -d "$here"/tests/fixtures/line-* >/dev/null 2>&1 || { echo "skip: no tests/fixtures/line-* (run from the tarball); this test needs the line fixtures"; exit 77; }
t=$(mktemp -d "${TMPDIR:-/tmp}/trust-static-test.XXXXXX") || exit 1
[ -d "$t" ] || exit 1
trap 'rm -rf "$t"' EXIT
fail() { echo "FAIL: $*"; exit 1; }
STUB="$t/stub"; mkdir -p "$STUB"; export STUB
mkdir -p "$t/shipyard"
SHIPYARD_SCRIPTS="$t/shipyard"; export SHIPYARD_SCRIPTS
read -r pin_repo pin_digest pin_sha pin_dir < "$here/tests/trust-cases.pin" || fail "tests/trust-cases.pin is unreadable"
[ -n "$pin_dir" ] || fail "tests/trust-cases.pin has no fourth field: the table's directory inside the repo"

# spec: tests/trust-static-test.sh -- the stub fetcher records its arguments and lays down what the real one does: DEST is the tarball's
#       top directory (<name>-<digest>, renamed to DEST), so the table is DEST/<the pin's fourth field>; it lays it at
#       DEST/$STUB_TABLE_DIR (default trust-cases, today's pin), with $STUB_ROWS consumer rows (default 3); STUB_FETCH_RC fails it
cat > "$t/shipyard/fetch_pinned_source.sh" <<'EOF'
#!/bin/sh
echo "$*" > "$STUB/fetch-args"
[ "${STUB_FETCH_RC:-0}" = 0 ] || { echo "fetch_pinned_source: could not fetch" >&2; exit "$STUB_FETCH_RC"; }
d="$4/${STUB_TABLE_DIR:-trust-cases}"
i=1; while [ $i -le "${STUB_ROWS:-3}" ]; do mkdir -p "$d/consumer/00$i-row"; : > "$d/consumer/00$i-row/case"; i=$((i + 1)); done
EOF

# spec: tests/trust-static-test.sh -- good transcripts, one per package; set_transcripts rewrites them, and a test edits one with sed
set_transcripts() {
  {
    i=1; while [ $i -le 12 ]; do echo "--- PASS: TestStoreCase$i (0.00s)"; i=$((i + 1)); done
    echo PASS; printf 'ok  \tcrypto/internal/mavergreentrust\t0.1s\n'
  } > "$STUB/test-mavergreentrust"
  {
    i=1; while [ $i -le 13 ]; do echo "=== RUN   TestCompiledTrustCase$i"; echo "--- PASS: TestCompiledTrustCase$i (0.00s)"; i=$((i + 1)); done
    for n in SystemCertPoolFollowsStore FallbackDoesNotDisplaceStore; do
      echo "=== RUN   TestCompiledTrust$n"
      echo "    root_compiledtrust_test.go:459: the store serves the system roots only on darwin"
      echo "--- SKIP: TestCompiledTrust$n (0.00s)"
    done
    for n in NeverAccepts IgnoresUnrelatedServerCert TerminatesOnCycle DepthCap; do echo "--- PASS: TestDenyProbe$n (0.00s)"; done
    echo "--- PASS: TestFallback (0.00s)"; echo "--- PASS: TestFallbackPanic (0.00s)"
    echo PASS; printf 'ok  \tcrypto/x509\t0.5s\n'
  } > "$STUB/test-x509"
  {
    echo "=== RUN   TestCompiledTrustTable"
    i=1; while [ $i -le 3 ]; do echo "    --- PASS: TestCompiledTrustTable/00$i-row (0.00s)"; i=$((i + 1)); done
    echo "--- PASS: TestCompiledTrustTable (0.01s)"
    echo "--- PASS: TestCompiledTrustDANEAndPinLeaf (0.00s)"
    i=1; while [ $i -le 7 ]; do echo "--- PASS: TestCompiledTrustTLSCase$i (0.00s)"; i=$((i + 1)); done
    echo PASS; printf 'ok  \tcrypto/tls\t0.3s\n'
  } > "$STUB/test-tls"
}

# spec: tests/trust-static-test.sh -- the crypto/tls hook sites, FILE|CALL|SITE: the call the line's tls patch adds, as the patch spells it,
#       and the site trust-static.sh names when it is gone
cat > "$t/tls-sites" <<'SITES'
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
# spec: tests/trust-static-test.sh -- tree <dir> <go version> <hook: 126|127> -- a stub Go tree: VERSION, the 10.9 systemVerify fix, the
#       loadSystemRoots hook, 0010's call and every crypto/tls hook site, and a go that builds anything, says its host is $STUB_HOST (default linux), records
#       each go test's arguments, and prints $STUB/test-<package> (exiting $STUB/rc-<package> when present)
tree() {
  d=$1; mkdir -p "$d/bin" "$d/src/crypto/x509" "$d/src/crypto/tls"
  printf '%s\ntime 2026-01-01T00:00:00Z\n' "$2" > "$d/VERSION"
  printf 'package x509\n' > "$d/src/crypto/x509/root.go"
  printf 'package x509\n\tSecTrustCreateWithCertificates(certs, sslPolicy)\n' > "$d/src/crypto/x509/root_darwin.go"
  printf 'package x509\n\tct, ctErr := compiledTrustBeginVerify(c, &opts)\n' > "$d/src/crypto/x509/verify.go"
  for _f in common.go handshake_client.go handshake_server.go handshake_server_tls13.go; do printf 'package tls\n' > "$d/src/crypto/tls/$_f"; done
  while IFS='|' read -r _f _call _site; do printf '\t\tif x := %s; x != nil {\n' "$_call" >> "$d/src/crypto/tls/$_f"; done < "$t/tls-sites"
  case "$3" in
    127) printf '\tif pool, handled, err := compiledTrustPlatformRoots(); handled {\n' >> "$d/src/crypto/x509/root.go" ;;
    126) printf '\tif roots, handled, err := compiledTrustPlatformRoots(); handled {\n' >> "$d/src/crypto/x509/root_darwin.go" ;;
  esac
  cat > "$d/bin/go" <<'GOEOF'
#!/bin/sh
case "$1" in
  env) echo "${STUB_HOST:-linux}" ;;
  test) for a in "$@"; do case "$a" in crypto/*) p="${a##*/}" ;; esac; done
        echo "$*" >> "$STUB/test-args"
        cat "$STUB/test-$p"
        if [ -f "$STUB/rc-$p" ]; then exit "$(cat "$STUB/rc-$p")"; fi ;;
esac
exit 0
GOEOF
  chmod +x "$d/bin/go"
}
# spec: tests/trust-static-test.sh -- run_line <line> <go version> <hook> -- the builder tree at the WORK env.sh derives for that fixture
run_line() {
  rm -rf "$t/mbr" "$STUB/test-args" "$STUB/fetch-args"; tree "$t/mbr/golang-go$1/go" "$2" "$3"
  LINE_ROOT="$here/tests/fixtures/line-$1" MAVERICKS_BUILD_ROOT="$t/mbr" sh "$here/tests/trust-static.sh" > "$t/out" 2>&1
}
pass() { run_line "$@" || fail "line $1, tree $2 with the $3 hook should pass: $(cat "$t/out")"; grep -q '^PASS: trust-static' "$t/out" || fail "no PASS line: $(cat "$t/out")"; }
refuse() { # line version hook want
  if run_line "$1" "$2" "$3"; then fail "line $1, tree $2 with the $3 hook should fail: $(cat "$t/out")"; fi
  grep -qF -- "$4" "$t/out" || fail "line $1, tree $2 with the $3 hook: want '$4', got: $(cat "$t/out")"
}
# spec: tests/trust-static-test.sh -- broken <name> <package> <sed> <want> -- one package's transcript edited, and the check fails naming why
broken() {
  set_transcripts
  sed -e "$3" "$STUB/test-$2" > "$STUB/edit" && mv "$STUB/edit" "$STUB/test-$2"
  if run_line 127 go1.27.4 127; then fail "$1: should fail: $(cat "$t/out")"; fi
  grep -qF -- "$4" "$t/out" || fail "$1: want '$4', got: $(cat "$t/out")"
}

set_transcripts
pass 126 go1.26.11 126
pass 127 go1.27.4 127
# spec: tests/trust-static-test.sh -- the fetch is exactly the pin, and the table it lays down is what the tls run is handed
set -- $(cat "$STUB/fetch-args")
[ "$1 $2 $3" = "$pin_repo $pin_digest $pin_sha" ] && [ $# = 4 ] \
  || fail "fetch_pinned_source.sh was not called with tests/trust-cases.pin's repo, digest and sha256 and a DEST: $(cat "$STUB/fetch-args")"
grep -q "^test crypto/tls .*-args -trustcases=$4/$pin_dir\$" "$STUB/test-args" \
  || fail "crypto/tls was not run against the fetched table: $(cat "$STUB/test-args")"
grep '^test crypto/internal/mavergreentrust' "$STUB/test-args" | grep -q -- '-run' \
  && fail "crypto/internal/mavergreentrust is ours whole: it runs without -run: $(cat "$STUB/test-args")"
grep -qF "test crypto/x509 -run CompiledTrust|DenyProbe|Fallback" "$STUB/test-args" \
  || fail "crypto/x509 runs CompiledTrust, DenyProbe and Fallback: $(cat "$STUB/test-args")"

refuse 126 go1.26.11 127 "root_darwin.go's loadSystemRoots no longer serves ca-certs' compiled trust (Go 1.26: the line's patch 0013)"
refuse 127 go1.27.4 126 "root.go's loadSystemRoots no longer hands darwin to ca-certs' compiled trust (Go 1.27: the line's patch 0016)"
refuse 126 go1.27.4 127 "is Go 1.26, but the tree at"

# spec: tests/trust-static-test.sh -- 0010's and 0022's calls are each required
rm -rf "$t/mbr"; tree "$t/mbr/golang-go127/go" go1.27.4 127
printf 'package x509\n' > "$t/mbr/golang-go127/go/src/crypto/x509/verify.go"
LINE_ROOT="$here/tests/fixtures/line-127" MAVERICKS_BUILD_ROOT="$t/mbr" sh "$here/tests/trust-static.sh" > "$t/out" 2>&1 && fail "verify.go without compiledTrustBeginVerify should fail"
grep -qF "verify.go no longer calls compiledTrustBeginVerify (the line's patch 0010)" "$t/out" || fail "0010 refusal: $(cat "$t/out")"
rm -rf "$t/mbr"; tree "$t/mbr/golang-go127/go" go1.27.4 127
printf 'package x509\n\tif err := compiledTrustBeforeVerify(c, &opts); err != nil {\n' > "$t/mbr/golang-go127/go/src/crypto/x509/verify.go"
LINE_ROOT="$here/tests/fixtures/line-127" MAVERICKS_BUILD_ROOT="$t/mbr" sh "$here/tests/trust-static.sh" > "$t/out" 2>&1
grep -qF "verify.go no longer calls" "$t/out" && fail "a 2.0.0 line's compiledTrustBeforeVerify should still pass: $(cat "$t/out")"
# spec: tests/trust-static-test.sh -- each crypto/tls hook site is required on its own: with only that call gone from its file, the check
#       fails naming the file, the call and the site
while IFS='|' read -r f call site; do
  rm -rf "$t/mbr"; tree "$t/mbr/golang-go127/go" go1.27.4 127
  g="$t/mbr/golang-go127/go/src/crypto/tls/$f"
  grep -vF -- "$call" "$g" > "$t/edit"; mv "$t/edit" "$g"
  LINE_ROOT="$here/tests/fixtures/line-127" MAVERICKS_BUILD_ROOT="$t/mbr" sh "$here/tests/trust-static.sh" > "$t/out" 2>&1 < /dev/null \
    && fail "$f without $site should fail"
  grep -qF "$f no longer calls $call at $site" "$t/out" || fail "$site refusal: $(cat "$t/out")"
done < "$t/tls-sites"

# spec: tests/trust-static-test.sh -- the table and the test results
broken "a row short" tls '/TestCompiledTrustTable\/003-row/d' "TestCompiledTrustTable passed 2 rows, but the table has 3"
broken "a row skipped" tls 's/--- PASS: TestCompiledTrustTable\/002-row/--- SKIP: TestCompiledTrustTable\/002-row/' "CompiledTrust tests skipped"
broken "the table did not pass" tls '/^--- PASS: TestCompiledTrustTable /d' "TestCompiledTrustTable did not pass"
broken "the table skipped" tls 's/^--- PASS: TestCompiledTrustTable /--- SKIP: TestCompiledTrustTable /' "CompiledTrust tests skipped"
broken "a CompiledTrust x509 skip" x509 's/PASS: TestCompiledTrustCase4 /SKIP: TestCompiledTrustCase4 /' "CompiledTrust tests skipped"
broken "the darwin-only skip, for another reason" x509 's/the store serves the system roots only on darwin/no network/' "CompiledTrust tests skipped"
# spec: tests/trust-static-test.sh -- a skip's reason is the one its own test printed (go test -v's === RUN/NAME/CONT lines say whose output
#       follows), not whatever line sits above its SKIP line: another test's output between them is no failure, and the darwin-only
#       reason printed by another test does not excuse a skip
set_transcripts
sed -e '/^--- SKIP: TestCompiledTrustFallbackDoesNotDisplaceStore /i\
=== NAME  TestCompiledTrustCase2\
    root_compiledtrust_test.go:12: unrelated output\
=== NAME  TestCompiledTrustFallbackDoesNotDisplaceStore' "$STUB/test-x509" > "$STUB/edit" && mv "$STUB/edit" "$STUB/test-x509"
pass 127 go1.27.4 127
broken "the darwin-only reason printed by another test" x509 '/^=== RUN   TestCompiledTrustFallbackDoesNotDisplaceStore/a\
=== NAME  TestCompiledTrustCase3' "CompiledTrust tests skipped on the host: TestCompiledTrustFallbackDoesNotDisplaceStore"
broken "too few x509 passes" x509 '/TestCompiledTrustCase13 /d' "expected >=13 CompiledTrust tests to pass in crypto/x509, saw 12"
broken "a DenyProbe test missing" x509 '/TestDenyProbeTerminatesOnCycle/d' "TestDenyProbeTerminatesOnCycle did not pass"
broken "the DenyProbe depth-cap test missing" x509 '/TestDenyProbeDepthCap/d' "TestDenyProbeDepthCap did not pass"
broken "no TestFallback" x509 '/^--- PASS: TestFallback (/d' "upstream TestFallback did not pass"
broken "a failure" mavergreentrust 's/PASS: TestStoreCase3 /FAIL: TestStoreCase3 /' "a test failed"
broken "no ok" mavergreentrust '/^ok /d' "go test crypto/internal/mavergreentrust did not report ok"
broken "too few tls passes" tls '/TestCompiledTrustTLSCase7 /d' "expected >=9 CompiledTrust tests to pass in crypto/tls, saw 8"
set_transcripts; echo 1 > "$STUB/rc-x509"
refuse 127 go1.27.4 127 "go test crypto/x509 failed"
rm -f "$STUB/rc-x509"
STUB_ROWS=4; export STUB_ROWS
refuse 127 go1.27.4 127 "TestCompiledTrustTable passed 3 rows, but the table has 4"
unset STUB_ROWS
STUB_FETCH_RC=1; export STUB_FETCH_RC
refuse 127 go1.27.4 127 "could not fetch ca-certs' trust-cases table at tests/trust-cases.pin"
unset STUB_FETCH_RC
# spec: tests/trust-static-test.sh -- the table's directory is the pin's fourth field, never guessed: the pin names trust-cases (ca-certs
#       3.135.0-mavericks.5 and later), so a tree holding its table at the old tests/trust-cases fails, and passes once a pin names that
#       directory; a pin without the field fails
[ "$pin_dir" = trust-cases ] || fail "tests/trust-cases.pin names $pin_dir; ca-certs 3.135.0-mavericks.5 and later keep the table in trust-cases"
STUB_TABLE_DIR=tests/trust-cases; export STUB_TABLE_DIR
refuse 127 go1.27.4 127 "has no consumer/ in trust-cases (the directory tests/trust-cases.pin names)"
printf '%s %s %s tests/trust-cases\n' "$pin_repo" "$pin_digest" "$pin_sha" > "$t/moved.pin"
TRUST_CASES_PIN="$t/moved.pin"; export TRUST_CASES_PIN
pass 127 go1.27.4 127
grep -q "^test crypto/tls .*-args -trustcases=.*/tests/trust-cases\$" "$STUB/test-args" \
  || fail "crypto/tls was not run against the pin's tests/trust-cases/: $(cat "$STUB/test-args")"
unset STUB_TABLE_DIR
printf '%s %s %s\n' "$pin_repo" "$pin_digest" "$pin_sha" > "$t/short.pin"
TRUST_CASES_PIN="$t/short.pin"
refuse 127 go1.27.4 127 "names no table directory (its fourth field)"
unset TRUST_CASES_PIN
mkdir -p "$t/no-shipyard"; SHIPYARD_SCRIPTS="$t/no-shipyard"
refuse 127 go1.27.4 127 "no fetch_pinned_source.sh"
SHIPYARD_SCRIPTS="$t/shipyard"
# spec: tests/trust-static-test.sh -- on a darwin host nothing is fetched or tested here (tests/on-target/run.sh is the gate)
STUB_HOST=darwin; export STUB_HOST
pass 127 go1.27.4 127
[ ! -f "$STUB/fetch-args" ] && [ ! -f "$STUB/test-args" ] || fail "a darwin host fetched or tested: $(cat "$STUB/fetch-args" "$STUB/test-args" 2>/dev/null)"
unset STUB_HOST

# spec: tests/trust-static-test.sh -- TRUST_STATIC_GOROOT names no line, so the tree's VERSION decides
tree "$t/g126" go1.26.11 126
TRUST_STATIC_GOROOT="$t/g126" sh "$here/tests/trust-static.sh" > "$t/out" 2>&1 || fail "a go1.26 tree with 0013's hook should pass: $(cat "$t/out")"
tree "$t/g126b" go1.26.11 127
TRUST_STATIC_GOROOT="$t/g126b" sh "$here/tests/trust-static.sh" > "$t/out" 2>&1 && fail "a go1.26 tree with only 0016's hook should fail: $(cat "$t/out")"
echo "PASS: trust-static-test"
