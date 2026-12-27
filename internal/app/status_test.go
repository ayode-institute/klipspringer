// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/internal/cli"
)

func writeStatusReady(t *testing.T, gatewayURL, pauseFile, toolsPath string, pid int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ready.json")
	document := map[string]any{
		"url": "http://127.0.0.1:1", "sessionID": "ses_status", "pid": pid,
		"runDir": "/run/status", "model": "blesbok/fixture", "pauseFile": pauseFile,
		"toolsPath": toolsPath,
		"gateway":   map[string]any{"url": gatewayURL, "pid": pid},
		"opencode":  map[string]any{"pid": pid},
	}
	body, _ := json.Marshal(document)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStatusReportsPausedProcessAndAgentStatus(t *testing.T) {
	pid := pauseInstance(t)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentStatusPath || r.Header.Get("Authorization") != "Bearer fixture-agent-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":"paused","verdict":"paused","paused":true,"alive":true,"idleMs":42,"activeRequests":0}`))
	}))
	defer gateway.Close()
	pauseFile := filepath.Join(t.TempDir(), "pause")
	if err := os.WriteFile(pauseFile, []byte("paused\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	toolsPath := filepath.Join(t.TempDir(), "tools.jsonl")
	ready := writeStatusReady(t, gateway.URL, pauseFile, toolsPath, pid)
	err, output := runPauseCommand(t, Status, cli.Args{"ready_file": ready})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var report StatusReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("status json: %v (%s)", err, output)
	}
	if report.ReadyFile != ready || report.PID != pid || report.SessionID != "ses_status" || !report.Alive || !report.Paused {
		t.Fatalf("report = %+v", report)
	}
	if report.PauseState != "effective" || len(report.PausePendingOn) != 0 {
		t.Fatalf("pause classification = %q %v", report.PauseState, report.PausePendingOn)
	}
	if report.RunDir != "/run/status" || report.Model != "blesbok/fixture" {
		t.Fatalf("identity = %+v", report)
	}
	for _, name := range []string{"klipspringer", "gateway", "opencode"} {
		if process, ok := report.Processes[name]; !ok || process.PID != pid || !process.Alive {
			t.Fatalf("process %s = %+v", name, report.Processes[name])
		}
	}
	agent, ok := report.Agent.(map[string]any)
	if !ok || agent["verdict"] != "paused" || agent["paused"] != true || report.AgentError != "" {
		t.Fatalf("agent = %#v error=%q", report.Agent, report.AgentError)
	}
}

func TestStatusReportsAnUnreachableGatewayWithoutFailing(t *testing.T) {
	pid := pauseInstance(t)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer gateway.Close()
	ready := writeStatusReady(t, gateway.URL, "", "", pid)
	err, output := runPauseCommand(t, Status, cli.Args{"ready_file": ready})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var report StatusReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatal(err)
	}
	if !report.Alive || report.Paused || report.Agent != nil || report.AgentError == "" {
		t.Fatalf("report = %+v", report)
	}
	if !strings.Contains(report.AgentError, "503") {
		t.Fatalf("agent error = %q", report.AgentError)
	}
}

func TestStatusRefusesAMissingReadyFile(t *testing.T) {
	err := Status(context.Background(), cli.Args{"ready_file": filepath.Join(t.TempDir(), "missing.json")})
	if err == nil {
		t.Fatal("status accepted a missing ready file")
	}
}

func TestStatusCommandParsing(t *testing.T) {
	parsed, err := cli.Parse([]string{"status", "--ready-file", "/tmp/ready.json"}, "/")
	if err != nil || parsed.String("command") != "status" || parsed.String("ready_file") != "/tmp/ready.json" {
		t.Fatalf("status parsed = %+v err=%v", parsed, err)
	}
}

func TestStatusClassifiesPendingPauseOnModelAndTool(t *testing.T) {
	pid := pauseInstance(t)
	active := 1
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"state": "paused", "verdict": "paused", "paused": true, "alive": true, "activeRequests": active,
		})
	}))
	defer gateway.Close()
	pauseFile := filepath.Join(t.TempDir(), "pause")
	if err := os.WriteFile(pauseFile, []byte("paused\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	toolsPath := filepath.Join(t.TempDir(), "tools.jsonl")
	ready := writeStatusReady(t, gateway.URL, pauseFile, toolsPath, pid)
	status := func() StatusReport {
		t.Helper()
		err, output := runPauseCommand(t, Status, cli.Args{"ready_file": ready})
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		var report StatusReport
		if err := json.Unmarshal([]byte(output), &report); err != nil {
			t.Fatal(err)
		}
		return report
	}
	if report := status(); report.PauseState != "pending" || len(report.PausePendingOn) != 1 || report.PausePendingOn[0] != "modelRequest" {
		t.Fatalf("model-pending report = %+v", report)
	}
	active = 0
	if err := os.WriteFile(toolsPath, []byte(`{"instance":"status","callId":"c1","tool":"shell","phase":"start","ts":"2026-12-27T01:00:00Z"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if report := status(); report.PauseState != "pending" || len(report.PausePendingOn) != 1 || report.PausePendingOn[0] != "tool" ||
		len(report.ActiveToolCalls) != 1 || report.ActiveToolCalls[0].CallID != "c1" || report.ActiveToolCalls[0].Tool != "shell" {
		t.Fatalf("tool-pending report = %+v", report)
	}
	if err := os.WriteFile(toolsPath, []byte(`{"instance":"status","callId":"c1","tool":"shell","phase":"start","ts":"2026-12-27T01:00:00Z"}`+"\n"+
		`{"instance":"status","callId":"c1","tool":"shell","phase":"end","ts":"2026-12-27T01:00:01Z"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if report := status(); report.PauseState != "effective" || len(report.PausePendingOn) != 0 || len(report.ActiveToolCalls) != 0 {
		t.Fatalf("effective report = %+v", report)
	}
}

func TestStatusPauseIsUnknownWithoutComponentObservations(t *testing.T) {
	pid := pauseInstance(t)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":"paused","verdict":"paused","paused":true,"alive":true}`))
	}))
	defer gateway.Close()
	pauseFile := filepath.Join(t.TempDir(), "pause")
	if err := os.WriteFile(pauseFile, []byte("paused\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ready := writeStatusReady(t, gateway.URL, pauseFile, "", pid)
	err, output := runPauseCommand(t, Status, cli.Args{"ready_file": ready})
	if err != nil {
		t.Fatal(err)
	}
	var report StatusReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatal(err)
	}
	if report.PauseState != "unknown" {
		t.Fatalf("pause state = %q, want unknown", report.PauseState)
	}
}

