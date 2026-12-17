// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

package mavergreentrust

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const h64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
const h40 = "0123456789abcdef0123456789abcdef01234567"

func stubParse(t *testing.T) {
	old := ParseCertificate
	ParseCertificate = func(der []byte) error {
		if string(der) == "junk" {
			return errors.New("junk")
		}
		return nil
	}
	t.Cleanup(func() { ParseCertificate = old })
}

func pemOf(der string) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte(der)}))
}

// build writes a build directory; "" for a file name's content is written
// as an empty file.
func build(t *testing.T, format, deny, keychain, bundle string) string {
	t.Helper()
	dir := t.TempDir()
	for n, c := range map[string]string{"format": format, "deny": deny, "keychain-anchors.pem": keychain, "bundle-anchors.pem": bundle} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadFormats(t *testing.T) {
	stubParse(t)
	for _, c := range []struct {
		format string
		want   State
		fmtn   int
	}{
		{"mavergreen-trust 1\n", Ready, 1},
		{"mavergreen-trust 2\nextra\n", Ready, 2},
		{"mavergreen-trust 3\n", Ready, 3},
		{"mavergreen-trust 4\n", Broken, 0},
		{"", Broken, 0},
	} {
		dir := build(t, c.format, "", "", "")
		s := Load(dir)
		if s.State != c.want || s.Format != c.fmtn {
			t.Errorf("format %q: state %v format %d", c.format, s.State, s.Format)
		}
		if c.want == Broken && s.BrokenPath != dir+"/format" {
			t.Errorf("format %q: BrokenPath %q", c.format, s.BrokenPath)
		}
	}
}

func TestLoadDenySyntax(t *testing.T) {
	stubParse(t)
	for _, c := range []struct {
		name, format, deny string
		want               State
	}{
		{"blank and comment", "1", "\n# c\n\nsha256 " + h64 + "\n", Ready},
		{"no final newline", "1", "sha1 " + h40, Ready},
		{"uppercase", "1", "sha256 " + strings.ToUpper(h64) + "\n", Broken},
		{"trailing space", "1", "sha256 " + h64 + " \n", Broken},
		{"crlf", "1", "sha256 " + h64 + "\r\n", Broken},
		{"sha1 with 64 hex", "1", "sha1 " + h64 + "\n", Broken},
		{"md5", "1", "md5 " + h40 + "\n", Broken},
		{"space-only line", "1", " \n", Broken},
		{"tbs in format 1", "1", "tbs-sha256 " + h64 + "\n", Broken},
		{"tbs in format 2", "2", "tbs-sha256 " + h64 + "\n", Ready},
	} {
		dir := build(t, "mavergreen-trust "+c.format+"\n", c.deny, "", "")
		s := Load(dir)
		if s.State != c.want {
			t.Errorf("%s: state %v", c.name, s.State)
		}
		if c.want == Broken && s.BrokenPath != dir+"/deny" {
			t.Errorf("%s: BrokenPath %q", c.name, s.BrokenPath)
		}
	}
}

func TestLoadMissingFiles(t *testing.T) {
	stubParse(t)
	for _, name := range []string{"deny", "keychain-anchors.pem", "bundle-anchors.pem", "format"} {
		dir := build(t, "mavergreen-trust 1\n", "", "", "")
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		s := Load(dir)
		if s.State != Broken || s.BrokenPath != dir+"/"+name {
			t.Errorf("missing %s: state %v path %q", name, s.State, s.BrokenPath)
		}
	}
	if os.Getuid() == 0 {
		t.Skip("root reads anything")
	}
	dir := build(t, "mavergreen-trust 1\n", "", "", "")
	if err := os.Chmod(dir+"/format", 0); err != nil {
		t.Fatal(err)
	}
	if s := Load(dir); s.State != Broken || s.BrokenPath != dir+"/format" {
		t.Errorf("unreadable format: %v %q", s.State, s.BrokenPath)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	if s := Load(dir); s.State != Broken || s.BrokenPath != dir+"/format" {
		t.Errorf("unreadable dir: %v %q", s.State, s.BrokenPath)
	}
}

func TestLoadTruncatedAnchorBlock(t *testing.T) {
	stubParse(t)
	trunc := "-----BEGIN CERTIFICATE-----\nYWJj\n"
	for _, c := range []string{trunc, pemOf("ok") + trunc} {
		dir := build(t, "mavergreen-trust 1\n", "", "", c)
		s := Load(dir)
		if s.State != Broken || s.BrokenPath != dir+"/bundle-anchors.pem" {
			t.Errorf("state %v path %q", s.State, s.BrokenPath)
		}
	}
}

func TestLoadUnparseableAnchorBlock(t *testing.T) {
	stubParse(t)
	dir := build(t, "mavergreen-trust 1\n", "", pemOf("junk"), "")
	s := Load(dir)
	if s.State != Broken || s.BrokenPath != dir+"/keychain-anchors.pem" {
		t.Errorf("state %v path %q", s.State, s.BrokenPath)
	}
}

func TestLoadNoCertificateParser(t *testing.T) {
	old := ParseCertificate
	ParseCertificate = nil
	defer func() { ParseCertificate = old }()
	dir := build(t, "mavergreen-trust 1\n", "", pemOf("a"), "")
	if s := Load(dir); s.State != Broken || s.BrokenPath != dir+"/keychain-anchors.pem" {
		t.Errorf("state %v path %q", s.State, s.BrokenPath)
	}
}

func TestLoadNonCertificateBlock(t *testing.T) {
	stubParse(t)
	crl := string(pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: []byte("crl")}))
	for _, c := range []string{crl, pemOf("a") + crl, crl + pemOf("a")} {
		dir := build(t, "mavergreen-trust 1\n", "", "", c)
		s := Load(dir)
		if s.State != Broken || s.BrokenPath != dir+"/bundle-anchors.pem" {
			t.Errorf("%q: state %v path %q", c, s.State, s.BrokenPath)
		}
	}
}

