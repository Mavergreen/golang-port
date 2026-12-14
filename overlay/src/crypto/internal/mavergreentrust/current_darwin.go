// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

//go:build darwin && !ios

package mavergreentrust

import (
	"os"
	"sync"
)

var trustRootForTest string // test seam; empty means TrustRoot

func newCurrent() func() *Store {
	return sync.OnceValue(func() *Store {
		root := TrustRoot
		if trustRootForTest != "" {
			root = trustRootForTest
		}
		dir, state, path, reason := resolve(root, os.Getuid())
		var s *Store
		switch state {
		case Ready:
			s = Load(dir)
		case Broken:
			s = broken(path, reason)
		default:
			s = &Store{State: Missing}
		}
		Report(s)
		return s
	})
}

var current = newCurrent()
