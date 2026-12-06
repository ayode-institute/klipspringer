// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package collector

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/ayode-institute/klipspringer/internal/redact"
)

// redactingSink is the collector's real contract in miniature: the store redacts
// before it persists, and a payload it cannot redact is an error the collector must
// never treat as success.
type redactingSink struct {
	fakeSink
	redactor *redact.Redactor
}

func (s *redactingSink) Emit(kind string, data any, id string) (int64, error) {
	clean, err := s.redactor.Clean(data)
	if err != nil {
		return 0, err
	}
	return s.fakeSink.Emit(kind, clean, id)
}

// blesbokManifestLine is one real record's shape, taken from the gateway journal of
// run 20261206T020552Z-d78d0331d2612d23, step plan-reviewed-4
// (raw/…/040400s931052Z-3244418-agent-plan-reviewer/journal/s000000000000.jsonl).
// Trimmed to the fields that matter here; the numbers are the point, because they
// are what the collector's decoder used to turn into float64.
const blesbokManifestLine = `{"data":{"application":"klipspringer","bootId":"2a14952e-8947-46e5-bb70-3fe1cef5fe6b","hostId":"29ff6ebc3d4c178a7e140f78a7d411c7a806b17db82f80cedd3caf498a84188e","pid":3244418,"rawFormatVersion":3,"registrySchemaVersion":1,"role":"agent-plan-reviewer","ticksSinceBoot":"244885746"},"eventId":"manifest","kind":"manifest","sequence":1,"timestamp":"2026-12-06T04:04:00.958939425Z","version":3}` + "\n"

// The exit criterion of klipspringer#4: one real blesbok record, redacted and
// published, with no "malformed input". Before the decoder was fixed this returned
// 503 and took the capture down, because every record's first number was a float64
// the redactor refuses.
func TestARealBlesbokRecordIsRedactedAndPublished(t *testing.T) {
	sink := &redactingSink{redactor: redact.NewRedactor(nil)}
	c, err := New(context.Background(), sink, "token", "run")
	if err != nil {
		t.Fatal(err)
	}
	base, err := c.Start(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c.Close(ctx)
	})
	if code := postBlesbok(t, base, blesbokBatch(t, blesbokManifestLine, nil), "token"); code != http.StatusAccepted {
		t.Fatalf("a real blesbok record was refused: %d", code)
	}
	if sink.count() != 1 || sink.events[0] != blesbokEventKind {
		t.Fatalf("the record was not published as %s: %v", blesbokEventKind, sink.events)
	}
	data, ok := sink.data[0].(map[string]any)
	if !ok {
		t.Fatalf("stored data = %#v", sink.data[0])
	}
	line, ok := data["line"].(map[string]any)
	if !ok {
		t.Fatalf("the stored line is not a record: %#v", data["line"])
	}
	if _, ok := line["sequence"]; !ok {
		t.Fatalf("the stored line lost its sequence: %#v", line)
	}
}
