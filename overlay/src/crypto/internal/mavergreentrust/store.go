// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

// Package mavergreentrust reads the trust that ca-certs compiles (formats
// 1 through 3) and matches its deny digests on raw bytes. It imports no crypto/x509,
// so crypto/x509 and crypto/tls can both use it.
package mavergreentrust

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// TrustRoot is where ca-certs publishes its compiled trust.
const TrustRoot = "/usr/local/mavergreen/ca-certs/var/trust"

// State says what Resolve and Load found.
type State int

const (
	Missing State = iota // TrustRoot itself does not exist
	Broken               // trust nothing
	Ready
)

// Store is one resolved build of ca-certs' compiled trust. A Store never
// changes once Load returns it.
type Store struct {
	State      State
	Dir        string // the resolved build-N directory it was read from
	Format     int
	BrokenPath string
	Anchors    [][]byte // DER, keychain file first

	reason string
	scoped bool
	sha256 map[[32]byte]scopes
	sha1   map[[20]byte]scopes
	tbs    map[[32]byte]scopes

	memoOnce sync.Once
	memoVal  any
}

var (
	ErrDenied      = errors.New("certificate is denied by ca-certs' compiled trust")
	ErrStoreBroken = errors.New("ca-certs' compiled trust store is broken; trusting nothing")
)

// Error is a verification failure caused by the compiled trust.
type Error struct {
	Reason error
	Path   string
	Err    error
}

func (e *Error) Error() string {
	s := "x509: " + e.Reason.Error()
	if e.Path != "" {
		s += ": " + e.Path
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() []error {
	if e.Err != nil {
		return []error{e.Reason, e.Err}
	}
	return []error{e.Reason}
}

// ParseCertificate is set by crypto/x509's init; Load uses it on anchor blocks.
var ParseCertificate func(der []byte) error

// Stderr receives the one line Report writes.
var Stderr io.Writer = os.Stderr

func reasonOf(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// resolve is Resolve plus the reason a Broken result is broken.
func resolve(trustRoot string, uid int) (dir string, state State, brokenPath, reason string) {
	if _, err := os.Lstat(trustRoot); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", Missing, "", ""
		}
		return "", Broken, trustRoot, reasonOf(err)
	}
	cur := filepath.Join(trustRoot, "uid", strconv.Itoa(uid), "current")
	fi, err := os.Lstat(cur)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return "", Broken, cur, reasonOf(err)
		}
		cur = filepath.Join(trustRoot, "system", "current")
		if fi, err = os.Lstat(cur); err != nil {
			return "", Broken, cur, reasonOf(err)
		}
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		return cur, Ready, "", ""
	}
	// spec: CONSUMER.md rule 1 -- ca-certs points current at a sibling build-N;
	//       one readlink names it, and a target outside current's directory is
	//       not a build ca-certs wrote.
	target, err := os.Readlink(cur)
	if err != nil {
		return "", Broken, cur, reasonOf(err)
	}
	target = filepath.Clean(target)
	if filepath.IsAbs(target) || target == "." || target == ".." || strings.HasPrefix(target, "../") {
		return "", Broken, cur, "points outside " + filepath.Dir(cur) + ": " + target
	}
	return filepath.Join(filepath.Dir(cur), target), Ready, "", ""
}

// Resolve picks uid/<uid>/current if it exists (even dangling), else
// system/current, and reads its link once: the build directory beside it.
// A target that does not exist resolves, and Load finds it broken. Missing
// means trustRoot itself does not exist.
func Resolve(trustRoot string, uid int) (dir string, state State, brokenPath string) {
	dir, state, brokenPath, _ = resolve(trustRoot, uid)
	return
}

func broken(path, reason string) *Store {
	return &Store{State: Broken, BrokenPath: path, reason: reason}
}

// missing is the one Missing store.
var missing = &Store{State: Missing}

