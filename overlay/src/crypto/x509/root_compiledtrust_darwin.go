// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

//go:build darwin && !ios

package x509

import "crypto/internal/mavergreentrust"

// compiledTrustPlatformRoots serves darwin's system roots (loadSystemRoots'
// hook): a ready store's anchors; a broken store's error; and when ca-certs is
// missing, upstream's systemPool marker, so Apple's verifier runs.
func compiledTrustPlatformRoots() (*CertPool, bool, error) {
	return compiledTrustRootsFor(mavergreentrust.Current())
}

func compiledTrustRootsFor(s *mavergreentrust.Store) (*CertPool, bool, error) {
	switch s.State {
	case mavergreentrust.Ready:
		return compiledTrustPool(s), true, nil
	case mavergreentrust.Broken:
		return nil, true, &mavergreentrust.Error{Reason: mavergreentrust.ErrStoreBroken, Path: s.BrokenPath}
	default:
		return &CertPool{systemPool: true}, true, nil
	}
}

// compiledTrustOwnsSystemRoots reports whether the store, not a program's
// SetFallbackRoots pool, decides darwin's system roots (the fallback hooks in
// initSystemRoots and SetFallbackRoots): a ready or broken store does, even
// with GODEBUG=x509usefallbackroots=1; a missing one leaves upstream's fallback.
func compiledTrustOwnsSystemRoots() bool {
	return mavergreentrust.Current().State != mavergreentrust.Missing
}

// compiledTrustFollowSystemRoots runs each time systemRootsPool is asked for
// the system roots, after they first load: when ca-certs has moved to another
// build, the cached roots become that build's. A missing store leaves
// upstream's cache, fallback included, unless the roots came from a store.
func compiledTrustFollowSystemRoots() {
	compiledTrustFollowSystemRootsTo(mavergreentrust.Current())
}

func compiledTrustFollowSystemRootsTo(s *mavergreentrust.Store) {
	systemRootsMu.RLock()
	last := compiledTrustRootsStore
	systemRootsMu.RUnlock()
	if last == s {
		return
	}
	systemRootsMu.Lock()
	defer systemRootsMu.Unlock()
	last = compiledTrustRootsStore
	if last == s {
		return
	}
	compiledTrustRootsStore = s
	// Missing never leaves the cache empty (loadSystemRoots returns the
	// marker), so an empty one came from a broken store.
	if s.State == mavergreentrust.Missing && (last == nil || last.State == mavergreentrust.Missing) && systemRoots != nil {
		return
	}
	systemRoots, _, systemRootsErr = compiledTrustRootsFor(s)
}

// compiledTrustMissingRoots gives a verification that begins with ca-certs
// missing, and no caller Roots, the system roots as they are for s: upstream's
// marker (Apple's verifier) or its fallback pool. Verify then never reads the
// cache again, so ca-certs appearing mid-verification cannot hand it the new
// build's anchors without that build's deny.
func compiledTrustMissingRoots(s *mavergreentrust.Store, opts *VerifyOptions) {
	if opts.Roots != nil {
		return
	}
	once.Do(initSystemRoots)
	compiledTrustFollowSystemRootsTo(s)
	systemRootsMu.RLock()
	roots := systemRoots
	systemRootsMu.RUnlock()
	if roots == nil {
		roots = &CertPool{systemPool: true}
	}
	opts.Roots = roots
}
