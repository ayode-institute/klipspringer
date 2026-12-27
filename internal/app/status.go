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

	"github.com/ayode-institute/klipspringer/internal/cli"
)

const agentStatusPath = "/v1/agent/status"

// StatusProcess is one process the ready document names and whether it is
// still alive. Resource figures are omitted when the process cannot be read.
type StatusProcess struct {
	PID      int   `json:"pid"`
	Alive    bool  `json:"alive"`
	RSSBytes int64 `json:"rssBytes,omitempty"`
	CPUTicks int64 `json:"cpuTicks,omitempty"`
}

// StatusReport is the current state of one Klipspringer instance: its identity,
// process table observations, pause gate and (when reachable) the Blesbok
// gateway's own liveness status.
type StatusReport struct {
	ReadyFile  string                   `json:"readyFile"`
	PID        int                      `json:"pid"`
	SessionID  string                   `json:"sessionID"`
	RunDir     string                   `json:"runDir,omitempty"`
	Model      string                   `json:"model,omitempty"`
	Alive      bool                     `json:"alive"`
	Paused     bool                     `json:"paused"`
	Processes  map[string]StatusProcess `json:"processes,omitempty"`
	Agent      any                      `json:"agent,omitempty"`
	AgentError string                   `json:"agentError,omitempty"`
}

type statusReady struct {
	URL       string `json:"url"`
	SessionID string `json:"sessionID"`
	PID       int    `json:"pid"`
	RunDir    string `json:"runDir"`
	Model     string `json:"model"`
	PauseFile string `json:"pauseFile"`
	Gateway   struct {
		URL string `json:"url"`
		PID int    `json:"pid"`
	} `json:"gateway"`
	OpenCode struct {
		PID int `json:"pid"`
	} `json:"opencode"`
}

func readStatusReady(path string) (string, statusReady, error) {
	readyPath, err := filepath.Abs(path)
	if err != nil {
		return "", statusReady{}, ErrOperation
	}
	info, err := os.Lstat(readyPath)
	if err != nil || !info.Mode().IsRegular() {
		return "", statusReady{}, fmt.Errorf("%w: ready file %q is not a regular file", ErrOperation, readyPath)
	}
	body, err := os.ReadFile(readyPath)
	if err != nil {
		return "", statusReady{}, fmt.Errorf("%w: ready file unreadable", ErrOperation)
	}
	var ready statusReady
	if err = json.Unmarshal(body, &ready); err != nil || ready.PID <= 0 || strings.TrimSpace(ready.URL) == "" || strings.TrimSpace(ready.SessionID) == "" {
		return "", statusReady{}, fmt.Errorf("%w: ready file %q carries no url, sessionID and pid", ErrOperation, readyPath)
	}
	if ready.PauseFile != "" && (!filepath.IsAbs(ready.PauseFile) || filepath.Clean(ready.PauseFile) != ready.PauseFile) {
		return "", statusReady{}, fmt.Errorf("%w: ready pauseFile %q must be a clean absolute path", ErrOperation, ready.PauseFile)
	}
	return readyPath, ready, nil
}

// Status reports the current state of the instance its ready file names. It
// never starts or stops anything and never writes to the instance: a dead
// process is reported as alive=false and an unreachable gateway as agentError.
func Status(ctx context.Context, a cli.Args) error {
	readyPath, ready, err := readStatusReady(a.String("ready_file"))
	if err != nil {
		return err
	}
	report := StatusReport{
		ReadyFile: readyPath, PID: ready.PID, SessionID: ready.SessionID,
		RunDir: ready.RunDir, Model: ready.Model,
		Processes: map[string]StatusProcess{},
	}
	addProcess := func(name string, pid int) bool {
		if pid <= 0 {
			return false
		}
		rss, ticks, alive := processStats(pid)
		report.Processes[name] = StatusProcess{PID: pid, Alive: alive, RSSBytes: rss, CPUTicks: ticks}
		return alive
	}
	klipspringerAlive := addProcess("klipspringer", ready.PID)
	gatewayAlive := addProcess("gateway", ready.Gateway.PID)
	opencodeAlive := addProcess("opencode", ready.OpenCode.PID)
	report.Alive = klipspringerAlive && gatewayAlive && opencodeAlive
	report.Paused = ready.PauseFile != "" && pauseGateExists(ready.PauseFile)
	if strings.TrimSpace(ready.Gateway.URL) != "" && ready.Gateway.PID > 0 {
		token, tokenErr := instanceEnv(ready.Gateway.PID, agentTokenEnvironment)
		if tokenErr != nil {
			report.AgentError = tokenErr.Error()
		} else if value, err := api(ctx, ready.Gateway.URL, agentStatusPath, "Bearer "+token, nil); err != nil {
			report.AgentError = err.Error()
		} else {
			report.Agent = value
			if status, ok := value.(map[string]any); ok {
				if paused, ok := status["paused"].(bool); ok && paused {
					report.Paused = true
				}
			}
		}
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}
