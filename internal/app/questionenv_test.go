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

// The callback and arbiter facts belong to the launch, not the step. A step
// declaration must not be able to replace the socket the plugin calls or turn
// off the arbiter's read-only mode.
func TestInjectLauncherEnvironmentUsesTheLaunchersFacts(t *testing.T) {
	env := map[string]string{
		"KLIP_HARTEBEEST_SOCKET": "/step/elsewhere.sock",
		"KLIP_HARTEBEEST_TOKEN":  "step-token",
		"KLIP_ARBITER":           "0",
		"KEEP":                   "x",
	}
	facts := map[string]string{
		"KLIP_HARTEBEEST_SOCKET":   "/var/tmp/eland/hartebeest-question-fixture.sock",
		"KLIP_HARTEBEEST_TOKEN":    "fixture-callback-token",
		"KLIP_QUESTION_TIMEOUT_MS": "330000",
		"KLIP_ARBITER":             "1",
		"KLIP_QUESTION_DISABLED":   "1",
		"KLIP_ARBITER_READ_PATHS":  `["/run","/evidence"]`,
	}
	injectLauncherEnvironment(env, func(name string) string { return facts[name] })
	for name, want := range facts {
		if env[name] != want {
			t.Fatalf("%s = %q, want %q", name, env[name], want)
		}
	}
	if env["KEEP"] != "x" {
		t.Fatalf("an unrelated child value was lost: %+v", env)
	}
}

// No callback means no invented callback. A route that asks without one must
// escalate; it must not be given a socket or token the launcher never set.
func TestInjectLauncherEnvironmentLeavesUnsetFactsAlone(t *testing.T) {
	env := map[string]string{}
	injectLauncherEnvironment(env, func(string) string { return "" })
	if len(env) != 0 {
		t.Fatalf("unset launcher facts were invented: %+v", env)
	}
}

// Keep the passthrough closed. Credentials and unrelated runtime variables must
// not become visible to the agent merely because they are present at launch.
func TestLauncherEnvironmentIsClosed(t *testing.T) {
	want := map[string]bool{
		"KLIP_HARTEBEEST_SOCKET":   true,
		"KLIP_HARTEBEEST_TOKEN":    true,
		"KLIP_QUESTION_TIMEOUT_MS": true,
		"KLIP_ARBITER":             true,
		"KLIP_QUESTION_DISABLED":   true,
		"KLIP_ARBITER_READ_PATHS":  true,
	}
	if len(launcherEnvironment) != len(want) {
		t.Fatalf("launcherEnvironment = %v", launcherEnvironment)
	}
	for _, name := range launcherEnvironment {
		if !want[name] {
			t.Fatalf("unexpected launcher variable %q", name)
		}
	}
	for _, name := range []string{"KLIP_COLLECTOR_TOKEN", "MODELROUTER_AUTH_TOKEN", "OPENAI_API_KEY"} {
		for _, listed := range launcherEnvironment {
			if strings.EqualFold(name, listed) {
				t.Fatalf("credential %q is in the launcher passthrough", name)
			}
		}
	}
}
