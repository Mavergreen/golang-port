// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

package x509

import (
	"crypto/internal/mavergreentrust"
	"errors"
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

// compiledTrustBeforeVerify runs after Verify's errNotParsed checks. A broken
// store fails every verification, caller Roots included. A ready store's
// anchors are the roots when the caller supplies none, which also keeps
// darwin's systemVerify out of it. A missing store changes nothing.
func compiledTrustBeforeVerify(c *Certificate, opts *VerifyOptions) error {
	s := mavergreentrust.Current()
	switch s.State {
	case mavergreentrust.Broken:
		return &mavergreentrust.Error{Reason: mavergreentrust.ErrStoreBroken, Path: s.BrokenPath, Err: UnknownAuthorityError{Cert: c}}
	case mavergreentrust.Ready:
		if opts.Roots == nil {
			opts.Roots = compiledTrustPool(s)
		}
	}
	return nil
}

func compiledTrustDenied(s *mavergreentrust.Store, cert *Certificate) bool {
	return s.Denied(cert.Raw, cert.RawTBSCertificate)
}

// compiledTrustFilterDenied drops every chain holding a denied cert, the
// anchor it reaches included. If that drops them all, the result is denied.
func compiledTrustFilterDenied(c *Certificate, chains [][]*Certificate) ([][]*Certificate, error) {
	s := mavergreentrust.Current()
	if s.State != mavergreentrust.Ready || len(chains) == 0 {
		return chains, nil
	}
	var kept [][]*Certificate
	for _, chain := range chains {
		denied := false
		for _, cert := range chain {
			if compiledTrustDenied(s, cert) {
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

// compiledTrustAfterVerify sees every failure after compiledTrustBeforeVerify
// passed. It may only turn a failure into denied, when the deny probe hits;
// the denied error wraps the original one.
func compiledTrustAfterVerify(c *Certificate, opts *VerifyOptions, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, mavergreentrust.ErrDenied) || errors.Is(err, mavergreentrust.ErrStoreBroken) {
		return err
	}
	if compiledTrustDenyProbe(c, opts) {
		return &mavergreentrust.Error{Reason: mavergreentrust.ErrDenied, Err: err}
	}
	return err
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
func compiledTrustDenyProbe(c *Certificate, opts *VerifyOptions) bool {
	s := mavergreentrust.Current()
	if s.State != mavergreentrust.Ready {
		return false
	}
	seen := map[string]bool{string(c.Raw): true}
	level := []*Certificate{c}
	for depth := 0; len(level) > 0; depth++ {
		var next []*Certificate
		for _, cert := range level {
			if compiledTrustDenied(s, cert) {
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

// compiledTrustPool is the store's anchors as a CertPool, built once per store.
func compiledTrustPool(s *mavergreentrust.Store) *CertPool {
	return s.Memo(func() any {
		pool := NewCertPool()
		for _, der := range s.Anchors {
			// Load has already parsed every anchor through ParseCertificate.
			if cert, err := ParseCertificate(der); err == nil {
				pool.AddCert(cert)
			}
		}
		return pool
	}).(*CertPool)
}
