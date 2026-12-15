#!/bin/sh
# platform: host-agnostic
# spec: tests/on-target/run.sh -- check 2 holds the darwin trust assertions: ca-certs' consumer table (the installed one; a missing table
#       fails) passes through crypto/tls with one PASS per row; crypto/internal/mavergreentrust passes whole; crypto/x509's CompiledTrust,
#       DenyProbe and LegacySecTrust tests pass with none skipped; TestFallback, TestFallbackPanic and TestSSLCertEnvOverride pass; patch
#       0018's SKIPs carry their exact reasons and no other test skips. On Go 1.26, which builds only TestIssue51759 and TestHybridPool of
#       0018's four on darwin and has no TestSSLCertEnvOverride, those two SKIPs are required and the other three must not run. The
#       real-store check runs tests/trust/untrusted against the installed ca-certs: REJECTED x509.UnknownAuthorityError and a silent
#       stderr. A missing var/trust fails (ca-certs 3.135.0-mavericks.3 and later always ship one); only a run that says it expects none
#       (ON_TARGET_EXPECT_NO_TRUST=1) accepts the missing-store line, says so, and fails if var/trust is there after all. Proven here with a
#       stub go replaying go test transcripts and a stub program, since the suite itself runs only in the 10.9 guest.
here=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d "${TMPDIR:-/tmp}/on-target-trust-test.XXXXXX") || exit 1
[ -d "$t" ] || exit 1
trap 'rm -rf "$t"' EXIT

die() { echo "FAIL: $*"; exit 1; }

# spec: tests/on-target-trust-test.sh -- the stub go: `go version` answers as go1.$STUB_MINOR (default 27) does on 10.9; `go test` prints
#       $t/transcript-<package> and exits $t/rc-<package> (default 0), recording its arguments in $t/test-args; `go build -o X` writes a
#       program X that prints $t/prog-out and, on stderr, $t/prog-err; anything else succeeds silently
mkdir -p "$t/goroot/bin" "$t/clang22/bin"
cat > "$t/goroot/bin/go" <<EOF
#!/bin/sh
T="$t"
if [ "\$1" = version ]; then echo "go version go1.\${STUB_MINOR:-27}.1 darwin/amd64"; exit 0; fi
if [ "\$1" = test ]; then
  for a in "\$@"; do case "\$a" in crypto/*) p="\${a##*/}" ;; esac; done
  echo "\$*" >> "\$T/test-args"
  cat "\$T/transcript-\$p"
  if [ -f "\$T/rc-\$p" ]; then exit "\$(cat "\$T/rc-\$p")"; fi
  exit 0
fi
if [ "\$1" = build ]; then
  o=""; prev=""; for a in "\$@"; do [ "\$prev" = -o ] && o="\$a"; prev="\$a"; done
  [ -n "\$o" ] && printf '#!/bin/sh\ncat "%s"\ncat "%s" >&2\n' "\$T/prog-out" "\$T/prog-err" > "\$o" && chmod +x "\$o"
fi
exit 0
EOF
for x in llvm-nm llvm-otool; do printf '#!/bin/sh\n' > "$t/clang22/bin/$x"; chmod +x "$t/clang22/bin/$x"; done
chmod +x "$t/goroot/bin/go"

# spec: tests/on-target-trust-test.sh -- the installed ca-certs: a consumer table of three rows, and a var/trust the suite looks for
mkdir -p "$t/cases/consumer/001-a" "$t/cases/consumer/002-b" "$t/cases/consumer/003-c" "$t/trust"
TRUST_CASES="$t/cases"; CA_CERTS_TRUST="$t/trust"; export TRUST_CASES CA_CERTS_TRUST

