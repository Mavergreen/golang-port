// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

package x509

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/internal/mavergreentrust"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ctNow is the verification time for every compiled-trust test.
var ctNow = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

type ctKey struct {
	priv *ecdsa.PrivateKey
	tmpl *Certificate
}

var ctSerial int64

func ctNewKey(t *testing.T, cn string, ca bool) *ctKey {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ctSerial++
	skid := sha1.Sum([]byte(cn))
	tmpl := &Certificate{
		SerialNumber:          big.NewInt(ctSerial),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             ctNow.Add(-24 * time.Hour),
		NotAfter:              ctNow.Add(365 * 24 * time.Hour),
		BasicConstraintsValid: true,
		IsCA:                  ca,
		SubjectKeyId:          skid[:],
	}
	if ca {
		tmpl.KeyUsage = KeyUsageCertSign | KeyUsageDigitalSignature
	} else {
		tmpl.KeyUsage = KeyUsageDigitalSignature
		tmpl.ExtKeyUsage = []ExtKeyUsage{ExtKeyUsageServerAuth}
	}
	return &ctKey{priv: priv, tmpl: tmpl}
}

// ctIssue signs subject's template (optionally adjusted) with issuer's key.
func ctIssue(t *testing.T, subject, issuer *ctKey, adjust func(*Certificate)) *Certificate {
	t.Helper()
	tmpl := *subject.tmpl
	ctSerial++
	tmpl.SerialNumber = big.NewInt(ctSerial)
	if adjust != nil {
		adjust(&tmpl)
	}
	der, err := CreateCertificate(rand.Reader, &tmpl, issuer.tmpl, &subject.priv.PublicKey, issuer.priv)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type ctPKI struct {
	r1, r2, i1, i1x, leaf, expired *Certificate
}

// ctMint mints root r1, intermediate i1 (under r1), i1x (i1 cross-signed by
// a second root r2), a leaf for trust-case.test under i1, and an expired leaf.
func ctMint(t *testing.T) *ctPKI {
	t.Helper()
	kr1 := ctNewKey(t, "Trust Case Root 1", true)
	kr2 := ctNewKey(t, "Trust Case Root 2", true)
	ki1 := ctNewKey(t, "Trust Case Intermediate", true)
	kleaf := ctNewKey(t, "trust-case.test", false)
	kleaf.tmpl.DNSNames = []string{"trust-case.test"}
	return &ctPKI{
		r1:   ctIssue(t, kr1, kr1, nil),
		r2:   ctIssue(t, kr2, kr2, nil),
		i1:   ctIssue(t, ki1, kr1, nil),
		i1x:  ctIssue(t, ki1, kr2, nil),
		leaf: ctIssue(t, kleaf, ki1, nil),
		expired: ctIssue(t, kleaf, ki1, func(c *Certificate) {
			c.NotBefore = ctNow.Add(-48 * time.Hour)
			c.NotAfter = ctNow.Add(-24 * time.Hour)
		}),
	}
}

func ctPEM(certs ...*Certificate) []byte {
	var b []byte
	for _, c := range certs {
		b = append(b, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
	}
	return b
}

func ctSha256(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func ctSha1(b []byte) string   { h := sha1.Sum(b); return hex.EncodeToString(h[:]) }

// ctStore writes an outputs directory, loads it with mavergreentrust.Load,
// and makes it the current store for the test.
func ctStore(t *testing.T, format int, deny []string, anchors ...*Certificate) *mavergreentrust.Store {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("format", []byte("mavergreen-trust "+strconv.Itoa(format)+"\n"))
	var d []byte
	d = append(d, "# test deny\n"...)
	for _, l := range deny {
		d = append(d, l+"\n"...)
	}
	write("deny", d)
	write("keychain-anchors.pem", nil)
	write("bundle-anchors.pem", ctPEM(anchors...))
	s := mavergreentrust.Load(dir)
	if s.State != mavergreentrust.Ready {
		t.Fatalf("Load(%s): state %v, broken at %q", dir, s.State, s.BrokenPath)
	}
	t.Cleanup(mavergreentrust.SetForTest(s))
	return s
}

func ctPool(certs ...*Certificate) *CertPool {
	p := NewCertPool()
	for _, c := range certs {
		p.AddCert(c)
	}
	return p
}

func ctOpts(name string, intermediates ...*Certificate) VerifyOptions {
	return VerifyOptions{
		DNSName:       name,
		Intermediates: ctPool(intermediates...),
		CurrentTime:   ctNow,
	}
}

func ctWantDenied(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v, want ErrDenied", err)
	}
	var uae UnknownAuthorityError
	if !errors.As(err, &uae) {
		t.Fatalf("err = %v, want it to unwrap to UnknownAuthorityError", err)
	}
}

func ctWantAccepted(t *testing.T, chains [][]*Certificate, err error, wantLen int) {
	t.Helper()
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if len(chains) == 0 {
		t.Fatal("Verify returned no chains")
	}
	for _, ch := range chains {
		if len(ch) != wantLen {
			t.Errorf("chain length %d, want %d", len(ch), wantLen)
		}
	}
}

func TestCompiledTrustAcceptsAnchor(t *testing.T) {
	p := ctMint(t)
	ctStore(t, 1, nil, p.r1)
	chains, err := p.leaf.Verify(ctOpts("trust-case.test", p.i1))
	ctWantAccepted(t, chains, err, 3)
	if !chains[0][2].Equal(p.r1) {
		t.Errorf("chain ends in %v, want r1", chains[0][2].Subject)
	}
}

func TestCompiledTrustNonSelfSignedAnchor(t *testing.T) {
	p := ctMint(t)
	ctStore(t, 1, nil, p.i1)
	chains, err := p.leaf.Verify(ctOpts("trust-case.test"))
	ctWantAccepted(t, chains, err, 2)
}

func TestCompiledTrustDeniedIntermediate(t *testing.T) {
	p := ctMint(t)
	ctStore(t, 1, []string{"sha256 " + ctSha256(p.i1.Raw)}, p.r1)
	_, err := p.leaf.Verify(ctOpts("trust-case.test", p.i1))
	ctWantDenied(t, err)
}

func TestCompiledTrustDeniedRootSha1(t *testing.T) {
	p := ctMint(t)
	ctStore(t, 1, []string{"sha1 " + ctSha1(p.r1.Raw)}, p.r1)
	_, err := p.leaf.Verify(ctOpts("trust-case.test", p.i1))
	ctWantDenied(t, err)
}

func TestCompiledTrustDeniedTBS(t *testing.T) {
	p := ctMint(t)
	ctStore(t, 2, []string{"tbs-sha256 " + ctSha256(p.i1.RawTBSCertificate)}, p.r1)
	_, err := p.leaf.Verify(ctOpts("trust-case.test", p.i1))
	ctWantDenied(t, err)
}

func TestCompiledTrustDeniedLeaf(t *testing.T) {
	p := ctMint(t)
	ctStore(t, 1, []string{"sha256 " + ctSha256(p.leaf.Raw)}, p.r1)
	_, err := p.leaf.Verify(ctOpts("trust-case.test", p.i1))
	ctWantDenied(t, err)
}

func TestCompiledTrustCleanAlternateChainAccepted(t *testing.T) {
	p := ctMint(t)
	ctStore(t, 1, []string{"sha256 " + ctSha256(p.r1.Raw)}, p.r1, p.r2)
	chains, err := p.leaf.Verify(ctOpts("trust-case.test", p.i1, p.i1x))
	ctWantAccepted(t, chains, err, 3)
	for _, ch := range chains {
		if !ch[len(ch)-1].Equal(p.r2) {
			t.Errorf("chain ends in %v, want r2", ch[len(ch)-1].Subject)
		}
	}
}

func TestCompiledTrustDeniedBeatsExpired(t *testing.T) {
	p := ctMint(t)
	ctStore(t, 1, []string{"sha256 " + ctSha256(p.r1.Raw)}, p.r1)
	_, err := p.expired.Verify(ctOpts("trust-case.test", p.i1))
	if !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v, want ErrDenied", err)
	}
	// The probe's denied error wraps the original failure.
	var cie CertificateInvalidError
	if !errors.As(err, &cie) || cie.Reason != Expired {
		t.Fatalf("err = %v, want it to wrap the expiry", err)
	}
}

func TestCompiledTrustDeniedBeatsHostname(t *testing.T) {
	p := ctMint(t)
	ctStore(t, 1, []string{"sha256 " + ctSha256(p.r1.Raw)}, p.r1)
	_, err := p.leaf.Verify(ctOpts("wrong.example", p.i1))
	if !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v, want ErrDenied", err)
	}
	var he HostnameError
	if !errors.As(err, &he) {
		t.Fatalf("err = %v, want it to wrap the hostname mismatch", err)
	}
}

