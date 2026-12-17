# PORT.md — what this port carries, and why

Go upstream does not support Mac OS X 10.9. This port carries changes to make it build and run
there. **This file is the authority for why each one exists.** Design specs are history; if a spec
and this file disagree, this file wins, and the change to it goes in the same commit as the code.

This file serves every Mavergreen golang line, not one: the overlay files and the port's own patches
(`patches/`) live here, and the hook patches each line repo still carries are explained here too. A line's `tests/port-md-test.sh` holds
that line's patches to this file (a hook patch with no section, or a line patch that re-adds an
overlay file, fails the line's build). This port's own `tests/port-md-test.sh` holds this file to
the overlay and to `patches/`.

Before changing or dropping any carried change during a port to a new Go minor: read its entry.
"Upstream changed this area" is a reason to re-read, never a reason to drop.

## Trust invariants (crypto/x509 and crypto/tls on darwin)

These hold on every line, from golang-port 2.0.0. ca-certs' consumer contract (its
`trust-cases/CONSUMER.md` and `README`, installed at `/usr/local/mavergreen/ca-certs/share/ca-certs/trust-cases/`)
is the specification, and its consumer table is the acceptance test: `tests/trust-static.sh` (the lines' Linux build) runs it
at the commit `tests/trust-cases.pin` names, and check 2 of `tests/on-target/run.sh` (the 10.9 guest) runs the installed
one. Tests named `TestCompiledTrust*`, `TestDenyProbe*` and the `crypto/internal/mavergreentrust` tests pin the rest. These
change only through a trust-policy brainstorm, never inside a port.

1. **Go trusts exactly what ca-certs' trust compiler writes.** The store is
   `/usr/local/mavergreen/ca-certs/var/trust`: `uid/<uid>/current` if it exists (Lstat, so a dangling link counts), else
   `system/current`. Every verification resolves `current` again: an Lstat of `var/trust`, of `uid/<uid>/current` (and of
   `system/current` when that is absent) and one readlink of `current`, no file reads. The link names a sibling `build-N`
   (ca-certs writes it relative); an absolute target, or one that leaves `current`'s directory, is a broken store. A new
   target is loaded, every file read from `<dir>/build-N`, never through `current`, so ca-certs swapping `current` mid-load
   cannot mix two builds; an unchanged target reuses the store already read. One verification uses one store from start to
   finish, so a running program picks up a new ca-certs build at its next verification (from golang-port 3.0.0; 2.0.0
   resolved once per process). A verification that begins with ca-certs missing keeps upstream's roots (the `systemPool`
   marker or a fallback pool, as cached then) to its end, even if ca-certs appears meanwhile. A pool from `SystemCertPool`
   taken while ca-certs was missing carries the marker; once a store is ready, verifying with it uses the pool's own
   certificates plus the store's anchors, never Apple's verifier, so deny applies. A TLS session is checked against the
   build current when it would resume: a verified session through `anyValidVerifiedChain`, which checks every cached chain for denials and on darwin runs
   `Verify` on the whole chain (so deny and a broken store apply), and a pinned one through 0022's leaf check (invariant 6);
   either way a failing session is not resumed, and a fresh handshake must pass. `format` (first line `mavergreen-trust 1`, `mavergreen-trust 2` or `mavergreen-trust 3`), `deny`,
   `keychain-anchors.pem` and `bundle-anchors.pem`, in that order.
   The anchors are darwin's system roots, verified by Go's own verifier. *Why:* one trust decision for the whole family,
   compiled from the keychains and Mozilla's list by ca-certs, instead of each consumer reading the keychains its own way
   (QUEUE, "golang-port reads ca-certs' compiled trust", maintainer 2026-12-13). *Reconsider:* when ca-certs changes its
   format (a new format line is a new consumer contract).
2. **Deny vetoes.** A certificate in a built chain, or the anchor the chain reaches, whose sha256 or sha1 of the whole
   certificate, or (formats 2 and 3) sha256 of its TBSCertificate, is in `deny` drops that chain; a clean chain still verifies.
   From golang-port 4.0.0, format 3 also accepts `host <name> <alg> <hex>` with single spaces and the same
   digest rules. Names contain 1 to 253 ASCII bytes from `[a-z0-9._-]` and cannot end in a dot. A host row in
   format 1 or 2 breaks the store. ca-certs keeps format 2 for stores without host rows.
   The requested DNSName or TLS ServerName must match exactly after ASCII case folding and removal of one
   final dot. With no peer identity, every matching digest applies. Certificate SANs never supply the identity.
   This applies to explicit roots, the failure probe, pin checks and resumption. Global rows always apply.
   When no chain survives and any chain, or the deny probe, met a denied certificate, the result is denied, never merely
   untrusted. The probe runs only on failure and can only turn a failure into denied; it follows issuer names among the
   anchors and intermediates, at most 16 deep, so a cycle terminates. *Why:* anchor exclusion alone cannot reject a denied
   intermediate that also chains to a trusted root, and the contract reports denied over untrusted, expired and
   hostname failures. *Reconsider:* never while Go reads ca-certs' compiled trust.
3. **A broken store trusts nothing.** A missing, unreadable or malformed file, an anchor block that does not parse (or has no
   END line), a dangling `current`: every verification fails, including one with caller-supplied `Roots` or `RootCAs` and a
   pinned connection (`InsecureSkipVerify` with a callback), and the process writes one stderr line naming the file each
   time it moves to a broken store (a ready build replaced by a broken one, or a different broken one), never once per
   verification. A repaired store is followed at the next verification. A build that loaded broken is read again at each
   verification (file reads only while every verification fails anyway), so a build `current` named before it existed, or
   one repaired in place, is followed too; the same broken line is not written twice. *Why:* a store that cannot be read is not evidence of trust, and a caller's own roots must not bypass a deny list
   nobody could read. *Reconsider:* never.
