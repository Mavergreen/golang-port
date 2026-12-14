// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

//go:build !darwin || ios

package mavergreentrust

// Other systems are inert and silent.
func current() *Store { return &Store{State: Missing} }
