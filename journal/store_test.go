// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package journal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/rawjson"
)

type fakePublisher struct {
	rows     map[string]Projection
	fail     bool
	calls    int
	conflict bool
}

func (p *fakePublisher) Publish(row Projection) error {
	p.calls++
	if p.fail {
		return ErrProjection
	}
	if p.conflict {
		return ErrConflict
	}
	if p.rows == nil {
		p.rows = map[string]Projection{}
	}
	if old, ok := p.rows[row.Event.EventID]; ok && old.Reference.SHA256 != row.Reference.SHA256 {
		return ErrConflict
	}
	p.rows[row.Event.EventID] = row
	return nil
}
func fixture(t *testing.T, p Publisher) (*Store, string) {
	t.Helper()
	path := t.TempDir()
	if e := os.Chmod(path, 0700); e != nil {
		t.Fatal(e)
	}
	s, e := Create(path, "run-1", "reviewer", "host-1", redact.NewRedactor([]string{"test-secret-token"}), p)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}
func TestRawBeforeProjectionAndIdempotentRepair(t *testing.T) {
	p := &fakePublisher{fail: true}
	s, path := fixture(t, p)
	seq, e := s.Emit("tool.result", map[string]any{"body": "value"}, "event-1")
	if seq != 1 || !errors.Is(e, ErrProjection) {
		t.Fatalf("failed projection acknowledged: %d %v", seq, e)
	}
	if _, e = os.Stat(filepath.Join(path, "projection-failed.json")); e != nil {
		t.Fatal("missing durable marker", e)
	}
	body, e := s.Read(1)
	if e != nil || body.(map[string]any)["body"] != "value" {
		t.Fatal("raw not retained", e)
	}
	if len(p.rows) != 0 {
		t.Fatal("failed publication fabricated")
	}
	p.fail = false
	seq, e = s.Emit("tool.result", map[string]any{"body": "value"}, "event-1")
	if seq != 1 || e != nil || len(p.rows) != 1 || p.calls != 2 {
		t.Fatal("retry did not repair exactly one publication", seq, e, len(p.rows), p.calls)
	}
	if len(s.events) != 1 {
		t.Fatal("raw duplicated")
	}
	if _, e = os.Stat(filepath.Join(path, "projection-failed.json")); !os.IsNotExist(e) {
		t.Fatal("repaired retry left failure marker", e)
	}
	for _, row := range p.rows {
		if row.Reference.Length >= 4096 {
			t.Fatal("registry contains payload")
		}
	}
	if e = s.Replay(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(path, "projection-failed.json")); !os.IsNotExist(e) {
		t.Fatal("successful replay left marker", e)
	}
	if _, e = s.Emit("tool.result", map[string]any{"body": "different"}, "event-1"); !errors.Is(e, ErrConflict) {
		t.Fatal("conflicting ID accepted", e)
	}
	if len(s.events) != 1 {
		t.Fatal("conflict wrote raw")
	}
}
func TestRestartReplaysProjectionFailureWithoutRawDuplication(t *testing.T) {
	p := &fakePublisher{fail: true}
	s, path := fixture(t, p)
	if _, e := s.Emit("event", json.Number("9007199254740993"), "event-1"); !errors.Is(e, ErrProjection) {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	p.fail = false
	reopened, e := Open(path, redact.NewRedactor(nil), p)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	if len(reopened.events) != 1 {
		t.Fatal("lost committed raw")
	}
	if e = reopened.Replay(); e != nil || len(p.rows) != 1 {
		t.Fatal("repair failed", e)
	}
	value, e := reopened.Read(1)
	if e != nil || value != json.Number("9007199254740993") {
		t.Fatal("integer corrupted", value, e)
	}
}
func TestConflictingProjectionRemainsFailure(t *testing.T) {
	p := &fakePublisher{conflict: true}
	s, path := fixture(t, p)
	if _, e := s.Emit("event", "value", "id"); !errors.Is(e, ErrProjection) {
		t.Fatal("conflict acknowledged", e)
	}
	if e := s.Replay(); !errors.Is(e, ErrProjection) {
		t.Fatal("conflict replay acknowledged", e)
	}
	if _, e := os.Stat(filepath.Join(path, "projection-failed.json")); e != nil {
		t.Fatal("conflict marker lost", e)
	}
	p.conflict = false
	if e := s.Replay(); e != nil {
		t.Fatal("valid repair", e)
	}
}
func TestBoundedPackingRolloverAndRedaction(t *testing.T) {
	p := &fakePublisher{}
	s, path := fixture(t, p)
	large := strings.Repeat("x", SegmentBytes+97) + "test-secret-token"
	if _, e := s.Emit("body", map[string]any{"value": large, "access_tokens": "sensitive", "input_tokens": json.Number("9007199254740993")}, "big"); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 130; i++ {
		if _, e := s.Emit("event", fmt.Sprintf("value-%d", i), fmt.Sprintf("id-%d", i)); e != nil {
			t.Fatal(e)
		}
	}
	journals, _ := filepath.Glob(filepath.Join(path, "journal", "*"))
	payloads, _ := filepath.Glob(filepath.Join(path, "payload", "*"))
	if len(journals) != 3 || len(payloads) != 2 {
		t.Fatal("unbounded file growth", len(journals), len(payloads))
	}
	for _, path := range append(journals, payloads...) {
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if len(b) > SegmentBytes {
			t.Fatal("segment exceeded")
		}
		if bytes.Contains(b, []byte("test-secret-token")) {
			t.Fatal("secret persisted")
		}
	}
	value, e := s.Read(1)
	if e != nil {
		t.Fatal(e)
	}
	m := value.(map[string]any)
	if m["input_tokens"] != json.Number("9007199254740993") || m["access_tokens"] != "[REDACTED]" {
		t.Fatal("usage or credential mismatch")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	again, e := Open(path, redact.NewRedactor(nil), p)
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	if len(again.events) != 131 {
		t.Fatal("reopen lost sequence")
	}
	if e = again.Replay(); e != nil || len(p.rows) != 131 {
		t.Fatal("replay", e)
	}
}
func TestTornOrCorruptRawRefusesBeforeProjection(t *testing.T) {
	for _, mode := range []string{"journal-tail", "payload-hash", "journal-hash", "payload-symlink"} {
		t.Run(mode, func(t *testing.T) {
			p := &fakePublisher{}
			s, path := fixture(t, p)
			if _, e := s.Emit("event", strings.Repeat("content", 2000), "id"); e != nil {
				t.Fatal(e)
			}
			s.Close()
			p.calls = 0
			j := filepath.Join(path, "journal", "s000000000000.jsonl")
			v := filepath.Join(path, "payload", "s000000000000.bin")
			switch mode {
			case "journal-tail":
				f, e := os.OpenFile(j, os.O_APPEND|os.O_WRONLY, 0600)
				if e != nil {
					t.Fatal(e)
				}
				f.WriteString("{")
				f.Close()
			case "payload-hash":
				if e := os.WriteFile(v, []byte("modified!"), 0600); e != nil {
					t.Fatal(e)
				}
			case "journal-hash":
				b, _ := os.ReadFile(j)
				b = bytes.Replace(b, []byte("content"), []byte("changed"), 1)
				b = bytes.Replace(b, []byte("eventId"), []byte("EVENTID"), 1)
				if e := os.WriteFile(j, b, 0600); e != nil {
					t.Fatal(e)
				}
			case "payload-symlink":
				outside := filepath.Join(t.TempDir(), "copy")
				b, _ := os.ReadFile(v)
				os.WriteFile(outside, b, 0600)
				os.Remove(v)
				if e := os.Symlink(outside, v); e != nil {
					t.Fatal(e)
				}
			}
			if next, e := Open(path, redact.NewRedactor(nil), p); e == nil {
				next.Close()
				t.Fatal("corruption accepted")
			}
			if p.calls != 0 {
				t.Fatal("published before validation")
			}
		})
	}
}
func TestLiveCorruptionBlocksReplay(t *testing.T) {
	p := &fakePublisher{}
	s, path := fixture(t, p)
	if _, e := s.Emit("event", strings.Repeat("content", 2000), "id"); e != nil {
		t.Fatal(e)
	}
	p.calls = 0
	f, e := os.OpenFile(filepath.Join(path, "journal", "s000000000000.jsonl"), os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.WriteAt([]byte("!"), 0)
	f.Close()
	if e = s.Replay(); e == nil {
		t.Fatal("corrupt live journal replayed")
	}
	if p.calls != 0 {
		t.Fatal("publication before all raw checks")
	}
}
func TestConcurrentWritersSerializeAndRestart(t *testing.T) {
	p := &fakePublisher{}
	s, path := fixture(t, p)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, e := s.Emit("event", fmt.Sprintf("v-%d", i), fmt.Sprintf("id-%d", i)); e != nil {
				t.Error(e)
			}
		}(i)
	}
	wg.Wait()
	if len(s.events) != 32 || len(p.rows) != 32 {
		t.Fatal("lost writes")
	}
	if second, e := Open(path, redact.NewRedactor(nil), p); e == nil {
		second.Close()
		t.Fatal("second writer accepted")
	}
	s.Close()
	again, e := Open(path, redact.NewRedactor(nil), p)
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	if len(again.events) != 32 {
		t.Fatal("lost persisted writes")
	}
}
func TestParentReplacementCannotAcknowledge(t *testing.T) {
	p := &fakePublisher{}
	s, path := fixture(t, p)
	moved := path + "-moved"
	t.Cleanup(func() { os.RemoveAll(moved) })
	if e := os.Rename(path, moved); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Emit("event", "value", "id"); e == nil {
		t.Fatal("replaced root acknowledged")
	}
	if len(p.rows) != 0 {
		t.Fatal("replaced root published")
	}
	names, e := os.ReadDir(path)
	if e != nil || len(names) != 0 {
		t.Fatal("write escaped into replacement", e)
	}
}

func TestInvalidKindCannotCommitRawOrPayload(t *testing.T) {
	pub := &fakePublisher{}
	s, path := fixture(t, pub)
	for _, kind := range []string{"bad/kind", "bad:kind", ".bad", "bad kind"} {
		if n, err := s.Emit(kind, map[string]any{"body": strings.Repeat("x", 20000)}, "bad-id"); err == nil || n != 0 {
			t.Fatal("invalid kind accepted", n, err)
		}
	}
	if len(s.events) != 0 || pub.calls != 0 {
		t.Fatal("invalid kind persisted or projected")
	}
	for _, dir := range []string{"journal", "payload"} {
		entries, err := os.ReadDir(filepath.Join(path, dir))
		if err != nil || len(entries) != 0 {
			t.Fatal(dir, entries, err)
		}
	}
	if n, err := s.Emit("valid.kind", map[string]any{}, "good-id"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestUnsupportedProjectionMarkerRefusesBeforeMutation(t *testing.T) {
	publisher := &fakePublisher{}
	store, directory := fixture(t, publisher)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "manifest.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old := bytes.Replace(original, []byte(`"rawFormatVersion":3`), []byte(`"rawFormatVersion":2`), 1)
	if bytes.Equal(old, original) {
		t.Fatal("test did not change selected marker")
	}
	if err = os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(directory, ".lock")); err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(directory, redact.NewRedactor(nil), publisher); err == nil {
		opened.Close()
		t.Fatal("historical projection accepted")
	}
	if _, err = os.Stat(filepath.Join(directory, ".lock")); !os.IsNotExist(err) {
		t.Fatal("old run modified", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(old, after) || publisher.calls != 0 {
		t.Fatal("refusal changed evidence", err)
	}
}

// A new run has no registry projection to version. The raw journal is the
// authority, and the manifest must say so by carrying no projection marker.
func TestManifestOmitsRegistryProjectionVersion(t *testing.T) {
	store, directory := fixture(t, &fakePublisher{})
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(directory, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte("registryProjectionVersion")) {
		t.Fatalf("new manifest still declares a registry projection: %s", body)
	}
}

// A run captured before the storage reset still carries the old marker. It must
// remain readable; the marker is accepted but never required.
func TestLegacyProjectionMarkerStillOpens(t *testing.T) {
	publisher := &fakePublisher{}
	store, directory := fixture(t, publisher)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "manifest.json")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := Manifest{Version: 3, RawFormatVersion: 3, RegistrySchemaVersion: 1, RegistryProjectionVersion: 2, RunID: "run-1", Role: "reviewer", Host: "host-1"}
	encoded, err := canonical(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(directory, ".lock")); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(directory, redact.NewRedactor(nil), publisher)
	if err != nil {
		t.Fatalf("legacy run refused: %v; old manifest was %s", err, body)
	}
	opened.Close()
}

// A projecting row cites (srcSeq, srcDigest); the digest must name the bytes the
// journal actually retained, not a re-render of the caller's unredacted value.
// This is the contract the per-agent writers rely on to prove a leaf row and a
// journal row describe the same payload.
func TestPayloadDigestNamesTheJournaledBytes(t *testing.T) {
	publisher := &fakePublisher{}
	store, _ := fixture(t, publisher)
	payload := map[string]any{"tool": "grep", "input": map[string]any{"pattern": "needle", "limit": json.Number("20")}}
	sequence, err := store.Emit("tool.execute.before", payload, "tool-before")
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.PayloadDigest(sequence)
	if err != nil {
		t.Fatal(err)
	}
	value, err := store.Read(sequence)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := rawjson.Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	if got != sum(canonical) || len(got) != 64 {
		t.Fatalf("digest = %q, want sha256 of the journaled payload %q", got, sum(canonical))
	}
	if _, err = store.PayloadDigest(sequence + 1); !errors.Is(err, ErrRaw) {
		t.Fatalf("a missing sequence returned %v, want ErrRaw", err)
	}
}

// Stream rows are written once and read back as the raw record; syncing each one
// turns every frame into a journal transaction. They must still be readable by a
// second reader immediately, and the decisions around them must still be synced.
func TestStreamRowsAreWrittenWithoutASync(t *testing.T) {
	publisher := &fakePublisher{rows: map[string]Projection{}}
	store, dir := fixture(t, publisher)
	stream, err := store.Emit("blesbok.event", map[string]any{"sse": "frame"}, "event-1")
	if err != nil {
		t.Fatal(err)
	}
	decision, err := store.Emit("run.completed", map[string]any{"ok": true}, "event-2")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}

	// Both kinds are part of the record once written: the stream row skips the
	// sync, and nothing about the decision row changes.
	reader, err := Open(dir, redact.NewRedactor(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, sequence := range []int64{stream, decision} {
		row, err := reader.Read(sequence)
		if err != nil || row == nil {
			t.Fatalf("row %d = %v, %v", sequence, row, err)
		}
	}
}
