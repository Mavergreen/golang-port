#!/bin/sh
# platform: macOS-only -- runs in the 10.9 guest against the installed toolchain
# spec: PORT.md, the build chain -- the on-target suite: what only a real 10.9 box can prove about an installed go1NN. Run it in the
#       mavericks-vm guest after installing the line's native pkg (and clang22, which cgo and the external link need).
#       usage: GO_LINE=127 sh tests/on-target/run.sh        (GOROOT=<dir> overrides /usr/local/mavergreen/go$GO_LINE; GO_LINE is then
#              read from `go version`; ON_TARGET_EXPECT_NO_TRUST=1 says the guest has no ca-certs var/trust, which otherwise fails)
#       Covers: go version; ca-certs' compiled trust (crypto/internal/mavergreentrust, crypto/x509's CompiledTrust, DenyProbe, LegacySecTrust
#       and fallback tests, crypto/tls against the installed ca-certs' consumer table, patch 0018's darwin SKIPs with their reasons per Go
#       minor, and an untrusted chain rejected through the installed store); the pure-Go link (default, CGO_ENABLED=0 and a go test
#       binary all run); a cgo program that defines its own SecTrustEvaluateWithError; a cgo hello; and no build prints a linker warning (tests/on-target/build-output.sh). Nothing here skips: a missing prerequisite is a failure, so the suite never passes by examining less.
#       Exits 0 only when every check passed.
set -eu
fail=0
bad() { echo "FAIL: $*"; fail=1; }
die() { echo "FAIL: $*"; exit 1; }

clang22="${MAVERGREEN_CLANG22:-/usr/local/mavergreen/clang22}"
for tool in llvm-nm llvm-otool; do
  [ -x "$clang22/bin/$tool" ] || die "no $clang22/bin/$tool -- install clang22 in the guest (sudo installer -pkg clang22-<version>.pkg -target /); this suite does not skip"
done

if [ -n "${GOROOT:-}" ]; then
  goroot="$GOROOT"
else
  [ -n "${GO_LINE:-}" ] || { echo "usage: GO_LINE=<126|127|...> sh tests/on-target/run.sh" >&2; exit 2; }
  goroot="/usr/local/mavergreen/go$GO_LINE"
fi
[ -x "$goroot/bin/go" ] || die "no go at $goroot/bin/go -- install the line's native pkg first; this suite does not skip"

here="$(cd "$(dirname "$0")/.." && pwd)"
. "$here/on-target/build-output.sh"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/on-target.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT
unset HTTPS_PROXY HTTP_PROXY ALL_PROXY GODEBUG GO_EXTLINK_ENABLED GOOS GOARCH CGO_ENABLED
export GOROOT="$goroot" PATH="$goroot/bin:$PATH" GOCACHE="$tmp/gocache" GOPATH="$tmp/gopath" GOFLAGS= GOTOOLCHAIN=local GOPROXY=off

# spec: on-target suite, check 1 -- go version: the line under test, built for this machine
ver="$(go version)" || die "go version failed"
echo "$ver"
minor="$(printf '%s\n' "$ver" | sed -n 's/^go version go1\.\([0-9][0-9]*\).*/\1/p')"
[ -n "$minor" ] || die "go version says '$ver', which is not a go1.N release"
: "${GO_LINE:=1$minor}"
[ "$GO_LINE" = "1$minor" ] || die "GO_LINE=$GO_LINE but $goroot/bin/go is Go 1.$minor"
printf '%s\n' "$ver" | grep -q ' darwin/amd64$' || bad "go version should end darwin/amd64: $ver"
gomod="go 1.$minor"

