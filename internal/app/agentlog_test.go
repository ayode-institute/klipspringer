// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/owned"
)

// The step is part of the agent-log identity and is required at initialization.
// A leaf without one is a launch error, not a silent downgrade: Blesbok refuses
// the same launch before its router exists.
func TestAgentLogRequiresAStepAtInitialization(t *testing.T) {
	if enabled, err := agentLogEnabledFor("", ""); err != nil || enabled {
		t.Fatalf("a run with no leaf enabled the agent log: %v %v", enabled, err)
	}
	for _, step := range []string{"", "   "} {
		enabled, err := agentLogEnabledFor("/state/registry/project/00/00/00/02/project-00000002", step)
		if err == nil || enabled {
			t.Fatalf("a leaf with step %q was accepted: enabled=%v err=%v", step, enabled, err)
		}
	}
	if enabled, err := agentLogEnabledFor("/state/registry/project/00/00/00/02/project-00000002", "planned-1"); err != nil || !enabled {
		t.Fatalf("a complete identity was refused: enabled=%v err=%v", enabled, err)
	}
}

// The gateway is told the leaf and the instance identity, but NOT the pid: the
// pid does not exist yet, and the gateway accepts it only after the agent starts.
func TestAgentLogArgumentsNameTheIdentityWithoutThePid(t *testing.T) {
	args := agentLogArguments("/state/registry/project/00/00/00/02/project-00000002", "instance-7", "step-3", agentTokenEnvironment, "agent-reviewer", false)
	want := []string{
		"-agent-leaf", "/state/registry/project/00/00/00/02/project-00000002",
		"-agent-instance", "instance-7",
		"-agent-step", "step-3",
		"-agent-role", "agent-reviewer",
		"-agent-token-env", agentTokenEnvironment,
	}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("agent-log arguments = %v, want %v", args, want)
	}
	for _, argument := range args {
		if argument == "-agent-pid" {
			t.Fatal("the launch argv carries the pid the gateway cannot know yet")
		}
	}
	observer := agentLogArguments("/leaf", "instance-8", "step-4", agentTokenEnvironment, "agent-supervisor", true)
	if observer[len(observer)-1] != "-agent-observer" {
		t.Fatalf("an observer launch did not carry -agent-observer: %v", observer)
	}
}

// The declaration carries the exact process identity the guardian reported, and
// uses the launcher's control credential rather than the gateway token.
func TestDeclareAgentSendsTheOwnedIdentity(t *testing.T) {
	type seen struct {
		method, path, authorization string
		body                        map[string]any
	}
	captured := make(chan seen, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		var decoded map[string]any
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		_ = decoder.Decode(&decoded)
		captured <- seen{method: r.Method, path: r.URL.Path, authorization: r.Header.Get("Authorization"), body: decoded}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	identity := owned.Identity{PID: 4242, TicksSinceBoot: "257549173", BootID: "boot-fixture"}
	if err := declareAgent(context.Background(), server.URL, "control-token", identity); err != nil {
		t.Fatal(err)
	}
	result := <-captured
	if result.method != http.MethodPost || result.path != agentDeclarationPath {
		t.Fatalf("declaration = %s %s, want POST %s", result.method, result.path, agentDeclarationPath)
	}
	if result.authorization != "Bearer control-token" {
		t.Fatalf("declaration authorization = %q, want the control token", result.authorization)
	}
	if result.body["version"] != json.Number("1") || result.body["pid"] != json.Number("4242") ||
		result.body["start_ticks"] != "257549173" || result.body["boot_id"] != "boot-fixture" {
		t.Fatalf("declaration body = %v, want the owned identity", result.body)
	}
}

// A refused declaration is an error: the gateway is still closed, and the run
// must not proceed to a prompt it cannot serve.
func TestDeclareAgentRefusesAClosedGateway(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "agent identity not declared", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	identity := owned.Identity{PID: 4242, TicksSinceBoot: "257549173", BootID: "boot-fixture"}
	if err := declareAgent(context.Background(), server.URL, "control-token", identity); err == nil {
		t.Fatal("a refused declaration was reported as success")
	}
}