func TestDenyProbeNeverAccepts(t *testing.T) {
	p := ctMint(t)
	// r1 is not an anchor; the deny entry is for a cert no path reaches.
	s := ctStore(t, 1, []string{"sha256 " + ctSha256(p.r2.Raw)}, p.r2)
	opts := ctOpts("trust-case.test", p.i1)
	chains, err := p.leaf.Verify(opts)
	if err == nil || chains != nil {
		t.Fatalf("Verify = %v, %v; want a failure", chains, err)
	}
	if errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v; want untrusted, not denied", err)
	}
	var uae UnknownAuthorityError
	if !errors.As(err, &uae) {
		t.Fatalf("err = %v, want UnknownAuthorityError", err)
	}

	orig := errors.New("original failure")
	opts.Roots = ctPool(p.r2)
	if got := compiledTrustAfterVerifyIn(s, p.leaf, &opts, orig); got != orig {
		t.Fatalf("compiledTrustAfterVerify = %v, want the original error unchanged", got)
	}
	if got := compiledTrustAfterVerifyIn(s, p.leaf, &opts, nil); got != nil {
		t.Fatalf("compiledTrustAfterVerify(nil) = %v, want nil", got)
	}
}

func TestDenyProbeIgnoresUnrelatedServerCert(t *testing.T) {
	p := ctMint(t)
	kx := ctNewKey(t, "Unrelated CA", true)
	unrelated := ctIssue(t, kx, kx, nil)
	ctStore(t, 1, []string{"sha256 " + ctSha256(unrelated.Raw)}, p.r2)
	_, err := p.leaf.Verify(ctOpts("trust-case.test", p.i1, unrelated))
	if err == nil {
		t.Fatal("Verify succeeded; want untrusted")
	}
	if errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v; an unreached server cert must not make it denied", err)
	}
}