# spec: on-target suite, check 2 -- ca-certs' compiled trust, run on the toolchain's own source (needs clang22: the test binaries link through
#       the wrapper). crypto/internal/mavergreentrust runs whole (it is ours); crypto/x509 runs its CompiledTrust, DenyProbe and LegacySecTrust
#       tests and the upstream tests the lines' patch 0018 answers for darwin; crypto/tls runs its CompiledTrust tests against the consumer
#       table of the installed ca-certs, the pkg's requirement, so a missing table fails. The lines' Linux CI cannot run the darwin half
#       (tests/trust-static.sh covers the rest), so nothing here is optional. TRUST_CASES and CA_CERTS_TRUST name another table and store
#       directory (tests/on-target-trust-test.sh).
table="${TRUST_CASES:-/usr/local/mavergreen/ca-certs/share/ca-certs/trust-cases}"
trustdir="${CA_CERTS_TRUST:-/usr/local/mavergreen/ca-certs/var/trust}"
nrows=""
if [ -d "$table/consumer" ]; then
  nrows="$(find "$table/consumer" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d ' ')"
else
  bad "no ca-certs consumer table at $table -- ca-certs (which the pkg requires) is missing, or older than its trust-cases table"
fi
# spec: on-target suite, check 2 -- gotest <var> <package> <go test args...>: runs one package's tests, leaves the transcript in <var>, and fails
#       a nonzero exit, a missing ok line, a FAIL line or a linker warning, naming the package
gotest() {
  _gt_var=$1; _gt_pkg=$2; shift 2
  _gt_rc=0
  _gt_out="$(go test "$_gt_pkg" "$@" 2>&1)" || _gt_rc=$?
  [ "$_gt_rc" = 0 ] || { printf '%s\n' "$_gt_out" | tail -40; bad "go test $_gt_pkg failed"; }
  ot_check_output "$_gt_pkg tests" "$_gt_out"
  printf '%s\n' "$_gt_out" | grep -q '^ok[[:space:]]' || bad "go test $_gt_pkg did not report ok"
  _gt_failed="$(printf '%s\n' "$_gt_out" | grep -E '^[[:space:]]*--- FAIL: ' || true)"
  [ -z "$_gt_failed" ] || bad "tests failed on the target ($_gt_pkg): $_gt_failed"
  eval "$_gt_var=\"\$_gt_out\""
}
gotest out_store crypto/internal/mavergreentrust -count=1 -v
gotest out crypto/x509 -run 'CompiledTrust|DenyProbe|LegacySecTrust|Fallback|TestEnvVars|ColonSeparatedDirs|SSLCertEnvOverride|TestIssue51759|TestHybridPool' -count=1 -v
if [ -n "$nrows" ]; then
  gotest out_tls crypto/tls -run CompiledTrust -count=1 -v -args -trustcases="$table"
else
  gotest out_tls crypto/tls -run CompiledTrust -count=1 -v
fi
# spec: on-target suite, check 2 -- each line's patch 0018 skips, with one reason per test, the upstream tests that assert upstream's darwin semantics.
#       Which of them exist on darwin depends on the Go minor: Go 1.26 builds TestEnvVars and TestLoadSystemCertsLoadColonSeparatedDirs
#       (root_unix_test.go) only for the BSDs, Linux and Solaris, and has no TestSSLCertEnvOverride (x509sslcertoverrideplatform arrived in
#       Go 1.27). So 1.27 and later must skip all four and pass TestSSLCertEnvOverride; 1.26 must skip TestIssue51759 and TestHybridPool,
#       and must not run the other three at all (if a later 1.26.x ran one, this list is stale and the line needs its 0018 reviewed).
if [ "$minor" -ge 27 ]; then
  skips="TestEnvVars TestLoadSystemCertsLoadColonSeparatedDirs TestIssue51759 TestHybridPool"
  absent=""
elif [ "$minor" -eq 26 ]; then
  skips="TestIssue51759 TestHybridPool"
  absent="TestEnvVars TestLoadSystemCertsLoadColonSeparatedDirs TestSSLCertEnvOverride"
else
  bad "no check-2 contract for Go 1.$minor: add one before a go1$minor line uses this suite"
  skips="" absent=""
fi
skipre="$(printf '%s' "$skips" | tr ' ' '|')"
# spec: on-target suite, check 2 -- patch 0018's SKIPs are expected; any other skip, in any of the three packages, is a test that did not run here
skipped="$(printf '%s\n%s\n%s\n' "$out_store" "$out" "$out_tls" | grep -E '^[[:space:]]*--- SKIP: ' \
  | grep -v -E "^--- SKIP: ($skipre) " || true)"
