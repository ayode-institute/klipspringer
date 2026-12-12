// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"strings"
	"testing"
)

// An MCP server must see the child-environment entries the runtime configuration
// declares. It did not: the servers were started with the launcher's own
// os.Environ(), so a tool that resolves a dependency through a configured
// variable could not find it and the step was refused for a dependency the
// configuration had already supplied (#4979, Playwright).
func TestMCPEnvironmentCarriesTheDeclaredChildEnvironment(t *testing.T) {
	env, err := mcpEnvironment([]childEnvironmentEntry{
		{Name: "PLAYWRIGHT_MODULE_PATH", Mode: "replace", Value: "/tools/api-check/node_modules/playwright"},
	}, map[string]string{"home": "/home/operator", "scratchDirectory": "/tmp/step"})
	if err != nil {
		t.Fatalf("mcpEnvironment() error = %v", err)
	}
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PLAYWRIGHT_MODULE_PATH=/tools/api-check/node_modules/playwright") {
		t.Fatalf("declared entry missing from %v", env)
	}
	for _, key := range []string{"OPENCODE_PASSWORD", "MODELROUTER_AUTH_TOKEN", "KLIP_AGENT_TOKEN"} {
		if strings.Contains(joined, key+"=") {
			t.Fatalf("%s reached an MCP server: %v", key, env)
		}
	}
}

// A malformed entry is refused rather than silently dropped: a tool started
// without the variable it needs fails later, in a place that cannot explain it.
func TestMCPEnvironmentRefusesAnInvalidEntry(t *testing.T) {
	_, err := mcpEnvironment([]childEnvironmentEntry{
		{Name: "OPENCODE_PASSWORD", Mode: "replace", Value: "x"},
	}, map[string]string{"home": "/home/operator"})
	if err == nil {
		t.Fatal("a refused variable name was accepted")
	}
}
