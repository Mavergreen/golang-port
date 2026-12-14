// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

package tls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/internal/mavergreentrust"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ctTLSChain mints a root, an intermediate i1 and a leaf, and returns
// leaf and i1 as DER.
func ctTLSChain(t *testing.T) (leaf, i1 *x509.Certificate) {
	t.Helper()
	now := time.Now()
	key := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	tmpl := func(serial int64, cn string, ca bool) *x509.Certificate {
		c := &x509.Certificate{
			SerialNumber:          big.NewInt(serial),
			Subject:               pkix.Name{CommonName: cn},
			NotBefore:             now.Add(-time.Hour),
			NotAfter:              now.Add(time.Hour),
			BasicConstraintsValid: true,
			IsCA:                  ca,
		}
		if ca {
			c.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature
		} else {
			c.KeyUsage = x509.KeyUsageDigitalSignature
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			c.DNSNames = []string{"example.test"}
		}
		return c
	}
	issue := func(sub *x509.Certificate, subKey *ecdsa.PrivateKey, iss *x509.Certificate, issKey *ecdsa.PrivateKey) *x509.Certificate {
		der, err := x509.CreateCertificate(rand.Reader, sub, iss, &subKey.PublicKey, issKey)
		if err != nil {
			t.Fatal(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	rk, ik, lk := key(), key(), key()
	rt := tmpl(1, "ct-tls root", true)
	root := issue(rt, rk, rt, rk)
	i1 = issue(tmpl(2, "ct-tls i1", true), ik, root, rk)
	leaf = issue(tmpl(3, "ct-tls leaf", false), lk, i1, ik)
	return leaf, i1
}

// ctTLSStore writes a compiled-trust outputs dir with the given format and
// deny lines (and no anchors), loads it, and makes it Current for the test.
func ctTLSStore(t *testing.T, format int, deny ...string) *mavergreentrust.Store {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"format":               "mavergreen-trust " + string(rune('0'+format)) + "\n",
		"deny":                 strings.Join(append(deny, ""), "\n"),
		"keychain-anchors.pem": "",
		"bundle-anchors.pem":   "",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := mavergreentrust.Load(dir)
	if s.State != mavergreentrust.Ready {
		t.Fatalf("store in %s is not ready: %+v", dir, s)
	}
	t.Cleanup(mavergreentrust.SetForTest(s))
	return s
}

// ctTLSBrokenStore makes a broken store (no format file) Current for the test.
func ctTLSBrokenStore(t *testing.T) {
	t.Helper()
	s := mavergreentrust.Load(t.TempDir())
	if s.State != mavergreentrust.Broken {
		t.Fatalf("store is not broken: %+v", s)
	}
	t.Cleanup(mavergreentrust.SetForTest(s))
}

func ctTLSDigest(b []byte) string {
	d := sha256.Sum256(b)
	return hex.EncodeToString(d[:])
}

// runPeerCerts runs the client's server-certificate check on raw, over a
// pipe whose far end is drained (alerts are written to it).
func runPeerCerts(t *testing.T, cfg *Config, raw [][]byte) error {
	t.Helper()
	p1, p2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		io.Copy(io.Discard, p2)
		close(done)
	}()
	c := Client(p1, cfg)
	c.serverName = cfg.ServerName
	err := c.verifyServerCertificate(raw)
	p1.Close()
	<-done
	p2.Close()
	return err
}

func ctTLSTrailingByte(der []byte) []byte {
	return append(append([]byte(nil), der...), 0)
}

func TestCompiledTrustTLSUnparseableDenied(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSStore(t, 2, "tbs-sha256 "+ctTLSDigest(i1.RawTBSCertificate))
	bad := ctTLSTrailingByte(i1.Raw)
	if _, err := x509.ParseCertificate(bad); err == nil {
		t.Fatal("i1 with a trailing byte parses; the test needs it not to")
	}
	err := runPeerCerts(t, &Config{ServerName: "example.test"}, [][]byte{leaf.Raw, bad})
	if !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v; want ErrDenied", err)
	}
	var cve *CertificateVerificationError
	if !errors.As(err, &cve) {
		t.Fatalf("err = %T %v; want *CertificateVerificationError", err, err)
	}
}

func TestCompiledTrustTLSUnparseableNotDenied(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSStore(t, 2)
	err := runPeerCerts(t, &Config{ServerName: "example.test"}, [][]byte{leaf.Raw, ctTLSTrailingByte(i1.Raw)})
	if err == nil || !strings.Contains(err.Error(), "failed to parse certificate from server") {
		t.Fatalf("err = %v; want upstream's parse error", err)
	}
	if errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v; must not be ErrDenied", err)
	}
}

