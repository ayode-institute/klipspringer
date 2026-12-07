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

// Every run serves one issue: a leaf, the canonical issue and a step are
// required at initialization. A leaf without either is a launch error, not a
// silent downgrade: Blesbok refuses the same launch before its router exists.
func TestAgentLogRequiresAnAddress(t *testing.T) {
	if err := agentLogAddress("", "", ""); err == nil {
		t.Fatal("a run with no leaf was accepted")
	}
	if err := agentLogAddress("/state/registry/project/00/00/00/02/project-00000002", "", "planned-1"); err == nil {
		t.Fatal("a run with no canonical issue was accepted")
	}
	for _, issueRef := range []string{"project#2", "owner/project", "owner/project#0", "owner/project#2x"} {
		if err := agentLogAddress("/state/registry/project/00/00/00/02/project-00000002", issueRef, "planned-1"); err == nil {
			t.Fatalf("an issue ref %q was accepted", issueRef)
		}
	}
	for _, step := range []string{"", "   "} {
		if err := agentLogAddress("/state/registry/project/00/00/00/02/project-00000002", "owner/project#2", step); err == nil {
			t.Fatalf("a leaf with step %q was accepted", step)
		}
	}
	if err := agentLogAddress("/state/registry/project/00/00/00/02/project-00000002", "owner/project#2", "planned-1"); err != nil {
		t.Fatalf("a complete address was refused: %v", err)
	}
}

// The gateway is told the leaf and the instance identity, but NOT the pid: the
// pid does not exist yet, and the gateway accepts it only after the agent starts.
func TestAgentLogArgumentsNameTheIdentityWithoutThePid(t *testing.T) {
	args := agentLogArguments("/state/registry/project/00/00/00/02/project-00000002", "owner/project#2", "/state/step/ready.json", "instance-7", "step-3", agentTokenEnvironment, "agent-reviewer", false)
	want := []string{
		"-agent-leaf", "/state/registry/project/00/00/00/02/project-00000002",
		"-agent-issue-ref", "owner/project#2",
		"-agent-instance", "instance-7",
		"-agent-step", "step-3",
		"-agent-role", "agent-reviewer",
		"-agent-token-env", agentTokenEnvironment,
		"-agent-ready-file", "/state/step/ready.json",
	}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("agent-log arguments = %v, want %v", args, want)
	}
	for _, argument := range args {
		if argument == "-agent-pid" {
			t.Fatal("the launch argv carries the pid the gateway cannot know yet")
		}
	}
	observer := agentLogArguments("/leaf", "owner/project#2", "", "instance-8", "step-4", agentTokenEnvironment, "agent-supervisor", true)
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