4. **No `var/trust` is upstream, and says so.** With no store directory (ca-certs not installed, or one that compiles no
   trust), darwin keeps upstream's `systemPool` marker, so Apple's verifier runs (on 10.9 through the legacy SecTrust calls
   of the lines' 0013), and the process writes one stderr line: `crypto/x509: ca-certs is not installed (no
   /usr/local/mavergreen/ca-certs/var/trust); using the system verifier`, once per process. Only `darwin && !ios`; every other GOOS is
   inert and silent. *Why:* the pkgs require ca-certs, but a toolchain still builds programs that run where it is absent.
   *Reconsider:* if a program should refuse to verify without ca-certs.
5. **Nothing displaces the store.** `SSL_CERT_FILE` and `SSL_CERT_DIR` are not honoured on darwin;
   `GODEBUG=x509usefallbackroots`, `GODEBUG=x509sslcertoverrideplatform` and a program's `SetFallbackRoots` do not replace
   a ready or broken store (the lines' 0017). When a ready or broken store later goes missing, darwin's system roots return
   to upstream's `systemPool` marker, not to a pool a program passed to `SetFallbackRoots` with
   `GODEBUG=x509usefallbackroots=1`. *Why:* a Never Trust must not stop applying because a Python or conda
   environment set `SSL_CERT_FILE`, or a program bundled its own fallback roots. *Reconsider:* never while Go reads ca-certs'
   compiled trust.
6. **crypto/tls checks what x509 cannot see, on both sides.** A peer certificate x509 cannot parse (a server's, or a
   client's sent to a server) is checked on its raw bytes: a ready store that denies it fails the handshake denied. A
   pinned connection gets the leaf veto and the broken-store failure before its callback runs: on the client,
   `InsecureSkipVerify` with `VerifyPeerCertificate` or `VerifyConnection` (or a rejected ECH with
   `EncryptedClientHelloRejectionVerify`); on the server, `RequestClientCert` or `RequireAnyClientCert` with
   `VerifyPeerCertificate` or `VerifyConnection` (from golang-port 3.0.0). Both fail with a `bad_certificate` alert. Plain
   `InsecureSkipVerify`, or a server that does not verify client certificates and has no callback, is upstream: no veto, no
   broken-store failure, except that an unparseable certificate the store denies fails denied (upstream fails it on the parse
   error anyway). A server that verifies client certificates (`VerifyClientCertIfGiven`, `RequireAndVerifyClientCert`) gets
   x509's veto through `Verify`. x509 callers holding unparseable bytes get Go's parse error; the deny reason is reported on
   crypto/tls's path. A pinned session whose leaf is now denied, or whose store is now broken, is not resumed (on either side):
   the full handshake runs instead and fails. *Why:* the contract's rows send unparseable and pinned leaves, a pin is a verification on either side
   (rule 5), and only crypto/tls holds their bytes. *Reconsider:* when upstream reshapes `verifyServerCertificate`,
   `processCertsFromClient`, `loadSession` (handshake_client.go), `checkForResumption` (handshake_server.go) or the PSK loop
   of handshake_server_tls13.go's `checkForResumption`.
7. **Go has no DANE.** The README's DANE-EE check is not applicable; the pinned-key check is
   `TestCompiledTrustDANEAndPinLeaf`. *Reconsider:* if crypto/tls gains DANE.
8. **Apple's verifier works on every macOS.** Below 10.15 `systemVerify` uses `SecTrustEvaluate` and
   `SecTrustGetCertificateAtIndex` (the lines' 0013, the overlay's `root_legacysectrust_darwin.go`), so a missing store
   (invariant 4) still verifies on 10.9. Go's verifier does no AIA fetching: a server that omits its intermediates fails, as
   with Go on Linux. *Reconsider:* never while 10.9 is a target.

## Hook ↔ overlay interface

Overlay = files this port adds whole (line-independent). Hooks = edits to upstream files (per-minor;
Go churns them, and each line carries its own). A renamed function breaks the hook at compile time,
which goes red on the line. So **renaming or removing an identifier in the second column is a major
bump** of this port (`tests/port-md-test.sh` holds every name here to the overlay). So is a new hook site the port's gates
require: when `tests/trust-static.sh`'s guards (or the overlay tests behind them) fail on a line that only bumped its port pin,
that line goes red just the same, so the port is a major release (4.0.0 for the DNSName argument and host-aware TLS checks).

| Hook patch (upstream file) | Uses from the overlay |
|---|---|
| 0010-verify-compiledtrust.patch (`verify.go`, `Verify`) | `compiledTrustBeginVerify`, `compiledTrustAfterVerifyIn`, `compiledTrustFilterDeniedIn`; a line on golang-port 2.0.0: `compiledTrustBeforeVerify`, `compiledTrustAfterVerify`, `compiledTrustFilterDenied` |
| 0013-root-darwin-loadsystemroots-legacy-sectrust.patch (Go 1.26: `root_darwin.go`, `systemVerify` and `loadSystemRoots`) | `compiledTrustPlatformRoots`, `legacySecTrust`, `legacySecTrustEvaluate` |
| 0013-root-darwin-legacy-sectrust.patch (Go 1.27 and later: `root_darwin.go`, `systemVerify`) | `legacySecTrust`, `legacySecTrustEvaluate` |
| 0016-root-loadsystemroots-compiledtrust-hook.patch (Go 1.27 and later: `root.go`, `loadSystemRoots`) | `compiledTrustPlatformRoots` (darwin: `root_compiledtrust_darwin.go`; elsewhere: `root_compiledtrust_other.go`) |
| 0017-root-fallback-compiledtrust-hook.patch (`root.go`, `systemRootsPool`, `initSystemRoots` and `SetFallbackRoots`) | `compiledTrustFollowSystemRoots` (from golang-port 3.0.0), `compiledTrustOwnsSystemRoots` |
| 0018-root-test-darwin-compiledtrust.patch (tests: crypto/x509's `root_test.go`, `verify_test.go`, `hybrid_pool_test.go`; crypto/tls's `bogo_shim_test.go`) | `compiledTrustOwnsSystemRoots` (Go 1.27's `TestSSLCertEnvOverride`), `mavergreentrust.SetForTest` (`TestFallback`, the BoGo shim) |
| 0021-deps-test-mavergreentrust.patch (`go/build/deps_test.go`) | — (places `crypto/internal/mavergreentrust` in the dependency graph) |
| 0022-tls-compiledtrust.patch (`crypto/tls/common.go` cached chains, `crypto/tls/handshake_client.go`, `verifyServerCertificate` and `loadSession`; `crypto/tls/handshake_server.go`, `processCertsFromClient` and `checkForResumption`, and `crypto/tls/handshake_server_tls13.go`, `checkForResumption`'s PSK loop, from golang-port 3.0.0) | `mavergreentrust.Current`, `mavergreentrust.Store.CheckRaw`, `mavergreentrust.Store.CheckLeaf`, `mavergreentrust.Store.CheckRawForHost`, `mavergreentrust.Store.CheckLeafForHost` |

| Overlay file (new file) | Uses from hooks |
|---|---|
| `root_legacysectrust_darwin.go` | 0005/0006's `internal/macos` wrappers (`SecTrustGetCssmResultCode`, `SecTrustResultType`) |
| `crypto/tls/*_test.go` | 0022's checks (the tests drive `verifyServerCertificate`, `processCertsFromClient`, `loadSession`, `checkForResumption` and the TLS 1.3 PSK loop through them) |
| `crypto/internal/mavergreentrust` | 0021's place in `deps_test.go` (`TestDependencies` fails without it) |

**Upstream internals the overlay relies on**

These are what break the overlay across Go minors — none of them are part of the hook/overlay
interface above, but the overlay reaches into upstream's own unexported state to do its job:

- `root_compiledtrust.go` uses `errNotParsed` (0010 calls it after those checks) and `CertPool.findPotentialParents` (the
  deny probe).
- `root_compiledtrust_darwin.go` returns `CertPool{systemPool: true}` for a missing store.
- `root_compiledtrust_darwin.go`'s `compiledTrustFollowSystemRoots` sets `systemRoots` and `systemRootsErr` under
  `systemRootsMu`.
- The compiled-trust tests (`root_compiledtrust_test.go`) reset `once`, `systemRootsMu`, `systemRoots`, `systemRootsErr`,
  `fallbacksSet` and `useFallbackRoots`, and read `systemPool`.
- `root_legacysectrust_darwin_test.go` calls `Certificate.systemVerify`.
- `compiledTrustBeginVerify` clears `systemPool` on a clone of a caller's marker pool; `compiledTrustMissingRoots` runs
  `once.Do(initSystemRoots)` and reads `systemRoots` under `systemRootsMu`.
- 0016 (Go 1.27 and later) relies on `loadSystemRoots` living in root.go; 0017 on the fallback swap living there.

## Carried changes
### 0001-make-bash-bootstrap-ldflags.patch
Hook. Injects the legacy-support link flags into cmd/dist's bootstrap build, from
`GO_BOOTSTRAP_LDFLAGS`; inert when unset. *Why:* the bootstrap toolchain must link the 10.9 shim.
*Reconsider:* if the build stops building a bootstrap that runs on 10.9.

### 0002-cmd-dist-buildtool-bootstrap-ldflags.patch
Hook. The same flags for the bootstrap-tools build; inert when unset. *Why/Reconsider:* as 0001.

### 0003-runtime-osinit-hack-version-guard.patch
Hook. Runs the osinit_hack fork+exec-hang workaround only on macOS ≥ 10.12, where
`notify_is_valid_token` exists. *Why:* on 10.9–10.11 the symbol is absent and binding it kills the
binary. *Reconsider:* never while 10.9 is a target.

### 0004-runtime-cgo-no-unknown-pragmas.patch
Hook. Appends `-Wno-unknown-pragmas` to runtime/cgo's flags. *Why:* 10.9's system clang (6.0) warns
on newer pragmas and runtime/cgo builds with `-Werror`, so on-box cgo builds fail. Diagnostic-only.
*Reconsider:* if runtime/cgo drops `-Werror` or its pragmas.

### 0005-macos-legacy-sectrust-wrappers.patch
Hook. Restores the older-macOS SecTrust calls upstream removed in 1.26 (Go 1.24 code: `SecTrustResultType`,
`SecTrustGetCertificateCount`, `SecTrustGetCertificateAtIndex`), plus `SecTrustGetCssmResultCode`; `SecTrustEvaluate` is still
upstream's. *Why:* Apple's verifier below 10.15 needs the older calls (invariant 8: the lines' 0013 and the overlay's
`root_legacysectrust_darwin.go`). The SecTrustSettings wrappers it restored for the keychain union are gone from both lines
since golang-port 2.0.0, and from golang-port 3.0.0 the file is named for what it restores. *Reconsider:* never while 10.9 is a target.

### 0006-macos-legacy-sectrust-trampolines.patch
Hook. The assembly trampolines for 0005's wrappers. *Why/Reconsider:* as 0005.

### 0010-verify-compiledtrust.patch
Hook. Names `Verify`'s results and calls the overlay's compiled-trust hooks: after the `errNotParsed` checks,
`compiledTrustBeginVerify` (a broken store fails everything, caller roots included; a ready store's anchors are the roots
when the caller gives none), which returns the store the rest of `Verify` passes to a deferred `compiledTrustAfterVerifyIn`
(the deny probe: denied beats untrusted) and to `compiledTrustFilterDeniedIn` where chains are built (drops every chain
holding a denied certificate or anchor). *Why:* invariants 1, 2 and 3: one verification reads one build. A line's 0010
written for golang-port 2.0.0 calls `compiledTrustBeforeVerify`, `compiledTrustAfterVerify` and `compiledTrustFilterDenied`,
which the overlay keeps (each looks the store up itself). *Reconsider:* never while Go reads ca-certs' compiled trust.

### 0011-cmd-dist-extlink-darwin-amd64.patch
Hook. Lets `GO_EXTLINK_ENABLED=darwin/amd64` be baked in at make.bash time. *Why/Reconsider:* 0012.

### 0012-cmd-link-extlink-darwin-amd64.patch
Hook. `GO_EXTLINK_ENABLED=darwin/amd64`: external-link every darwin/amd64 binary, keep the automatic
choice elsewhere. *Why:* Go internal-links cgo-free binaries, which never run the CC wrapper, so on
10.9 they lack the legacy shim, carry a modern minimum-OS stamp (12.0 in 1.26, 13.0 in 1.27) and die
with `_clock_gettime` unresolved. `tests/pure-go-link.sh` is the gate. *Reconsider:* never while
10.9 is a target.

### 0013-root-darwin-loadsystemroots-legacy-sectrust.patch
Hook (Go 1.26). Does what 0013-root-darwin-legacy-sectrust.patch does for `systemVerify` (below), and also carries darwin's
`loadSystemRoots` in `root_darwin.go`, because Go 1.26 keeps it there: it hands darwin to `compiledTrustPlatformRoots()`,
which returns a ready store's anchors, a broken store's error, or upstream's `systemPool` marker when ca-certs is missing
(GOOS=ios is not handled and keeps the marker). *Why:* invariants 1, 3, 4 and 8. *Reconsider:* never while those hold; the
`loadSystemRoots` half goes away if Go 1.26 ever moves it to `root.go`, as Go 1.27 did (then 0016 is the hook).

### 0013-root-darwin-legacy-sectrust.patch
Hook. Makes upstream's `systemVerify` work on 10.9: the SSL policy is passed as a single
`SecPolicyRef` (10.9's SecTrustEvaluate faults on a policies CFArray built by
`CFArrayCreateMutable`), and below 10.15 evaluation and chain extraction use `SecTrustEvaluate` /
`SecTrustGetCertificateAtIndex`, through the overlay's `legacySecTrust` and `legacySecTrustEvaluate`. *Why:* invariant 8 —
Apple's verifier must work on every macOS, and it is what runs when ca-certs is missing (invariant 4).
*Reconsider:* never while invariant 8 holds.

### 0016-root-loadsystemroots-compiledtrust-hook.patch
Hook (Go 1.27 and later). One statement at the top of `root.go`'s `loadSystemRoots` hands darwin to
`compiledTrustPlatformRoots`. *Why:* invariant 1; Go 1.27 moved darwin's `loadSystemRoots` there from
`root_darwin.go`. Keep it one statement so it survives future moves. *Reconsider:* only if upstream
moves `loadSystemRoots` again.

### 0017-root-fallback-compiledtrust-hook.patch
Hook. After `systemRootsPool`'s `once`, `compiledTrustFollowSystemRoots` moves the cached system roots to the build ca-certs
serves now (its anchors, or its store-broken error), so `SystemCertPool` follows a new build as `Verify` does (invariant 1);
a missing store leaves upstream's cache unless the roots came from a store. One guard each in `root.go`'s
`initSystemRoots` and `SetFallbackRoots` returns before the fallback swap when `compiledTrustOwnsSystemRoots` is true
(darwin, ready or broken store). *Why:* invariant 5 — a program's `SetFallbackRoots`
pool, with `GODEBUG=x509usefallbackroots=1` or over an empty store, would otherwise replace the store as `SystemCertPool`,
and a broken store's error with a usable pool. A missing store and other platforms keep upstream's fallback.
*Reconsider:* only if upstream moves the fallback swap out of `root.go`.

### 0018-root-test-darwin-compiledtrust.patch
Hook (tests; every line, cut per minor). Upstream tests that assert upstream's darwin semantics skip on darwin: `TestEnvVars`
and `TestLoadSystemCertsLoadColonSeparatedDirs` (env-exclusive roots, which darwin deliberately lacks — invariant 5), and
`TestIssue51759` (verify_test.go) and `TestHybridPool` (hybrid_pool_test.go), which assume Apple's verifier is the default
(Apple's error strings; AIA-fetched intermediates — invariants 1, 8). The reasons say "the compiled trust store serves" and
"Go's verifier over the compiled trust store is the default"; `tests/on-target/run.sh` matches those. `TestSSLCertEnvOverride` keeps running
and asserts on darwin that `x509sslcertoverrideplatform` has no effect: the roots are the store, or upstream's `systemPool`
marker exactly when `compiledTrustOwnsSystemRoots` is false (ca-certs missing). `tests/on-target/run.sh` requires all four
skips, each with its exact reason, and `TestSSLCertEnvOverride` passing (`tests/on-target-trust-test.sh` proves the check).
**Go 1.26** builds `TestEnvVars` and `TestLoadSystemCertsLoadColonSeparatedDirs` (root_unix_test.go) only for the BSDs,
Linux and Solaris, never darwin, and has no `TestSSLCertEnvOverride` (`x509sslcertoverrideplatform` arrived in 1.27);
golang-126's 0018 skips the other two with the same reason strings, and on 1.26 the suite requires those two skips and fails
if any of the other three runs (its per-minor list is then stale). Upstream's `TestFallback` tests the fallback swap, which
darwin keeps only while ca-certs is missing (0017), so on darwin it runs with `mavergreentrust.SetForTest` holding a missing
store, whatever the host has installed; `TestCompiledTrustFallbackDoesNotDisplaceStore` covers a ready or broken one. crypto/tls's
BoGo shim (`bogo_shim_test.go`) does the same on darwin, because BoGo's runner fails a shim that writes to stderr, as a missing
store's one line would. *Reconsider:* when upstream's tests stop asserting upstream's darwin semantics; when the reasons
change, change the suite's match with them.

### 0020-cmd-go-goroot-relative-cc.patch
Port patch (line-independent, in this port's `patches/`; `build/apply-patches.sh` applies it after the line's hook patches, and
it applies unchanged to Go 1.26 and 1.27). `cmd/go/internal/cfg`'s `readEnvFile`, for a value read from `$GOROOT/go.env`, passes
CC and CXX through `gorootRelativeCC`: a command that is relative and has a separator (`bin/mavericks-clang`) is joined to
GOROOT, and quoted if the result holds a space, as Go quotes any CC. Values from the environment or the user's `go env -w` file,
absolute paths and bare names (a PATH lookup) are untouched. The three build scripts write `CC=bin/mavericks-clang` or
`CC=bin/mavericks-cross-clang`, so `go env CC` prints the toolchain's own wrapper wherever the toolchain is: for an installed
pkg, the same absolute path as before. *Why:* Go does not expand go.env values, so with an absolute prefix in go.env a
toolchain copied or unpacked anywhere else execs a path that does not exist, and every darwin link is external; a standalone
archive must work wherever it is unpacked. *Upstreamable:* `go env -w` already refuses this shape as relative, so no existing
go.env can mean anything else by it (queued: upstream GOROOT-relative CC in go.env). *Reconsider:* when a Go release carries it,
or the toolchains stop naming their own wrapper in go.env.

### 0021-deps-test-mavergreentrust.patch
Hook (tests). `go/build`'s `deps_test.go` gives `crypto/internal/mavergreentrust` a rule of its own, `CRYPTO, encoding/hex,
encoding/pem < crypto/internal/mavergreentrust`, and adds it to the head of the chain that ends in `crypto/x509` and
`crypto/tls`. Its imports (bytes, crypto/sha1, crypto/sha256, encoding/hex, encoding/pem, errors, io, io/fs, os, path/filepath,
strconv, strings, sync, sync/atomic) are all under those three (encoding/pem brings FMT, and with it os and path/filepath), so
it is allowed nothing of crypto/x509's chain. *Why:* `TestDependencies` fails for any std import its graph does not allow, and
the overlay's new internal package is imported by crypto/x509 and, through 0022, by crypto/tls. *Reconsider:* when upstream
reorders that part of the graph, or the package gains an import outside those three.

### 0022-tls-compiledtrust.patch
Hook. The same two checks on each side, through `mavergreentrust.Current()`: in `handshake_client.go`'s
`verifyServerCertificate`, and (from golang-port 3.0.0) in `handshake_server.go`'s `processCertsFromClient`, which serves TLS
1.2 and 1.3. A peer certificate x509 cannot parse is checked on its raw bytes (`CheckRaw`): if a ready store denies it, the
handshake fails denied (a `CertificateVerificationError` wrapping `ErrDenied`, with no `UnverifiedCertificates`) instead of
upstream's parse error. When x509 verification will not run but a callback that sees the peer's certificates will,
`CheckLeaf` runs before any callback: a broken store fails store-broken (a `mavergreentrust.Error`), a denied leaf denied,
each with a `bad_certificate` alert. On the client that is `InsecureSkipVerify` with `VerifyPeerCertificate` or
`VerifyConnection`, or a rejected ECH with `EncryptedClientHelloRejectionVerify`; on the server, a `ClientAuth` below
`VerifyClientCertIfGiven` with `VerifyPeerCertificate` or `VerifyConnection` (which runs after `processCertsFromClient`).
Plain `InsecureSkipVerify`, or a server with neither callback that does not verify, is upstream, unchecked, except that the
unparseable-certificate deny reason applies there too (upstream fails that handshake on the parse error anyway; a denied one
fails denied). Resumption (from golang-port 3.0.0): a pinned session (the client's `InsecureSkipVerify` with either callback,
in `loadSession`, which also drops the cached session; the server's condition above, for a session carrying client
certificates, in TLS 1.2's `checkForResumption` and TLS 1.3's PSK loop) is not resumed when `CheckLeaf` now fails on its
leaf, so the full handshake that follows fails denied or store-broken. From 4.0.0, switching from verification to a pin
requires a fresh handshake on either side so callbacks never inherit stale verified chains. For verified sessions
`anyValidVerifiedChain` checks all cached chains against one store before its path checks (invariant 1).
Each subsequent x509 verification and any fresh handshake resolve the current store independently. *Why:* invariant 6 — x509's veto (0010) never sees bytes it cannot parse, nor a pinned
connection that skips `Verify`. Its number is the line's: it was 0020 before golang-port 3.0.0, the number of the port's own
0020-cmd-go-goroot-relative-cc.patch, a different patch. *Reconsider:* when upstream reshapes
`verifyServerCertificate` or `processCertsFromClient`.

### overlay/src/crypto/internal/mavergreentrust/store.go
Overlay (portable). The store: `Resolve` (`uid/<uid>/current`, else `system/current`, never falling back from a user link
that is there; one readlink names the sibling build, and an absolute or escaping target is broken), `Load` (format, deny, the two anchor files, in that order), `Store.Denied` (sha256, sha1, and in formats 2 and 3
`tbs-sha256`), `LiftTBS` (a TBSCertificate from bytes x509 cannot parse), `Store.CheckRaw` and `Store.CheckLeaf` (0022's
checks), `Error`, `ErrDenied`, `ErrStoreBroken`, `Report` (the one stderr line) and `Current`. It imports no crypto/x509, so
crypto/x509 and crypto/tls can both use it; crypto/x509 lends it `ParseCertificate`. *Why:* invariants 1–4 and 6, in one
place both packages share. *Reconsider:* never while Go reads ca-certs' compiled trust.

### overlay/src/crypto/internal/mavergreentrust/store_test.go
Overlay (portable tests). Pins the format and deny syntax (uppercase, a trailing space, a CR, a tbs line in format 1 are
malformed), the read order, a truncated or unparseable anchor block, a block that is not CERTIFICATE, no certificate parser,
text between blocks, `Resolve`'s relative sibling links, its dangling user link (resolved, then broken at `format` by
`Load`) and its refusal of absolute and escaping targets, `LiftTBS`, `CheckRaw`/`CheckLeaf`, the one stderr line, and (off
darwin) the one missing store. *Reconsider:* as `store.go`.

### overlay/src/crypto/internal/mavergreentrust/current_darwin.go
Overlay (`darwin && !ios`). `Current` resolves `/usr/local/mavergreen/ca-certs/var/trust` (`TrustRoot`) on every call
and loads a store only when `current` names a new target. The last store sits in an atomic pointer, so an unchanged build
costs one resolution and no lock; a change is loaded under a mutex after resolving again, so concurrent callers load it
once and an older build never replaces a newer one. A store, once returned, never changes; a build that loaded broken is
loaded again at the next call, and kept as the same store while it fails the same way. If a build fails to load because
ca-certs replaced and removed it meanwhile, the new one is read. The broken line is written when it differs from the last
one written, the missing line once per process. *Why:* invariants 1, 3 and 4. *Reconsider:* as `store.go`.

### overlay/src/crypto/internal/mavergreentrust/current_darwin_test.go
Overlay (`darwin && !ios` tests). Many first verifications at once read one store and write one stderr line; `current`
swapped between builds the way ca-certs swaps it (a `current.tmp` renamed over `current`) gives the new build's store and
leaves the old store unchanged; an unchanged target is not re-read; ready, broken and ready again write one line per
transition; a missing store writes one line per process; a uid build appearing is picked up; a build `current` names
before it exists, or repaired in place, is loaded once it is good; goroutines verifying while
`current` flips never see a torn store (run with `-race` where the host allows). *Reconsider:* as `current_darwin.go`.

### overlay/src/crypto/internal/mavergreentrust/current_other.go
Overlay (`!darwin || ios`). `Current` is always the one missing store, and silent. *Why:* invariant 4 — every other GOOS is inert.
*Reconsider:* if another GOOS should read ca-certs' compiled trust.

### overlay/src/crypto/x509/root_compiledtrust.go
Overlay (portable). 0010's hooks (`compiledTrustBeginVerify`, `compiledTrustFilterDeniedIn`, `compiledTrustAfterVerifyIn`, and
2.0.0's three), the deny probe (issuer names through the anchors and intermediates, depth 16), and the memoized anchor pool. *Why:* invariants
2 and 3, and portable so the lines' Linux build runs them. *Reconsider:* never while Go reads ca-certs' compiled trust.

### overlay/src/crypto/x509/root_compiledtrust_darwin.go
Overlay (`darwin && !ios`). `compiledTrustPlatformRoots` (0013 on Go 1.26, 0016 from 1.27: a ready store's anchors, a broken
store's error, a missing store's `systemPool` marker), 0017's `compiledTrustFollowSystemRoots` and
`compiledTrustOwnsSystemRoots`, and `compiledTrustMissingRoots`, which hands a verification that begins with ca-certs
missing upstream's system roots (the cache when it came from a missing store, else the marker), reading the cache under
one lock and never writing it. Follow looks the store up again under `systemRootsMu`'s write lock, so cache writes follow
the order ca-certs published the builds in; until the first follow, the store `loadSystemRoots` last served
(`compiledTrustLoadedStore`) counts as the cache's source. *Why:* invariants 1, 3, 4
and 5. *Reconsider:* as `root_compiledtrust.go`.

### overlay/src/crypto/x509/root_compiledtrust_other.go
Overlay (`!darwin || ios`). `compiledTrustPlatformRoots` returns `handled=false`, `compiledTrustOwnsSystemRoots` false and
`compiledTrustFollowSystemRoots` and `compiledTrustMissingRoots` do nothing, so 0016 and 0017 are inert off darwin. *Why:* without it `crypto/x509` does not compile for other GOOS (cross-compiling from a
Mac to linux must keep working; `tests/trust-static.sh` builds linux and windows). *Reconsider:* never while 0016 or 0017
exists.

### overlay/src/crypto/x509/root_compiledtrust_test.go
Overlay (portable tests). `TestCompiledTrust*` (anchors, non-self-signed anchors, denied leaf, intermediate, root by sha1 and
by TBS, a clean alternate chain, denied beating expired and hostname, a broken store refusing caller roots, a missing store
as upstream, the platform roots, the pool's memo, and `SetFallbackRoots` not displacing the store, which skips off darwin
with "the store serves the system roots only on darwin") and `TestDenyProbe*` (never accepts, ignores an unrelated server
certificate, terminates on a cycle). A verification keeps the store it began with, and one begun missing keeps upstream's
roots; `SystemCertPool` follows the store, also under concurrent swaps. *Reconsider:* as `root_compiledtrust.go`.

### overlay/src/crypto/x509/root_legacysectrust_darwin.go
Overlay (darwin). `legacySecTrust` (below 10.15, or `legacySecTrustForce` in tests), `legacySecTrustEvaluate`
(`SecTrustEvaluate`, its CSSM result mapped to the error upstream's `SecTrustEvaluateWithError` path returns),
`legacySecTrustMacOSVersion` (SystemVersion.plist, no `sw_vers`), and the CSSM codes. 0013 calls them. *Why:* invariant 8.
*Reconsider:* never while 10.9 is a target.

### overlay/src/crypto/x509/root_legacysectrust_darwin_test.go
Overlay (darwin tests). `TestLegacySecTrustRejectsUntrusted`, `TestLegacySecTrustSystemVerifyVerifiesChain` (forced legacy
and auto) and `TestLegacySecTrustTypedErrors` (hostname, expired). `TestCompiledTrustSystemPoolMarkerGetsDeny` and
`TestCompiledTrustSystemPoolMarkerUsesStoreAnchors`: a `SystemCertPool` taken while ca-certs was missing, used once a store
is ready, gets deny (the fixture's top certificate denied) and the store's anchors (a minted chain). They skip only when the host's Apple verifier does not
trust the fixture's root, probed through the non-forced path; `tests/on-target/run.sh` fails any skip on 10.9.
*Reconsider:* as `root_legacysectrust_darwin.go`.

### overlay/src/crypto/x509/testdata/legacysectrust-isrgrootx1-chain.pem
Overlay (testdata). The ISRG Root X1 chain the legacy SecTrust tests verify against. *Reconsider:* as
`root_legacysectrust_darwin_test.go`.

### overlay/src/crypto/tls/compiledtrust_table_test.go
Overlay (portable tests). `TestCompiledTrustTable` runs ca-certs' consumer table (`-args -trustcases=<dir>`; unset, it
skips) through crypto/tls, one subtest per `consumer/*/` row, each against a copy of its store with the row's verdict
(accept, untrusted, denied, store-broken). Untrusted is only a `CertificateVerificationError` wrapping
`x509.UnknownAuthorityError`, denied only the denied error; any other error fails the row, naming it. The parser refuses a
`case` file whose first key is not `desc`, or that repeats a key. `TestCompiledTrustDANEAndPinLeaf` is the pinned-key check
(invariant 7), with its positive control: 041's store with an empty deny runs the callback. The
row count must equal the table's: `tests/trust-static.sh` and `tests/on-target/run.sh` check it. *Why:* the table is the
contract's acceptance test. *Reconsider:* when ca-certs changes the table's layout.

### overlay/src/crypto/tls/handshake_compiledtrust_test.go
Overlay (portable tests). `TestCompiledTrustTLS*`, on the client: unparseable denied (by raw sha256, sha1 and lifted TBS)
and not denied, pinned (every callback, ECH rejection under `InsecureSkipVerify` included) denied leaf by digest and by TBS,
a broken store failing a pinned connection, a denied intermediate ignored under a pin, and plain `InsecureSkipVerify` staying
upstream, each failure's alert checked. `TestCompiledTrustTLSServer*`, on the server, through full TLS 1.2 and 1.3
handshakes: unparseable client certificates denied and not denied, `RequestClientCert` and `RequireAnyClientCert` with each
callback (denied leaf by sha256, sha1 and TBS, broken store, denied intermediate ignored), no callback staying upstream, and
the verifying modes keeping x509's veto; an unparseable denied client certificate on a full handshake. Resumption on both
sides and both versions: a clean leaf resumes, and after the store turns denied or broken the session is not resumed and
the handshake fails. A rejected ECH without `EncryptedClientHelloRejectionVerify` is left to x509's `Verify`. *Why:* invariant 6. *Reconsider:* as 0022.

## Build chain

The port holds the build chain the golang lines share: a line (golang-126, golang-127, ...) supplies only its inputs, and
`build/` turns them into a toolchain, the same way on every host (a Mac, the 10.9 box, Linux CI). Each entry below is a rule
the chain keeps because Go would otherwise bake the build host into the result. Rules are checked by `tests/`; a change to one
goes in the same commit as its entry.

### -trimpath on every toolchain binary
Build rule. `build-native.sh` installs `cmd` with `go install -a -trimpath -ldflags=-linkmode=external`, and
`build-cross.sh` and `build-linux-cross.sh` with `-trimpath`, so no binary carries the build host's checkout or cache paths. *Why:* without it two hosts
building the same inputs produce different bytes, and Linux CI could not be a byte reference for the 10.9 box.
`-linkmode=external` is the other half: Go internal-links pure-Go darwin binaries and stamps its own minimum-OS floor, so
every binary must go through the C wrapper to get minos 10.9 and Recaulk. *Invariant:* the tree built on Linux and the tree
built on 10.9 differ in no file (`tests/cross-host-bytes.sh`, shipyard's build-equivalence). *Reconsider:* if Go makes the
paths it embeds reproducible without the flag, or `tests/cross-host-bytes.sh` stops being the gate.

### Fixed C-toolchain paths
Build rule. Go hashes the C compiler's absolute path into build IDs, so every host reaches the compiler, the SDK and Recaulk
at the family's installed prefixes: `/usr/local/mavergreen/clang22`, `/usr/local/mavergreen/sdk10-9/SDKs/MacOSX10.9.sdk`,
`/usr/local/mavergreen/recaulk`, and the products' own `/usr/local/mavergreen/go1NN` and `go1NN-cross`. These are build-time paths
only: what ships does not depend on its own prefix. Each shipped wrapper (`build/write-wrappers.sh`) finds Recaulk in `../lib`
beside itself, from `$0` by expansion (with `CDPATH` emptied), and its clang22 and 10.9 SDK at the family prefix unless `MAVERGREEN_CLANG22`
(`MAVERGREEN_CLANG22_CROSS` for the cross wrapper, whose compiler is another product), or `MAVERGREEN_SDK10_9` (an sdk10-9
directory, the one holding `SDKs/MacOSX10.9.sdk`), names another; go.env names the wrapper relative to GOROOT (patch 0020).
`tests/relocate-test.sh` moves the wrappers to a path with a space.
The lookup is relative to the path the wrapper was called by, never resolved: a symlinked wrapper looks for `../lib` beside the link. On Linux,
install@v1 `products:` puts each at its pkg's prefix, as it does on a Mac. `build/c-toolchain.sh` checks each against the line's pin
(`components/<name>/version`) and writes the build wrapper `$WORK/cc/bin/clang`; nothing falls back to a cache path.
The wrapper may sit anywhere because Go reaches it by the bare name `clang` on `PATH`, but `build/env.sh` spells `$WORK` clean (one
slash between parts, no `./`, no trailing slash; relative or `..` refuses), since an unclean GOROOT leaves the work path in
`runtime/cgo` and so changes every darwin/amd64 build ID (`tests/work-path-test.sh`).
*Why:* a path that differs per host changes build IDs, hence bytes. *Invariant:* the paths are derived from the line
(`/usr/local/mavergreen/go${GO_LINE}`), never spelled per line (`tests/prefix-check.sh`); the build is Rosetta-free
(`tests/rosetta-free-guard.sh`); the cross toolchain ships no SDK fetcher (`tests/no-sdk-fetcher-test.sh`). *Reconsider:* if
Go stops hashing compiler paths, or the family moves its prefix.

### CC and CC_FOR_TARGET are unset during make.bash
Build rule. `build-builder.sh` unsets `CC`, `CXX`, `CC_FOR_TARGET`, `CXX_FOR_TARGET`, the target and `CGO_*` before make.bash,
and `tl_go_env` does the same before every `go install`; each variable it found set is named on stderr. The wrapper is found
on `PATH` as `clang`, the same name on every host. *Why:* make.bash bakes `CC` into `zdefaultcc.go`, so a caller's compiler
(Apple's clang on a Mac, gcc on Linux) would become the toolchain's default C compiler. *Invariant:* `go env CC` of a shipped
toolchain is its own wrapper. *Reconsider:* if Go stops baking `CC` from the environment.

### DWARF is kept: dsymutil and strip come from clang22
Build rule. The darwin link runs `dsymutil` and `strip` (and `ar` for a c-archive) by asking the C compiler
`--print-prog-name`. The wrappers answer those three from the clang22 prefix (`dsymutil`, `llvm-strip`, `llvm-ar`), never
from the host's `PATH`; `c-toolchain.sh` refuses a clang22 without them. *Why:* the host's strip differs per host (Apple's on a
Mac, GNU's on Linux, none on a minimal image), and a stripped binary loses the DWARF the shipped toolchain keeps for
debugging. *Invariant:* every linked toolchain binary has a `__DWARF` segment and is byte-identical across hosts; `-a` relinks
them all every build, because `dsymutil` and `strip` are not in Go's action IDs. *Reconsider:* when clang22 stops shipping the
three tools, or the family decides the toolchain ships without DWARF.

### Standing rules and known differences
Rules the chain keeps and differences a reader will notice; none is a regression.

- **Pins.** `build/c-toolchain.sh` is strict (version drift refuses) when `CI=true` or `MAVERGREEN_STRICT_PINS=1`, and lenient on
  a dev box (drift warns once per product and the build goes on; `MAVERGREEN_STRICT_PINS=0` forces lenient even in CI). A missing
  product always refuses. The versions actually used are recorded in build-info, so a lenient build says what it was built with.
- **Apple Silicon is interface-equal, not byte-equal.** An Apple Silicon Mac builds with `clang22-cross`, at another prefix,
  because `clang22`'s pkg is x86_64-only; the compiler path is hashed into build IDs (rule above), so those bytes differ. Linux
  CI and the 10.9 box are the byte references. Exit: a `clang22` alias on Macs; revisit if anyone needs to byte-reproduce a
  release on Apple Silicon.
- **The builder key leaves out the bootstrap on purpose.** `$WORK/builder.key` covers the Go version, the patches, the overlay, the
  clang22 version and `uname -sm`, not the bootstrap Go: make.bash rebuilds the toolchain in three stages, so its output does
  not depend on the bootstrap. Do not add it back.
  sdk10-9 and Recaulk versions are left out too, deliberately: nothing make.bash builds ships as-is (native relinks with `-a`; cross
  and linux are `CGO_ENABLED=0`), so nobody should add them "for safety".
- **The builder's `bin/` is overwritten by the product build:** `build-native.sh` on a darwin host, `build-linux-cross.sh` on a
  Linux host, install the product's binaries over it (same Go version, so later builds are unaffected).
- **The Linux archive** (`go1NN-cross-<version>-linux-x86_64.tar.gz`) is laid out for install@v1 `products:`: every entry is under
  `opt/mavergreen/go1NN-cross/` (shipyard's `product-tar.sh` refuses anything else), and it carries its own
  `opt/mavergreen/go1NN-cross/mavergreen.plist`, rendered by shipyard's `stage_product.sh` with the cross pkg's identifier,
  product, name, line and version but Linux requires: `clang22>=22.1.8-mavericks.26` (the first with dsymutil, which the Linux
  wrapper answers from clang22's prefix) and `sdk10-9`. Listing `go1NN-cross@<version>` under install@v1 `products:` on a Linux
  runner installs it at `/usr/local/mavergreen/go1NN-cross` (`tests/linux-cross-test.sh` installs it through `product-tar.sh`, shipyard v1.0.1130 or later).
  Its contents are identical whichever host built it, but its `.tar.gz` bytes differ per host (the gzip implementation), so
  compare trees, not archives. Its `go.env` names `CC=bin/mavericks-cross-clang`, which patch 0020 resolves against GOROOT, so it
  works unpacked anywhere with no `CC` set (`tests/linux-cross-test.sh` builds cgo from a copy at a path with a space).
- **The standalone archive** (`go1NN-<version>-macos-x86_64.tar.gz`, `go1NN-cross-<version>-macos-arm64.tar.gz`) ships beside
  each pkg: one build, two forms. `build/package.sh` runs shipyard's `stage_standalone.sh` on the pkg root `stage_product.sh`
  filled, so the archive is the product's tree as the pkg installs it, under one top directory `go1NN[-cross]-<version>/`,
  without the manifest, the updater or the install scripts. Its arch is read from the Mach-O headers in `bin/` and `pkg/tool/`,
  never assumed (native x86_64, cross arm64), and a toolchain of two arches refuses. The cross tree's `SDKs -> ../sdk10-9/SDKs`
  link stays the pkg's alone: package.sh stages the cross archive from a copy of the product tree without it, so the pkg root
  is left as it was. sdk10-9 is a declared require, and the wrapper finds the SDK itself. `check-standalone-archive.sh --plist`
  against the staged manifest must pass, or package.sh fails. That check lets a script name `/usr/local/mavergreen/<require>`,
  so both pkgs declare everything their wrappers name: clang22 (clang22-cross for cross) and sdk10-9. Standalone means nothing
  installs the toolchain itself; clang22 and sdk10-9 stay dependencies, at the family prefix or at the `MAVERGREEN_*` overrides.
  package.sh prints the archive's path, then the pkg's last. `tests/standalone-smoke.sh ARCHIVE` unpacks it under a directory
  with a space and checks that `go env GOROOT` and `go env CC` name the unpacked copy. It then builds a pure-Go and a cgo hello
  through that copy's wrapper, each x86_64 and minos 10.9; they run on an x86_64 host and are only inspected on an arm64 one.
  The lines' on-target job runs it on the native archive, and modern-smoke on the cross archive. Without an archive, or on a
  host that cannot run its arch, it skips (77). `src/crypto/internal/mavergreentrust/store.go` names ca-certs' store,
  `/usr/local/mavergreen/ca-certs/var/trust`, where a built program looks on the machine it runs on; the toolchain never reads
  it. Both pkgs require `ca-certs>=3.135.0-mavericks.3` (the release that ships the format-1 compiler), so the checker allows
  that text with no deviation; a line still declaring the retired `- standalone-text:src/crypto/x509/root_keychainunion_darwin*.go`
  fails, since it excuses nothing (`tests/package-test.sh`). package.sh hands the checker the line's INGREDIENTS.md with
  `--repo "$LINE_ROOT"`. The check
  runs after `build_component_pkg.sh` normalises the root's modes, so the archive's modes are the pkg's. The pkg root and the
  cross archive's filtered copy are made with `cp -pRP`, never an unpacking tar, so the packager's umask changes no mode, and
  a trap removes the filtered copy even when `stage_standalone.sh` fails.
- **The overlay is copied verbatim.** `apply-overlay.sh <goroot>` copies every overlay file unchanged (it took a CA-bundle
  directory to substitute before golang-port 2.0.0; a second argument is now a usage error), and refuses a file upstream
  already ships. **Modes do not depend on how the port arrived.** `apply-overlay.sh` writes every overlay file 0644: a port unpacked from a
  `git archive` as root keeps 0664, and shipyard's build-equivalence (1.0.845 and later) compares modes across hosts
  (`tests/apply-overlay-test.sh`).
- **Linux installs the C toolchain with install@v1 `products:`**, the same as a Mac: `clang22@<version> sdk10-9@<tag>
  recaulk@<version>` (pins from the line's `components/*/version`), each at its pkg's prefix with that pkg's `mavergreen.plist`
  (shipyard 1.0.822 and later). The port carries no installer of its own; the refusals in `build/c-toolchain.sh` and the
  Linux wrapper name `install@v1 products:`.
- **On-target builds link without warnings.** `tests/on-target/run.sh` fails any check whose build output, stderr included,
  holds `newer than target minimum` or any `ld64.lld: warning:`, naming the line (`tests/on-target/build-output.sh`,
  proven by `tests/on-target-output-test.sh`). The lines' patch 0019 removes the `go.o has version 13.0.0` warning every
  external link used to print.
- **The trust gates are split by what each host can prove.** The lines' Linux build job runs `tests/trust-static.sh` on the
  patched `$WORK/go`: the source greps (`SecTrustCreateWithCertificates(certs, sslPolicy)`, the 10.9 fix; where the line's Go
  minor keeps `loadSystemRoots`, read from the line's `UPSTREAM_VERSION`: root.go's `compiledTrustPlatformRoots(); handled`
  (patch 0016) from Go 1.27, root_darwin.go's `compiledTrustPlatformRoots()` (Go 1.26's patch 0013), one place per minor,
  never either; verify.go's `compiledTrustBeginVerify` (0010; a 2.0.0 line's `compiledTrustBeforeVerify`); and every crypto/tls
  hook site of the line's tls patch, each by its file and the call the patch adds, never by the patch's number, and each named
  when it is gone: in common.go the cached chain check, in handshake_client.go `verifyServerCertificate`'s `CheckRawForHost` and `CheckLeafForHost` and
  `loadSession`'s DNSName and `CheckLeafForHost`, in handshake_server.go `processCertsFromClient`'s `CheckRaw` and
  `CheckLeaf(certs[0]…)` and the TLS 1.2 `checkForResumption`'s `CheckLeaf(sessionState.peerCertificates[0]…)`, and the same
  call in handshake_server_tls13.go's PSK loop), `crypto/x509` and `crypto/tls` building for linux and windows (the overlay's `_other.go` stubs), and, on a
  non-darwin host, ca-certs' consumer table. `tests/trust-cases.pin` names it (`REPO DIGEST SHA256 DIR`: the first three for
  `fetch_pinned_source.sh`, DIR the table's directory inside the repo, `tests/trust-cases` before ca-certs 3.135.0-mavericks.5 and
  `trust-cases` from it, read and never guessed, and a DIR with no `consumer/` fails; it ships in the port's tarball, so the lines
  read the port's pin); `crypto/internal/mavergreentrust`
  runs whole, `crypto/x509` its `CompiledTrust|DenyProbe|Fallback` tests, and `crypto/tls` its `CompiledTrust` tests with
  `-args -trustcases=<table>`. `TestCompiledTrustTable` must pass one subtest per `consumer/*/` row, at least 13 x509 and 9 tls
  `TestCompiledTrust*` must pass, the four `TestDenyProbe*`, `TestFallback` and `TestFallbackPanic` too, and no
  `TestCompiledTrust*` may skip unless that test itself printed the darwin-only reason (a skip is matched to its reason through
  go test -v's `=== RUN`/`NAME`/`CONT` lines, by the test's name, not by the line above it) (`tests/trust-static-test.sh`
  proves each check). The pin is the ca-certs 3.135.0-mavericks.5 tag's commit `344aacc0…`, DIR `trust-cases`, rows 001-067
  (28 rows). Everything that needs darwin is check 2 of `tests/on-target/run.sh` in the 10.9 guest,
  against the installed ca-certs' table (missing, it fails): the same three packages, at least 14 x509 `TestCompiledTrust*`
  passes, the four `TestDenyProbe*` and three `TestLegacySecTrust*`, `TestFallback`, `TestFallbackPanic`,
  `TestSSLCertEnvOverride` (Go 1.27 and later), patch 0018's skips with their reasons, each matched to its test by name as above (four from 1.27; on 1.26
  the two that exist on darwin), no other skip in any of the three, and the real store: `tests/trust/untrusted` must print `REJECTED
  x509.UnknownAuthorityError` with nothing on stderr. A missing `var/trust` fails (ca-certs 3.135.0-mavericks.3 and later
  always ship one); only a run started with `ON_TARGET_EXPECT_NO_TRUST=1` accepts the missing-store line (invariant 4)
  instead, says so, and fails if `var/trust` is there after all (`tests/on-target-trust-test.sh` proves each).
  *Reconsider:* if a line builds on a macOS runner again.
- **Tests that need a built product skip (77) without one** (`cross-vet.sh`, `trust-static.sh`, `linux-cross-test.sh`,
  `standalone-smoke.sh`, `updater-test.sh`, `compat-guard.sh` without binaries). `tests/on-target/run.sh` is the other
  direction: it runs in the 10.9 guest against the installed toolchain and never skips.

*Reconsider:* each bullet when the rule it states stops holding; the byte-reference rule when the family has a `clang22` for
Apple Silicon.

## Not carried here

- ca-certs' compiled trust, its compiler and its consumer table are ca-certs' (`Mavergreen/ca-certs`), a declared require of
  both pkgs; its `CONSUMER.md` is the contract this port implements.
- No CA bundle. Go programs read ca-certs' compiled trust from golang-port 2.0.0, and from 3.0.0 neither pkg nor archive ships
  the Mozilla bundle the lines once vendored (`etc/openssl`): `build/package.sh` refuses a staged one.
- The 10.9 legacy-support shim is an ingredient (`Mavergreen/recaulk`).

## Last verified

- golang-port 2.0.0 (compiled trust): 2026-12-14, on a modern Mac with no ca-certs `var/trust` (a missing store) and on
  Linux (pet-power-plant); see the compiled-trust task report. Not yet verified on 10.9: the lines' on-target job is the gate.
  The entries below are the keychain union's, kept as history.

- golang-126: 2026-10-03: this overlay with golang-126's hook patches, applied to go1.26.8 on
  ultimate-hat (10.9.5) — `go test crypto/x509 -run 'KeychainUnion|Fallback'` passed (27
  `KeychainUnion` passes, `TestFallback` and `TestFallbackPanic` included, no SKIP or FAIL);
  `crypto/x509` builds for linux (`CGO_ENABLED=0`) and windows.
- golang-127: 2026-09-25: go1.27.1 on ultimate-hat (10.9.5) -- smoke, pure-go-link, acceptance-onbox (incl. SSL_CERT_FILE); Keychain "Never Trust" on ISRG Root X1 rejected valid-isrgrootx1.letsencrypt.org with and without SSL_CERT_FILE, and restoring Always Trust verified it; cross toolchain minos 13.0
