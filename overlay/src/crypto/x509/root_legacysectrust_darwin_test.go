//go:build darwin

package x509

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/internal/mavergreentrust"
	"crypto/rand"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"testing"
	"time"
)

func legacySecTrustForceInTest(t *testing.T) {
	t.Helper()
	legacySecTrustForce = true
	t.Cleanup(func() { legacySecTrustForce = false })
}

// legacySecTrustSelfSignedServer returns a self-signed TLS server certificate for name.
func legacySecTrustSelfSignedServer(t *testing.T, name string) *Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &Certificate{
		SerialNumber:          big.NewInt(42),
		Subject:               pkix.Name{CommonName: name},
		DNSNames:              []string{name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              KeyUsageDigitalSignature,
		ExtKeyUsage:           []ExtKeyUsage{ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestLegacySecTrustRejectsUntrusted(t *testing.T) {
	legacySecTrustForceInTest(t)
	cert := legacySecTrustSelfSignedServer(t, "legacy.legacysectrust.test")
	_, err := cert.systemVerify(&VerifyOptions{DNSName: "legacy.legacysectrust.test", CurrentTime: time.Now()})
	if _, ok := err.(UnknownAuthorityError); !ok {
		t.Fatalf("got %v (%T), want UnknownAuthorityError", err, err)
	}
}

// legacySecTrustFixture returns the captured leaf and a pool of the rest of its chain.
func legacySecTrustFixture(t *testing.T) (*Certificate, *CertPool) {
	t.Helper()
	certs := legacySecTrustFixtureCerts(t)
	inters := NewCertPool()
	for _, c := range certs[1:] {
		inters.AddCert(c)
	}
	return certs[0], inters
}

// legacySecTrustFixtureCerts returns the captured chain, leaf first.
func legacySecTrustFixtureCerts(t *testing.T) []*Certificate {
	t.Helper()
	data, err := os.ReadFile("testdata/legacysectrust-isrgrootx1-chain.pem")
	if err != nil {
		t.Fatal(err)
	}
	var certs []*Certificate
	for len(data) > 0 {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		certs = append(certs, cert)
	}
	if len(certs) < 2 || len(certs[0].DNSNames) == 0 {
		t.Fatalf("fixture: want a leaf with a DNS name plus its chain, got %d certificates", len(certs))
	}
	return certs
}

// legacySecTrustHostTrustsFixture reports whether this host's Apple verifier accepts the
// fixture at a time inside its validity, probed through the NON-forced systemVerify. It is
// the only reason a legacy-path test may skip: once the host trusts the fixture, any error
// from the path under test is a failure, so a broken legacy path cannot pass as a skip.
//
// On macOS 10.15+ (CI) the non-forced path is the modern API, so this probe is independent
// of the legacy code. Below 10.15 the non-forced path is the legacy one too, so a broken
// legacy path would skip here; tests/on-target/run.sh fails any skip on those hosts.
func legacySecTrustHostTrustsFixture(t *testing.T) bool {
	t.Helper()
	saved := legacySecTrustForce
	legacySecTrustForce = false
	defer func() { legacySecTrustForce = saved }()
	leaf, inters := legacySecTrustFixture(t)
	opts := &VerifyOptions{DNSName: leaf.DNSNames[0], Intermediates: inters, CurrentTime: leaf.NotBefore.Add(24 * time.Hour)}
	if _, err := leaf.systemVerify(opts); err != nil {
		t.Logf("probe: this host's Apple verifier does not accept the fixture: %v", err)
		return false
	}
	return true
}

// Apple's verifier, through the older-macOS calls (forced) and through whatever this macOS
// selects (auto). Skips only when legacySecTrustHostTrustsFixture says the host doesn't trust
// the fixture's root (ISRG Root X1).
func TestLegacySecTrustSystemVerifyVerifiesChain(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		name := map[bool]string{true: "legacy", false: "auto"}[legacy]
		t.Run(name, func(t *testing.T) {
			if !legacySecTrustHostTrustsFixture(t) {
				t.Skip("this host's keychain does not trust the fixture's root")
			}
			if legacy {
				legacySecTrustForceInTest(t)
			}
			leaf, inters := legacySecTrustFixture(t)
			opts := &VerifyOptions{DNSName: leaf.DNSNames[0], Intermediates: inters, CurrentTime: leaf.NotBefore.Add(24 * time.Hour)}
			chains, err := leaf.systemVerify(opts)
			if err != nil {
				t.Fatalf("the host trusts the fixture, but systemVerify failed: %v", err)
			}
			if len(chains) != 1 || len(chains[0]) < 2 || !chains[0][0].Equal(leaf) {
				t.Fatalf("unexpected chains: %v", chains)
			}
		})
	}
}

func TestLegacySecTrustTypedErrors(t *testing.T) {
	if !legacySecTrustHostTrustsFixture(t) {
		t.Skip("this host's keychain does not trust the fixture's root")
	}
	legacySecTrustForceInTest(t)
	leaf, inters := legacySecTrustFixture(t)
	inside := leaf.NotBefore.Add(24 * time.Hour)
	if _, err := leaf.systemVerify(&VerifyOptions{DNSName: leaf.DNSNames[0], Intermediates: inters, CurrentTime: inside}); err != nil {
		t.Fatalf("the host trusts the fixture, but the legacy path failed on it: %v", err)
	}
	_, err := leaf.systemVerify(&VerifyOptions{DNSName: "wrong.legacysectrust.test", Intermediates: inters, CurrentTime: inside})
	if _, ok := err.(HostnameError); !ok {
		t.Errorf("wrong host: got %v (%T), want HostnameError", err, err)
	}
	_, err = leaf.systemVerify(&VerifyOptions{DNSName: leaf.DNSNames[0], Intermediates: inters, CurrentTime: leaf.NotAfter.Add(48 * time.Hour)})
	if e, ok := err.(CertificateInvalidError); !ok || e.Reason != Expired {
		t.Errorf("expired: got %v (%T), want CertificateInvalidError{Reason: Expired}", err, err)
	}
}

// A pool taken from SystemCertPool while ca-certs was missing carries
// upstream's systemPool marker. Once ca-certs is ready, a verification with
// that pool must not take Apple's verifier, whose success would skip deny:
// it verifies against the pool's own certificates plus the store's anchors.
func TestCompiledTrustSystemPoolMarkerGetsDeny(t *testing.T) {
	if !legacySecTrustHostTrustsFixture(t) {
		t.Skip("this host's keychain does not trust the fixture's root")
	}
	ctResetSystemRoots(t)
	certs := legacySecTrustFixtureCerts(t)
	leaf, inters := legacySecTrustFixture(t)
	top := certs[len(certs)-1]

	t.Cleanup(mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Missing}))
	pool, err := SystemCertPool()
	if err != nil || !pool.systemPool {
		t.Fatalf("missing: SystemCertPool = %v, %v; want upstream's systemPool marker", pool, err)
	}
	pool.AddCert(top)
	opts := VerifyOptions{DNSName: leaf.DNSNames[0], Intermediates: inters, Roots: pool, CurrentTime: leaf.NotBefore.Add(24 * time.Hour)}
	if _, err := leaf.Verify(opts); err != nil {
		t.Fatalf("missing: Apple's verifier should accept the fixture: %v", err)
	}

	ctStore(t, 1, []string{"sha256 " + ctSha256(top.Raw)})
	_, err = leaf.Verify(opts)
	if !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("ready, appended root denied: err = %v, want ErrDenied", err)
	}
}

func TestCompiledTrustSystemPoolMarkerUsesStoreAnchors(t *testing.T) {
	ctResetSystemRoots(t)
	p := ctMint(t)
	t.Cleanup(mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Missing}))
	pool, err := SystemCertPool()
	if err != nil || !pool.systemPool {
		t.Fatalf("missing: SystemCertPool = %v, %v; want upstream's systemPool marker", pool, err)
	}
	ctStore(t, 1, nil, p.r1)
	opts := ctOpts("trust-case.test", p.i1)
	opts.Roots = pool
	chains, err := p.leaf.Verify(opts)
	ctWantAccepted(t, chains, err, 3)
	if !pool.systemPool || pool.contains(p.r1) {
		t.Error("the caller's pool was changed")
	}

	t.Cleanup(mavergreentrust.SetForTest(&mavergreentrust.Store{State: mavergreentrust.Broken, BrokenPath: "/broken/deny"}))
	if _, err := p.leaf.Verify(opts); !errors.Is(err, mavergreentrust.ErrStoreBroken) {
		t.Fatalf("broken: err = %v, want ErrStoreBroken", err)
	}
}
