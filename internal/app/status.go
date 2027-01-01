// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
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

// ActiveToolCall is one tool call that has started but has no closing `end`
// row yet. Phase follows the tool lifecycle (`start` or `input`).
type ActiveToolCall struct {
	CallID string `json:"callId"`
	Tool   string `json:"tool,omitempty"`
	Phase  string `json:"phase"`
	TS     string `json:"ts,omitempty"`
	AgeMs  *int64 `json:"ageMs,omitempty"`
}

// StatusReport is the current state of one Klipspringer instance: its identity,
// process table observations, pause gate and (when reachable) the Blesbok
// gateway's own liveness status.
type StatusReport struct {
	ReadyFile        string                   `json:"readyFile"`
	PID              int                      `json:"pid"`
	SessionID        string                   `json:"sessionID"`
	RunDir           string                   `json:"runDir,omitempty"`
	Model            string                   `json:"model,omitempty"`
	Alive            bool                     `json:"alive"`
	Paused           bool                     `json:"paused"`
	PauseState       string                   `json:"pauseState"`
	PausePendingOn   []string                 `json:"pausePendingOn,omitempty"`
	ControlState     string                   `json:"controlState,omitempty"`
	ControlPendingOn []string                 `json:"controlPendingOn,omitempty"`
	ControlAuditPath string                   `json:"controlAuditPath,omitempty"`
	Processes        map[string]StatusProcess `json:"processes,omitempty"`
	ToolsPath        string                   `json:"toolsPath,omitempty"`
	ToolsError       string                   `json:"toolsError,omitempty"`
	ActiveToolCalls  []ActiveToolCall         `json:"activeToolCalls,omitempty"`
	Agent            any                      `json:"agent,omitempty"`
	AgentError       string                   `json:"agentError,omitempty"`
}

type statusReady struct {
	URL       string           `json:"url"`
	SessionID string           `json:"sessionID"`
	PID       int              `json:"pid"`
	RunDir    string           `json:"runDir"`
	Model     string           `json:"model"`
	PauseFile string           `json:"pauseFile"`
	ToolsPath string           `json:"toolsPath"`
	Control   *controlIdentity `json:"control"`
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
	if ready.ToolsPath != "" && (!filepath.IsAbs(ready.ToolsPath) || filepath.Clean(ready.ToolsPath) != ready.ToolsPath) {
		return "", statusReady{}, fmt.Errorf("%w: ready toolsPath %q must be a clean absolute path", ErrOperation, ready.ToolsPath)
	}
	return readyPath, ready, nil
}

// activeToolCalls reads the append-only tool lifecycle feed and returns the
// calls of this instance that started without a matching end row. A missing
// feed means no tool call has started yet; an unreadable feed is an error the
// status reports instead of silently claiming there is no active tool.
func activeToolCalls(path, instance string) ([]ActiveToolCall, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer file.Close()
	open := map[string]ActiveToolCall{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var row struct {
			Instance string `json:"instance"`
			CallID   string `json:"callId"`
			Tool     string `json:"tool"`
			Phase    string `json:"phase"`
			TS       string `json:"ts"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || strings.TrimSpace(row.CallID) == "" {
			continue
		}
		if instance != "" && row.Instance != "" && row.Instance != instance {
			continue
		}
		switch row.Phase {
		case "end":
			delete(open, row.CallID)
		case "start", "input":
			call := open[row.CallID]
			call.CallID = row.CallID
			if row.Tool != "" {
				call.Tool = row.Tool
			}
			call.Phase = row.Phase
			if row.TS != "" {
				call.TS = row.TS
			}
			open[row.CallID] = call
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	calls := make([]ActiveToolCall, 0, len(open))
	for _, call := range open {
		calls = append(calls, call)
	}
	sort.Slice(calls, func(left, right int) bool { return calls[left].CallID < calls[right].CallID })
	return calls, nil
}

func activeRequestCount(agent any) (int, bool) {
	document, ok := agent.(map[string]any)
	if !ok {
		return 0, false
	}
	value, present := document["activeRequests"]
	if !present {
		return 0, false
	}
	switch number := value.(type) {
	case int:
		return number, true
	case int64:
		return int(number), true
	case float64:
		return int(number), true
	case json.Number:
		parsed, err := strconv.Atoi(number.String())
		if err == nil {
			return parsed, true
		}
	}
	return 0, false
}

// pauseClassification reports whether a requested pause is effective or still
// waiting on an in-flight model request or tool. An unknown component quorum
// yields "unknown" rather than a false claim of effectiveness.
func pauseClassification(paused bool, activeRequests int, requestsKnown bool, activeTools []ActiveToolCall, toolsKnown bool) (string, []string) {
	if !paused {
		return "none", nil
	}
	reasons := []string{}
	if requestsKnown && activeRequests > 0 {
		reasons = append(reasons, "modelRequest")
	}
	if len(activeTools) > 0 {
		reasons = append(reasons, "tool")
	}
	if len(reasons) > 0 {
		return "pending", reasons
	}
	if requestsKnown && toolsKnown {
		return "effective", nil
	}
	return "unknown", nil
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
		Processes: map[string]StatusProcess{}, ToolsPath: ready.ToolsPath,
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
	toolsKnown := false
	if ready.ToolsPath != "" {
		instance := ""
		if ready.RunDir != "" {
			instance = filepath.Base(ready.RunDir)
		}
		calls, toolErr := activeToolCalls(ready.ToolsPath, instance)
		if toolErr != nil {
			report.ToolsError = toolErr.Error()
		} else {
			report.ActiveToolCalls = calls
			toolsKnown = true
		}
	}
	activeRequests, requestsKnown := 0, false
	if strings.TrimSpace(ready.Gateway.URL) != "" && ready.Gateway.PID > 0 {
		token, tokenErr := instanceEnv(ready.Gateway.PID, agentTokenEnvironment)
		if tokenErr != nil {
			report.AgentError = tokenErr.Error()
		} else if value, err := api(ctx, ready.Gateway.URL, agentStatusPath, "Bearer "+token, nil); err != nil {
			report.AgentError = err.Error()
		} else {
			report.Agent = value
			activeRequests, requestsKnown = activeRequestCount(value)
			if status, ok := value.(map[string]any); ok {
				if paused, ok := status["paused"].(bool); ok && paused {
					report.Paused = true
				}
			}
		}
	}
	report.PauseState, report.PausePendingOn = pauseClassification(report.Paused, activeRequests, requestsKnown, report.ActiveToolCalls, toolsKnown)
	if ready.Control != nil && ready.Control.Leaf != "" {
		instance := ready.Control.Instance
		if instance == "" && ready.RunDir != "" {
			instance = filepath.Base(ready.RunDir)
		}
		row, found, controlErr := readLatestControl(ready.Control.Leaf, instance)
		if controlErr != nil {
			return controlErr
		}
		if found && row != nil {
			report.ControlState = row.State
			report.ControlPendingOn = append([]string(nil), row.PendingOn...)
		}
		report.ControlAuditPath = ready.Control.AuditPath
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}
