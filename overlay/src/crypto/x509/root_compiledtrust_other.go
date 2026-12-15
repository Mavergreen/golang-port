// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

//go:build !darwin || ios

package x509

import "crypto/internal/mavergreentrust"

// compiledTrustPlatformRoots leaves every other system's roots to upstream.
func compiledTrustPlatformRoots() (*CertPool, bool, error) { return nil, false, nil }

// compiledTrustOwnsSystemRoots leaves every other system's fallback to upstream.
func compiledTrustOwnsSystemRoots() bool { return false }

// compiledTrustFollowSystemRoots leaves every other system's cache to upstream.
func compiledTrustFollowSystemRoots() {}

// compiledTrustMissingRoots leaves every other system's roots to upstream.
func compiledTrustMissingRoots(*mavergreentrust.Store, *VerifyOptions) {}