# spec: tests/on-target-trust-test.sh -- good transcripts, shaped as go1.$1 (27 or 26) with the lines' patches prints them on 10.9, and a
#       real-store program answering as a ready store does
good() {
  {
    i=1; while [ $i -le 13 ]; do echo "--- PASS: TestStoreCase$i (0.00s)"; i=$((i + 1)); done
    echo PASS; printf 'ok  \tcrypto/internal/mavergreentrust\t0.2s\n'
  } > "$t/transcript-mavergreentrust"
  {
    i=1; while [ $i -le 14 ]; do echo "--- PASS: TestCompiledTrustCase$i (0.00s)"; i=$((i + 1)); done
    for n in NeverAccepts IgnoresUnrelatedServerCert TerminatesOnCycle DepthCap; do echo "--- PASS: TestDenyProbe$n (0.00s)"; done
    for n in RejectsUntrusted SystemVerifyVerifiesChain TypedErrors; do echo "--- PASS: TestLegacySecTrust$n (0.10s)"; done
    echo "--- PASS: TestFallback (0.00s)"
    echo "--- PASS: TestFallbackPanic (0.00s)"
    if [ "$1" = 27 ]; then
      echo "=== RUN   TestSSLCertEnvOverride"
      echo "--- PASS: TestSSLCertEnvOverride (0.06s)"
      echo "=== RUN   TestEnvVars"
      echo "    root_test.go:129: darwin: the compiled trust store serves the system roots, and SSL_CERT_FILE and SSL_CERT_DIR are not honoured (PORT.md invariant 5)"
      echo "--- SKIP: TestEnvVars (0.00s)"
      echo "=== RUN   TestLoadSystemCertsLoadColonSeparatedDirs"
      echo "    root_test.go:259: darwin: the compiled trust store serves the system roots, and SSL_CERT_FILE and SSL_CERT_DIR are not honoured (PORT.md invariant 5)"
      echo "--- SKIP: TestLoadSystemCertsLoadColonSeparatedDirs (0.00s)"
    fi
    echo "=== RUN   TestIssue51759"
    echo "    verify_test.go:1704: darwin: Go's verifier over the compiled trust store is the default, not Apple's (PORT.md)"
    echo "--- SKIP: TestIssue51759 (0.00s)"
    echo "=== RUN   TestHybridPool"
    echo "    hybrid_pool_test.go:24: darwin: Go's verifier over the compiled trust store is the default, and it does no AIA fetching (PORT.md)"
    echo "--- SKIP: TestHybridPool (0.00s)"
    echo PASS; printf 'ok  \tcrypto/x509\t3.205s\n'
  } > "$t/transcript-x509"
  {
    echo "=== RUN   TestCompiledTrustTable"
    for r in 001-a 002-b 003-c; do echo "    --- PASS: TestCompiledTrustTable/$r (0.00s)"; done
    echo "--- PASS: TestCompiledTrustTable (0.02s)"
    echo "--- PASS: TestCompiledTrustDANEAndPinLeaf (0.00s)"
    i=1; while [ $i -le 7 ]; do echo "--- PASS: TestCompiledTrustTLSCase$i (0.00s)"; i=$((i + 1)); done
    echo PASS; printf 'ok  \tcrypto/tls\t0.4s\n'
  } > "$t/transcript-tls"
  echo 'REJECTED x509.UnknownAuthorityError' > "$t/prog-out"
  : > "$t/prog-err"
  rm -f "$t"/rc-* "$t/test-args"
}

# spec: tests/on-target-trust-test.sh -- check2 <minor> <package> <sed script>: runs the suite on the good transcripts, that package's edited
#       by the sed script, and leaves check 2's lines (those before the first pure-go line) in $t/check2 and its FAIL lines in $t/fails
check2() {
  good "$1"
  sed -e "$3" "$t/transcript-$2" > "$t/edit" && mv "$t/edit" "$t/transcript-$2"
  [ -z "${EXTRA:-}" ] || printf '%s\n' "$EXTRA" >> "$t/transcript-x509"
  suite "$1"
}
# spec: tests/on-target-trust-test.sh -- suite <minor>: check2's run, on the transcripts as they stand
suite() {
  STUB_MINOR=$1 MAVERGREEN_CLANG22="$t/clang22" GOROOT="$t/goroot" sh "$here/tests/on-target/run.sh" > "$t/suite" 2>&1
  sed -n '/pure-go \[/q;p' "$t/suite" > "$t/check2"
  sed -n '/^FAIL: /p' "$t/check2" > "$t/fails"
}
expect() { # name package sed want-substring
  check2 27 "$2" "$3"
  grep -qF -- "$4" "$t/fails" || die "$1: check 2 should fail with '$4', got: $(cat "$t/fails")"
}
expect126() { # name package sed want-substring
  check2 26 "$2" "$3"
  grep -qF -- "$4" "$t/fails" || die "1.26 $1: check 2 should fail with '$4', got: $(cat "$t/fails")"
}

