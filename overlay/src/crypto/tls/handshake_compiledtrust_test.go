// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

package tls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/internal/mavergreentrust"
	"crypto/rand"
	"crypto/sha1"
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

// ctTLSMinted is a minted root, intermediate i1 and leaf; the leaf serves
// either side of a handshake.
type ctTLSMinted struct {
	root, i1, leaf *x509.Certificate
	leafKey        *ecdsa.PrivateKey
}

func ctTLSMint(t *testing.T) ctTLSMinted {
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
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
			c.DNSNames = []string{"example.test", "sibling.test"}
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
	m := ctTLSMinted{root: issue(rt, rk, rt, rk), leafKey: lk}
	m.i1 = issue(tmpl(2, "ct-tls i1", true), ik, m.root, rk)
	m.leaf = issue(tmpl(3, "ct-tls leaf", false), lk, m.i1, ik)
	return m
}

// ctTLSChain mints a root, an intermediate i1 and a leaf, and returns
// leaf and i1.
func ctTLSChain(t *testing.T) (leaf, i1 *x509.Certificate) {
	t.Helper()
	m := ctTLSMint(t)
	return m.leaf, m.i1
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

func ctTLSDigestSHA1(b []byte) string {
	d := sha1.Sum(b)
	return hex.EncodeToString(d[:])
}

// ctTLSNoAlert is the alert reported when none was sent.
const ctTLSNoAlert = -1

// ctTLSFirstAlert is the description of the first record in b when that
// record is a plaintext alert.
func ctTLSFirstAlert(b []byte) int {
	if len(b) < 7 || recordType(b[0]) != recordTypeAlert {
		return ctTLSNoAlert
	}
	return int(b[6])
}

// ctTLSRun runs f, which writes to p1, while p1's far end p2 is drained,
// and returns the alert written and f's error.
func ctTLSRun(p1, p2 net.Conn, f func() error) (int, error) {
	got := make(chan []byte)
	go func() {
		b, _ := io.ReadAll(p2)
		got <- b
	}()
	err := f()
	p1.Close()
	b := <-got
	p2.Close()
	return ctTLSFirstAlert(b), err
}

// runPeerCertsAlert runs the client's server-certificate check on raw and
// returns the alert it sent and its error.
func runPeerCertsAlert(t *testing.T, cfg *Config, raw [][]byte) (int, error) {
	t.Helper()
	p1, p2 := net.Pipe()
	c := Client(p1, cfg)
	c.serverName = cfg.ServerName
	return ctTLSRun(p1, p2, func() error { return c.verifyServerCertificate(raw) })
}

// runPeerCerts runs the client's server-certificate check on raw.
func runPeerCerts(t *testing.T, cfg *Config, raw [][]byte) error {
	t.Helper()
	_, err := runPeerCertsAlert(t, cfg, raw)
	return err
}

// runClientCertsAlert runs the server's client-certificate check on raw
// and returns the alert it sent and its error.
func runClientCertsAlert(t *testing.T, cfg *Config, raw [][]byte) (int, error) {
	t.Helper()
	p1, p2 := net.Pipe()
	c := Server(p1, cfg)
	c.vers = VersionTLS13
	return ctTLSRun(p1, p2, func() error { return c.processCertsFromClient(Certificate{Certificate: raw}) })
}

func ctTLSTrailingByte(der []byte) []byte {
	return append(append([]byte(nil), der...), 0)
}

type ctTLSDeny struct {
	format int
	line   string
}

// ctTLSUnparseableDenies name i1 with a trailing byte, which x509 cannot
// parse, by each digest CheckRaw takes.
func ctTLSUnparseableDenies(i1 *x509.Certificate) map[string]ctTLSDeny {
	bad := ctTLSTrailingByte(i1.Raw)
	return map[string]ctTLSDeny{
		"sha256":     {1, "sha256 " + ctTLSDigest(bad)},
		"sha1":       {1, "sha1 " + ctTLSDigestSHA1(bad)},
		"tbs-sha256": {2, "tbs-sha256 " + ctTLSDigest(i1.RawTBSCertificate)},
	}
}

// ctTLSWantDeniedUnparseable checks the failure for unparseable bytes a
// ready store denies.
func ctTLSWantDeniedUnparseable(t *testing.T, alert int, err error) {
	t.Helper()
	if !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v; want ErrDenied", err)
	}
	var cve *CertificateVerificationError
	if !errors.As(err, &cve) || cve.UnverifiedCertificates != nil {
		t.Fatalf("err = %#v; want *CertificateVerificationError with no certificates", err)
	}
	if alert != int(alertBadCertificate) {
		t.Fatalf("alert = %d; want bad_certificate (%d)", alert, alertBadCertificate)
	}
}

