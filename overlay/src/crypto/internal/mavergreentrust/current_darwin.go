// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

//go:build darwin && !ios

package mavergreentrust

import (
	"os"
	"sync"
	"sync/atomic"
)

var trustRootForTest string // test seam; empty means TrustRoot

// resolved is what one resolve call saw: two equal values name the same
// build, or the same reason none could be resolved.
type resolved struct {
	dir   string
	state State
	path  string
	why   string
}

func resolveNow() resolved {
	root := TrustRoot
	if trustRootForTest != "" {
		root = trustRootForTest
	}
	var r resolved
	r.dir, r.state, r.path, r.why = resolve(root, os.Getuid())
	return r
}

type entry struct {
	at resolved
	s  *Store
}

// fresh reports whether e still serves r. A build that loaded broken is read
// again at each call: current can name a build before it exists, and a build
// can be repaired in place.
func (e *entry) fresh(r resolved) bool {
	return e != nil && e.at == r && !(r.state == Ready && e.s.State == Broken)
}

// tracker follows ca-certs' current build. Every call resolves current: an
// Lstat of TrustRoot, of uid/<uid>/current (and of system/current when that
// is absent), and a readlink of current; no file is read. Only a new target
// loads a Store, and a Store, once returned, never changes.
type tracker struct {
	last atomic.Pointer[entry]

	mu         sync.Mutex // serializes loads and reports
	line       string     // the line last written for a broken store
	sawMissing bool
}

func (t *tracker) get() *Store {
	r := resolveNow()
	if e := t.last.Load(); e.fresh(r) {
		return e.s
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// spec: CONSUMER.md rule 1 -- resolve again under the lock, so a caller
	//       that saw an older build never installs it over a newer one.
	r = resolveNow()
	e := t.last.Load()
	if e.fresh(r) {
		return e.s
	}
	r, s := t.load(r)
	if e != nil && e.at == r && s.State == Broken && e.s.State == Broken && reportLine(s) == reportLine(e.s) {
		return e.s
	}
	t.report(s)
	t.last.Store(&entry{at: r, s: s})
	return s
}

// load reads the build r names. If that build fails to load because ca-certs
// published a new one and removed it meanwhile, load reads the new one.
func (t *tracker) load(r resolved) (resolved, *Store) {
	for tries := 0; ; tries++ {
		switch r.state {
		case Broken:
			return r, broken(r.path, r.why)
		case Missing:
			return r, missing
		}
		s := Load(r.dir)
		if s.State == Ready || tries == 2 {
			return r, s
		}
		next := resolveNow()
		if next == r {
			return r, s
		}
		r = next
	}
}

// report writes a broken store's line when it is not the line last written,
// and the missing line once per process.
func (t *tracker) report(s *Store) {
	switch s.State {
	case Broken:
		if l := reportLine(s); l != t.line {
			t.line = l
			Report(s)
		}
		return
	case Missing:
		if !t.sawMissing {
			t.sawMissing = true
			Report(s)
		}
	}
	t.line = ""
}

func newCurrent() func() *Store { return new(tracker).get }

var current = newCurrent()