// ctTLSPinnedConfigs are the pinning callbacks that run when x509
// verification does not: each records whether it was called, and accepts.
func ctTLSPinnedConfigs(called *bool) map[string]*Config {
	return map[string]*Config{
		"VerifyPeerCertificate": {
			InsecureSkipVerify: true,
			VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error {
				*called = true
				return nil
			},
		},
		"VerifyConnection": {
			InsecureSkipVerify: true,
			VerifyConnection: func(ConnectionState) error {
				*called = true
				return nil
			},
		},
		"EncryptedClientHelloRejectionVerify": {
			// Only nil-ness is consulted here; the client did not accept ECH.
			EncryptedClientHelloConfigList: []byte{0},
			EncryptedClientHelloRejectionVerify: func(ConnectionState) error {
				*called = true
				return nil
			},
		},
	}
}

func TestCompiledTrustTLSPinnedDeniedLeaf(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSStore(t, 1, "sha256 "+ctTLSDigest(leaf.Raw))
	var called bool
	for name, cfg := range ctTLSPinnedConfigs(&called) {
		t.Run(name, func(t *testing.T) {
			called = false
			err := runPeerCerts(t, cfg, [][]byte{leaf.Raw, i1.Raw})
			if !errors.Is(err, mavergreentrust.ErrDenied) {
				t.Fatalf("err = %v; want ErrDenied", err)
			}
			var cve *CertificateVerificationError
			if !errors.As(err, &cve) || len(cve.UnverifiedCertificates) != 2 {
				t.Fatalf("err = %#v; want *CertificateVerificationError with both certs", err)
			}
			if called {
				t.Fatal("the callback ran for a denied leaf")
			}
		})
	}
}

func TestCompiledTrustTLSPinnedDeniedLeafByTBS(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSStore(t, 2, "tbs-sha256 "+ctTLSDigest(leaf.RawTBSCertificate))
	var called bool
	cfg := ctTLSPinnedConfigs(&called)["VerifyPeerCertificate"]
	err := runPeerCerts(t, cfg, [][]byte{leaf.Raw, i1.Raw})
	if !errors.Is(err, mavergreentrust.ErrDenied) || called {
		t.Fatalf("err = %v, called = %v; want ErrDenied and no callback", err, called)
	}
}

func TestCompiledTrustTLSPinnedBrokenStore(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSBrokenStore(t)
	var called bool
	for name, cfg := range ctTLSPinnedConfigs(&called) {
		t.Run(name, func(t *testing.T) {
			called = false
			err := runPeerCerts(t, cfg, [][]byte{leaf.Raw, i1.Raw})
			if !errors.Is(err, mavergreentrust.ErrStoreBroken) {
				t.Fatalf("err = %v; want ErrStoreBroken", err)
			}
			if called {
				t.Fatal("the callback ran with a broken store")
			}
		})
	}
}

func TestCompiledTrustTLSPinnedCleanLeafRunsCallback(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSStore(t, 2, "sha256 "+ctTLSDigest(i1.Raw)) // only the leaf is checked here
	var called bool
	for name, cfg := range ctTLSPinnedConfigs(&called) {
		t.Run(name, func(t *testing.T) {
			called = false
			if err := runPeerCerts(t, cfg, [][]byte{leaf.Raw, i1.Raw}); err != nil {
				t.Fatalf("err = %v; want nil", err)
			}
			if !called {
				t.Fatal("the callback did not run")
			}
		})
	}
}

func TestCompiledTrustTLSInsecureNoCallbackUpstream(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSBrokenStore(t)
	if err := runPeerCerts(t, &Config{InsecureSkipVerify: true}, [][]byte{leaf.Raw, i1.Raw}); err != nil {
		t.Fatalf("broken store: err = %v; want nil", err)
	}
	ctTLSStore(t, 1, "sha256 "+ctTLSDigest(leaf.Raw))
	if err := runPeerCerts(t, &Config{InsecureSkipVerify: true}, [][]byte{leaf.Raw, i1.Raw}); err != nil {
		t.Fatalf("denied leaf: err = %v; want nil", err)
	}
}
