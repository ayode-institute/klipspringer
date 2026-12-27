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

func writeStatusReady(t *testing.T, gatewayURL, pauseFile string, pid int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ready.json")
	document := map[string]any{
		"url": "http://127.0.0.1:1", "sessionID": "ses_status", "pid": pid,
		"runDir": "/run/status", "model": "blesbok/fixture", "pauseFile": pauseFile,
		"gateway":  map[string]any{"url": gatewayURL, "pid": pid},
		"opencode": map[string]any{"pid": pid},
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
		_, _ = w.Write([]byte(`{"state":"paused","verdict":"paused","paused":true,"alive":true,"idleMs":42}`))
	}))
	defer gateway.Close()
	pauseFile := filepath.Join(t.TempDir(), "pause")
	if err := os.WriteFile(pauseFile, []byte("paused\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ready := writeStatusReady(t, gateway.URL, pauseFile, pid)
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
	ready := writeStatusReady(t, gateway.URL, "", pid)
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