func TestDenyProbeTerminatesOnCycle(t *testing.T) {
	// a and b issue each other; c is self-issued (issuer == subject) under a
	// different key; the leaf hangs under a.
	ka := ctNewKey(t, "Cycle A", true)
	kb := ctNewKey(t, "Cycle B", true)
	kc := ctNewKey(t, "Cycle C", true)
	kleaf := ctNewKey(t, "cycle.test", false)
	a := ctIssue(t, ka, kb, nil)
	b := ctIssue(t, kb, ka, nil)
	kcOther := &ctKey{priv: kb.priv, tmpl: kc.tmpl}
	c := ctIssue(t, kc, kcOther, nil) // self-issued, not self-signed
	ac := ctIssue(t, ka, kc, nil)     // a also under c
	leaf := ctIssue(t, kleaf, ka, nil)

	deep := []*Certificate{}
	prev := ka
	for i := 0; i < 20; i++ {
		k := ctNewKey(t, "Deep "+strconv.Itoa(i), true)
		deep = append(deep, ctIssue(t, prev, k, nil)) // prev under k
		prev = k
	}

	run := func(s *mavergreentrust.Store, inter ...*Certificate) bool {
		t.Helper()
		opts := ctOpts("cycle.test", inter...)
		done := make(chan bool, 1)
		go func() { done <- compiledTrustDenyProbe(s, leaf, &opts) }()
		select {
		case hit := <-done:
			return hit
		case <-time.After(10 * time.Second):
			t.Fatal("deny probe did not terminate")
		}
		return false
	}

	clean := ctStore(t, 1, nil)
	if run(clean, a, b, c, ac) {
		t.Error("probe over a cycle with nothing denied hit")
	}
	denyC := ctStore(t, 1, []string{"sha256 " + ctSha256(c.Raw)})
	if !run(denyC, a, b, c, ac) {
		t.Error("probe missed a denied self-issued cert on a path")
	}
	denyB := ctStore(t, 1, []string{"sha256 " + ctSha256(b.Raw)})
	if !run(denyB, a, b, c, ac) {
		t.Error("probe missed a denied cert in the cycle")
	}

	// deep[0] has a's subject (the leaf's issuer); deep[i] sits at depth i+1.
	near := ctStore(t, 1, []string{"sha256 " + ctSha256(deep[3].Raw)})
	if !run(near, deep...) {
		t.Error("probe missed a denied cert at depth 4")
	}
	far := ctStore(t, 1, []string{"sha256 " + ctSha256(deep[19].Raw)})
	if run(far, deep...) {
		t.Error("probe went past the depth cap to depth 20")
	}
}

