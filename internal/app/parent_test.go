// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/ayode-institute/klipspringer/owned"
)

func TestWatchLaunchParentCancelsWhenParentDies(t *testing.T) {
	command := exec.Command("sleep", "30")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	})
	parent, err := owned.ReadIdentity(command.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		watchLaunchParent(ctx, cancel, parent, 10*time.Millisecond)
		close(done)
	}()
	select {
	case <-ctx.Done():
		t.Fatal("cancelled while the parent was alive")
	case <-time.After(50 * time.Millisecond):
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = command.Process.Wait()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("run was not cancelled when its parent died")
	}
	<-done
}

// A recycled PID with different start ticks is not the launcher even though the
// PID exists: the watch must cancel rather than let an orphan keep the claim.
func TestWatchLaunchParentRejectsARecycledPidIdentity(t *testing.T) {
	self, err := owned.ReadIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	altered := self
	altered.TicksSinceBoot = "0"
	if altered.TicksSinceBoot == self.TicksSinceBoot {
		altered.TicksSinceBoot = self.TicksSinceBoot + "9"
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		watchLaunchParent(ctx, cancel, altered, 10*time.Millisecond)
		close(done)
	}()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("watch accepted a changed process identity for the same PID")
	}
	<-done
}
