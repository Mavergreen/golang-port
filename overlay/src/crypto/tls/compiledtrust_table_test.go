// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

package tls

import (
	"bytes"
	"crypto/internal/mavergreentrust"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var trustCasesDir = flag.String("trustcases", "", "ca-certs' tests/trust-cases directory; unset skips the consumer table")

// ctCase is one parsed consumer/*/case file.
type ctCase struct {
	expect, reason, expectStderr string
	unreadable                   bool
}

func parseCTCase(path string) (*ctCase, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(b, '\r') >= 0 {
		return nil, errors.New("carriage return in case file")
	}
	c := &ctCase{}
	seen := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("malformed line %q", line)
		}
		if len(seen) == 0 && k != "desc" {
			return nil, fmt.Errorf("first key is %q, not desc", k)
		}
		if seen[k] {
			return nil, fmt.Errorf("key %q repeated", k)
		}
		seen[k] = true
		switch k {
		case "desc":
		case "expect":
			c.expect = v
		case "reason":
			c.reason = v
		case "expect-stderr":
			c.expectStderr = v
		case "unreadable":
			if v != "outputs" {
				return nil, fmt.Errorf("unreadable=%q", v)
			}
			c.unreadable = true
		default:
			return nil, fmt.Errorf("unknown key %q", k)
		}
	}
	if len(seen) == 0 {
		return nil, errors.New("no keys")
	}
	switch c.expect {
	case "accept":
		if c.reason != "" {
			return nil, errors.New("reason with expect=accept")
		}
	case "refuse":
		switch c.reason {
		case "untrusted", "denied", "store-broken":
		default:
			return nil, fmt.Errorf("reason=%q", c.reason)
		}
	default:
		return nil, fmt.Errorf("expect=%q", c.expect)
	}
	if c.expectStderr != "empty" && !strings.HasPrefix(c.expectStderr, "contains:") {
		return nil, fmt.Errorf("expect-stderr=%q", c.expectStderr)
	}
	return c, nil
}

func readCTChain(t *testing.T, path string) [][]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw [][]byte
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			break
		}
		if blk.Type == "CERTIFICATE" {
			raw = append(raw, blk.Bytes)
		}
	}
	if len(raw) == 0 {
		t.Fatalf("%s holds no certificates", path)
	}
	return raw
}

func copyCTDir(t *testing.T, src, dst string) {
	t.Helper()
	ents, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// captureStderr points mavergreentrust.Stderr at a buffer until cleanup.
func captureStderr(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := mavergreentrust.Stderr
	mavergreentrust.Stderr = &buf
	t.Cleanup(func() { mavergreentrust.Stderr = old })
	return &buf
}

// ctVerdict is the table's name for the client's result, and false for an
// error the table has no name for: untrusted is only a
// CertificateVerificationError wrapping x509.UnknownAuthorityError.
func ctVerdict(err error) (string, bool) {
	switch {
	case err == nil:
		return "accept", true
	case errors.Is(err, mavergreentrust.ErrStoreBroken):
		return "store-broken", true
	case errors.Is(err, mavergreentrust.ErrDenied):
		return "denied", true
	}
	var cve *CertificateVerificationError
	var uae x509.UnknownAuthorityError
	if errors.As(err, &cve) && errors.As(cve.Err, &uae) {
		return "untrusted", true
	}
	return "", false
}

func TestCompiledTrustTableVerdicts(t *testing.T) {
	uae := x509.UnknownAuthorityError{}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, "accept"},
		{"broken", &CertificateVerificationError{Err: &mavergreentrust.Error{Reason: mavergreentrust.ErrStoreBroken, Err: uae}}, "store-broken"},
		{"denied", &CertificateVerificationError{Err: &mavergreentrust.Error{Reason: mavergreentrust.ErrDenied, Err: uae}}, "denied"},
		{"unknown authority", &CertificateVerificationError{Err: uae}, "untrusted"},
		{"expired", &CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.Expired}}, ""},
		{"bare unknown authority", uae, ""},
		{"parse error", errors.New("tls: failed to parse certificate from server: x509: malformed certificate"), ""},
	} {
		got, ok := ctVerdict(tc.err)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: ctVerdict = %q, %v; want %q", tc.name, got, ok, tc.want)
		}
	}
}

func TestCompiledTrustCaseParser(t *testing.T) {
	for _, tc := range []struct {
		name, body, wantErr string
	}{
		{"good", "# a row\ndesc=d\nexpect=refuse\nreason=denied\nexpect-stderr=empty\n", ""},
		{"desc not first", "expect=accept\ndesc=d\nexpect-stderr=empty\n", "not desc"},
		{"repeated key", "desc=d\nexpect=accept\nexpect=accept\nexpect-stderr=empty\n", "repeated"},
		{"repeated desc", "desc=d\ndesc=e\nexpect=accept\nexpect-stderr=empty\n", "repeated"},
		{"empty", "# nothing\n", "no keys"},
	} {
		path := filepath.Join(t.TempDir(), "case")
		if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := parseCTCase(path)
		if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("%s: parseCTCase = %v; want %q", tc.name, err, tc.wantErr)
		}
	}
}