// The probe looks at issuers up to compiledTrustProbeDepth steps above the
// leaf and no further: a deny there is found, one step beyond it is not.
func TestDenyProbeDepthCap(t *testing.T) {
	kleaf := ctNewKey(t, "depth.test", false)
	ktop := ctNewKey(t, "Depth 0", true)
	leaf := ctIssue(t, kleaf, ktop, nil)
	// chain[i] is i+1 steps above the leaf: chain[0] issued the leaf.
	var chain []*Certificate
	prev := ktop
	for i := 0; i < compiledTrustProbeDepth+2; i++ {
		k := ctNewKey(t, "Depth "+strconv.Itoa(i+1), true)
		chain = append(chain, ctIssue(t, prev, k, nil))
		prev = k
	}
	probe := func(deny *Certificate) bool {
		s := ctStore(t, 1, []string{"sha256 " + ctSha256(deny.Raw)})
		opts := ctOpts("depth.test", chain...)
		return compiledTrustDenyProbe(s, leaf, &opts)
	}
	if !probe(chain[compiledTrustProbeDepth-1]) {
		t.Errorf("probe missed a denied cert %d steps above the leaf (the cap)", compiledTrustProbeDepth)
	}
	if probe(chain[compiledTrustProbeDepth]) {
		t.Errorf("probe found a denied cert %d steps above the leaf, past the cap of %d", compiledTrustProbeDepth+1, compiledTrustProbeDepth)
	}
}

func TestCompiledTrustBrokenStoreRefusesCallerRoots(t *testing.T) {
	p := ctMint(t)
	defer mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Broken, BrokenPath: "/broken/deny"})()
	opts := ctOpts("trust-case.test", p.i1)
	opts.Roots = ctPool(p.r1)
	_, err := p.leaf.Verify(opts)
	if !errors.Is(err, mavergreentrust.ErrStoreBroken) {
		t.Fatalf("err = %v, want ErrStoreBroken", err)
	}
	var uae UnknownAuthorityError
	if !errors.As(err, &uae) {
		t.Fatalf("err = %v, want it to unwrap to UnknownAuthorityError", err)
	}
	var me *mavergreentrust.Error
	if !errors.As(err, &me) || me.Path != "/broken/deny" {
		t.Fatalf("err = %v, want a *mavergreentrust.Error naming /broken/deny", err)
	}
}

func TestCompiledTrustMissingIsUpstream(t *testing.T) {
	p := ctMint(t)
	defer mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Missing})()
	opts := ctOpts("trust-case.test", p.i1)
	opts.Roots = ctPool(p.r1)
	chains, err := p.leaf.Verify(opts)
	ctWantAccepted(t, chains, err, 3)
}

func TestCompiledTrustPlatformRoots(t *testing.T) {
	p := ctMint(t)
	s := ctStore(t, 1, nil, p.r1)
	roots, handled, err := compiledTrustPlatformRoots()
	if runtime.GOOS != "darwin" {
		if handled || roots != nil || err != nil {
			t.Fatalf("compiledTrustPlatformRoots = %v, %v, %v; want inert", roots, handled, err)
		}
		return
	}
	if !handled || err != nil || roots != compiledTrustPool(s) || !roots.contains(p.r1) {
		t.Fatalf("Ready: compiledTrustPlatformRoots = %v, %v, %v; want the store's pool", roots, handled, err)
	}

	mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Broken, BrokenPath: "/broken/format"})
	roots, handled, err = compiledTrustPlatformRoots()
	if !handled || roots != nil || !errors.Is(err, mavergreentrust.ErrStoreBroken) {
		t.Fatalf("Broken: compiledTrustPlatformRoots = %v, %v, %v", roots, handled, err)
	}

	mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Missing})
	roots, handled, err = compiledTrustPlatformRoots()
	if !handled || err != nil || roots == nil || !roots.systemPool {
		t.Fatalf("Missing: compiledTrustPlatformRoots = %v, %v, %v; want the systemPool marker", roots, handled, err)
	}
}