check2 27 x509 ''
[ ! -s "$t/fails" ] || die "the good transcripts should pass check 2: $(cat "$t/fails")"
grep -qF "ok   crypto/x509: 14 CompiledTrust, 4 DenyProbe and 3 LegacySecTrust tests, TestFallback, TestFallbackPanic, TestSSLCertEnvOverride; patch 0018's 4 SKIPs with their reasons" "$t/check2" \
  || die "the good transcripts should report crypto/x509 ok: $(cat "$t/check2")"
grep -qF "ok   crypto/tls: ca-certs' consumer table at $t/cases, 3 rows of 3" "$t/check2" || die "the table's ok line: $(cat "$t/check2")"
grep -qF "ok   real store [$t/trust]: REJECTED x509.UnknownAuthorityError" "$t/check2" || die "the real-store ok line: $(cat "$t/check2")"
grep -q '^test crypto/internal/mavergreentrust' "$t/test-args" || die "crypto/internal/mavergreentrust did not run: $(cat "$t/test-args")"
grep '^test crypto/internal/mavergreentrust' "$t/test-args" | grep -q -- -run && die "crypto/internal/mavergreentrust is ours whole: no -run: $(cat "$t/test-args")"
grep -q "^test crypto/tls .*-run CompiledTrust .*-args -trustcases=$t/cases\$" "$t/test-args" || die "crypto/tls is run against the installed table: $(cat "$t/test-args")"

# spec: tests/on-target-trust-test.sh -- crypto/x509
expect "13 CompiledTrust passes" x509 '/TestCompiledTrustCase14 /d' "expected >=14 CompiledTrust tests to pass in crypto/x509, saw 13"
expect "a CompiledTrust skip" x509 's/PASS: TestCompiledTrustCase3 /SKIP: TestCompiledTrustCase3 /' "tests skipped on the target"
expect "a LegacySecTrust skip" x509 's/PASS: TestLegacySecTrustTypedErrors /SKIP: TestLegacySecTrustTypedErrors /' "tests skipped on the target"
expect "no LegacySecTrust chain test" x509 '/TestLegacySecTrustSystemVerifyVerifiesChain/d' "TestLegacySecTrustSystemVerifyVerifiesChain did not pass"
expect "no DenyProbe cycle test" x509 '/TestDenyProbeTerminatesOnCycle/d' "TestDenyProbeTerminatesOnCycle did not pass"
expect "no DenyProbe depth-cap test" x509 '/TestDenyProbeDepthCap/d' "TestDenyProbeDepthCap did not pass"
EXTRA='    --- SKIP: TestFallback/sub (0.00s)'
expect "a subtest skip" x509 '' "tests skipped on the target"
EXTRA=
expect "no TestFallback" x509 '/^--- PASS: TestFallback (/d' "upstream TestFallback did not pass"
expect "no TestFallbackPanic" x509 '/TestFallbackPanic/d' "upstream TestFallbackPanic did not pass"
expect "no TestSSLCertEnvOverride" x509 '/TestSSLCertEnvOverride/d' "TestSSLCertEnvOverride did not pass"
expect "TestEnvVars passes" x509 's/SKIP: TestEnvVars /PASS: TestEnvVars /' "upstream TestEnvVars did not SKIP on darwin"
expect "TestHybridPool missing" x509 '/TestHybridPool/d' "upstream TestHybridPool did not SKIP on darwin"
expect "wrong reason" x509 's/root_test.go:259: darwin: the compiled trust store serves/root_test.go:259: no network/' \
  "TestLoadSystemCertsLoadColonSeparatedDirs skipped, but its reason is not patch 0018's"
expect "reason without darwin:" x509 's/verify_test.go:1704: darwin: /verify_test.go:1704: /' "TestIssue51759 skipped, but its reason is not patch 0018's"
expect "reasons swapped" x509 's/root_test.go:129: darwin: .*/root_test.go:129: darwin: Go'"'"'s verifier over the compiled trust store is the default (PORT.md)/' \
  "TestEnvVars skipped, but its reason is not patch 0018's"
