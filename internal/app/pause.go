// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/owned"
)

const (
	agentPausePath  = "/v1/agent/pause"
	agentResumePath = "/v1/agent/resume"
)

// pauseReady is the control surface a running step publishes for pause/resume:
// the supervisor that owns the collector, the Blesbok gateway control endpoint
// and the gate file the OpenCode plugin polls before the next boundary.
type pauseReady struct {
	PID          int    `json:"pid"`
	CollectorURL string `json:"collectorURL"`
	PauseFile    string `json:"pauseFile"`
	Gateway      struct {
		URL string `json:"url"`
		PID int    `json:"pid"`
	} `json:"gateway"`
}

func readPauseReady(path string) (pauseReady, error) {
	readyPath, err := filepath.Abs(path)
	if err != nil {
		return pauseReady{}, ErrOperation
	}
	info, err := os.Lstat(readyPath)
	if err != nil || !info.Mode().IsRegular() {
		return pauseReady{}, fmt.Errorf("%w: ready file %q is not a regular file", ErrOperation, readyPath)
	}
	body, err := os.ReadFile(readyPath)
	if err != nil {
		return pauseReady{}, fmt.Errorf("%w: ready file unreadable", ErrOperation)
	}
	var ready pauseReady
	if err = json.Unmarshal(body, &ready); err != nil || ready.PID <= 0 || strings.TrimSpace(ready.PauseFile) == "" ||
		strings.TrimSpace(ready.Gateway.URL) == "" || ready.Gateway.PID <= 0 {
		return pauseReady{}, fmt.Errorf("%w: ready file carries no pid, pauseFile or gateway control endpoint", ErrOperation)
	}
	if !filepath.IsAbs(ready.PauseFile) || filepath.Clean(ready.PauseFile) != ready.PauseFile {
		return pauseReady{}, fmt.Errorf("%w: ready pauseFile %q must be a clean absolute path", ErrOperation, ready.PauseFile)
	}
	return ready, nil
}

// Pause holds the agent at its next response/tool boundary and records the
// liveness pause on the Blesbok gateway. The gate file is written only after the
// gateway accepts the pause so a failed control call cannot leave the agent
// blocked by a state the observer never saw.
func Pause(ctx context.Context, a cli.Args) error {
	return setPaused(ctx, a, true)
}

// Resume releases the pause gate after the gateway has resumed the liveness
// observer, so a long pause cannot immediately become stalled.
func Resume(ctx context.Context, a cli.Args) error {
	return setPaused(ctx, a, false)
}

func setPaused(ctx context.Context, a cli.Args, paused bool) error {
	ready, err := readPauseReady(a.String("ready_file"))
	if err != nil {
		return err
	}
	action, path, kind := "resume", agentResumePath, "resume"
	if paused {
		action, path, kind = "pause", agentPausePath, "pause"
	}
	token, err := instanceEnv(ready.Gateway.PID, agentTokenEnvironment)
	if err != nil {
		emitIntervention(ctx, ready.PID, ready.CollectorURL, kind+".refused", map[string]any{
			"kind": kind, "outcome": "refused", "reason": err.Error(),
		})
		return fmt.Errorf("%w: %s refused: %v", ErrOperation, action, err)
	}
	if _, err = api(ctx, ready.Gateway.URL, path, "Bearer "+token, map[string]any{}); err != nil {
		emitIntervention(ctx, ready.PID, ready.CollectorURL, kind+".refused", map[string]any{
			"kind": kind, "outcome": "refused", "reason": err.Error(),
		})
		return fmt.Errorf("%w: %s refused: %v", ErrOperation, action, err)
	}
	if paused {
		if err = owned.Atomic(ready.PauseFile, []byte("paused\n")); err != nil {
			// Roll the observer back when the gate cannot be published.
			_, _ = api(ctx, ready.Gateway.URL, agentResumePath, "Bearer "+token, map[string]any{})
			emitIntervention(ctx, ready.PID, ready.CollectorURL, "pause.refused", map[string]any{
				"kind": "pause", "outcome": "refused", "reason": err.Error(),
			})
			return fmt.Errorf("%w: pause gate unwritable: %v", ErrOperation, err)
		}
	} else if err = clearPauseFile(ready.PauseFile); err != nil {
		emitIntervention(ctx, ready.PID, ready.CollectorURL, "resume.refused", map[string]any{
			"kind": "resume", "outcome": "refused", "reason": err.Error(),
		})
		return fmt.Errorf("%w: resume gate removal failed: %v", ErrOperation, err)
	}
	emitIntervention(ctx, ready.PID, ready.CollectorURL, kind+".issued", map[string]any{
		"kind": kind, "outcome": "issued", "pauseFile": ready.PauseFile,
	})
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"paused": paused})
}

// clearPauseFile removes the gate through its exact private parent; a missing
// gate is already the resumed state and is not an error.
func clearPauseFile(path string) error {
	dir, err := owned.OpenDirectory(filepath.Dir(path))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer dir.Close()
	return dir.Remove(filepath.Base(path))
}

// pauseGateExists reports whether the control command has published the gate
// file. The gate is a plain marker file; its presence is the paused state.
func pauseGateExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// activeElapsed is the wall time since started excluding deliberate pauses.
func activeElapsed(now, started time.Time, pausedSince time.Time, pausedTotal time.Duration) time.Duration {
	elapsed := now.Sub(started) - pausedTotal
	if !pausedSince.IsZero() {
		elapsed -= now.Sub(pausedSince)
	}
	if elapsed < 0 {
		return 0
	}
	return elapsed
}