// SystemCertPool hands out a copy on a ready store: a caller that adds to it
// changes neither the next call's pool nor the store's own anchor pool.
func TestCompiledTrustSystemCertPoolIsACopy(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the store serves the system roots only on darwin")
	}
	ctResetSystemRoots(t)
	p := ctMint(t)
	s := ctStore(t, 1, nil, p.r1)
	mine, err := SystemCertPool()
	if err != nil || mine == compiledTrustPool(s) {
		t.Fatalf("SystemCertPool = %p, %v; want a copy of the store's pool %p", mine, err, compiledTrustPool(s))
	}
	mine.AddCert(p.r2)
	next, err := SystemCertPool()
	if err != nil || next == mine || next.contains(p.r2) || next.len() != 1 {
		t.Fatalf("after adding to one copy, SystemCertPool = %v, %v; want the store's anchor alone", next, err)
	}
	if compiledTrustPool(s).contains(p.r2) {
		t.Fatal("adding to SystemCertPool's result changed the store's anchor pool")
	}
}

// One verification reads one store: the hooks after compiledTrustBeginVerify
// use the store it returned, even when Current has moved to another build.
func TestCompiledTrustVerifyKeepsItsStore(t *testing.T) {
	p := ctMint(t)
	clean := ctStore(t, 1, nil, p.r1)
	opts := ctOpts("trust-case.test", p.i1)
	s, err := compiledTrustBeginVerify(p.leaf, &opts)
	if s != clean || err != nil || opts.Roots != compiledTrustPool(clean) {
		t.Fatalf("compiledTrustBeginVerify = %p, %v; want the current store %p and its pool", s, err, clean)
	}
	ctStore(t, 1, []string{"sha256 " + ctSha256(p.i1.Raw)}, p.r1)

	chains := [][]*Certificate{{p.leaf, p.i1, p.r1}}
	if got, err := compiledTrustFilterDeniedIn(s, p.leaf, chains, ""); err != nil || len(got) != 1 {
		t.Fatalf("compiledTrustFilterDenied = %v, %v; want the chain the starting build allows", got, err)
	}
	orig := errors.New("original failure")
	if got := compiledTrustAfterVerifyIn(s, p.leaf, &opts, orig); got != orig {
		t.Fatalf("compiledTrustAfterVerify = %v; want the original error: the starting build denies nothing", got)
	}
	if !compiledTrustDenyProbe(mavergreentrust.Current(), p.leaf, &opts) {
		t.Fatal("the new build denies i1, but its probe did not find it")
	}

	// A 2.0.0 line's hooks still compile and look the store up themselves.
	if err := compiledTrustBeforeVerify(p.leaf, &opts); err != nil {
		t.Fatalf("compiledTrustBeforeVerify: %v", err)
	}
	if _, err := compiledTrustFilterDenied(p.leaf, chains); !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("compiledTrustFilterDenied = %v; want the current build's deny", err)
	}
	if err := compiledTrustAfterVerify(p.leaf, &opts, orig); !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("compiledTrustAfterVerify = %v; want the current build's deny", err)
	}
}

// A process follows ca-certs to a new build: SystemCertPool serves the build
// current when it is called, not the one the system roots first loaded from.
func TestCompiledTrustSystemCertPoolFollowsStore(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the store serves the system roots only on darwin")
	}
	ctResetSystemRoots(t)
	p := ctMint(t)
	want := func(t *testing.T, step string, in, out *Certificate) {
		t.Helper()
		pool, err := SystemCertPool()
		if err != nil || pool.len() != 1 || !pool.contains(in) || pool.contains(out) {
			t.Fatalf("%s: SystemCertPool = %v, %v; want only the current build's anchor", step, pool, err)
		}
	}
	ctStore(t, 1, nil, p.r1)
	want(t, "first build", p.r1, p.r2)
	ctStore(t, 1, nil, p.r2)
	want(t, "second build", p.r2, p.r1)

	t.Cleanup(mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Broken, BrokenPath: "/broken/deny"}))
	if pool, err := SystemCertPool(); pool != nil || !errors.Is(err, mavergreentrust.ErrStoreBroken) {
		t.Fatalf("broken: SystemCertPool = %v, %v; want ErrStoreBroken", pool, err)
	}
	ctStore(t, 1, nil, p.r1)
	want(t, "repaired", p.r1, p.r2)

	t.Cleanup(mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Missing}))
	if pool := systemRootsPool(); pool == nil || !pool.systemPool {
		t.Fatalf("missing: systemRootsPool = %v; want upstream's systemPool marker", pool)
	}

	one, two := ctStore(t, 1, nil, p.r1), ctStore(t, 1, nil, p.r2)
	var stop atomic.Bool
	var wg sync.WaitGroup
	bad := make(chan string, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				pool, err := SystemCertPool()
				if err != nil || pool.len() != 1 {
					bad <- fmt.Sprint(pool, err)
					return
				}
			}
		}()
	}
	for i := range 200 {
		mavergreentrust.SetForTest([]*mavergreentrust.Store{one, two}[i%2])
	}
	stop.Store(true)
	wg.Wait()
	close(bad)
	for b := range bad {
		t.Errorf("concurrent SystemCertPool: %s; want one build's anchor", b)
	}
}