[ -z "$skipped" ] || bad "tests skipped on the target (they must run here): $skipped"
passed="$(printf '%s\n' "$out" | grep -c '^--- PASS: TestCompiledTrust' || true)"
[ "$passed" -ge 14 ] || bad "expected >=14 CompiledTrust tests to pass in crypto/x509, saw $passed -- did -run match nothing?"
for t in TestDenyProbeNeverAccepts TestDenyProbeIgnoresUnrelatedServerCert TestDenyProbeTerminatesOnCycle TestDenyProbeDepthCap \
  TestLegacySecTrustRejectsUntrusted TestLegacySecTrustSystemVerifyVerifiesChain TestLegacySecTrustTypedErrors; do
  printf '%s\n' "$out" | grep -q "^--- PASS: $t " || bad "$t did not pass"
done
for t in TestFallback TestFallbackPanic; do
  printf '%s\n' "$out" | grep -q "^--- PASS: $t " || bad "upstream $t did not pass"
done
if [ "$minor" -ge 27 ]; then
  printf '%s\n' "$out" | grep -q '^--- PASS: TestSSLCertEnvOverride ' \
    || bad "TestSSLCertEnvOverride did not pass -- on darwin it pins that x509sslcertoverrideplatform has no effect"
fi
for t in $absent; do
  if printf '%s\n' "$out" | grep -qE "^[[:space:]]*--- (PASS|FAIL|SKIP): $t "; then
    bad "upstream $t ran on darwin, but Go 1.$minor does not build it there -- this suite's per-minor list is stale; review the line's patch 0018"
  fi
done
# spec: on-target suite, check 2 -- a bare SKIP is no proof: a test can skip for its own reason, so each must carry patch 0018's. A test's own
#       output is what go test -v prints after its === RUN, CONT, NAME or PAUSE line and before another such line, so the reason is matched
#       to its test by name, not by the line above its SKIP line (another test's output can come between them).
own_lines() {
  awk -v t="$1" '/^=== (RUN|CONT|NAME|PAUSE) / { cur = $3; next } /^[ \t]*--- / { next } cur == t'
}
for t in $skips; do
  case "$t" in
    TestEnvVars|TestLoadSystemCertsLoadColonSeparatedDirs) reason="the compiled trust store serves" ;;
    *) reason="Go's verifier over the compiled trust store is the default" ;;
  esac
  if printf '%s\n' "$out" | grep -q "^--- SKIP: $t "; then
    skipreason="$(printf '%s\n' "$out" | own_lines "$t")"
    printf '%s\n' "$skipreason" | grep -F "darwin:" | grep -qF "$reason" \
      || bad "$t skipped, but its reason is not patch 0018's (want 'darwin:' + \"$reason\"), got: $(printf '%s' "$skipreason" | tr '\n' ' ')"
  else
    bad "upstream $t did not SKIP on darwin -- patch 0018 is missing, or it asserts upstream's darwin semantics (env-exclusive roots, or Apple's verifier as the default), which go$GO_LINE deliberately does not have"
  fi
done
nskips="$(printf '%s' "$skips" | wc -w | tr -d ' ')"
if [ "$minor" -ge 27 ]; then also=", TestSSLCertEnvOverride"; else also=""; fi
echo "ok   crypto/internal/mavergreentrust: $(printf '%s\n' "$out_store" | grep -c '^--- PASS: ' || true) tests"
echo "ok   crypto/x509: $passed CompiledTrust, 4 DenyProbe and 3 LegacySecTrust tests, TestFallback, TestFallbackPanic$also; patch 0018's $nskips SKIPs with their reasons"
# spec: on-target suite, check 2 -- ca-certs' consumer table: TestCompiledTrustTable passes one subtest per consumer/*/ row
tlspassed="$(printf '%s\n' "$out_tls" | grep -c '^--- PASS: TestCompiledTrust' || true)"
[ "$tlspassed" -ge 9 ] || bad "expected >=9 CompiledTrust tests to pass in crypto/tls, saw $tlspassed -- did -run match nothing?"
if [ -n "$nrows" ]; then
  if printf '%s\n' "$out_tls" | grep -q '^--- PASS: TestCompiledTrustTable '; then
    rows="$(printf '%s\n' "$out_tls" | grep -c '^[[:space:]]*--- PASS: TestCompiledTrustTable/' || true)"
    if [ "$rows" = "$nrows" ]; then echo "ok   crypto/tls: ca-certs' consumer table at $table, $rows rows of $nrows; $tlspassed CompiledTrust tests"
    else bad "TestCompiledTrustTable passed $rows rows, but the table at $table has $nrows"; fi
  else
    bad "TestCompiledTrustTable did not pass"
  fi
