// Copyright 2026 Mavergreen. All rights reserved.
// Use of this source code is governed by a BSD-style license.

//go:build darwin && !ios

package mavergreentrust

import (
	"bytes"
	"os"
	"strings"
	"sync"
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

func TestCurrentOnceUnderConcurrency(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(root+"/system/current", 0o755) // empty build: broken, naming format
	oldRoot, oldCur, oldErr := trustRootForTest, current, Stderr
	var buf lockedBuf
	trustRootForTest, current, Stderr = root, newCurrent(), &buf
	defer func() { trustRootForTest, current, Stderr = oldRoot, oldCur, oldErr }()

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
	out := buf.b.String()
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "/format: ") {
		t.Errorf("stderr: %q", out)
	}
}