func TestLoadTextBetweenBlocks(t *testing.T) {
	stubParse(t)
	dir := build(t, "mavergreen-trust 1\n", "", "# keychain\n"+pemOf("a")+"some text\n", "Subject: x\n"+pemOf("b"))
	s := Load(dir)
	if s.State != Ready || len(s.Anchors) != 2 || string(s.Anchors[0]) != "a" || string(s.Anchors[1]) != "b" {
		t.Errorf("state %v anchors %q", s.State, s.Anchors)
	}
}

func TestResolve(t *testing.T) {
	root := t.TempDir()
	if _, st, _ := Resolve(filepath.Join(root, "nope"), 501); st != Missing {
		t.Errorf("no root: %v", st)
	}
	// root exists, no system/current
	if _, st, p := Resolve(root, 501); st != Broken || p != root+"/system/current" {
		t.Errorf("no system/current: %v %q", st, p)
	}
	// mk makes <sub>/build-1 and a current that names it the way ca-certs
	// does: relative, a sibling.
	mk := func(sub string) string {
		d := filepath.Join(root, sub, "build-1")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("build-1", filepath.Join(root, sub, "current")); err != nil {
			t.Fatal(err)
		}
		return d
	}
	sys := mk("system")
	if d, st, _ := Resolve(root, 501); st != Ready || d != sys {
		t.Errorf("system: %v %q want %q", st, d, sys)
	}
	usr := mk("uid/501")
	if d, st, _ := Resolve(root, 501); st != Ready || d != usr {
		t.Errorf("uid: %v %q want %q", st, d, usr)
	}
	if d, st, _ := Resolve(root, 502); st != Ready || d != sys {
		t.Errorf("other uid: %v %q", st, d)
	}
}