fi

# spec: on-target suite, check 2 -- the real store: tests/trust/untrusted, a chain to an unknown CA, verified with the installed ca-certs' compiled
#       trust, is rejected as untrusted and the program says nothing on stderr. ca-certs 3.135.0-mavericks.3 and later always ship var/trust,
#       so a missing one fails. Only a run that says it expects none (ON_TARGET_EXPECT_NO_TRUST=1: an older ca-certs, or none) accepts Go's
#       missing-store behaviour -- Apple's verifier, and its one stderr line -- and the suite says so; such a run with var/trust there fails.
cp -R "$here/trust/untrusted" "$tmp/untrusted"
printf 'module untrusted\n\n%s\n' "$gomod" > "$tmp/untrusted/go.mod"
if ot_build "untrusted" "$tmp/untrusted" go build -o "$tmp/untrusted.bin" .; then
  want='REJECTED x509.UnknownAuthorityError'
  rs_out="$("$tmp/untrusted.bin" 2>"$tmp/untrusted.err")" || true
  rs_err="$(cat "$tmp/untrusted.err")"
  if [ "${ON_TARGET_EXPECT_NO_TRUST:-}" = 1 ] && [ -d "$trustdir" ]; then
    bad "real store: ON_TARGET_EXPECT_NO_TRUST=1, but $trustdir exists -- this run was to have no ca-certs store"
  elif [ "${ON_TARGET_EXPECT_NO_TRUST:-}" != 1 ] && [ ! -d "$trustdir" ]; then
    bad "real store: $trustdir does not exist -- ca-certs 3.135.0-mavericks.3 and later always ship one (set ON_TARGET_EXPECT_NO_TRUST=1 only for a run that expects none)"
  elif [ "$rs_out" != "$want" ]; then
    if [ -d "$trustdir" ]; then bad "real store [$trustdir]: want '$want', got: $rs_out"; else bad "real store [missing $trustdir]: want '$want', got: $rs_out"; fi
  elif [ -d "$trustdir" ]; then
    if [ -z "$rs_err" ]; then echo "ok   real store [$trustdir]: $rs_out"
    else bad "real store [$trustdir]: the program said on stderr: $rs_err"; fi
  else
    case "$rs_err" in
      *"ca-certs is not installed"*)
        [ "$(printf '%s\n' "$rs_err" | wc -l | tr -d ' ')" = 1 ] || bad "real store: the missing-store line must be one line, got: $rs_err"
        echo "ok   real store: MISSING, as ON_TARGET_EXPECT_NO_TRUST=1 says -- $trustdir does not exist, so Go used Apple's verifier: $rs_out" ;;
      *) bad "real store: $trustdir does not exist, but the program did not say ca-certs is missing (stderr: ${rs_err:-empty})" ;;
    esac
  fi
else bad "untrusted: the fixture does not build"; fi

# spec: on-target suite, check 3 -- pure-go-link: a pure-Go program must be 10.9-safe -- external-linked through the wrapper (Recaulk, minos 10.9), not internal-linked
#       to Go's own floor with clock_gettime unresolved. Each build must run here.
mkdir -p "$tmp/pure"
cat > "$tmp/pure/main.go" <<'GOEOF'
package main

import (
	"fmt"
	"time"
)

// time.Now reaches clock_gettime, which 10.9's libSystem lacks: Recaulk must be linked in.
func main() { fmt.Println("pure-go ok", time.Now().Year() > 2000) }
GOEOF
cat > "$tmp/pure/main_test.go" <<'GOEOF'
package main