expect "a SKIP with no reason line" x509 '/hybrid_pool_test.go:24:/d' "TestHybridPool skipped, but its reason is not patch 0018's"
# spec: tests/on-target/run.sh -- a skip's reason is its own test's output, matched by name: another test's output between a reason and its SKIP
#       line passes, and the reason printed under another test's === NAME line, even just above the SKIP line, fails
good 27
awk '{ print } /verify_test.go:1704:/ { print "=== NAME  TestFallback"; print "    root_test.go:300: another test'"'"'s line"; print "=== NAME  TestIssue51759" }' \
  "$t/transcript-x509" > "$t/edit" && mv "$t/edit" "$t/transcript-x509"
suite 27
[ ! -s "$t/fails" ] || die "another test's output between a reason and its SKIP line should pass: $(cat "$t/fails")"
good 27
awk '/hybrid_pool_test.go:24:/ { print "=== NAME  TestFallback" } { print }' "$t/transcript-x509" > "$t/edit" && mv "$t/edit" "$t/transcript-x509"
suite 27
grep -qF "TestHybridPool skipped, but its reason is not patch 0018's" "$t/fails" \
  || die "a reason printed under another test's === NAME line should fail: $(cat "$t/fails")"
expect "no ok line" x509 '/^ok /d' "go test crypto/x509 did not report ok"
EXTRA='    --- FAIL: TestFallback/sub (0.00s)'
expect "a FAIL line" x509 '' "tests failed on the target"
EXTRA=
good 27; echo 1 > "$t/rc-x509"
STUB_MINOR=27 MAVERGREEN_CLANG22="$t/clang22" GOROOT="$t/goroot" sh "$here/tests/on-target/run.sh" > "$t/suite" 2>&1
grep -qF "go test crypto/x509 failed" "$t/suite" || die "go test exiting 1 should fail check 2: $(cat "$t/suite")"

# spec: tests/on-target-trust-test.sh -- crypto/internal/mavergreentrust and crypto/tls
expect "a store test fails" mavergreentrust 's/PASS: TestStoreCase2 /FAIL: TestStoreCase2 /' "tests failed on the target"
expect "a store test skips" mavergreentrust 's/PASS: TestStoreCase2 /SKIP: TestStoreCase2 /' "tests skipped on the target"
expect "no store ok" mavergreentrust '/^ok /d' "go test crypto/internal/mavergreentrust did not report ok"
expect "a row short" tls '/TestCompiledTrustTable\/003-c/d' "TestCompiledTrustTable passed 2 rows, but the table at $t/cases has 3"
expect "a row skipped" tls 's/--- PASS: TestCompiledTrustTable\/002-b/--- SKIP: TestCompiledTrustTable\/002-b/' "tests skipped on the target"
expect "the table skipped" tls 's/^--- PASS: TestCompiledTrustTable /--- SKIP: TestCompiledTrustTable /' "tests skipped on the target"
expect "the table did not pass" tls '/^--- PASS: TestCompiledTrustTable /d' "TestCompiledTrustTable did not pass"
expect "too few tls passes" tls '/TestCompiledTrustTLSCase7 /d' "expected >=9 CompiledTrust tests to pass in crypto/tls, saw 8"
mv "$t/cases" "$t/cases.away"
check2 27 x509 ''
grep -qF "no ca-certs consumer table at $t/cases" "$t/fails" || die "a missing table should fail check 2: $(cat "$t/fails")"
mv "$t/cases.away" "$t/cases"