// Load reads a resolved build directory: format, deny, keychain-anchors.pem,
// bundle-anchors.pem, stopping at the first broken file. It never prints.
// dir must be the build itself, not current, so one Load reads one build.
// Without ParseCertificate the anchors cannot be checked, so the store is broken.
func Load(dir string) *Store {
	fpath := dir + "/format"
	fb, err := os.ReadFile(fpath)
	if err != nil {
		return broken(fpath, reasonOf(err))
	}
	first, _, _ := bytes.Cut(fb, []byte("\n"))
	s := &Store{Dir: dir}
	switch string(first) {
	case "mavergreen-trust 1":
		s.Format = 1
	case "mavergreen-trust 2":
		s.Format = 2
	case "mavergreen-trust 3":
		s.Format = 3
	default:
		return broken(fpath, "unrecognized format line")
	}

	dpath := dir + "/deny"
	db, err := os.ReadFile(dpath)
	if err != nil {
		return broken(dpath, reasonOf(err))
	}
	s.sha256 = map[[32]byte]scopes{}
	s.sha1 = map[[20]byte]scopes{}
	s.tbs = map[[32]byte]scopes{}
	if err := s.parseDeny(db); err != nil {
		return broken(dpath, err.Error())
	}

	for _, name := range []string{"keychain-anchors.pem", "bundle-anchors.pem"} {
		p := dir + "/" + name
		if ParseCertificate == nil {
			return broken(p, "no certificate parser")
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return broken(p, reasonOf(err))
		}
		ders, err := parseAnchors(b)
		if err != nil {
			return broken(p, err.Error())
		}
		s.Anchors = append(s.Anchors, ders...)
	}
	s.State = Ready
	return s
}

func lowerHex(h string, n int) ([]byte, bool) {
	if len(h) != n {
		return nil, false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return nil, false
		}
	}
	b, err := hex.DecodeString(h)
	return b, err == nil
}

// An empty key applies to every host. An absent peer identity matches
// every scope on this digest, even if the certificate has DNS SANs.
type scopes map[string]bool

func (a scopes) add(host string) scopes {
	if a == nil {
		a = make(scopes)
	}
	a[host] = true
	return a
}

func (a scopes) matches(host string) bool {
	return len(a) != 0 && (host == "" || a[""] || a[host])
}

func validHost(host string) bool {
	if len(host) == 0 || len(host) > 253 || strings.HasSuffix(host, ".") {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func (s *Store) parseRow(line string) bool {
	var host string
	if s.Format == 3 && strings.HasPrefix(line, "host ") {
		host, line, _ = strings.Cut(line[5:], " ")
		if !validHost(host) {
			return false
		}
		s.scoped = true
	}
	alg, h, _ := strings.Cut(line, " ")
	switch alg {
	case "sha1":
		if d, ok := lowerHex(h, 40); ok {
			k := [20]byte(d)
			s.sha1[k] = s.sha1[k].add(host)
			return true
		}
	case "sha256", "tbs-sha256":
		digests := s.sha256
		if alg == "tbs-sha256" {
			if s.Format < 2 {
				return false
			}
			digests = s.tbs
		}
		if d, ok := lowerHex(h, 64); ok {
			k := [32]byte(d)
			digests[k] = digests[k].add(host)
			return true
		}
	}
	return false
}

func (s *Store) parseDeny(b []byte) error {
	lineNo := 0
	for len(b) > 0 {
		var line []byte
		line, b, _ = bytes.Cut(b, []byte("\n"))
		lineNo++
		l := string(line)
		if l == "" || l[0] == '#' {
			continue
		}
		if !s.parseRow(l) {
			return errors.New("malformed line " + strconv.Itoa(lineNo))
		}
	}
	return nil
}

const beginCert = "-----BEGIN CERTIFICATE-----"

// parseAnchors needs ParseCertificate set.
func parseAnchors(b []byte) ([][]byte, error) {
	var ders [][]byte
	rest := b
	for {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		n := strconv.Itoa(len(ders) + 1)
		// spec: CONSUMER.md rule 3 -- the compiler writes only certificate
		//       blocks, so any other block is a file it did not write.
		if blk.Type != "CERTIFICATE" {
			return nil, errors.New("block " + n + " is " + blk.Type + ", not CERTIFICATE")
		}
		if err := ParseCertificate(blk.Bytes); err != nil {
			return nil, errors.New("certificate block " + n + " does not parse: " + err.Error())
		}
		ders = append(ders, blk.Bytes)
	}
	// pem.Decode skips a block it cannot decode (no END line, bad base64).
	// spec: CONSUMER.md rule 3 -- text between blocks is fine, but text that
	//       holds a BEGIN CERTIFICATE line counts as a block, so a file whose
	//       text quotes one reads as broken: fail closed, as for a cut block.
	if bytes.Count(b, []byte(beginCert)) != len(ders) {
		return nil, errors.New("truncated or undecodable certificate block")
	}
	return ders, nil
}

// Denied checks a certificate without a peer identity.
func (s *Store) Denied(raw, tbs []byte) bool {
	return s.DeniedForHost(raw, tbs, "")
}

// DeniedForHost matches the requested identity, folding only ASCII letters
// and ignoring a single final dot.
func (s *Store) DeniedForHost(raw, tbs []byte, host string) bool {
	if s.sha256 == nil {
		return false
	}
	if s.scoped {
		host = strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' {
				return r + ('a' - 'A')
			}
			return r
		}, strings.TrimSuffix(host, "."))
	}
	return s.sha256[sha256.Sum256(raw)].matches(host) ||
		s.sha1[sha1.Sum(raw)].matches(host) ||
		tbs != nil && s.tbs[sha256.Sum256(tbs)].matches(host)
}

