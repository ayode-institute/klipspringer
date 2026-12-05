// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eventkind

import (
	"github.com/ayode-institute/klipspringer/internal/record"
	"strings"
	"testing"
)

func TestKindAdmissionMatchesSharedCaptureContract(t *testing.T) {
	for _, kind := range []string{"event", "plugin.ready", "tool_result-1", "1", strings.Repeat("a", 128), "", "-x", ".x", "x/y", "x:y", "x y", "x\n", "é", strings.Repeat("a", 129)} {
		r := record.Record{SchemaVersion: 1, Owner: "klipspringer", Kind: "capture-event", RecordID: "event-1", EventID: "event-1", StreamID: "run-1", Sequence: 1, Timestamp: "2026-11-29T00:00:00Z", CaptureEvent: &record.CaptureEvent{EventType: kind, Artifact: record.Reference{Version: 1, Owner: "klipspringer", Host: "host-1", Path: "/synthetic/raw.jsonl", Length: 2, SHA256: strings.Repeat("a", 64), MediaType: "application/json", ArtifactVersion: "klipspringer-raw-v3"}, Correlation: record.Correlation{Version: 1, Mode: "unattributed", Reason: "synthetic fixture"}}}
		_, err := record.Encode(r)
		if Valid(kind) != (err == nil) {
			t.Fatalf("kind %q diverges from shared contract: %v", kind, err)
		}
	}
}