func TestCompiledTrustTLSUnparseableDenied(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	bad := ctTLSTrailingByte(i1.Raw)
	if _, err := x509.ParseCertificate(bad); err == nil {
		t.Fatal("i1 with a trailing byte parses; the test needs it not to")
	}
	for name, d := range ctTLSUnparseableDenies(i1) {
		t.Run(name, func(t *testing.T) {
			ctTLSStore(t, d.format, d.line)
			alert, err := runPeerCertsAlert(t, &Config{ServerName: "example.test"}, [][]byte{leaf.Raw, bad})
			ctTLSWantDeniedUnparseable(t, alert, err)
		})
	}
}

func TestCompiledTrustTLSUnparseableNotDenied(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSStore(t, 2)
	alert, err := runPeerCertsAlert(t, &Config{ServerName: "example.test"}, [][]byte{leaf.Raw, ctTLSTrailingByte(i1.Raw)})
	if err == nil || !strings.Contains(err.Error(), "failed to parse certificate from server") {
		t.Fatalf("err = %v; want upstream's parse error", err)
	}
	if errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v; must not be ErrDenied", err)
	}
	if alert != int(alertDecodeError) {
		t.Fatalf("alert = %d; want upstream's decode_error (%d)", alert, alertDecodeError)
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
		"InsecureSkipVerify+EncryptedClientHelloRejectionVerify": {
			InsecureSkipVerify:             true,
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
			alert, err := runPeerCertsAlert(t, cfg, [][]byte{leaf.Raw, i1.Raw})
			if !errors.Is(err, mavergreentrust.ErrDenied) {
				t.Fatalf("err = %v; want ErrDenied", err)
			}
			var cve *CertificateVerificationError
			if !errors.As(err, &cve) || len(cve.UnverifiedCertificates) != 2 {
				t.Fatalf("err = %#v; want *CertificateVerificationError with both certs", err)
			}
			if alert != int(alertBadCertificate) {
				t.Fatalf("alert = %d; want bad_certificate (%d)", alert, alertBadCertificate)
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
	alert, err := runPeerCertsAlert(t, cfg, [][]byte{leaf.Raw, i1.Raw})
	if !errors.Is(err, mavergreentrust.ErrDenied) || called || alert != int(alertBadCertificate) {
		t.Fatalf("err = %v, called = %v, alert = %d; want ErrDenied, no callback, bad_certificate", err, called, alert)
	}
}

func TestCompiledTrustTLSPinnedBrokenStore(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSBrokenStore(t)
	var called bool
	for name, cfg := range ctTLSPinnedConfigs(&called) {
		t.Run(name, func(t *testing.T) {
			called = false
			alert, err := runPeerCertsAlert(t, cfg, [][]byte{leaf.Raw, i1.Raw})
			if !errors.Is(err, mavergreentrust.ErrStoreBroken) {
				t.Fatalf("err = %v; want ErrStoreBroken", err)
			}
			if alert != int(alertBadCertificate) {
				t.Fatalf("alert = %d; want bad_certificate (%d)", alert, alertBadCertificate)
			}
			if called {
				t.Fatal("the callback ran with a broken store")
			}
		})
	}
}

// Under a pin only the leaf is checked: a denied intermediate does not stop
// the callback, which decides.
func TestCompiledTrustTLSPinnedDeniedIntermediateIgnored(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSStore(t, 2, "sha256 "+ctTLSDigest(i1.Raw))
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

// The server side mirrors the client: unparseable client certificates get
// the deny reason, and a client certificate the server does not verify
// (ClientAuth below VerifyClientCertIfGiven) but hands to a callback gets
// the leaf veto and the broken-store failure first.

func TestCompiledTrustTLSServerUnparseableDenied(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	bad := ctTLSTrailingByte(i1.Raw)
	for name, d := range ctTLSUnparseableDenies(i1) {
		for _, auth := range []ClientAuthType{RequestClientCert, RequireAnyClientCert, RequireAndVerifyClientCert} {
			t.Run(name+"/"+auth.String(), func(t *testing.T) {
				ctTLSStore(t, d.format, d.line)
				alert, err := runClientCertsAlert(t, &Config{ClientAuth: auth}, [][]byte{leaf.Raw, bad})
				ctTLSWantDeniedUnparseable(t, alert, err)
			})
		}
	}
}

func TestCompiledTrustTLSServerUnparseableNotDenied(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSStore(t, 2)
	alert, err := runClientCertsAlert(t, &Config{ClientAuth: RequireAnyClientCert}, [][]byte{leaf.Raw, ctTLSTrailingByte(i1.Raw)})
	if err == nil || !strings.Contains(err.Error(), "failed to parse client certificate") {
		t.Fatalf("err = %v; want upstream's parse error", err)
	}
	if errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v; must not be ErrDenied", err)
	}
	if alert != int(alertDecodeError) {
		t.Fatalf("alert = %d; want upstream's decode_error (%d)", alert, alertDecodeError)
	}
}

// ctTLSResult is what each side of ctTLSConnect saw.
type ctTLSResult struct {
	clientErr, serverErr     error
	clientAlert, serverAlert int  // the alert each side received
	resumed                  bool // the server resumed a session
}

func ctTLSAlertOf(err error) int {
	var a alert
	if errors.As(err, &a) {
		return int(a)
	}
	return ctTLSNoAlert
}

// ctTLSConnect runs one handshake between client and server, the client
// reading until the server closes (so a TLS 1.3 client takes its tickets,
// and sees an alert the server sends after the client's Finished).
func ctTLSConnect(t *testing.T, client, server *Config) ctTLSResult {
	t.Helper()
	cRaw, sRaw := localPipe(t)
	deadline := time.Now().Add(30 * time.Second)
	cRaw.SetDeadline(deadline)
	sRaw.SetDeadline(deadline)
	type serverSide struct {
		err     error
		resumed bool
	}
	done := make(chan serverSide, 1)
	go func() {
		s := Server(sRaw, server)
		err := s.Handshake()
		if err != nil {
			io.Copy(io.Discard, sRaw)
		}
		resumed := s.ConnectionState().DidResume
		s.Close()
		done <- serverSide{err, resumed}
	}()
	c := Client(cRaw, client)
	err := c.Handshake()
	if err == nil {
		if _, err = c.Read(make([]byte, 1)); err == io.EOF {
			err = nil
		}
	}
	c.Close()
	ss := <-done
	return ctTLSResult{
		clientErr: err, serverErr: ss.err,
		clientAlert: ctTLSAlertOf(err), serverAlert: ctTLSAlertOf(ss.err),
		resumed: ss.resumed,
	}
}

// ctTLSChainCert is m's leaf and i1 with the leaf's key.
func ctTLSChainCert(m ctTLSMinted) Certificate {
	return Certificate{Certificate: [][]byte{m.leaf.Raw, m.i1.Raw}, PrivateKey: m.leafKey}
}

// ctTLSHandshake runs a full handshake at vers in which the client presents
// chain (m's leaf and i1 when nil) and checks nothing; it returns the alert
// the client received and the server's error.
func ctTLSHandshake(t *testing.T, m ctTLSMinted, server *Config, vers uint16, chain ...[]byte) (int, error) {
	t.Helper()
	own := ctTLSChainCert(m)
	server.Certificates = []Certificate{own}
	server.MinVersion, server.MaxVersion = vers, vers
	if chain != nil {
		own.Certificate = chain
	}
	client := &Config{
		Certificates:       []Certificate{own},
		InsecureSkipVerify: true,
		MinVersion:         vers,
		MaxVersion:         vers,
	}
	r := ctTLSConnect(t, client, server)
	return r.clientAlert, r.serverErr
}

var ctTLSVersions = map[string]uint16{"TLS12": VersionTLS12, "TLS13": VersionTLS13}

// ctTLSServerPinnedConfigs are the server configs whose callback sees a
// client certificate x509 did not verify: each records whether it was
// called with one, and accepts.
func ctTLSServerPinnedConfigs(called *bool) map[string]func() *Config {
	peer := func(raw [][]byte, _ [][]*x509.Certificate) error {
		if len(raw) > 0 {
			*called = true
		}
		return nil
	}
	conn := func(cs ConnectionState) error {
		if len(cs.PeerCertificates) > 0 {
			*called = true
		}
		return nil
	}
	return map[string]func() *Config{
		"RequireAnyClientCert/VerifyPeerCertificate": func() *Config {
			return &Config{ClientAuth: RequireAnyClientCert, VerifyPeerCertificate: peer}
		},
		"RequestClientCert/VerifyPeerCertificate": func() *Config {
			return &Config{ClientAuth: RequestClientCert, VerifyPeerCertificate: peer}
		},
		"RequireAnyClientCert/VerifyConnection": func() *Config {
			return &Config{ClientAuth: RequireAnyClientCert, VerifyConnection: conn}
		},
		"RequestClientCert/VerifyConnection": func() *Config {
			return &Config{ClientAuth: RequestClientCert, VerifyConnection: conn}
		},
	}
}

func TestCompiledTrustTLSServerPinned(t *testing.T) {
	m := ctTLSMint(t)
	cases := []struct {
		name  string
		store func(t *testing.T)
		want  error // nil: the callback runs and the handshake succeeds
	}{
		{"DeniedLeaf", func(t *testing.T) { ctTLSStore(t, 1, "sha256 "+ctTLSDigest(m.leaf.Raw)) }, mavergreentrust.ErrDenied},
		{"DeniedLeafBySHA1", func(t *testing.T) { ctTLSStore(t, 1, "sha1 "+ctTLSDigestSHA1(m.leaf.Raw)) }, mavergreentrust.ErrDenied},
		{"DeniedLeafByTBS", func(t *testing.T) { ctTLSStore(t, 2, "tbs-sha256 "+ctTLSDigest(m.leaf.RawTBSCertificate)) }, mavergreentrust.ErrDenied},
		{"BrokenStore", ctTLSBrokenStore, mavergreentrust.ErrStoreBroken},
		// Under a pin only the leaf is checked; the callback decides.
		{"DeniedIntermediateIgnored", func(t *testing.T) { ctTLSStore(t, 2, "sha256 "+ctTLSDigest(m.i1.Raw)) }, nil},
	}
	var called bool
	for vname, vers := range ctTLSVersions {
		for cname, cfg := range ctTLSServerPinnedConfigs(&called) {
			for _, tc := range cases {
				t.Run(vname+"/"+cname+"/"+tc.name, func(t *testing.T) {
					tc.store(t)
					called = false
					alert, err := ctTLSHandshake(t, m, cfg(), vers)
					if tc.want == nil {
						if err != nil {
							t.Fatalf("err = %v; want nil", err)
						}
						if !called {
							t.Fatal("the callback did not run")
						}
						return
					}
					if !errors.Is(err, tc.want) {
						t.Fatalf("err = %v; want %v", err, tc.want)
					}
					var cve *CertificateVerificationError
					if !errors.As(err, &cve) || len(cve.UnverifiedCertificates) != 2 {
						t.Fatalf("err = %#v; want *CertificateVerificationError with both certs", err)
					}
					if alert != int(alertBadCertificate) {
						t.Fatalf("client got alert %d; want bad_certificate (%d)", alert, alertBadCertificate)
					}
					if called {
						t.Fatal("the callback ran")
					}
				})
			}
		}
	}
}

// With no callback, a server that does not verify client certificates is
// upstream: no veto, no broken-store failure.
func TestCompiledTrustTLSServerNoCallbackUpstream(t *testing.T) {
	m := ctTLSMint(t)
	stores := map[string]func(t *testing.T){
		"BrokenStore": ctTLSBrokenStore,
		"DeniedLeaf":  func(t *testing.T) { ctTLSStore(t, 1, "sha256 "+ctTLSDigest(m.leaf.Raw)) },
	}
	for vname, vers := range ctTLSVersions {
		for _, auth := range []ClientAuthType{RequestClientCert, RequireAnyClientCert} {
			for sname, store := range stores {
				t.Run(vname+"/"+auth.String()+"/"+sname, func(t *testing.T) {
					store(t)
					if _, err := ctTLSHandshake(t, m, &Config{ClientAuth: auth}, vers); err != nil {
						t.Fatalf("err = %v; want nil", err)
					}
				})
			}
		}
	}
}

// A server that verifies client certificates gets x509's veto (0010), not
// 0022's: the callback never runs for a denied leaf.
func TestCompiledTrustTLSServerVerifiedClientCert(t *testing.T) {
	m := ctTLSMint(t)
	ctTLSStore(t, 1, "sha256 "+ctTLSDigest(m.leaf.Raw))
	for vname, vers := range ctTLSVersions {
		for _, auth := range []ClientAuthType{VerifyClientCertIfGiven, RequireAndVerifyClientCert} {
			t.Run(vname+"/"+auth.String(), func(t *testing.T) {
				called := false
				roots := x509.NewCertPool()
				roots.AddCert(m.root)
				cfg := &Config{
					ClientAuth: auth,
					ClientCAs:  roots,
					VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error {
						called = true
						return nil
					},
				}
				if _, err := ctTLSHandshake(t, m, cfg, vers); !errors.Is(err, mavergreentrust.ErrDenied) {
					t.Fatalf("err = %v; want ErrDenied", err)
				}
				if called {
					t.Fatal("the callback ran for a denied leaf")
				}
			})
		}
	}
}

// The unparseable check on a full handshake: the server fails denied and
// the client receives bad_certificate.
func TestCompiledTrustTLSServerUnparseableDeniedHandshake(t *testing.T) {
	m := ctTLSMint(t)
	bad := ctTLSTrailingByte(m.i1.Raw)
	for vname, vers := range ctTLSVersions {
		for name, d := range ctTLSUnparseableDenies(m.i1) {
			t.Run(vname+"/"+name, func(t *testing.T) {
				ctTLSStore(t, d.format, d.line)
				alert, err := ctTLSHandshake(t, m, &Config{ClientAuth: RequireAnyClientCert}, vers, m.leaf.Raw, bad)
				ctTLSWantDeniedUnparseable(t, alert, err)
			})
		}
	}
}

// With a rejected ECH and no EncryptedClientHelloRejectionVerify, upstream
// verifies with x509 even under InsecureSkipVerify, so 0022's leaf check
// does not run: the denied leaf is refused by Verify (its error wraps the
// UnknownAuthorityError Verify reported), before VerifyPeerCertificate.
func TestCompiledTrustTLSECHRejectedWithoutRejectionVerifyRunsVerify(t *testing.T) {
	leaf, i1 := ctTLSChain(t)
	ctTLSStore(t, 1, "sha256 "+ctTLSDigest(leaf.Raw))
	called := false
	cfg := &Config{
		InsecureSkipVerify:             true,
		EncryptedClientHelloConfigList: []byte{0},
		VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error {
			called = true
			return nil
		},
	}
	err := runPeerCerts(t, cfg, [][]byte{leaf.Raw, i1.Raw})
	if !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Fatalf("err = %v; want ErrDenied", err)
	}
	var uae x509.UnknownAuthorityError
	if !errors.As(err, &uae) {
		t.Fatalf("err = %#v; want x509's denied error (wrapping UnknownAuthorityError), not 0022's leaf check", err)
	}
	if called {
		t.Fatal("the callback ran for a denied leaf")
	}
}

// ctTLSResumeFlips turn a clean store denied or broken between handshakes.
func ctTLSResumeFlips(m ctTLSMinted) []struct {
	name  string
	store func(t *testing.T)
	want  error
} {
	return []struct {
		name  string
		store func(t *testing.T)
		want  error
	}{
		{"Denied", func(t *testing.T) { ctTLSStore(t, 1, "sha256 "+ctTLSDigest(m.leaf.Raw)) }, mavergreentrust.ErrDenied},
		{"Broken", ctTLSBrokenStore, mavergreentrust.ErrStoreBroken},
	}
}

// ctTLSResumeOnce makes client and server hold a session on a clean store,
// and shows that a clean leaf resumes it.
func ctTLSResumeOnce(t *testing.T, client, server *Config) {
	t.Helper()
	ctTLSStore(t, 2)
	if r := ctTLSConnect(t, client, server); r.clientErr != nil || r.serverErr != nil || r.resumed {
		t.Fatalf("first handshake: %+v; want a full handshake", r)
	}
	if r := ctTLSConnect(t, client, server); r.clientErr != nil || r.serverErr != nil || !r.resumed {
		t.Fatalf("second handshake: %+v; want a resumed session", r)
	}
}

// A pinned server does not resume a session whose client leaf is now
// denied, or under a broken store: the full handshake fails instead.
func TestCompiledTrustTLSServerPinnedResumption(t *testing.T) {
	m := ctTLSMint(t)
	var called bool
	for vname, vers := range ctTLSVersions {
		for cname, cfg := range ctTLSServerPinnedConfigs(&called) {
			for _, flip := range ctTLSResumeFlips(m) {
				t.Run(vname+"/"+cname+"/"+flip.name, func(t *testing.T) {
					server := cfg()
					server.Certificates = []Certificate{ctTLSChainCert(m)}
					server.MinVersion, server.MaxVersion = vers, vers
					client := &Config{
						Certificates:       []Certificate{ctTLSChainCert(m)},
						InsecureSkipVerify: true,
						ClientSessionCache: NewLRUClientSessionCache(4),
						MinVersion:         vers,
						MaxVersion:         vers,
					}
					ctTLSResumeOnce(t, client, server)
					flip.store(t)
					called = false
					r := ctTLSConnect(t, client, server)
					if r.resumed {
						t.Fatal("the session resumed")
					}
					if !errors.Is(r.serverErr, flip.want) {
						t.Fatalf("server err = %v; want %v", r.serverErr, flip.want)
					}
					if r.clientAlert != int(alertBadCertificate) {
						t.Fatalf("client got alert %d; want bad_certificate (%d)", r.clientAlert, alertBadCertificate)
					}
					if called {
						t.Fatal("the callback ran")
					}
				})
			}
		}
	}
}

// ctTLSSessionCache is a ClientSessionCache that records the keys it was
// given a session for, and the keys it was told to drop.
type ctTLSSessionCache struct {
	ClientSessionCache
	stored, dropped []string
}

func (c *ctTLSSessionCache) Put(key string, cs *ClientSessionState) {
	if cs == nil {
		c.dropped = append(c.dropped, key)
	} else {
		c.stored = append(c.stored, key)
	}
	c.ClientSessionCache.Put(key, cs)
}

// A pinned client does not resume a session whose server leaf is now
// denied, or under a broken store: the full handshake fails instead, and
// the cached session is dropped.
func TestCompiledTrustTLSClientPinnedResumption(t *testing.T) {
	m := ctTLSMint(t)
	var called bool
	pins := map[string]func(*Config){
		"VerifyPeerCertificate": func(c *Config) {
			c.VerifyPeerCertificate = func([][]byte, [][]*x509.Certificate) error {
				called = true
				return nil
			}
		},
		"VerifyConnection": func(c *Config) {
			c.VerifyConnection = func(ConnectionState) error {
				called = true
				return nil
			}
		},
	}
	for vname, vers := range ctTLSVersions {
		for pname, pin := range pins {
			for _, flip := range ctTLSResumeFlips(m) {
				t.Run(vname+"/"+pname+"/"+flip.name, func(t *testing.T) {
					server := &Config{
						Certificates: []Certificate{ctTLSChainCert(m)},
						MinVersion:   vers,
						MaxVersion:   vers,
					}
					cache := &ctTLSSessionCache{ClientSessionCache: NewLRUClientSessionCache(4)}
					client := &Config{
						InsecureSkipVerify: true,
						ClientSessionCache: cache,
						MinVersion:         vers,
						MaxVersion:         vers,
					}
					pin(client)
					ctTLSResumeOnce(t, client, server)
					if len(cache.stored) == 0 {
						t.Fatal("the client cached no session")
					}
					key := cache.stored[len(cache.stored)-1]
					cache.dropped = nil
					flip.store(t)
					called = false
					r := ctTLSConnect(t, client, server)
					if len(cache.dropped) != 1 || cache.dropped[0] != key {
						t.Fatalf("the client dropped %q; want its cached session %q dropped once", cache.dropped, key)
					}
					if cs, ok := cache.Get(key); ok || cs != nil {
						t.Fatal("the refused session is still cached")
					}
					if r.resumed {
						t.Fatal("the session resumed")
					}
					if !errors.Is(r.clientErr, flip.want) {
						t.Fatalf("client err = %v; want %v", r.clientErr, flip.want)
					}
					if r.serverAlert != int(alertBadCertificate) {
						t.Fatalf("server got alert %d; want bad_certificate (%d)", r.serverAlert, alertBadCertificate)
					}
					if called {
						t.Fatal("the callback ran")
					}
				})
			}
		}
	}
}

func TestCompiledTrustTLSHostResumption(t *testing.T) {
	m := ctTLSMint(t)
	roots := x509.NewCertPool()
	roots.AddCert(m.root)
	for v, vers := range ctTLSVersions {
		for kind, cert := range map[string]*x509.Certificate{"pin": m.leaf, "issuer": m.i1, "anchor": m.root} {
			for _, host := range []string{"EXAMPLE.test.", "sibling.test"} {
				t.Run(v+"/"+kind+"/"+host, func(t *testing.T) {
					server := &Config{Certificates: []Certificate{ctTLSChainCert(m)}}
					called := false
					client := &Config{ServerName: host, RootCAs: roots, MinVersion: vers, MaxVersion: vers, ClientSessionCache: NewLRUClientSessionCache(4),
						InsecureSkipVerify: kind == "pin", VerifyConnection: func(ConnectionState) error { called = true; return nil }}
					ctTLSResumeOnce(t, client, server)
					ctTLSStore(t, 3, "host example.test sha256 "+ctTLSDigest(cert.Raw))
					called = false
					r := ctTLSConnect(t, client, server)
					if host == "sibling.test" {
						if r.clientErr != nil || r.serverErr != nil || !called {
							t.Fatalf("allowed sibling: %+v", r)
						}
						client.ClientSessionCache = nil
						if r := ctTLSConnect(t, client, server); r.clientErr != nil || r.serverErr != nil {
							t.Fatalf("fresh sibling: %+v", r)
						}
					} else if r.resumed || called || !errors.Is(r.clientErr, mavergreentrust.ErrDenied) {
						t.Fatalf("denied host: %+v callback=%t", r, called)
					}
				})
			}
		}
	}
}

func TestCompiledTrustTLSHostRawAndPin(t *testing.T) {
	m := ctTLSMint(t)
	ctTLSStore(t, 3, "host example.test tbs-sha256 "+ctTLSDigest(m.leaf.RawTBSCertificate))
	for _, host := range []string{"", "example.test", "sibling.test"} {
		for _, raw := range [][]byte{m.leaf.Raw, ctTLSTrailingByte(m.leaf.Raw)} {
			called := false
			cfg := &Config{ServerName: host, InsecureSkipVerify: true, VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error { called = true; return nil }}
			err := runPeerCerts(t, cfg, [][]byte{raw})
			if host == "sibling.test" {
				if errors.Is(err, mavergreentrust.ErrDenied) || called != (len(raw) == len(m.leaf.Raw)) {
					t.Errorf("sibling: %v callback=%t", err, called)
				}
			} else if !errors.Is(err, mavergreentrust.ErrDenied) || called {
				t.Errorf("host %q: %v callback=%t", host, err, called)
			}
		}
	}
}

func TestCompiledTrustTLSVerifiedToPin(t *testing.T) {
	m := ctTLSMint(t)
	roots := x509.NewCertPool()
	roots.AddCert(m.root)
	for v, vers := range ctTLSVersions {
		t.Run(v, func(t *testing.T) {
			server := &Config{Certificates: []Certificate{ctTLSChainCert(m)}}
			client := &Config{ServerName: "example.test", RootCAs: roots, MinVersion: vers, MaxVersion: vers, ClientSessionCache: NewLRUClientSessionCache(4)}
			ctTLSResumeOnce(t, client, server)
			ctTLSStore(t, 3, "host example.test sha256 "+ctTLSDigest(m.root.Raw))
			pin := client.Clone()
			pin.InsecureSkipVerify = true
			pin.VerifyConnection = func(cs ConnectionState) error {
				if len(cs.VerifiedChains) != 0 {
					return errors.New("pin saw stale verified chains")
				}
				return nil
			}
			if r := ctTLSConnect(t, pin, server); r.resumed || r.clientErr != nil || r.serverErr != nil {
				t.Fatalf("want a fresh pinned handshake: %+v", r)
			}
		})
	}
}

func TestCompiledTrustTLSServerVerifiedToPin(t *testing.T) {
	m := ctTLSMint(t)
	roots := x509.NewCertPool()
	roots.AddCert(m.root)
	for v, vers := range ctTLSVersions {
		t.Run(v, func(t *testing.T) {
			server := &Config{Certificates: []Certificate{ctTLSChainCert(m)}, ClientAuth: RequireAndVerifyClientCert, ClientCAs: roots}
			client := &Config{Certificates: []Certificate{ctTLSChainCert(m)}, InsecureSkipVerify: true, MinVersion: vers, MaxVersion: vers, ClientSessionCache: NewLRUClientSessionCache(4)}
			ctTLSResumeOnce(t, client, server)
			ctTLSStore(t, 3, "host other.test sha256 "+ctTLSDigest(m.root.Raw))
			pin := server.Clone()
			pin.ClientAuth = RequireAnyClientCert
			pin.VerifyConnection = func(cs ConnectionState) error {
				if len(cs.VerifiedChains) != 0 {
					return errors.New("server pin saw stale verified chains")
				}
				return nil
			}
			if r := ctTLSConnect(t, client, pin); r.resumed || r.clientErr != nil || r.serverErr != nil {
				t.Fatalf("want a fresh pinned handshake: %+v", r)
			}
		})
	}
}
