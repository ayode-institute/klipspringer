// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package runstore

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/internal/record"
	"github.com/ayode-institute/klipspringer/journal"
)

func captureFixture(kind string, body string) journal.Projection {
	return journal.Projection{
		Event:     journal.Event{Version: 3, RunID: "run-a", Role: "reviewer", Sequence: 7, EventID: "event-a", Kind: kind, Timestamp: "2026-12-04T00:00:00Z"},
		Reference: journal.Reference{Version: 1, Owner: "klipspringer", Host: "host-a", Path: "/run/journal/s000000000000.jsonl", Offset: 0, Length: 64, SHA256: strings.Repeat("a", 64), MediaType: "application/json", ArtifactVersion: "klipspringer-raw-v3"},
		Body:      []byte(body),
	}
}

func TestCaptureRowCarriesTheDeclaredCorrelation(t *testing.T) {
	expected := record.Correlation{Version: 1, Mode: "review", ReviewID: "review-a", SegmentID: "segment-a", CallerRequestID: "caller-a"}
	wire, err := json.Marshal(map[string]any{"correlation": expected, "callID": "caller-a"})
	if err != nil {
		t.Fatal(err)
	}
	item := captureFixture("model.gateway.request", string(wire))
	row, err := captureRow(item)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := record.Decode(row)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Kind != record.KindCaptureEvent || decoded.StreamID != "run-a" || decoded.Sequence != 7 || decoded.CaptureEvent == nil || decoded.CaptureEvent.Correlation != expected {
		t.Fatalf("capture mapping lost correlation: %+v", decoded)
	}
	if decoded.CaptureEvent.Artifact.Path != item.Reference.Path || decoded.CaptureEvent.Artifact.SHA256 != item.Reference.SHA256 {
		t.Fatal("capture mapping lost the retained artifact")
	}
}

func TestUnrelatedCaptureCannotIntroduceReviewCorrelation(t *testing.T) {
	item := captureFixture("tool.result", `{"correlation":"untrusted arbitrary data"}`)
	row, err := captureRow(item)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := record.Decode(row)
	if err != nil || decoded.CaptureEvent.Correlation.Mode != "unattributed" {
		t.Fatalf("tool body introduced a relation: %+v", decoded.CaptureEvent)
	}
}

func TestCaptureRowRefusesAnInvalidCorrelation(t *testing.T) {
	item := captureFixture("model.http.request", `{"correlation":{"version":2}}`)
	if _, err := captureRow(item); err == nil {
		t.Fatal("unsupported correlation mapped")
	}
}
