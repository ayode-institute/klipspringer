// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package guardian contains a Linux process group after its launcher disappears.
package guardian

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ayode-institute/klipspringer/owned"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

var ErrBoundary = errors.New("guardian parent or private process group refused")

// Run must execute as the leader of a newly allocated group. It deliberately
// kills that group, including itself, after publishing the child's exit record.
// No process group identifier supplied by an external caller is accepted.
func Run(ctx context.Context, parent owned.Identity, argv []string, stdout, stderr, lifecycle io.Writer) error {
	self, err := owned.Current()
	if err != nil || len(argv) == 0 || !parent.Matches() || parent.PID != os.Getppid() {
		return ErrBoundary
	}
	group, err := syscall.Getpgid(0)
	if err != nil || group != self.PID {
		return ErrBoundary
	}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	child := exec.Command(argv[0], argv[1:]...)
	child.Stdout = stdout
	child.Stderr = stderr
	child.Stdin = os.Stdin
	if err = child.Start(); err != nil {
		return fmt.Errorf("start owned child: %w", err)
	}
	childID, err := owned.ReadIdentity(child.Process.Pid)
	if err != nil {
		_ = syscall.Kill(-self.PID, syscall.SIGKILL)
		return err
	}
	// Read identity before Wait can reap a fast-exiting child. The guardian
	// remains alive, pinning its own group identity until final containment.
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	emit := func(kind string, value any) error {
		b, e := json.Marshal(value)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintf(lifecycle, "%s %s\n", kind, b)
		return e
	}
	err = emit("KLIP_PROCESS_STARTED", childID)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	terminating := err != nil
	exited := false
	if !terminating {
	loop:
		for {
			select {
			case <-ctx.Done():
				terminating = true
				break loop
			case <-signals:
				terminating = true
				break loop
			case <-ticker.C:
				if os.Getppid() != parent.PID || !parent.Matches() {
					// Say why the child is about to be killed: a containment that
					// acts silently leaves the parent reading an unexplained exit.
					fmt.Fprintf(stderr, "guardian: terminating child %d: parent pid %d, ppid %d, matches %v\n",
						childID.PID, parent.PID, os.Getppid(), parent.Matches())
					terminating = true
					break loop
				}
			case <-done:
				exited = true
				break loop
			}
		}
	}
	// Validate our own still-live identity before every group signal. Descendants
	// inherit this group even if its original child has already exited.
	kill := func(sig syscall.Signal) error {
		if !self.Matches() {
			return ErrBoundary
		}
		g, e := syscall.Getpgid(0)
		if e != nil || g != self.PID {
			return ErrBoundary
		}
		return syscall.Kill(-self.PID, sig)
	}
	if e := kill(syscall.SIGTERM); e != nil {
		return errors.Join(err, e)
	}
	if !exited {
		timer := time.NewTimer(10 * time.Second)
		select {
		case <-done:
			exited = true
		case <-timer.C:
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
	exitCode := -1
	if exited && child.ProcessState != nil {
		exitCode = child.ProcessState.ExitCode()
	}
	err = errors.Join(err, emit("KLIP_PROCESS_EXIT", map[string]any{"pid": childID.PID, "exitCode": exitCode, "terminationRequested": terminating}))
	// SIGKILL handles grandchildren retaining output pipes and children ignoring
	// SIGTERM. It never names another group, nor depends on a stale child PID.
	return errors.Join(err, kill(syscall.SIGKILL))
}
