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
