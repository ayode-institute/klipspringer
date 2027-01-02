// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultShellLimitsPathUsesHomeAndRuntimeOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(shellLimitsPathEnvironment, "")
	if got, want := defaultShellLimitsPath(), filepath.Join(home, ".config", "server-limits.json"); got != want {
		t.Fatalf("defaultShellLimitsPath() = %q, want %q", got, want)
	}
	override := filepath.Join(t.TempDir(), "custom-limits.json")
	t.Setenv(shellLimitsPathEnvironment, override)
	if got := defaultShellLimitsPath(); got != override {
		t.Fatalf("override path = %q, want %q", got, override)
	}
}

func TestLoadShellPolicyAbsentFileMeansNoBlockedPrograms(t *testing.T) {
	for _, path := range []string{"", filepath.Join(t.TempDir(), "missing.json")} {
		policy, err := loadShellPolicy(path)
		if err != nil {
			t.Fatalf("absent policy %q returned error: %v", path, err)
		}
		if len(policy.BlockedPrograms) != 0 || policy.Message != "" {
			t.Fatalf("absent policy %q = %+v, want empty", path, policy)
		}
		value, err := policy.environmentValue()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(value, `"blockedPrograms":null`) {
			t.Fatalf("encoded empty policy used null: %s", value)
		}
	}
}

func TestLoadShellPolicyReadsConfiguredPrograms(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(shellLimitsPathEnvironment, "")
	configDir := filepath.Join(home, ".config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{
	  "version": 1,
	  "shell": {
	    "blockedPrograms": ["go", "govulncheck"],
	    "message": "Direct Go toolchain commands are blocked; use ops-console MCP run_go_check so checks share the build:global build slot."
	  }
	}`
	if err := os.WriteFile(filepath.Join(configDir, "server-limits.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	policy, err := loadShellPolicy(defaultShellLimitsPath())
	if err != nil {
		t.Fatal(err)
	}
	if len(policy.BlockedPrograms) != 2 || policy.BlockedPrograms[0] != "go" || policy.BlockedPrograms[1] != "govulncheck" {
		t.Fatalf("blocked programs = %v", policy.BlockedPrograms)
	}
	if !strings.Contains(policy.Message, "ops-console MCP run_go_check") {
		t.Fatalf("message = %q", policy.Message)
	}
}

func TestLoadShellPolicyAcceptsSharedServerLimitsDocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server-limits.json")
	body := `{
	  "version": 1,
	  "host": {"cgroup": {"memoryHigh": "40G", "memoryMax": "48G", "memorySwapMax": "8G"}, "minAvailableMemory": "12G"},
	  "step": {"cgroup": {"memoryHigh": "5G", "memoryMax": "7G"}, "builder": {"memoryHigh": "8G", "memoryMax": "12G"}},
	  "workloadCGroups": {
	    "default": {"memoryHigh": "5G", "memoryMax": "7G", "memorySwapMax": "1G", "cpuQuotaPercent": 400, "tasksMax": 512},
	    "builder": {"memoryHigh": "8G", "memoryMax": "12G", "memorySwapMax": "2G", "cpuQuotaPercent": 400, "tasksMax": 512}
	  },
	  "goCheck": {"gomaxprocs": 4, "packageParallelism": 4},
	  "shell": {"blockedPrograms": ["go", "govulncheck"], "message": "use run_go_check"},
	  "concurrency": {"maxActiveRoutes": 8, "maxHeavySteps": 4}
	}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	policy, err := loadShellPolicy(path)
	if err != nil {
		t.Fatalf("shared server-limits document refused: %v", err)
	}
	if len(policy.BlockedPrograms) != 2 || policy.Message != "use run_go_check" {
		t.Fatalf("policy = %+v", policy)
	}
}

