// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package journal persists redacted raw records before checked registry acknowledgement.
package journal

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/internal/snapshot"
	"github.com/ayode-institute/klipspringer/rawjson"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotExactlyOnceRedactionAndRestart(t *testing.T) {
	p := &fakePublisher{}
	s, path := fixture(t, p)
	previous := []byte(nil)
	count := 0
	for n := 0; n < 5; n++ {
		body := map[string]any{"padding": strings.Repeat("unchanged", 200), "nested": `{"password":"test-secret-token","text":"source"}`, "integer": json.Number("9007199254740993"), "changed": json.Number(string(rune('0' + n)))}
		next, newCount, e := s.Snapshot("/api/session", previous, count, body, "snapshot-"+string(rune('0'+n)))
		if e != nil {
			t.Fatal(e)
		}
		value, e := s.Read(int64(n + 1))
		if e != nil {
			t.Fatal(e)
		}
		wire, e := rawjson.Encode(value)
		if e != nil {
			t.Fatal(e)
		}
		restored, e := snapshot.Restore("/api/session", previous, wire)
		if e != nil || !bytes.Equal(restored, next) {
			t.Fatal("snapshot checksum changed", e)
		}
		if bytes.Contains(next, []byte("test-secret-token")) || !bytes.Contains(next, []byte("9007199254740993")) {
			t.Fatal("lost numeric/redaction semantics")
		}
		previous = next
		count = newCount
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(path, redact.NewRedactor([]string{"test-secret-token"}), p)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	rows, e := reopened.History()
	if e != nil || len(rows) != 5 {
		t.Fatal(rows, e)
	}
	previous = nil
	for _, row := range rows {
		value, e := reopened.Read(row.Sequence)
		if e != nil {
			t.Fatal(e)
		}
		wire, _ := rawjson.Encode(value)
		previous, e = snapshot.Restore("/api/session", previous, wire)
		if e != nil {
			t.Fatal(e)
		}
	}
}
func TestAttachmentRetryDoesNotAllocateAgain(t *testing.T) {
	p := &fakePublisher{fail: true}
	s, path := fixture(t, p)
	raw := []byte(strings.Repeat("ordinary", 600000) + "test-secret-token")
	seq, e := s.Attachment("/fixture", raw)
	if seq != 1 || !errors.Is(e, ErrProjection) {
		t.Fatal(seq, e)
	}
	sizes := func() int64 {
		var n int64
		_ = filepath.WalkDir(filepath.Join(path, "payload"), func(p string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if !d.IsDir() {
				i, _ := d.Info()
				n += i.Size()
			}
			return nil
		})
		return n
	}
	before := sizes()
	if before < 4<<20 {
		t.Fatal("large attachment fixture did not allocate expected payload", before)
	}
	p.fail = false
	seq, e = s.Attachment("/fixture", raw)
	if seq != 1 || e != nil || sizes() != before {
		t.Fatal("retry duplicated payload", seq, e, sizes(), before)
	}
	value, e := s.Read(seq)
	if e != nil {
		t.Fatal(e)
	}
	wire, _ := json.Marshal(value.(map[string]any)["payload"])
	var ref Payload
	_ = json.Unmarshal(wire, &ref)
	restored, e := s.ReadPayload(ref)
	if e != nil || bytes.Contains(restored, []byte("test-secret-token")) {
		t.Fatal("attachment redaction", e)
	}
}

func TestRawReplayRefusesMissingSnapshotPredecessor(t *testing.T) {
	p := &fakePublisher{}
	s, path := fixture(t, p)
	first := map[string]any{"stable": strings.Repeat("x", 3000), "value": json.Number("1")}
	previous, count, e := s.Snapshot("/api/history", nil, 0, first, "first")
	if e != nil {
		t.Fatal(e)
	}
	first["value"] = json.Number("2")
	if _, _, e = s.Snapshot("/api/history", previous, count, first, "second"); e != nil {
		t.Fatal(e)
	}
	value, e := s.Read(2)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := value.(map[string]any)["operations"]; !ok {
		t.Fatal("fixture did not produce delta")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	good, e := Open(path, redact.NewRedactor(nil), p)
	if e != nil {
		t.Fatal("valid twin", e)
	}
	good.Close()
	file := filepath.Join(path, "journal/s000000000000.jsonl")
	wire, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	rows := bytes.Split(bytes.TrimSuffix(wire, []byte{'\n'}), []byte{'\n'})
	event, e := decodeEvent(rows[0])
	if e != nil {
		t.Fatal(e)
	}
	event.Kind = "unrelated.snapshot"
	event.Fingerprint = sum(append([]byte(event.Kind+"\x00"), event.Data...))
	rows[0], e = encodeEvent(event)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(file, append(bytes.Join(rows, []byte{'\n'}), '\n'), 0600); e != nil {
		t.Fatal(e)
	}
	before := p.calls
	bad, e := Open(path, redact.NewRedactor(nil), p)
	if e == nil {
		bad.Close()
		t.Fatal("snapshot without predecessor accepted")
	}
	if p.calls != before {
		t.Fatal("invalid history projected")
	}
}

func TestUnsupportedHistoryIsUntouched(t *testing.T) {
	path := t.TempDir()
	if e := os.Chmod(path, 0700); e != nil {
		t.Fatal(e)
	}
	original := []byte("{\"version\":2,\"historical\":true}\n")
	if e := os.WriteFile(filepath.Join(path, "manifest.json"), original, 0600); e != nil {
		t.Fatal(e)
	}
	if s, e := Open(path, redact.NewRedactor(nil), &fakePublisher{}); e == nil {
		s.Close()
		t.Fatal("historical format adopted")
	}
	names, e := os.ReadDir(path)
	if e != nil {
		t.Fatal(e)
	}
	if len(names) != 1 || names[0].Name() != "manifest.json" {
		t.Fatal("historical run mutated", names)
	}
	after, e := os.ReadFile(filepath.Join(path, "manifest.json"))
	if e != nil || !bytes.Equal(original, after) {
		t.Fatal("historical manifest changed", e)
	}
}

func TestSnapshotAdmissionRejectsStaleBaseAndUntrustedEnvelope(t *testing.T) {
	p := &fakePublisher{}
	s, _ := fixture(t, p)
	previous, count, e := s.Snapshot("/api/history", nil, 0, map[string]any{"body": "first"}, "one")
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.Snapshot("/api/history", nil, 0, map[string]any{"body": "stale"}, "two"); e == nil {
		t.Fatal("stale base accepted")
	}
	if _, _, e = s.Snapshot("/api/history", previous, count, map[string]any{"body": "second"}, "two"); e != nil {
		t.Fatal("valid base refused", e)
	}
	if _, e = s.Emit("api.snapshot", map[string]any{"path": "/api/fake"}, "spoofed"); e == nil {
		t.Fatal("untrusted snapshot envelope accepted")
	}
}

func TestAttachmentCorruptionRefusesReplayAndRestart(t *testing.T) {
	for _, mode := range []string{"changed", "missing", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			p := &fakePublisher{}
			s, path := fixture(t, p)
			if _, e := s.Attachment("fixture", []byte(strings.Repeat("attachment-data", 1000))); e != nil {
				t.Fatal(e)
			}
			if e := s.Replay(); e != nil {
				t.Fatal("valid attachment", e)
			}
			payload := filepath.Join(path, "payload/s000000000000.bin")
			before, e := os.ReadFile(payload)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "changed":
				before[0] ^= 1
				if e := os.WriteFile(payload, before, 0600); e != nil {
					t.Fatal(e)
				}
			case "missing":
				if e := os.Remove(payload); e != nil {
					t.Fatal(e)
				}
			case "symlink":
				outside := filepath.Join(t.TempDir(), "copy")
				if e := os.WriteFile(outside, before, 0600); e != nil {
					t.Fatal(e)
				}
				if e := os.Remove(payload); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink(outside, payload); e != nil {
					t.Fatal(e)
				}
			}
			p.calls = 0
			if e := s.Replay(); e == nil {
				t.Fatal("corrupt attachment replayed")
			}
			if p.calls != 0 {
				t.Fatal("published corrupt attachment")
			}
			if e := s.Close(); e != nil {
				t.Fatal(e)
			}
			if reopened, e := Open(path, redact.NewRedactor(nil), p); e == nil {
				reopened.Close()
				t.Fatal("reopened corrupt attachment")
			}
		})
	}
}
func TestEventIdentityIncludesKindAfterRestart(t *testing.T) {
	p := &fakePublisher{}
	s, path := fixture(t, p)
	if _, e := s.Emit("first", "value", "identity"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	next, e := Open(path, redact.NewRedactor(nil), p)
	if e != nil {
		t.Fatal(e)
	}
	defer next.Close()
	if n, e := next.Emit("first", "value", "identity"); e != nil || n != 1 {
		t.Fatal("valid retry", n, e)
	}
	if _, e := next.Emit("second", "value", "identity"); !errors.Is(e, ErrConflict) {
		t.Fatal("kind conflict accepted", e)
	}
	if rows, e := next.History(); e != nil || len(rows) != 1 {
		t.Fatal("conflict changed history", rows, e)
	}
}

func TestMalformedStructuredEventRefusesBeforePersistence(t *testing.T) {
	p := &fakePublisher{}
	s, _ := fixture(t, p)
	malformed := string([]byte{0xff, 0xfe})
	if _, e := s.Emit("tool.result", map[string]any{"output": malformed}, "bad"); e == nil {
		t.Fatal("malformed UTF-8 accepted")
	}
	rows, e := s.History()
	if e != nil || len(rows) != 0 || p.calls != 0 {
		t.Fatal("malformed input produced evidence", rows, e, p.calls)
	}
	if _, e := s.Emit("tool.result", map[string]any{"output": "valid"}, "good"); e != nil {
		t.Fatal("valid recovery", e)
	}
}
func TestUnchangedPayloadBytesAndDigestPreserved(t *testing.T) {
	s, _ := fixture(t, &fakePublisher{})
	b := []byte(strings.Repeat("ordinary UTF-8 λ", 10000))
	ref, e := s.PayloadBytes(b)
	if e != nil {
		t.Fatal(e)
	}
	if ref.SHA256 != sum(b) || ref.Length != int64(len(b)) {
		t.Fatal("unchanged payload identity changed")
	}
	got, e := s.ReadPayload(ref)
	if e != nil || !bytes.Equal(got, b) {
		t.Fatal("unchanged payload bytes changed", e)
	}
}
