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
)

// A committed reference is the only coordinates a consumer needs; resolving it
// must validate the retained bytes, and reading by sequence must validate the
// journal it walks.
func TestCommittedReferenceAndSequenceReadResolveTheSameEvent(t *testing.T) {
	store, path := fixture(t)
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
	s, err := Create(path, "run-1", "reviewer", "host-1", redact.NewRedactor(nil))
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