// A verification that begins while ca-certs is missing stays on upstream's
// roots to the end, even when ca-certs becomes ready before it reads them.
func TestCompiledTrustMissingVerificationKeepsItsRoots(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the store serves the system roots only on darwin")
	}
	ctResetSystemRoots(t)
	p := ctMint(t)
	missing := &mavergreentrust.Store{State: mavergreentrust.Missing}
	t.Cleanup(mavergreentrust.SetForTest(missing))
	opts := ctOpts("trust-case.test", p.i1)
	s, err := compiledTrustBeginVerify(p.leaf, &opts)
	if s != missing || err != nil || opts.Roots == nil || !opts.Roots.systemPool {
		t.Fatalf("missing: %p, %v, Roots %v; want upstream's systemPool marker as the roots", s, err, opts.Roots)
	}
	roots := opts.Roots
	ctStore(t, 1, nil, p.r1)
	if pool := systemRootsPool(); pool == nil || pool.systemPool {
		t.Fatalf("ready: systemRootsPool = %v; want the store's anchors", pool)
	}
	if opts.Roots != roots || !roots.systemPool {
		t.Fatal("the verification that began missing lost its roots")
	}
}

// The missing path reads the shared system roots but never writes them, so a
// verification that saw ca-certs missing cannot undo a newer store's roots.
func TestCompiledTrustMissingRootsNeverWritesCache(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the store serves the system roots only on darwin")
	}
	ctResetSystemRoots(t)
	p := ctMint(t)
	ready := ctStore(t, 1, nil, p.r1)
	if pool := systemRootsPool(); pool != compiledTrustPool(ready) {
		t.Fatalf("ready: systemRootsPool = %v", pool)
	}
	opts := ctOpts("trust-case.test", p.i1)
	compiledTrustMissingRoots(&mavergreentrust.Store{State: mavergreentrust.Missing}, &opts)
	if opts.Roots == nil || !opts.Roots.systemPool {
		t.Fatalf("missing over a store's cache: Roots %v; want upstream's systemPool marker", opts.Roots)
	}
	systemRootsMu.RLock()
	cached, from := systemRoots, compiledTrustRootsSource()
	systemRootsMu.RUnlock()
	if cached != compiledTrustPool(ready) || from != ready {
		t.Fatal("the missing path wrote the shared system roots")
	}
}

// The store the first load used counts as the cache's source, so the first
// follow after a change replaces it.
func TestCompiledTrustFirstLoadIsRecorded(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the store serves the system roots only on darwin")
	}
	ctResetSystemRoots(t)
	p := ctMint(t)
	ctStore(t, 1, nil, p.r1)
	once.Do(initSystemRoots)
	t.Cleanup(mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Missing}))
	if pool := systemRootsPool(); pool == nil || !pool.systemPool {
		t.Fatalf("missing after a ready first load: systemRootsPool = %v; want upstream's systemPool marker", pool)
	}
}

func TestCompiledTrustPoolMemoized(t *testing.T) {
	p := ctMint(t)
	s := ctStore(t, 1, nil, p.r1, p.r2)
	a, b := compiledTrustPool(s), compiledTrustPool(s)
	if a != b || a.len() != 2 {
		t.Fatalf("compiledTrustPool: %p (%d certs), %p; want one memoized pool of 2", a, a.len(), b)
	}
}

