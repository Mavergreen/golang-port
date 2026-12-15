// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

//go:build darwin && !ios

package x509

import "crypto/internal/mavergreentrust"

// compiledTrustPlatformRoots serves darwin's system roots (loadSystemRoots'
// hook): a ready store's anchors; a broken store's error; and when ca-certs is
// missing, upstream's systemPool marker, so Apple's verifier runs.
func compiledTrustPlatformRoots() (*CertPool, bool, error) {
	s := mavergreentrust.Current()
	compiledTrustLoadedStore.Store(s)
	return compiledTrustRootsFor(s)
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
//
// spec: PORT.md, invariant 5 -- when this reports true the hooks return
// before upstream's x509usefallbackroots.IncNonDefault: the setting has no
// effect on a ready or broken store, so no non-default behaviour happened and
// none is counted.
func compiledTrustOwnsSystemRoots() bool {
	return mavergreentrust.Current().State != mavergreentrust.Missing
}

// compiledTrustFollowSystemRoots runs each time systemRootsPool is asked for
// the system roots, after they first load: when ca-certs has moved to another
// build, the cached roots become that build's. A missing store leaves
// upstream's cache, fallback included, unless the roots came from a store.
func compiledTrustFollowSystemRoots() {
	s := mavergreentrust.Current()
	systemRootsMu.RLock()
	last := compiledTrustRootsSource()
	systemRootsMu.RUnlock()
	if last == s {
		return
	}
	systemRootsMu.Lock()
	defer systemRootsMu.Unlock()
	// spec: CONSUMER.md rule 1 -- look the store up again under the lock, so
	//       writes to the cache follow the order ca-certs published the builds
	//       in, and a caller that saw an older one never puts it back.
	s = mavergreentrust.Current()
	last = compiledTrustRootsSource()
	if last == s {
		return
	}
	compiledTrustRootsStore = s
	if s.State == mavergreentrust.Missing && (last == nil || last.State == mavergreentrust.Missing) {
		return
	}
	systemRoots, _, systemRootsErr = compiledTrustRootsFor(s)
}

// compiledTrustMissingRoots gives a verification that begins with ca-certs
// missing, and no caller Roots, upstream's system roots: the cached pool
// (the marker, so Apple's verifier runs, or a fallback pool) when it came
// from a missing store, else the marker. It reads the cache in one lock and
// never writes it. Verify then never reads the cache again, so ca-certs
// appearing mid-verification cannot hand it the new build's anchors without
// that build's deny.
func compiledTrustMissingRoots(_ *mavergreentrust.Store, opts *VerifyOptions) {
	if opts.Roots != nil {
		return
	}
	once.Do(initSystemRoots)
	systemRootsMu.RLock()
	var roots *CertPool
	if src := compiledTrustRootsSource(); src == nil || src.State == mavergreentrust.Missing {
		roots = systemRoots
	}
	systemRootsMu.RUnlock()
	if roots == nil {
		roots = &CertPool{systemPool: true}
	}
	opts.Roots = roots
}
