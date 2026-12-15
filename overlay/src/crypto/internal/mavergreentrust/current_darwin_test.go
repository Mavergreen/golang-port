// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

//go:build darwin && !ios

package mavergreentrust

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (l *lockedBuf) lines() int { return strings.Count(l.String(), "\n") }

// tracking points Current at a fresh tracker over root, with stderr captured.
func tracking(t *testing.T, root string) *lockedBuf {
	t.Helper()
	oldRoot, oldCur, oldErr := trustRootForTest, current, Stderr
	buf := &lockedBuf{}
	trustRootForTest, current, Stderr = root, newCurrent(), buf
	t.Cleanup(func() { trustRootForTest, current, Stderr = oldRoot, oldCur, oldErr })
	return buf
}

func mustMkdir(t *testing.T, d string) {
	t.Helper()
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
}

// writeBuild writes <parent>/<name>, a ready format-1 build that denies
// sha256(deny) and anchors one certificate whose DER is anchor.
func writeBuild(t *testing.T, parent, name, deny, anchor string) string {
	t.Helper()
	d := filepath.Join(parent, name)
	mustMkdir(t, d)
	sum := sha256.Sum256([]byte(deny))
	for n, c := range map[string]string{
		"format":               "mavergreen-trust 1\n",
		"deny":                 "sha256 " + hex.EncodeToString(sum[:]) + "\n",
		"keychain-anchors.pem": pemOf(anchor),
		"bundle-anchors.pem":   "",
	} {
		if err := os.WriteFile(filepath.Join(d, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// publish points <parent>/current at name the way ca-certs does: a
// current.tmp symlink renamed over current.
func publish(t *testing.T, parent, name string) {
	t.Helper()
	tmp := filepath.Join(parent, "current.tmp")
	if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(name, tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(parent, "current")); err != nil {
		t.Fatal(err)
	}
}

func anchorsOf(s *Store) string {
	var names []string
	for _, a := range s.Anchors {
		names = append(names, string(a))
	}
	return strings.Join(names, ",")
}

func TestCurrentOnceUnderConcurrency(t *testing.T) {
	root := t.TempDir()
	mustMkdir(t, root+"/system/current") // empty build: broken, naming format
	buf := tracking(t, root)

	var wg sync.WaitGroup
	got := make([]*Store, 50)
	for i := range got {
		wg.Add(1)
		go func() { defer wg.Done(); got[i] = Current() }()
	}
	wg.Wait()
	for _, s := range got {
		if s != got[0] || s.State != Broken {
			t.Fatalf("stores differ or not broken: %v", s)
		}
	}
	out := buf.String()
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "/format: ") {
		t.Errorf("stderr: %q", out)
	}
}

func TestCurrentFollowsPublishedBuild(t *testing.T) {
	stubParse(t)
	root := t.TempDir()
	sys := root + "/system"
	writeBuild(t, sys, "build-1", "one", "anchor-1")
	writeBuild(t, sys, "build-2", "two", "anchor-2")
	publish(t, sys, "build-1")
	buf := tracking(t, root)

	s1 := Current()
	if s1.State != Ready || anchorsOf(s1) != "anchor-1" || !s1.Denied([]byte("one"), nil) || s1.Denied([]byte("two"), nil) {
		t.Fatalf("build-1: %v %q", s1.State, anchorsOf(s1))
	}
	publish(t, sys, "build-2")
	s2 := Current()
	if s2 == s1 || s2.State != Ready || anchorsOf(s2) != "anchor-2" || !s2.Denied([]byte("two"), nil) || s2.Denied([]byte("one"), nil) {
		t.Fatalf("build-2: %v %q", s2.State, anchorsOf(s2))
	}
	if anchorsOf(s1) != "anchor-1" || !s1.Denied([]byte("one"), nil) {
		t.Error("the build-1 store changed under its holder")
	}
	if !strings.HasSuffix(s2.Dir, "/build-2") {
		t.Errorf("Dir %q is not the build", s2.Dir)
	}
	if buf.lines() != 0 {
		t.Errorf("stderr: %q", buf.String())
	}
}

func TestCurrentUnchangedBuildIsNotReread(t *testing.T) {
	stubParse(t)
	root := t.TempDir()
	sys := root + "/system"
	b1 := writeBuild(t, sys, "build-1", "one", "anchor-1")
	publish(t, sys, "build-1")
	tracking(t, root)

	s1 := Current()
	for _, n := range []string{"format", "deny", "keychain-anchors.pem", "bundle-anchors.pem"} {
		if err := os.Remove(filepath.Join(b1, n)); err != nil {
			t.Fatal(err)
		}
	}
	if s2 := Current(); s2 != s1 || s2.State != Ready {
		t.Errorf("unchanged build reloaded: %p %p %v", s1, s2, s2.State)
	}
}

func TestCurrentReportsEachTransitionOnce(t *testing.T) {
	stubParse(t)
	root := t.TempDir()
	sys := root + "/system"
	writeBuild(t, sys, "build-1", "one", "anchor-1")
	writeBuild(t, sys, "build-2", "two", "anchor-2")
	bad := writeBuild(t, sys, "build-bad", "x", "x")
	if err := os.WriteFile(bad+"/deny", []byte("nonsense\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buf := tracking(t, root)

	for i, st := range []struct {
		target string // "" removes current: broken at resolve
		state  State
		lines  int
	}{
		{"build-1", Ready, 0},
		{"build-bad", Broken, 1},
		{"build-2", Ready, 1},
		{"", Broken, 2},
		{"build-1", Ready, 2},
		{"build-bad", Broken, 3},
	} {
		if st.target == "" {
			if err := os.Remove(sys + "/current"); err != nil {
				t.Fatal(err)
			}
		} else {
			publish(t, sys, st.target)
		}
		for range 3 {
			if s := Current(); s.State != st.state {
				t.Fatalf("step %d (%q): state %v", i, st.target, s.State)
			}
		}
		if n := buf.lines(); n != st.lines {
			t.Fatalf("step %d (%q): %d stderr lines, want %d: %q", i, st.target, n, st.lines, buf.String())
		}
	}
	out := buf.String()
	if strings.Count(out, "build-bad/deny: malformed line 1\n") != 2 || strings.Count(out, "system/current: ") != 1 {
		t.Errorf("stderr: %q", out)
	}
}

func TestCurrentMissingReportsOncePerProcess(t *testing.T) {
	stubParse(t)
	root := filepath.Join(t.TempDir(), "trust")
	buf := tracking(t, root)
	for range 3 {
		if s := Current(); s.State != Missing {
			t.Fatalf("state %v", s.State)
		}
	}
	writeBuild(t, root+"/system", "build-1", "one", "anchor-1")
	publish(t, root+"/system", "build-1")
	if s := Current(); s.State != Ready {
		t.Fatalf("after install: %v", s.State)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if s := Current(); s.State != Missing {
		t.Fatalf("after removal: %v", s.State)
	}
	if n := buf.lines(); n != 1 || !strings.Contains(buf.String(), "is not installed") {
		t.Errorf("stderr: %q", buf.String())
	}
}

func TestCurrentPicksUpNewUserBuild(t *testing.T) {
	stubParse(t)
	root := t.TempDir()
	writeBuild(t, root+"/system", "build-1", "one", "system-anchor")
	publish(t, root+"/system", "build-1")
	tracking(t, root)
	if s := Current(); anchorsOf(s) != "system-anchor" {
		t.Fatalf("system: %v %q", s.State, anchorsOf(s))
	}
	user := root + "/uid/" + strconv.Itoa(os.Getuid())
	writeBuild(t, user, "build-1", "one", "user-anchor")
	publish(t, user, "build-1")
	if s := Current(); s.State != Ready || anchorsOf(s) != "user-anchor" {
		t.Fatalf("uid: %v %q", s.State, anchorsOf(s))
	}
}

func TestCurrentNeverTornUnderSwaps(t *testing.T) {
	stubParse(t)
	root := t.TempDir()
	sys := root + "/system"
	writeBuild(t, sys, "build-1", "one", "anchor-1")
	writeBuild(t, sys, "build-2", "two", "anchor-2")
	publish(t, sys, "build-1")
	buf := tracking(t, root)

	var stop atomic.Bool
	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				s := Current()
				a := anchorsOf(s)
				one := a == "anchor-1" && s.Denied([]byte("one"), nil) && !s.Denied([]byte("two"), nil)
				two := a == "anchor-2" && s.Denied([]byte("two"), nil) && !s.Denied([]byte("one"), nil)
				if s.State != Ready || !one && !two {
					errs <- s.Dir + ": " + a
					return
				}
			}
		}()
	}
	for i := range 200 {
		publish(t, sys, "build-"+strconv.Itoa(i%2+1))
	}
	stop.Store(true)
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Errorf("torn or wrong store: %s", e)
	}
	if buf.lines() != 0 {
		t.Errorf("stderr: %q", buf.String())
	}
}

// A broken load is retried at each call: current can name a build before
// it exists, and a build can be repaired in place.
func TestCurrentRetriesBrokenBuild(t *testing.T) {
	stubParse(t)
	root := t.TempDir()
	sys := root + "/system"
	mustMkdir(t, sys)
	publish(t, sys, "build-7")
	buf := tracking(t, root)

	first := Current()
	if first.State != Broken || first.BrokenPath != sys+"/build-7/format" {
		t.Fatalf("not yet there: %v %q", first.State, first.BrokenPath)
	}
	if s := Current(); s != first {
		t.Error("the same broken load gave a new store")
	}
	writeBuild(t, sys, "build-7", "seven", "anchor-7")
	if s := Current(); s.State != Ready || anchorsOf(s) != "anchor-7" {
		t.Fatalf("after build-7 appeared: %v %q", s.State, anchorsOf(s))
	}

	if err := os.WriteFile(sys+"/build-7/deny", []byte("nonsense\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	publish(t, sys, "build-7")
	// same target: the ready store stays until current changes
	if s := Current(); s.State != Ready {
		t.Fatalf("unchanged ready target reloaded: %v", s.State)
	}
	writeBuild(t, sys, "build-8", "eight", "anchor-8")
	if err := os.WriteFile(sys+"/build-8/deny", []byte("nonsense\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	publish(t, sys, "build-8")
	for range 3 {
		if s := Current(); s.State != Broken {
			t.Fatalf("broken build-8: %v", s.State)
		}
	}
	writeBuild(t, sys, "build-8", "eight", "anchor-8")
	if s := Current(); s.State != Ready || anchorsOf(s) != "anchor-8" {
		t.Fatalf("build-8 repaired in place: %v %q", s.State, anchorsOf(s))
	}
	if n := buf.lines(); n != 2 {
		t.Errorf("%d stderr lines, want one per broken spell: %q", n, buf.String())
	}
}