// ctResetSystemRoots gives a test a fresh, not-yet-loaded system-roots state,
// and leaves a fresh one behind so later tests load lazily again.
func ctResetSystemRoots(t *testing.T) {
	t.Helper()
	reset := func() {
		systemRootsMu.Lock()
		defer systemRootsMu.Unlock()
		once = sync.Once{}
		systemRoots, systemRootsErr = nil, nil
		compiledTrustRootsStore = nil
		compiledTrustLoadedStore.Store(nil)
		fallbacksSet, useFallbackRoots = false, false
	}
	reset()
	t.Cleanup(reset)
}

// A Ready or Broken store owns darwin's system roots: neither SetFallbackRoots
// (before or after the roots load) nor GODEBUG=x509usefallbackroots=1 displaces
// it. A Missing store keeps upstream's fallback behaviour.
func TestCompiledTrustFallbackDoesNotDisplaceStore(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the store serves the system roots only on darwin")
	}
	p := ctMint(t)
	// A store that keeps the system roots is no non-default behaviour, so
	// x509usefallbackroots is not counted (root_compiledtrust_darwin.go).
	fallbackEvents := func(t *testing.T) uint64 {
		t.Helper()
		m := []metrics.Sample{{Name: "/godebug/non-default-behavior/x509usefallbackroots:events"}}
		metrics.Read(m)
		if m[0].Value.Kind() != metrics.KindUint64 {
			t.Fatalf("%s is not a counter", m[0].Name)
		}
		return m[0].Value.Uint64()
	}
	before := fallbackEvents(t)
	fallback := func() *CertPool { return ctPool(p.r2) }
	wantOnlyR1 := func(t *testing.T) {
		t.Helper()
		pool, err := SystemCertPool()
		if err != nil {
			t.Fatalf("SystemCertPool: %v", err)
		}
		if pool.len() != 1 || !pool.contains(p.r1) {
			t.Fatalf("SystemCertPool has %d certs (r1: %v, r2: %v); want only the store's anchor r1", pool.len(), pool.contains(p.r1), pool.contains(p.r2))
		}
	}

	t.Run("ready, forced, set before load", func(t *testing.T) {
		ctResetSystemRoots(t)
		ctStore(t, 1, nil, p.r1)
		t.Setenv("GODEBUG", "x509usefallbackroots=1")
		SetFallbackRoots(fallback())
		wantOnlyR1(t)
	})
	t.Run("ready, forced, set after load", func(t *testing.T) {
		ctResetSystemRoots(t)
		ctStore(t, 1, nil, p.r1)
		t.Setenv("GODEBUG", "x509usefallbackroots=1")
		systemRootsPool()
		SetFallbackRoots(fallback())
		wantOnlyR1(t)
	})
	t.Run("ready, no anchors", func(t *testing.T) {
		ctResetSystemRoots(t)
		ctStore(t, 1, nil)
		t.Setenv("GODEBUG", "")
		SetFallbackRoots(fallback())
		pool, err := SystemCertPool()
		if err != nil || pool.len() != 0 {
			t.Fatalf("SystemCertPool = %d certs, %v; want the store's empty pool", pool.len(), err)
		}
	})
	for _, after := range []bool{false, true} {
		t.Run("broken, set after load "+strconv.FormatBool(after), func(t *testing.T) {
			ctResetSystemRoots(t)
			t.Cleanup(mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Broken, BrokenPath: "/broken/deny"}))
			t.Setenv("GODEBUG", "x509usefallbackroots=1")
			if after {
				systemRootsPool()
			}
			SetFallbackRoots(fallback())
			pool, err := SystemCertPool()
			if pool != nil || !errors.Is(err, mavergreentrust.ErrStoreBroken) {
				t.Fatalf("SystemCertPool = %v, %v; want ErrStoreBroken", pool, err)
			}
		})
	}
	if after := fallbackEvents(t); after != before {
		t.Errorf("x509usefallbackroots counted %d non-default events with the store in charge; want none", after-before)
	}
	t.Run("missing, forced: upstream", func(t *testing.T) {
		ctResetSystemRoots(t)
		t.Cleanup(mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Missing}))
		t.Setenv("GODEBUG", "x509usefallbackroots=1")
		fb := fallback()
		was := fallbackEvents(t)
		SetFallbackRoots(fb)
		if systemRootsPool() != fb {
			t.Fatal("a missing store must leave upstream's fallback in charge")
		}
		if fallbackEvents(t) == was {
			t.Error("upstream's fallback over Apple's verifier counted no x509usefallbackroots event")
		}
	})
}