// derHeader reads one definite-length DER header (any length form,
// including non-minimal) and returns the header and content lengths.
func derHeader(b []byte) (hdr, n int, ok bool) {
	if len(b) < 2 {
		return 0, 0, false
	}
	l := int(b[1])
	if l < 0x80 {
		return 2, l, true
	}
	k := l & 0x7f
	if k == 0 || k > 4 || len(b) < 2+k {
		return 0, 0, false
	}
	n = 0
	for _, c := range b[2 : 2+k] {
		n = n<<8 | int(c)
	}
	return 2 + k, n, true
}

// LiftTBS returns the first element of der's outer SEQUENCE, as a subslice,
// when that is itself a SEQUENCE: the tbsCertificate as it appears in the
// bytes. It is lenient and validates nothing further; nil if it does not fit.
func LiftTBS(der []byte) []byte {
	if len(der) < 2 || der[0] != 0x30 {
		return nil
	}
	oh, on, ok := derHeader(der)
	if !ok || on < 0 || on > len(der)-oh {
		return nil
	}
	content := der[oh : oh+on]
	if len(content) < 2 || content[0] != 0x30 {
		return nil
	}
	ih, in, ok := derHeader(content)
	if !ok || in < 0 || in > len(content)-ih {
		return nil
	}
	return content[:ih+in]
}

// CheckRaw is for bytes x509 could not parse: ErrDenied if the digests of
// der, or of its lifted tbs, are denied.
func (s *Store) CheckRaw(der []byte) error { return s.CheckRawForHost(der, "") }

func (s *Store) CheckRawForHost(der []byte, host string) error {
	if s.State != Ready {
		return nil
	}
	if s.DeniedForHost(der, LiftTBS(der), host) {
		return &Error{Reason: ErrDenied}
	}
	return nil
}

// CheckLeaf fails a Broken store or a denied leaf.
func (s *Store) CheckLeaf(raw, tbs []byte) error { return s.CheckLeafForHost(raw, tbs, "") }

func (s *Store) CheckLeafForHost(raw, tbs []byte, host string) error {
	if s.State == Broken {
		return &Error{Reason: ErrStoreBroken, Path: s.BrokenPath}
	}
	if s.DeniedForHost(raw, tbs, host) {
		return &Error{Reason: ErrDenied}
	}
	return nil
}

func reportLine(s *Store) string {
	switch s.State {
	case Broken:
		return "crypto/x509: ca-certs trust store is broken, trusting nothing: " + s.BrokenPath + ": " + s.reason + "\n"
	case Missing:
		return "crypto/x509: ca-certs is not installed (no " + TrustRoot + "); using the system verifier\n"
	}
	return ""
}

// Report writes the one stderr line for a Broken or Missing store.
func Report(s *Store) {
	if l := reportLine(s); l != "" {
		io.WriteString(Stderr, l)
	}
}

// Memo computes f once per Store.
func (s *Store) Memo(f func() any) any {
	s.memoOnce.Do(func() { s.memoVal = f() })
	return s.memoVal
}

var override atomic.Pointer[Store]

// Current is the store for ca-certs' current build. On darwin it resolves
// current on every call and reads a build only when current names a new one;
// a store's stderr line is written when the process moves to it.
func Current() *Store {
	if s := override.Load(); s != nil {
		return s
	}
	return current()
}

// SetForTest makes Current return s until restore is called.
func SetForTest(s *Store) (restore func()) {
	old := override.Swap(s)
	return func() { override.Store(old) }
}
