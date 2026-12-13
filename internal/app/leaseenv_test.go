// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import "testing"

// The lease facts belong to the launch. A step declaration cannot overwrite the
// launcher's store, and the agent sees the id Hartebeest exported so it can run
// `kudu explain` and the protected tools.
func TestInjectLeaseEnvironmentUsesTheLaunchersFacts(t *testing.T) {
	env := map[string]string{"SASSABY_ROOT": "/step/elsewhere", "KEEP": "x"}
	facts := map[string]string{
		"KUDU_LEASE_ID":   "lease-4117-1",
		"SASSABY_ROOT":    "/home/david-ben-yaakov/eland/registry",
		"KUDU_LEASE_GATE": "enforce",
	}
	injectLeaseEnvironment(env, func(name string) string { return facts[name] })
	if env["SASSABY_ROOT"] != facts["SASSABY_ROOT"] {
		t.Fatalf("the step's SASSABY_ROOT won: %q", env["SASSABY_ROOT"])
	}
	if env["KUDU_LEASE_ID"] != "lease-4117-1" || env["KUDU_LEASE_GATE"] != "enforce" {
		t.Fatalf("lease facts were not injected: %+v", env)
	}
	if env["KEEP"] != "x" {
		t.Fatalf("an unrelated child value was lost: %+v", env)
	}
}

// No lease means no id. A delivery that needs one must refuse; the launcher must
// not invent a value for it.
func TestInjectLeaseEnvironmentLeavesUnsetFactsAlone(t *testing.T) {
	env := map[string]string{}
	injectLeaseEnvironment(env, func(string) string { return "" })
	if len(env) != 0 {
		t.Fatalf("unset lease facts were invented: %+v", env)
	}
}