func TestLoadShellPolicyRefusesMalformed(t *testing.T) {
	malformed := map[string]string{
		"invalid json":          `{`,
		"empty document":        ``,
		"trailing content":      `{"version":1}{"version":1}`,
		"unknown field":         `{"version":1,"other":true}`,
		"missing version":       `{"shell":{"blockedPrograms":["go"]}}`,
		"unsupported version":   `{"version":2,"shell":{"blockedPrograms":["go"]}}`,
		"shell wrong type":      `{"version":1,"shell":[]}`,
		"programs wrong type":   `{"version":1,"shell":{"blockedPrograms":"go"}}`,
		"program wrong element": `{"version":1,"shell":{"blockedPrograms":[1]}}`,
		"empty program":         `{"version":1,"shell":{"blockedPrograms":[""]}}`,
		"path separator":        `{"version":1,"shell":{"blockedPrograms":["/usr/bin/go"]}}`,
		"backslash separator":   `{"version":1,"shell":{"blockedPrograms":["bin\\go"]}}`,
		"whitespace in program": `{"version":1,"shell":{"blockedPrograms":["go build"]}}`,
		"dot program":           `{"version":1,"shell":{"blockedPrograms":[".."]}}`,
		"duplicate program":     `{"version":1,"shell":{"blockedPrograms":["go","go"]}}`,
		"message wrong type":    `{"version":1,"shell":{"message":42}}`,
		"unknown shell field":   `{"version":1,"shell":{"blockedPrograms":["go"],"extra":true}}`,
	}
	for name, body := range malformed {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "server-limits.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadShellPolicy(path); err == nil {
				t.Fatalf("malformed policy %q was accepted", body)
			} else if !strings.Contains(err.Error(), "server-limits") {
				t.Fatalf("malformed policy error lacks context: %v", err)
			}
		})
	}
}

func TestInjectShellPolicyEnvironmentOverridesChildValue(t *testing.T) {
	policy := shellPolicy{
		BlockedPrograms: []string{"go", "govulncheck"},
		Message:         "Direct Go toolchain commands are blocked; use ops-console MCP run_go_check so checks share the build:global build slot.",
	}
	env := map[string]string{shellPolicyEnvironment: "tampered-by-step", "KEEP": "value"}
	entries, err := parseChildEnvironment([]string{"GOFLAGS=replace:-mod=readonly"})
	if err != nil {
		t.Fatal(err)
	}
	if err := applyChildEnvironment(env, entries, nil); err != nil {
		t.Fatal(err)
	}
	if err := injectShellPolicyEnvironment(env, policy); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Version         int      `json:"version"`
		BlockedPrograms []string `json:"blockedPrograms"`
		Message         string   `json:"message"`
	}
	if err := json.Unmarshal([]byte(env[shellPolicyEnvironment]), &decoded); err != nil {
		t.Fatalf("injected policy is not JSON: %v (%q)", err, env[shellPolicyEnvironment])
	}
	if decoded.Version != 1 || len(decoded.BlockedPrograms) != 2 ||
		decoded.BlockedPrograms[0] != "go" || decoded.BlockedPrograms[1] != "govulncheck" ||
		decoded.Message != policy.Message {
		t.Fatalf("injected policy = %+v", decoded)
	}
	if env["KEEP"] != "value" || env["GOFLAGS"] != "-mod=readonly" {
		t.Fatalf("unrelated child environment changed: %v", env)
	}
}

func TestChildEnvironmentRefusesRuntimeOwnedKLIPNames(t *testing.T) {
	for _, raw := range []string{
		"KLIP_SHELL_POLICY=replace:{}",
		"KLIP_SHELL_DENY_PROGRAMS=replace:go",
		"KLIP_ANYTHING=replace:x",
	} {
		if _, err := parseChildEnvironment([]string{raw}); err == nil {
			t.Fatalf("%s was accepted", raw)
		} else if !strings.Contains(err.Error(), "refused") {
			t.Fatalf("%s: unexpected error %v", raw, err)
		}
	}
}
