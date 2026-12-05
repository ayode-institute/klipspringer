// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package testutil

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func Mount(t *testing.T) (string, func()) {
	t.Helper()
	if os.Getenv("KLIP_FUSE_TEST") != "1" {
		t.Skip("requires disposable real Sassaby mount")
	}
	binary := os.Getenv("SASSABY")
	if !filepath.IsAbs(binary) {
		t.Fatal("absolute Sassaby binary required")
	}
	mount, backing := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, binary, "mount", mount, "--source", backing)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	attached := false
	detach := func() {
		if attached {
			if b, e := exec.Command("fusermount3", "-u", "-z", mount).CombinedOutput(); e != nil {
				t.Fatalf("unmount: %v %s", e, b)
			}
			attached = false
		}
	}
	t.Cleanup(func() {
		detach()
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("mount did not stop")
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var stat syscall.Statfs_t
		if syscall.Statfs(mount, &stat) == nil && stat.Type == 0x65735546 {
			attached = true
			return mount, detach
		}
		select {
		case e := <-done:
			t.Fatalf("mount exited %v %s", e, stderr.String())
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("mount not ready")
	return "", nil
}