func TestStatusReportsSassabyControlState(t *testing.T) {
	pid := pauseInstance(t)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":"paused","verdict":"paused","paused":true,"alive":true,"activeRequests":0}`))
	}))
	defer gateway.Close()
	root := t.TempDir()
	leaf := filepath.Join(root, "leaf")
	if err := os.MkdirAll(leaf, 0o700); err != nil {
		t.Fatal(err)
	}
	auditPath := filepath.Join(root, "control-events.jsonl")
	if err := os.WriteFile(filepath.Join(leaf, "@control"), []byte(`{"v":1,"ts":"2026-12-27T02:00:00Z","issue":"owner/project#1","run":"host/run","host":"host","step":"planned-1","instance":"status","agent":"agent","event":"pause-effective","state":"pause-effective","pendingOn":["tool"]}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "ready.json")
	document := map[string]any{
		"url": "http://127.0.0.1:1", "sessionID": "ses_status", "pid": pid,
		"runDir": "/run/status", "pauseFile": "", "toolsPath": filepath.Join(root, "tools.jsonl"),
		"gateway":  map[string]any{"url": gateway.URL, "pid": pid},
		"opencode": map[string]any{"pid": pid},
		"control": map[string]any{
			"issue": "owner/project#1", "run": "host/run", "host": "host", "step": "planned-1",
			"instance": "status", "agent": "agent", "leaf": leaf, "auditPath": auditPath,
		},
	}
	body, _ := json.Marshal(document)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	err, output := runPauseCommand(t, Status, cli.Args{"ready_file": path})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var report StatusReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatal(err)
	}
	if report.ControlState != "pause-effective" || len(report.ControlPendingOn) != 1 || report.ControlPendingOn[0] != "tool" || report.ControlAuditPath != auditPath {
		t.Fatalf("control report = %+v", report)
	}
}
