// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package record

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goldenRow is the exact bytes the module-backed implementation published for
// this record, captured before the dependency was removed. It is the whole point
// of this package: every run directory on disk contains rows in this form, and a
// reader that could not reproduce them would strand every existing run.
const goldenRow = `{"captureEvent":{"artifact":{"artifactVersion":"klipspringer-raw-v3","host":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","length":64,"mediaType":"application/json","offset":0,"owner":"klipspringer","path":"/run/journal/s000000000000.jsonl","sha256":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","version":1},"correlation":{"callerRequestId":"caller-a","mode":"review","reviewId":"review-a","segmentId":"segment-a","version":1},"eventType":"model.gateway.request"},"digest":"404853d1857c2d3a3522a25cdba114d1f25a8dca85eaf23481442465848dfffd","eventId":"capture-1","kind":"capture-event","owner":"klipspringer","recordId":"capture-1","schemaVersion":1,"sequence":7,"streamId":"run-golden","timestamp":"2026-12-04T00:00:00Z"}`

func goldenRecord() Record {
	return Record{
		SchemaVersion: 1,
		Owner:         "klipspringer",
		Kind:          "capture-event",
		RecordID:      "capture-1",
		EventID:       "capture-1",
		StreamID:      "run-golden",
		Sequence:      7,
		Timestamp:     "2026-12-04T00:00:00Z",
		CaptureEvent: &CaptureEvent{
			EventType: "model.gateway.request",
			Artifact: Reference{Version: 1, Owner: "klipspringer", Host: strings.Repeat("a", 64), Path: "/run/journal/s000000000000.jsonl",
				Offset: 0, Length: 64, SHA256: strings.Repeat("b", 64), MediaType: "application/json", ArtifactVersion: "klipspringer-raw-v3"},
			Correlation: Correlation{Version: 1, Mode: "review", ReviewID: "review-a", SegmentID: "segment-a", CallerRequestID: "caller-a"},
		},
	}
}

// TestEncodingReproducesEveryPublishedRow is the compatibility gate: it must hold
// byte for byte, digest included, or this package is not a drop-in replacement for
// the rows already on disk.
func TestEncodingReproducesEveryPublishedRow(t *testing.T) {
	wire, err := Encode(goldenRecord())
	if err != nil {
		t.Fatal(err)
	}
	if string(wire) != goldenRow {
		t.Fatalf("encoded row differs from the published form:\n got %s\nwant %s", wire, goldenRow)
	}
	decoded, err := Decode([]byte(goldenRow))
	if err != nil {
		t.Fatalf("a published row no longer decodes: %v", err)
	}
	if decoded.Digest != "404853d1857c2d3a3522a25cdba114d1f25a8dca85eaf23481442465848dfffd" {
		t.Fatalf("digest changed: %s", decoded.Digest)
	}
	forged := decoded
	forged.CaptureEvent.EventType = "changed"
	if err := forged.Validate(); err == nil {
		t.Fatal("digest did not cover the payload")
	}
}

func TestDecodeRefusesAmbiguousOrForeignRows(t *testing.T) {
	for name, mutation := range map[string][]byte{
		"duplicate-key":  bytes.Replace([]byte(goldenRow), []byte(`"kind":"capture-event"`), []byte(`"kind":"capture-event","kind":"capture-event"`), 1),
		"null":           bytes.Replace([]byte(goldenRow), []byte(`"sequence":7`), []byte(`"sequence":null`), 1),
		"non-integer":    bytes.Replace([]byte(goldenRow), []byte(`"sequence":7`), []byte(`"sequence":7.0`), 1),
		"unknown-key":    bytes.Replace([]byte(goldenRow), []byte(`"kind"`), []byte(`"review":{},"kind"`), 1),
		"trailing":       append([]byte(goldenRow), []byte("{}")...),
		"reserved-key":   bytes.Replace([]byte(goldenRow), []byte(`"kind"`), []byte(`"_metadata":1,"kind"`), 1),
		"unpaired-utf16": bytes.Replace([]byte(goldenRow), []byte(`"capture-1"`), []byte(`"\ud800"`), 1),
		"empty":          {},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(mutation); err == nil {
				t.Fatalf("%s accepted", name)
			}
		})
	}
}

func TestOnlyThisRepositorysRowsAreAccepted(t *testing.T) {
	r := goldenRecord()
	r.Owner = "blesbok"
	if _, err := Encode(r); err == nil {
		t.Fatal("a row claimed by another producer was accepted")
	}
	r = goldenRecord()
	r.Kind = "review"
	if _, err := Encode(r); err == nil {
		t.Fatal("a kind this repository does not publish was accepted")
	}
	r = goldenRecord()
	r.CaptureEvent.Artifact.Owner = "blesbok"
	if _, err := Encode(r); err == nil {
		t.Fatal("an artifact claimed by another producer was accepted")
	}
}

