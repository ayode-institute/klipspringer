// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package journal

import (
	"encoding/json"
	"testing"
)

func TestConfigurationAcceptanceRefusesInvalidDeclaredSizesBeforePublication(t *testing.T) {
	for _, size := range []any{json.Number("-1"), json.Number("0"), json.Number("8388609"), json.Number("1.5"), true, "123"} {
		p := &fakePublisher{}
		s, _ := fixture(t, p)
		_, err := s.Emit("configuration.accepted", map[string]any{"version": json.Number("1"), "path": "configuration.json", "bytes": size, "sha256": sum([]byte("{}"))}, "configuration")
		if err == nil || len(s.events) != 0 || p.calls != 0 {
			t.Fatalf("invalid length accepted or published: %v", size)
		}
	}
}
