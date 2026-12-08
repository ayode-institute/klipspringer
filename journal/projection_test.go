// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package journal

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/rawjson"
)

// The journal no longer knows what a caller's record means, so the one piece a
// caller needs is the event's body. It must survive a restart exactly, including
// for an event whose bytes live in a payload segment.
func TestProjectionCarriesTheEventBodyAcrossRestart(t *testing.T) {
	publisher := &fakePublisher{}
	store, path := fixture(t, publisher)
	wire, _ := json.Marshal(map[string]any{"callID": "caller-a", "correlation": map[string]any{"version": json.Number("1"), "mode": "review", "reviewId": "review-a", "segmentId": "segment-a", "callerRequestId": "caller-a"}})
	value, err := rawjson.Decode(wire)
	if err != nil {
		t.Fatal(err)
	}
	want, err := rawjson.Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Emit("model.gateway.request", value, "event-a"); err != nil {
		t.Fatal(err)
	}
	got, ok := publisher.rows["event-a"]
	if !ok || got.Event.Kind != "model.gateway.request" || !bytes.Equal(got.Body, want) || got.Reference.Length < 1 {
		t.Fatalf("projection lost the event body: %+v", got)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	rebuilt := &fakePublisher{}
	reopened, err := Open(path, redact.NewRedactor(nil), rebuilt)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.Replay(); err != nil {
		t.Fatal(err)
	}
	restored, ok := rebuilt.rows["event-a"]
	if !ok || !bytes.Equal(restored.Body, want) {
		t.Fatalf("restart changed the event body: %+v", restored)
	}
}

func TestProjectionBodyIsResolvedFromARetainedPayload(t *testing.T) {
	publisher := &fakePublisher{}
	store, _ := fixture(t, publisher)
	body := map[string]any{"blob": strings.Repeat("x", 16<<10)}
	value, err := rawjson.Decode(mustJSON(t, body))
	if err != nil {
		t.Fatal(err)
	}
	want, err := rawjson.Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	sequence, err := store.Emit("tool.result", value, "event-large")
	if err != nil || sequence != 1 {
		t.Fatal(sequence, err)
	}
	got, ok := publisher.rows["event-large"]
	if !ok || got.Event.Payload == nil || !bytes.Equal(got.Body, want) {
		t.Fatalf("payload-backed projection lost its body: payload=%v", got.Event.Payload)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A committed reference is the only coordinates a consumer needs; resolving it
// must validate the retained bytes, and reading by sequence must validate the
// journal it walks.
func TestCommittedReferenceAndSequenceReadResolveTheSameEvent(t *testing.T) {
	publisher := &fakePublisher{}
	store, path := fixture(t, publisher)
	for i := 1; i <= 3; i++ {
		if _, err := store.Emit("tool.result", map[string]any{"index": json.Number(string(rune('0' + i)))}, "event-"+string(rune('0'+i))); err != nil {
			t.Fatal(err)
		}
	}
	ref, err := store.CommittedReference(2)
	if err != nil {
		t.Fatal(err)
	}
	byReference, err := ReferenceOf(t.Context(), path, ref)
	if err != nil || byReference.Sequence != 2 || byReference.EventID != "event-2" {
		t.Fatalf("reference did not resolve: %+v %v", byReference, err)
	}
	bySequence, err := ReadEvent(t.Context(), path, 2)
	if err != nil || bySequence.EventID != byReference.EventID || !bytes.Equal(bySequence.Data, byReference.Data) {
		t.Fatalf("sequence read differs from reference read: %+v %v", bySequence, err)
	}
	tampered := ref
	tampered.SHA256 = strings.Repeat("0", 64)
	if _, err = ReferenceOf(t.Context(), path, tampered); err == nil {
		t.Fatal("tampered reference accepted")
	}
	if _, err = ReadEvent(t.Context(), path, 99); err == nil {
		t.Fatal("absent sequence accepted")
	}
}

func TestCommittedReferenceDoesNotRequireAPublisher(t *testing.T) {
	path := t.TempDir()
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := Create(path, "run-1", "reviewer", "host-1", redact.NewRedactor(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Emit("tool.result", map[string]any{"body": "value"}, "event-1"); err != nil {
		t.Fatal(err)
	}
	ref, err := s.CommittedReference(1)
	if err != nil {
		t.Fatalf("a committed raw event was not readable without a publisher: %v", err)
	}
	event, err := ReferenceOf(t.Context(), path, ref)
	if err != nil || event.Sequence != 1 || event.EventID != "event-1" {
		t.Fatalf("committed reference did not resolve: %+v %v", event, err)
	}
	if _, err = s.CommittedReference(2); err == nil {
		t.Fatal("absent sequence claimed committed")
	}
}