# spec: tests/on-target-trust-test.sh -- the real-store check: a ready store rejects silently; a missing var/trust fails, unless the run
#       expects none (ON_TARGET_EXPECT_NO_TRUST=1), when the missing-store line is accepted and said
good 27; echo 'VERIFIED' > "$t/prog-out"
check2_prog() { # name want, with prog-out/prog-err already set after good
  STUB_MINOR=27 MAVERGREEN_CLANG22="$t/clang22" GOROOT="$t/goroot" sh "$here/tests/on-target/run.sh" > "$t/suite" 2>&1
  sed -n '/pure-go \[/q;/^FAIL: /p' "$t/suite" > "$t/fails"
  grep -qF -- "$2" "$t/fails" || die "$1: check 2 should fail with '$2', got: $(cat "$t/fails")"
}
check2_prog "an untrusted chain verified" "real store [$t/trust]: want 'REJECTED x509.UnknownAuthorityError', got: VERIFIED"
good 27; echo 'crypto/x509: ca-certs is not installed (no /usr/local/mavergreen/ca-certs/var/trust); using the system verifier' > "$t/prog-err"
check2_prog "the missing-store line with a var/trust" "real store [$t/trust]: the program said on stderr:"
good 27; echo 'crypto/x509: ca-certs is not installed (no /usr/local/mavergreen/ca-certs/var/trust); using the system verifier' > "$t/prog-err"
ON_TARGET_EXPECT_NO_TRUST=1; export ON_TARGET_EXPECT_NO_TRUST
check2_prog "a run expecting no var/trust, with one there" "real store: ON_TARGET_EXPECT_NO_TRUST=1, but $t/trust exists"
rmdir "$t/trust"
STUB_MINOR=27 MAVERGREEN_CLANG22="$t/clang22" GOROOT="$t/goroot" sh "$here/tests/on-target/run.sh" > "$t/suite" 2>&1
sed -n '/pure-go \[/q;p' "$t/suite" > "$t/check2"
grep '^FAIL: ' "$t/check2" && die "no var/trust, expected: the missing-store behaviour should be accepted: $(cat "$t/check2")"
grep -qF "ok   real store: MISSING, as ON_TARGET_EXPECT_NO_TRUST=1 says -- $t/trust does not exist, so Go used Apple's verifier: REJECTED x509.UnknownAuthorityError" "$t/check2" \
  || die "no var/trust, expected: the suite must say it accepted the missing store: $(cat "$t/check2")"
good 27; rmdir "$t/trust" 2>/dev/null
check2_prog "no var/trust and no missing-store line" "real store: $t/trust does not exist, but the program did not say ca-certs is missing"
unset ON_TARGET_EXPECT_NO_TRUST
good 27; echo 'crypto/x509: ca-certs is not installed (no /usr/local/mavergreen/ca-certs/var/trust); using the system verifier' > "$t/prog-err"
rmdir "$t/trust" 2>/dev/null
check2_prog "no var/trust, not expected" "real store: $t/trust does not exist -- ca-certs 3.135.0-mavericks.3 and later always ship one"
mkdir "$t/trust"

# spec: tests/on-target-trust-test.sh -- Go 1.26: 0018 skips TestIssue51759 and TestHybridPool with 127's reasons; the other three do not exist
check2 26 x509 ''
[ ! -s "$t/fails" ] || die "the good 1.26 transcripts should pass check 2: $(cat "$t/fails")"
grep -qF "ok   crypto/x509: 14 CompiledTrust, 4 DenyProbe and 3 LegacySecTrust tests, TestFallback, TestFallbackPanic; patch 0018's 2 SKIPs with their reasons" "$t/check2" \
  || die "the good 1.26 transcripts should report ok with 2 SKIPs: $(cat "$t/check2")"
expect126 "TestHybridPool runs" x509 's/SKIP: TestHybridPool /PASS: TestHybridPool /' "upstream TestHybridPool did not SKIP on darwin"
expect126 "TestIssue51759 upstream reason" x509 's/verify_test.go:1704: darwin: .*/verify_test.go:1715: behavior only enforced in macOS 11 and after/' \
  "TestIssue51759 skipped, but its reason is not patch 0018's"
EXTRA='--- PASS: TestEnvVars (0.00s)'
expect126 "TestEnvVars ran" x509 '' "upstream TestEnvVars ran on darwin, but Go 1.26 does not build it there"
EXTRA='--- PASS: TestSSLCertEnvOverride (0.00s)'
expect126 "TestSSLCertEnvOverride ran" x509 '' "upstream TestSSLCertEnvOverride ran on darwin, but Go 1.26 does not build it there"
EXTRA='    root_test.go:129: darwin: the compiled trust store serves the system roots (PORT.md)
--- SKIP: TestEnvVars (0.00s)'
expect126 "a 1.27-only SKIP on 1.26" x509 '' "tests skipped on the target"
EXTRA=

echo "PASS: on-target-trust"
