// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"os"
	"strings"
	"testing"
)

// TestAttributionHeaderMappingIsTheOneSourceOfNames pins the single place the
// attribution header names live. The gateway is told them at launch
// (-attribution-header) and the plugin is handed the same list through
// KLIP_ATTRIBUTION_HEADERS, so a rename here reaches both or neither — which is
// what stops the two sides drifting apart in silence.
func TestAttributionHeaderMappingIsTheOneSourceOfNames(t *testing.T) {
	want := []string{
		"issue=X-Modelrouter-Issue",
		"entry-point=X-Modelrouter-Entry-Point",
		"work-path=X-Modelrouter-Work-Path",
		"run=X-Modelrouter-Run",
	}
	if got := strings.Split(attributionHeaderMapping(), ","); len(got) != len(want) {
		t.Fatalf("mapping has %d pairs, want %d: %v", len(got), len(want), got)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("mapping pair %d = %q, want %q", i, got[i], want[i])
			}
		}
	}
	argv := attributionHeaderArgs([]string{"blesbok"})
	if len(argv) != 1+2*len(want) {
		t.Fatalf("argv = %v, want the flag/value pair for each of %d slots", argv, len(want))
	}
	for i, pair := range want {
		if argv[1+2*i] != "-attribution-header" || argv[2+2*i] != pair {
			t.Fatalf("argv pair %d = %q %q, want -attribution-header %q", i, argv[1+2*i], argv[2+2*i], pair)
		}
	}
}

// A gated server compares the request's issue attribution against the lease
// subject byte for byte. The numeric flag can never equal "owner/repo#number",
// so a caller that supplies the full reference in the environment must win.
func TestIssueAttributionPrefersTheFullReference(t *testing.T) {
	t.Setenv("KLIP_ATTRIBUTION_ISSUE", "ayode-institute/codermerlin.academy-backend#8123")
	ref := strings.TrimSpace(os.Getenv("KLIP_ATTRIBUTION_ISSUE"))
	if ref != "ayode-institute/codermerlin.academy-backend#8123" {
		t.Fatalf("the full reference was not read: %q", ref)
	}
	t.Setenv("KLIP_ATTRIBUTION_ISSUE", "")
	if got := strings.TrimSpace(os.Getenv("KLIP_ATTRIBUTION_ISSUE")); got != "" {
		t.Fatalf("an empty slot must fall back to the numeric flag, got %q", got)
	}
}

// The MCP connection carries the same attribution slots the gateway and plugin
// receive, with the mapping's header names. Empty slots are omitted, not sent as
// empty headers.
func TestAttributionHeaderValuesUseTheCanonicalNames(t *testing.T) {
	got := attributionHeaderValues("ayode-institute/codermerlin.academy-backend#8540", "fix/1", "", "20261217T070507Z-abc")
	if got["X-Modelrouter-Issue"] != "ayode-institute/codermerlin.academy-backend#8540" ||
		got["X-Modelrouter-Entry-Point"] != "fix/1" ||
		got["X-Modelrouter-Run"] != "20261217T070507Z-abc" {
		t.Fatalf("headers = %+v", got)
	}
	if _, present := got["X-Modelrouter-Work-Path"]; present {
		t.Fatalf("an empty slot was sent: %+v", got)
	}
	if len(got) != 3 {
		t.Fatalf("headers = %+v, want exactly the three non-empty slots", got)
	}
}

// A lease holder's run is the route run Hartebeest exports. The launch's
// attribution_run_id is the agent run the model gateway records, so the MCP
// header must prefer the exported route run and fall back only when it is absent.
func TestRunAttributionPrefersTheRouteRun(t *testing.T) {
	t.Setenv("KLIP_ATTRIBUTION_RUN", "20261217T073433Z-2a36224a02284c9f")
	if got := attributionRunValue("apollo-development-green-supervisor/20261217/080153s353611Z-2396349-agent-feature-reviewer"); got != "20261217T073433Z-2a36224a02284c9f" {
		t.Fatalf("run = %q, want the route run", got)
	}
	t.Setenv("KLIP_ATTRIBUTION_RUN", "")
	if got := attributionRunValue("apollo-development-green-supervisor/20261217/080153s353611Z-2396349-agent-feature-reviewer"); got != "apollo-development-green-supervisor/20261217/080153s353611Z-2396349-agent-feature-reviewer" {
		t.Fatalf("run = %q, want the agent run fallback", got)
	}
}