func TestCompiledTrustTable(t *testing.T) {
	if *trustCasesDir == "" {
		t.Skip("-trustcases not set; the consumer table did not run")
	}
	rows, err := filepath.Glob(filepath.Join(*trustCasesDir, "consumer", "*", "case"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(rows)
	if len(rows) == 0 {
		t.Fatalf("no consumer rows under %s", *trustCasesDir)
	}
	for _, caseFile := range rows {
		row := filepath.Dir(caseFile)
		t.Run(filepath.Base(row), func(t *testing.T) {
			c, err := parseCTCase(caseFile)
			if err != nil {
				t.Fatalf("%s: %v", caseFile, err)
			}
			dir := filepath.Join(row, "outputs")
			if c.unreadable {
				if os.Getuid() == 0 {
					t.Skip("root: not run")
				}
				dir = filepath.Join(t.TempDir(), "outputs")
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				copyCTDir(t, filepath.Join(row, "outputs"), dir)
				if err := os.Chmod(dir, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(dir, 0o755) })
			}
			stderr := captureStderr(t)
			s := mavergreentrust.Load(dir)
			if s.State == mavergreentrust.Broken {
				mavergreentrust.Report(s)
			}
			t.Cleanup(mavergreentrust.SetForTest(s))

			raw := readCTChain(t, filepath.Join(row, "chain.pem"))
			err = runPeerCerts(t, &Config{ServerName: "trust-case.test"}, raw)

			want := c.expect
			if want == "refuse" {
				want = c.reason
			}
			if got, ok := ctVerdict(err); !ok {
				t.Errorf("row %s: err %v (%T) is no verdict of the table's (want %s): not denied, not store-broken, not a CertificateVerificationError wrapping x509.UnknownAuthorityError", filepath.Base(row), err, err, want)
			} else if got != want {
				t.Errorf("row %s: verdict = %s (err %v); want %s", filepath.Base(row), got, err, want)
			}
			if c.expectStderr == "empty" {
				if stderr.Len() != 0 {
					t.Errorf("stderr = %q; want empty", stderr.String())
				}
			} else {
				want := strings.ReplaceAll(strings.TrimPrefix(c.expectStderr, "contains:"), "$STORE", dir)
				out := stderr.String()
				if n := strings.Count(out, "\n"); n != 1 || !strings.HasSuffix(out, "\n") || !strings.Contains(out, want) {
					t.Errorf("stderr = %q; want exactly one line containing %q", out, want)
				}
			}
		})
	}
}

// Go has no DANE; the pin is the VerifyPeerCertificate path under
// InsecureSkipVerify.
func TestCompiledTrustDANEAndPinLeaf(t *testing.T) {
	if *trustCasesDir == "" {
		t.Skip("-trustcases not set; the consumer table did not run")
	}
	row := filepath.Join(*trustCasesDir, "consumer", "041-denied-leaf")
	stderr := captureStderr(t)
	s := mavergreentrust.Load(filepath.Join(row, "outputs"))
	if s.State != mavergreentrust.Ready {
		t.Fatalf("041's store is not ready: %+v", s)
	}
	t.Cleanup(mavergreentrust.SetForTest(s))
	leaf := readCTChain(t, filepath.Join(row, "chain.pem"))[:1]
	called := false
	cfg := &Config{
		ServerName:         "trust-case.test",
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error {
			called = true
			return nil
		},
	}
	err := runPeerCerts(t, cfg, leaf)
	if !errors.Is(err, mavergreentrust.ErrDenied) {
		t.Errorf("err = %v; want ErrDenied", err)
	}
	if called {
		t.Error("the pinning callback ran for a denied leaf")
	}

	// The positive control: 041's store with its deny emptied accepts the
	// same pinned leaf, and the callback runs.
	clean := filepath.Join(t.TempDir(), "outputs")
	if err := os.Mkdir(clean, 0o755); err != nil {
		t.Fatal(err)
	}
	copyCTDir(t, filepath.Join(row, "outputs"), clean)
	if err := os.WriteFile(filepath.Join(clean, "deny"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cs := mavergreentrust.Load(clean)
	if cs.State != mavergreentrust.Ready {
		t.Fatalf("041's store with an empty deny is not ready: %+v", cs)
	}
	t.Cleanup(mavergreentrust.SetForTest(cs))
	called = false
	if err := runPeerCerts(t, cfg, leaf); err != nil || !called {
		t.Errorf("clean store: err = %v, callback ran %v; want nil and the callback run", err, called)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q; want empty", stderr.String())
	}
}
