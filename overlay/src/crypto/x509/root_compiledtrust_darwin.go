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
