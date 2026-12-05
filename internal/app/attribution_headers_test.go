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