func TestEventTypeRuleMatchesTheMountsPathRules(t *testing.T) {
	for _, kind := range []string{"event", "plugin.ready", "tool_result-1", "1", strings.Repeat("a", 128)} {
		r := goldenRecord()
		r.CaptureEvent.EventType = kind
		if _, err := Encode(r); err != nil {
			t.Fatalf("kind %q refused: %v", kind, err)
		}
	}
	for _, kind := range []string{"", "-x", ".x", "x/y", "x:y", "x y", "x\n", "é", strings.Repeat("a", 129)} {
		r := goldenRecord()
		r.CaptureEvent.EventType = kind
		if _, err := Encode(r); err == nil {
			t.Fatalf("kind %q accepted", kind)
		}
	}
}

func TestCorrelationModesAreClosed(t *testing.T) {
	for _, c := range []Correlation{
		{Version: 1, Mode: "review", ReviewID: "review-a", SegmentID: "segment-a", CallerRequestID: "call-a"},
		{Version: 1, Mode: "unattributed", Reason: "ordinary non-review client"},
	} {
		if err := c.Validate(); err != nil {
			t.Fatalf("valid correlation refused: %+v %v", c, err)
		}
	}
	for _, c := range []Correlation{
		{Version: 1, Mode: "review", SegmentID: "s", CallerRequestID: "c"},
		{Version: 1, Mode: "review", ReviewID: "r", SegmentID: "s"},
		{Version: 1, Mode: "unattributed"},
		{Version: 1, Mode: "unattributed", Reason: "why", ReviewID: "r"},
		{Version: 2, Mode: "review", ReviewID: "r", SegmentID: "s", CallerRequestID: "c"},
		{Version: 1, Mode: "review", ReviewID: "../r", SegmentID: "s", CallerRequestID: "c"},
	} {
		if err := c.Validate(); err == nil {
			t.Fatalf("invalid correlation accepted: %+v", c)
		}
	}
	if _, err := DecodeCorrelation([]byte(`{"version":1,"mode":"review","reviewId":"r","segmentId":"s","callerRequestId":"c","unexpected":1}`)); err == nil {
		t.Fatal("unknown correlation field accepted")
	}
}

func TestReferenceValidationBoundsTheExtent(t *testing.T) {
	valid := goldenRecord().CaptureEvent.Artifact
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Reference){
		"foreign-owner": func(r *Reference) { r.Owner = "blesbok" },
		"relative-path": func(r *Reference) { r.Path = "journal/s.jsonl" },
		"unclean-path":  func(r *Reference) { r.Path = "/run/journal/../journal/s.jsonl" },
		"over-bound":    func(r *Reference) { r.Length = MaxReferenceBytes + 1 },
		"negative":      func(r *Reference) { r.Offset = -1 },
		"bad-digest":    func(r *Reference) { r.SHA256 = "not-a-digest" },
		"future-format": func(r *Reference) { r.Version = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			ref := valid
			mutate(&ref)
			if err := ref.Validate(); err == nil {
				t.Fatalf("%s accepted: %+v", name, ref)
			}
		})
	}
}

func TestHostIdentityIsStableAndOpaque(t *testing.T) {
	const machine = "0123456789abcdef0123456789abcdef"
	first, err := HostID(machine)
	if err != nil {
		t.Fatal(err)
	}
	// A FROZEN domain: every run's metadata already records the value this string
	// produced, and reopening a run compares against a freshly derived one. This
	// literal was produced by the module-backed implementation before the
	// dependency was removed, so it pins the domain rather than restating it.
	if first != "7a0033972416387eed2ba1ea3a3479e991cde9d1b4e1eb661968121d7007c736" {
		t.Fatalf("host identity domain changed: %s", first)
	}
	second, _ := HostID(machine)
	if first != second || len(first) != 64 {
		t.Fatal("host identity is not stable", first, second)
	}
	if other, _ := HostID("fedcba9876543210fedcba9876543210"); other == first {
		t.Fatal("two machines share one identity")
	}
	for _, bad := range []string{"", "too-short", strings.Repeat("g", 32), strings.Repeat("a", 31)} {
		if _, err = HostID(bad); err == nil {
			t.Fatalf("invalid machine id accepted: %q", bad)
		}
	}
}

func TestReadCollectionVerifiesTheMountsTrailer(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "@events")
	body := append([]byte(goldenRow), '\n')
	sum := sha256.Sum256(body)
	trailer := `{"_metadata":{"fileVersion":"` + hex.EncodeToString(sum[:]) + `"}}` + "\n"
	if err := os.WriteFile(path, append(append([]byte(nil), body...), trailer...), 0600); err != nil {
		t.Fatal(err)
	}
	count := 0
	if err := ReadCollection(context.Background(), path, 1, func(row []byte) error {
		count++
		if string(row) != goldenRow {
			t.Fatalf("row changed: %s", row)
		}
		return nil
	}); err != nil || count != 1 {
		t.Fatalf("valid collection refused: %v rows=%d", err, count)
	}
	if err := os.WriteFile(path, append(append([]byte(nil), body...), `{"_metadata":{"fileVersion":"`+strings.Repeat("0", 64)+`"}}`+"\n"...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ReadCollection(context.Background(), path, 1, func([]byte) error { return nil }); err == nil {
		t.Fatal("rewritten collection accepted")
	}
	if err := ReadCollection(context.Background(), path, 0, func([]byte) error { return nil }); err == nil {
		t.Fatal("invalid ordinal accepted")
	}
}