import "testing"

func TestPure(t *testing.T) {}
GOEOF
printf 'module purego\n\n%s\n' "$gomod" > "$tmp/pure/go.mod"
minos_of() { "$clang22/bin/llvm-otool" -l "$1" | awk '/LC_VERSION_MIN_MACOSX/{f=1} f&&/ version /{print $2; exit}'; }
pure_check() { # binary label
  if out="$("$1" 2>&1)"; then
    m="$(minos_of "$1")"
    if [ "$m" = 10.9 ]; then echo "ok   pure-go [$2]: runs, LC_VERSION_MIN_MACOSX 10.9: $(printf '%s' "$out" | tail -1)"
    else bad "pure-go [$2]: runs but minos is '${m:-none}', want 10.9 (internal-linked?)"; fi
  else bad "pure-go [$2]: does not run: $out"; fi
}
ot_build "pure-go [default]" "$tmp/pure" go build -o "$tmp/pure-default" . && pure_check "$tmp/pure-default" default || bad "pure-go [default]: build failed"
ot_build "pure-go [CGO_ENABLED=0]" "$tmp/pure" env CGO_ENABLED=0 go build -o "$tmp/pure-nocgo" . && pure_check "$tmp/pure-nocgo" CGO_ENABLED=0 || bad "pure-go [CGO_ENABLED=0]: build failed"
if ot_build "pure-go [go test binary]" "$tmp/pure" go test -c -o "$tmp/pure.test" .; then pure_check "$tmp/pure.test" "go test binary"; else bad "pure-go [go test binary]: build failed"; fi
if ot_build "pure-go [GOOS=linux]" "$tmp/pure" env GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$tmp/pure-linux" .; then
  # spec: on-target suite, check 3 -- an ELF header: 0x7f E L F (the cross-OS build still links internally)
  if [ "$(head -c 4 "$tmp/pure-linux" | od -An -c | tr -d ' ')" = '177ELF' ]; then echo "ok   pure-go [GOOS=linux]: internal-linked ELF"
  else bad "pure-go [GOOS=linux]: not an ELF binary"; fi
else bad "pure-go [GOOS=linux]: build failed"; fi

# spec: on-target suite, check 4 -- cgo-own-polyfill: a cgo program that defines its own SecTrustEvaluateWithError must link, with the symbol defined once (its own)
cp -R "$here/cgo-own-polyfill" "$tmp/polyfill"
printf 'module cgoownpolyfill\n\n%s\n' "$gomod" > "$tmp/polyfill/go.mod"
if ot_build "cgo-own-polyfill" "$tmp/polyfill" env CGO_ENABLED=1 go build -o "$tmp/polyfill.bin" .; then
  n="$("$clang22/bin/llvm-nm" -m "$tmp/polyfill.bin" | grep -cE '\(__TEXT,__text\) (non-)?external _SecTrustEvaluateWithError$' || true)"
  if [ "$n" = 1 ]; then
    if out="$("$tmp/polyfill.bin" 2>&1)"; then echo "ok   cgo-own-polyfill: _SecTrustEvaluateWithError defined once; runs: $out"
    else bad "cgo-own-polyfill: does not run: $out"; fi
  else bad "cgo-own-polyfill: _SecTrustEvaluateWithError is defined $n times, want once (the program's own)"; fi
else bad "cgo-own-polyfill: a cgo program that defines its own SecTrustEvaluateWithError must link"; fi

# spec: on-target suite, check 5 -- a plain cgo program builds and runs with no CGO_*/CC in the environment: go.env bakes them in
cp -R "$here/hello-cgo" "$tmp/hello"
printf 'module hellocgo\n\n%s\n' "$gomod" > "$tmp/hello/go.mod"
if ot_build "hello-cgo" "$tmp/hello" go build -o "$tmp/hello.bin" .; then
  if out="$("$tmp/hello.bin" 2>&1)"; then echo "ok   hello-cgo: $out"
  else bad "hello-cgo: does not run: $out"; fi
else bad "hello-cgo: build failed"; fi

[ "$fail" = 0 ] || exit 1
echo "PASS: on-target"