func TestResolveDanglingUserCurrent(t *testing.T) {
	stubParse(t)
	root := t.TempDir()
	// a good system build must not rescue it
	for _, d := range []string{root + "/system/current", root + "/uid/" + strconv.Itoa(501)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("gone", root+"/uid/501/current"); err != nil {
		t.Fatal(err)
	}
	d, st, _ := Resolve(root, 501)
	if st != Ready || d != root+"/uid/501/gone" {
		t.Fatalf("%v %q", st, d)
	}
	if s := Load(d); s.State != Broken || s.BrokenPath != root+"/uid/501/gone/format" {
		t.Errorf("dangling build: %v %q", s.State, s.BrokenPath)
	}
}

func TestResolveRefusesTargetOutsideItsDirectory(t *testing.T) {
	for _, target := range []string{"/elsewhere/build-1", "../build-1", "..", ".", "build-1/../../x"} {
		root := t.TempDir()
		if err := os.MkdirAll(root+"/system", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, root+"/system/current"); err != nil {
			t.Fatal(err)
		}
		if _, st, p := Resolve(root, 501); st != Broken || p != root+"/system/current" {
			t.Errorf("%q: %v %q", target, st, p)
		}
	}
}

func TestDenied(t *testing.T) {
	stubParse(t)
	raw, tbs := []byte("raw bytes"), []byte("tbs bytes")
	r256, r1, t256 := sha256.Sum256(raw), sha1.Sum(raw), sha256.Sum256(tbs)
	other := []byte("other")
	near := r256
	near[31] ^= 1
	for _, c := range []struct {
		name, format, deny string
		raw, tbs           []byte
		want               bool
	}{
		{"sha256", "1", "sha256 " + hex.EncodeToString(r256[:]) + "\n", raw, nil, true},
		{"sha1", "1", "sha1 " + hex.EncodeToString(r1[:]) + "\n", raw, nil, true},
		{"tbs", "2", "tbs-sha256 " + hex.EncodeToString(t256[:]) + "\n", other, tbs, true},
		{"tbs nil means none", "2", "tbs-sha256 " + hex.EncodeToString(t256[:]) + "\n", other, nil, false},
		{"near miss", "1", "sha256 " + hex.EncodeToString(near[:]) + "\nsha1 " + h40 + "\n", raw, tbs, false},
	} {
		s := Load(build(t, "mavergreen-trust "+c.format+"\n", c.deny, "", ""))
		if s.State != Ready {
			t.Fatalf("%s: %v", c.name, s.State)
		}
		if got := s.Denied(c.raw, c.tbs); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// a format-1 store never matches on tbs: the line is malformed there.
	s := Load(build(t, "mavergreen-trust 1\n", "", "", ""))
	if s.Denied(other, tbs) {
		t.Error("empty store denies")
	}
}

func seq(content []byte, longForm bool) []byte {
	n := len(content)
	if longForm {
		return append([]byte{0x30, 0x81, byte(n)}, content...)
	}
	return append([]byte{0x30, byte(n)}, content...)
}

func TestLiftTBS(t *testing.T) {
	inner := seq([]byte{0x02, 0x01, 0x05, 0x04, 0x01, 'x'}, false)
	innerLong := seq([]byte{0x02, 0x01, 0x05}, true)
	rest := []byte{0x30, 0x00, 0x03, 0x02, 0x00, 0x00}
	for _, c := range []struct {
		name string
		der  []byte
		want []byte
	}{
		{"short", seq(append(append([]byte{}, inner...), rest...), false), inner},
		{"long form inner", seq(append(append([]byte{}, innerLong...), rest...), false), innerLong},
		{"long form outer", seq(append(append([]byte{}, inner...), rest...), true), inner},
		{"trailing byte after outer", append(seq(append(append([]byte{}, inner...), rest...), false), 0), inner},
		{"empty", nil, nil},
		{"garbage", []byte("garbage!"), nil},
		{"outer not sequence", append([]byte{0x31}, seq(inner, false)[1:]...), nil},
		{"first element not sequence", seq([]byte{0x02, 0x01, 0x05}, false), nil},
		{"outer overruns", []byte{0x30, 0x10, 0x30, 0x00}, nil},
		{"inner overruns outer", seq([]byte{0x30, 0x05, 0x00}, false), nil},
		{"indefinite", []byte{0x30, 0x80, 0x30, 0x00, 0x00, 0x00}, nil},
		{"length near MaxInt32", []byte{0x30, 0x84, 0x7f, 0xff, 0xff, 0xfe, 0x30, 0x00}, nil},
		{"inner length near MaxInt32", []byte{0x30, 0x08, 0x30, 0x84, 0x7f, 0xff, 0xff, 0xfe, 0x00, 0x00}, nil},
		{"length 0xffffffff", []byte{0x30, 0x84, 0xff, 0xff, 0xff, 0xff, 0x30, 0x00}, nil},
		{"truncated long length", []byte{0x30, 0x82, 0x01}, nil},
	} {
		got := LiftTBS(c.der)
		if !bytes.Equal(got, c.want) || (c.want == nil) != (got == nil) {
			t.Errorf("%s: got %x want %x", c.name, got, c.want)
		}
	}
	der := seq(append(append([]byte{}, inner...), rest...), false)
	got := LiftTBS(der)
	if &got[0] != &der[2] {
		t.Error("not a subslice")
	}
}

func TestCheckRawAndLeaf(t *testing.T) {
	stubParse(t)
	inner := seq([]byte{0x02, 0x01, 0x05}, false)
	der := seq(append(append([]byte{}, inner...), 0x04, 0x00), false)
	tbs := sha256.Sum256(inner)
	sum := sha256.Sum256(der)

	s := Load(build(t, "mavergreen-trust 2\n", "tbs-sha256 "+hex.EncodeToString(tbs[:])+"\n", "", ""))
	if err := s.CheckRaw(der); !errors.Is(err, ErrDenied) {
		t.Errorf("CheckRaw tbs: %v", err)
	}
	var e *Error
	if err := s.CheckRaw(der); !errors.As(err, &e) || e.Reason != ErrDenied {
		t.Errorf("not *Error: %v", err)
	} else if !strings.HasPrefix(err.Error(), "x509: ") {
		t.Errorf("message %q", err)
	}
	if err := (&Store{State: Broken}).CheckRaw(der); err != nil {
		t.Errorf("CheckRaw on broken store: %v", err)
	}
	if err := s.CheckRaw([]byte("other")); err != nil {
		t.Errorf("CheckRaw clean: %v", err)
	}
	s = Load(build(t, "mavergreen-trust 1\n", "sha256 "+hex.EncodeToString(sum[:])+"\n", "", ""))
	if err := s.CheckLeaf(der, nil); !errors.Is(err, ErrDenied) {
		t.Errorf("CheckLeaf denied: %v", err)
	}
	if err := s.CheckLeaf([]byte("x"), nil); err != nil {
		t.Errorf("CheckLeaf clean: %v", err)
	}
	b := &Store{State: Broken, BrokenPath: "/p/deny"}
	err := b.CheckLeaf(der, nil)
	if !errors.Is(err, ErrStoreBroken) || !errors.As(err, &e) || e.Path != "/p/deny" {
		t.Errorf("CheckLeaf broken: %v", err)
	}
	wrapped := &Error{Reason: ErrDenied, Err: os.ErrNotExist}
	if !errors.Is(wrapped, ErrDenied) || !errors.Is(wrapped, os.ErrNotExist) {
		t.Error("Unwrap does not expose both")
	}
}

func TestReportAndMemo(t *testing.T) {
	var buf bytes.Buffer
	old := Stderr
	Stderr = &buf
	defer func() { Stderr = old }()
	Report(&Store{State: Broken, BrokenPath: "/x/deny", reason: "malformed line 2"})
	Report(&Store{State: Missing})
	Report(&Store{State: Ready})
	want := "crypto/x509: ca-certs trust store is broken, trusting nothing: /x/deny: malformed line 2\n" +
		"crypto/x509: ca-certs is not installed (no /usr/local/mavergreen/ca-certs/var/trust); using the system verifier\n"
	if buf.String() != want {
		t.Errorf("got %q", buf.String())
	}
	s := &Store{}
	n := 0
	for i := 0; i < 3; i++ {
		s.Memo(func() any { n++; return n })
	}
	if n != 1 || s.Memo(nil) != 1 {
		t.Errorf("memo ran %d times", n)
	}
	if runtime.GOOS != "darwin" {
		if s := Current(); s != Current() || s.State != Missing {
			t.Errorf("other systems: %p %v", s, s.State)
		}
	}
	cur := &Store{State: Ready}
	restore := SetForTest(cur)
	if Current() != cur {
		t.Error("SetForTest")
	}
	restore()
}

func TestHostDeny(t *testing.T) {
	stubParse(t)
	raw, tbs := []byte("raw"), []byte("tbs")
	a, b, c := sha1.Sum(raw), sha256.Sum256(raw), sha256.Sum256(tbs)
	for _, row := range []string{"sha1 " + hex.EncodeToString(a[:]), "sha256 " + hex.EncodeToString(b[:]), "tbs-sha256 " + hex.EncodeToString(c[:])} {
		load := func(lines string) *Store {
			s := Load(build(t, "mavergreen-trust 3\n", lines, "", ""))
			if s.State != Ready {
				t.Fatal(lines)
			}
			return s
		}
		lines := "host k._-1 " + row + "\nhost " + strings.Repeat("a", 253) + " " + row
		s := load(lines)
		for _, host := range []string{"", "K._-1.", "k._-1", strings.Repeat("A", 253)} {
			if !s.DeniedForHost(raw, tbs, host) {
				t.Errorf("%q missed %q", lines, host)
			}
		}
		for _, host := range []string{"k._-1..", "sub.k._-1", "K._-1", "other"} {
			if s.DeniedForHost(raw, tbs, host) {
				t.Errorf("%q denied %q", lines, host)
			}
		}
		for _, mixed := range []string{row + "\n" + lines, lines + "\n" + row} {
			if !load(mixed).DeniedForHost(raw, tbs, "other") {
				t.Fatal("lost global denial", mixed)
			}
		}
	}
}

func TestHostDenySyntax(t *testing.T) {
	stubParse(t)
	for _, format := range []string{"1", "2", "3"} {
		for _, prefix := range []string{"host a sha1 ", "host  sha1 ", "host A sha1 ", "host ä sha1 ", "host a. sha1 ", "host a  sha1 ", "host a sha1  ", "host a\tsha1 ", "host a sha256 ", "host a md5 ", "host *.a sha1 ", "host " + strings.Repeat("a", 254) + " sha1 "} {
			s := Load(build(t, "mavergreen-trust "+format, "sha1 "+h40+"\n"+prefix+h40, "", ""))
			want := Broken
			if format == "3" && prefix == "host a sha1 " {
				want = Ready
			}
			if s.State != want {
				t.Errorf("format %s %q: got %v want %v", format, prefix, s.State, want)
			}
		}
	}
}
