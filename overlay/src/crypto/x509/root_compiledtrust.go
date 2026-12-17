// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

package x509

import (
	"crypto/internal/mavergreentrust"
	"errors"
	"sync/atomic"
)

// Verify's hooks (line patch 0010) and the darwin system roots (0016 on Go
// 1.27, 0013 on 1.26) serve ca-certs' compiled trust, which
// crypto/internal/mavergreentrust reads.

func init() {
	mavergreentrust.ParseCertificate = func(der []byte) error {
		_, err := ParseCertificate(der)
		return err
	}
}

// compiledTrustBeginVerify runs after Verify's errNotParsed checks and
// returns the store the rest of that verification uses, so one verification
// reads one ca-certs build. A broken store fails every verification, caller
// Roots included. A ready store's anchors are the roots when the caller
// supplies none, which also keeps darwin's systemVerify out of it; a caller
// pool that carries upstream's systemPool marker (SystemCertPool taken while
// ca-certs was missing) becomes its own certificates plus the anchors, so
// Apple's verifier cannot accept what deny refuses. A missing store keeps
// upstream's roots (on darwin, those of the system roots at this moment).
func compiledTrustBeginVerify(c *Certificate, opts *VerifyOptions) (*mavergreentrust.Store, error) {
	s := mavergreentrust.Current()
	switch s.State {
	case mavergreentrust.Broken:
		return s, &mavergreentrust.Error{Reason: mavergreentrust.ErrStoreBroken, Path: s.BrokenPath, Err: UnknownAuthorityError{Cert: c}}
	case mavergreentrust.Ready:
		if opts.Roots == nil {
			opts.Roots = compiledTrustPool(s)
		} else if opts.Roots.systemPool {
			roots := opts.Roots.Clone()
			roots.systemPool = false
			for _, cert := range compiledTrustAnchorsOf(s).certs {
				roots.AddCert(cert)
			}
			opts.Roots = roots
		}
	default:
		compiledTrustMissingRoots(s, opts)
	}
	return s, nil
}

func compiledTrustDenied(s *mavergreentrust.Store, cert *Certificate, host string) bool {
	return s.DeniedForHost(cert.Raw, cert.RawTBSCertificate, host)
}

// compiledTrustFilterDeniedIn drops every chain holding a cert s denies, the
// anchor it reaches included. If that drops them all, the result is denied.
func compiledTrustFilterDeniedIn(s *mavergreentrust.Store, c *Certificate, chains [][]*Certificate, host string) ([][]*Certificate, error) {
	if s.State != mavergreentrust.Ready || len(chains) == 0 {
		return chains, nil
	}
	var kept [][]*Certificate
	for _, chain := range chains {
		denied := false
		for _, cert := range chain {
			if compiledTrustDenied(s, cert, host) {
				denied = true
				break
			}
		}
		if !denied {
			kept = append(kept, chain)
		}
	}
	if len(kept) == 0 {
		return nil, &mavergreentrust.Error{Reason: mavergreentrust.ErrDenied, Err: UnknownAuthorityError{Cert: c}}
	}
	return kept, nil
}

// compiledTrustAfterVerifyIn sees every failure after compiledTrustBeginVerify
// passed. It may only turn a failure into denied, when the deny probe of s
// hits; the denied error wraps the original one.
func compiledTrustAfterVerifyIn(s *mavergreentrust.Store, c *Certificate, opts *VerifyOptions, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, mavergreentrust.ErrDenied) || errors.Is(err, mavergreentrust.ErrStoreBroken) {
		return err
	}
	if compiledTrustDenyProbe(s, c, opts) {
		return &mavergreentrust.Error{Reason: mavergreentrust.ErrDenied, Err: err}
	}
	return err
}

// The hooks a golang-port 2.0.0 line's 0010 calls; each looks up the store
// itself, so a build published mid-verification can mix with the one it
// began on. A line on this port calls the store-passing hooks above.

func compiledTrustBeforeVerify(c *Certificate, opts *VerifyOptions) error {
	_, err := compiledTrustBeginVerify(c, opts)
	return err
}

func compiledTrustFilterDenied(c *Certificate, chains [][]*Certificate) ([][]*Certificate, error) {
	return compiledTrustFilterDeniedIn(mavergreentrust.Current(), c, chains, "")
}

func compiledTrustAfterVerify(c *Certificate, opts *VerifyOptions, err error) error {
	return compiledTrustAfterVerifyIn(mavergreentrust.Current(), c, opts, err)
}

// compiledTrustProbeDepth caps the probe: issuers more than this many steps
// above the leaf are not looked at.
const compiledTrustProbeDepth = 16

// compiledTrustDenyProbe reports whether any cert on any path from c (c
// included) up through opts.Intermediates and opts.Roots is denied. Parents are
// found by name and key id only: no signature, time, name, EKU or constraint
// checks. A cert lies on some path of at most compiledTrustProbeDepth steps
// exactly when its shortest path is that short, so a breadth-first walk that
// visits each cert once gives the answer, and ends on cycles and self-issued
// loops.
func compiledTrustDenyProbe(s *mavergreentrust.Store, c *Certificate, opts *VerifyOptions) bool {
	if s.State != mavergreentrust.Ready {
		return false
	}
	seen := map[string]bool{string(c.Raw): true}
	level := []*Certificate{c}
	for depth := 0; len(level) > 0; depth++ {
		var next []*Certificate
		for _, cert := range level {
			if compiledTrustDenied(s, cert, opts.DNSName) {
				return true
			}
			if depth == compiledTrustProbeDepth {
				continue
			}
			for _, pool := range []*CertPool{opts.Intermediates, opts.Roots} {
				for _, p := range pool.findPotentialParents(cert) {
					if !seen[string(p.cert.Raw)] {
						seen[string(p.cert.Raw)] = true
						next = append(next, p.cert)
					}
				}
			}
		}
		level = next
	}
	return false
}

// compiledTrustRootsStore is the store darwin's system roots were last set
// from by compiledTrustFollowSystemRoots; systemRootsMu guards it. Until the
// first follow, compiledTrustLoadedStore, the store loadSystemRoots last
// served, stands in for it.
var (
	compiledTrustRootsStore  *mavergreentrust.Store
	compiledTrustLoadedStore atomic.Pointer[mavergreentrust.Store]
)

// compiledTrustRootsSource is the store the cached system roots came from.
// The caller holds systemRootsMu.
func compiledTrustRootsSource() *mavergreentrust.Store {
	if compiledTrustRootsStore != nil {
		return compiledTrustRootsStore
	}
	return compiledTrustLoadedStore.Load()
}

type compiledTrustAnchors struct {
	pool  *CertPool
	certs []*Certificate
}

// compiledTrustAnchorsOf is the store's anchors, parsed once per store.
func compiledTrustAnchorsOf(s *mavergreentrust.Store) *compiledTrustAnchors {
	return s.Memo(func() any {
		a := &compiledTrustAnchors{pool: NewCertPool()}
		for _, der := range s.Anchors {
			// Load has already parsed every anchor through ParseCertificate.
			if cert, err := ParseCertificate(der); err == nil {
				a.pool.AddCert(cert)
				a.certs = append(a.certs, cert)
			}
		}
		return a
	}).(*compiledTrustAnchors)
}

// compiledTrustPool is the store's anchors as a CertPool, built once per store.
func compiledTrustPool(s *mavergreentrust.Store) *CertPool {
	return compiledTrustAnchorsOf(s).pool
}
