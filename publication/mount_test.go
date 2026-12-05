// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package publication

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ayode-institute/klipspringer/internal/record"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/rawjson"
)

func mounted(t *testing.T) (string, func()) {
	t.Helper()
	if os.Getenv("KLIP_FUSE_TEST") != "1" {
		t.Skip("requires disposable real Sassaby mount")
	}
	binary := os.Getenv("SASSABY")
	if !filepath.IsAbs(binary) {
		t.Fatal("absolute Sassaby binary required")
	}
	mount, backing := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, binary, "mount", mount, "--source", backing)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	attached := false
	detach := func() {
		if attached {
			if b, e := exec.Command("fusermount3", "-u", "-z", mount).CombinedOutput(); e != nil {
				t.Fatalf("unmount: %v %s", e, b)
			}
			attached = false
		}
	}
	t.Cleanup(func() {
		detach()
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("mount did not stop")
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var stat syscall.Statfs_t
		if syscall.Statfs(mount, &stat) == nil && stat.Type == 0x65735546 {
			attached = true
			return mount, detach
		}
		select {
		case e := <-done:
			t.Fatalf("mount exited %v %s", e, stderr.String())
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("mount not ready")
	return "", nil
}
func testRow(n int64) record.Record {
	hash := sha256.Sum256([]byte("raw"))
	return record.Record{SchemaVersion: record.SchemaVersion, Owner: record.Owner, Kind: record.KindCaptureEvent, RecordID: fmt.Sprintf("event-%d", n), EventID: fmt.Sprintf("event-%d", n), StreamID: "run-1", Sequence: n, Timestamp: "2026-11-29T10:00:00Z", CaptureEvent: &record.CaptureEvent{EventType: "test.event", Artifact: record.Reference{Version: 1, Owner: record.Owner, Host: "host-1", Path: "/test/raw.jsonl", Offset: 0, Length: 3, SHA256: hex.EncodeToString(hash[:]), MediaType: "application/json", ArtifactVersion: "test-v1"}, Correlation: record.Correlation{Version: 1, Mode: "unattributed", Reason: "test"}}}
}

// testCodec is the capture-event format the mount tests publish.
type testCodec struct{}

func (testCodec) Identify(row []byte) (string, int64, error) {
	decoded, err := record.Decode(row)
	if err != nil || decoded.Owner != record.Owner || decoded.Kind != record.KindCaptureEvent || decoded.Sequence < 1 {
		return "", 0, ErrMount
	}
	return decoded.StreamID, decoded.Sequence, nil
}

func (testCodec) Read(path string, ordinal int64) ([][]byte, error) {
	var rows [][]byte
	err := record.ReadCollection(context.Background(), path, ordinal, func(row []byte) error {
		rows = append(rows, row)
		return nil
	})
	return rows, err
}

func mustWire(t *testing.T, row record.Record) []byte {
	t.Helper()
	wire, err := record.Encode(row)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func mustWires(t *testing.T, records []record.Record) [][]byte {
	t.Helper()
	rows := make([][]byte, len(records))
	for i, r := range records {
		rows[i] = mustWire(t, r)
	}
	return rows
}

// projectionPublisher maps a journal projection into the capture record this
// test's mount accepts.
type projectionPublisher struct{ mount *Mount }

func (p projectionPublisher) Publish(item journal.Projection) error {
	wire, err := journalRecord(item)
	if err != nil {
		return err
	}
	return p.mount.Publish(wire)
}

func journalRecord(item journal.Projection) ([]byte, error) {
	return record.Encode(record.Record{
		SchemaVersion: record.SchemaVersion, Owner: record.Owner, Kind: record.KindCaptureEvent,
		RecordID: fmt.Sprintf("capture-%d", item.Event.Sequence), EventID: fmt.Sprintf("capture-%d", item.Event.Sequence),
		StreamID: item.Event.RunID, Sequence: item.Event.Sequence, Timestamp: item.Event.Timestamp,
		CaptureEvent: &record.CaptureEvent{EventType: item.Event.Kind, Artifact: record.Reference{Version: item.Reference.Version, Owner: item.Reference.Owner, Host: item.Reference.Host, Path: item.Reference.Path, Offset: item.Reference.Offset, Length: item.Reference.Length, SHA256: item.Reference.SHA256, MediaType: item.Reference.MediaType, ArtifactVersion: item.Reference.ArtifactVersion}, Correlation: record.Correlation{Version: 1, Mode: "unattributed", Reason: "test"}},
	})
}

func TestMountedCheckedAppendDuplicateConflictAndRollover(t *testing.T) {
	mount, _ := mounted(t)
	p, e := Open(mount, "host/date/run", testCodec{})
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	for n := int64(1); n <= 65; n++ {
		r := mustWire(t, testRow(n))
		if e = p.Publish(r); e != nil {
			t.Fatalf("append %d: %v", n, e)
		}
		if e = p.Publish(r); e != nil {
			t.Fatalf("idempotence %d: %v", n, e)
		}
	}
	for index, count := range []int{64, 1} {
		b, e := os.ReadFile(filepath.Join(mount, "host/date/run/registry-v2", fmt.Sprintf("s%020d", index*64+1), "@events"))
		if e != nil {
			t.Fatal(e)
		}
		lines := bytes.Split(bytes.TrimSpace(b), []byte{'\n'})
		if len(lines) != count+1 {
			t.Fatal("duplicate rows or wrong rollover", len(lines))
		}
		for _, line := range lines[:count] {
			if _, e = record.Decode(line); e != nil {
				t.Fatal("invalid record", e)
			}
		}
	}
	changed := testRow(1)
	changed.CaptureEvent.EventType = "changed"
	if e = p.Publish(mustWire(t, changed)); e == nil {
		t.Fatal("conflicting publication overwritten")
	}
	if e = p.Publish(mustWire(t, testRow(67))); e == nil {
		t.Fatal("sequence gap accepted")
	}
	if e = p.Publish(mustWire(t, testRow(66))); e != nil {
		t.Fatal("next legal append", e)
	}
}
func TestMountedDetachRefusesWithoutBackingWrite(t *testing.T) {
	mount, detach := mounted(t)
	p, e := Open(mount, "run", testCodec{})
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	if e = p.Publish(mustWire(t, testRow(1))); e != nil {
		t.Fatal("positive publish", e)
	}
	detach()
	if e = p.Publish(mustWire(t, testRow(2))); e == nil {
		t.Fatal("detached mount acknowledged")
	}
	names, e := os.ReadDir(mount)
	if e != nil || len(names) != 0 {
		t.Fatal("fell through to mount backing directory", e)
	}
}
func TestMountedJournalEndToEndReferencesAndRepair(t *testing.T) {
	mount, _ := mounted(t)
	p, e := Open(mount, "run", testCodec{})
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	path := t.TempDir()
	if e = os.Chmod(path, 0700); e != nil {
		t.Fatal(e)
	}
	store, e := journal.Create(path, "run-1", "reviewer", "host-1", redact.NewRedactor([]string{"canary-secret"}), projectionPublisher{p})
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	for n := 0; n < 3; n++ {
		if _, e = store.Emit("tool.result", map[string]any{"message": strings.Repeat("x", 2000) + "canary-secret", "input_tokens": json.Number("9007199254740993")}, fmt.Sprintf("id-%d", n)); e != nil {
			t.Fatal(e)
		}
	}
	collection := filepath.Join(mount, "run/registry-v2/s00000000000000000001/@events")
	b, e := os.ReadFile(collection)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(b, []byte("canary-secret")) || bytes.Contains(b, []byte(strings.Repeat("x", 100))) {
		t.Fatal("registry contains payload")
	}
	rawRoot, e := os.OpenRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer rawRoot.Close()
	lines := bytes.Split(bytes.TrimSpace(b), []byte{'\n'})
	for _, line := range lines[:len(lines)-1] {
		r, e := record.Decode(line)
		if e != nil {
			t.Fatal(e)
		}
		if e = record.VerifyExtent(context.Background(), rawRoot, r.CaptureEvent.Artifact); e != nil {
			t.Fatal("reference does not resolve", e)
		}
	}
	if e = os.Remove(collection); e != nil {
		t.Fatal("remove projection for repair control", e)
	}
	if e = store.Replay(); e != nil {
		t.Fatal("checked repair", e)
	}
	after, e := os.ReadFile(collection)
	if e != nil || !bytes.Equal(b, after) {
		t.Fatal("repaired projection differs", e)
	}
}
func TestRejectsOrdinaryDirectoryAndSymlinkMount(t *testing.T) {
	if p, e := Open(t.TempDir(), "run", testCodec{}); e == nil {
		p.Close()
		t.Fatal("ordinary directory accepted")
	}
	mount, _ := mounted(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if e := os.Symlink(mount, alias); e != nil {
		t.Fatal(e)
	}
	if p, e := Open(alias, "run", testCodec{}); e == nil {
		p.Close()
		t.Fatal("mount alias accepted")
	}
}

func TestMountedTenThousandStorageMeasurement(t *testing.T) {
	if os.Getenv("KLIP_STORAGE_MEASURE") != "1" {
		t.Skip("explicit long storage measurement")
	}
	started := time.Now()
	mount, _ := mounted(t)
	publisher, e := Open(mount, "fixture", testCodec{})
	if e != nil {
		t.Fatal(e)
	}
	defer publisher.Close()
	path := t.TempDir()
	if e = os.Chmod(path, 0700); e != nil {
		t.Fatal(e)
	}
	store, e := journal.Create(path, "run-1", "fixture", "host-1", redact.NewRedactor(nil), projectionPublisher{publisher})
	if e != nil {
		t.Fatal(e)
	}
	defer func() { store.Close() }()
	if _, e = store.Emit("manifest", map[string]any{"format": json.Number("3")}, "manifest"); e != nil {
		t.Fatal(e)
	}
	var first journal.Payload
	var firstBytes []byte
	for i := 0; i < 10000; i++ {
		raw := []byte(strings.Repeat(fmt.Sprintf("chunk-%05d-", i), 8))
		ref, e := store.PayloadBytes(raw)
		if e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			first = ref
			firstBytes = raw
		}
		b, _ := json.Marshal(ref)
		value, e := rawjson.Decode(b)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.Emit("process.output", map[string]any{"payload": value, "index": json.Number(fmt.Sprint(i))}, fmt.Sprintf("chunk:%d", i)); e != nil {
			t.Fatalf("emit %d: %v", i, e)
		}
		if i > 0 && i%1000 == 0 {
			t.Logf("durably published %d chunks elapsed=%s", i, time.Since(started))
		}
	}
	got, e := store.ReadPayload(first)
	if e != nil || !bytes.Equal(got, firstBytes) {
		t.Fatal("first payload", e)
	}
	readProjection := func() [][]byte {
		t.Helper()
		files, e := filepath.Glob(filepath.Join(mount, "fixture/registry-v2/*/@events"))
		if e != nil {
			t.Fatal(e)
		}
		out := [][]byte{}
		for _, file := range files {
			b, e := os.ReadFile(file)
			if e != nil {
				t.Fatal(e)
			}
			lines := bytes.Split(bytes.TrimSpace(b), []byte{'\n'})
			for _, line := range lines[:len(lines)-1] {
				r, e := record.Decode(line)
				if e != nil {
					t.Fatal(e)
				}
				canonical, e := record.Encode(r)
				if e != nil {
					t.Fatal(e)
				}
				out = append(out, canonical)
			}
		}
		return out
	}
	before := readProjection()
	store.Close()
	store, e = journal.Open(path, redact.NewRedactor(nil), projectionPublisher{publisher})
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Replay(); e != nil {
		t.Fatal(e)
	}
	after := readProjection()
	if len(after) != 10001 || len(before) != len(after) {
		t.Fatal("history count")
	}
	for i := range before {
		if !bytes.Equal(before[i], after[i]) {
			t.Fatal("replay differs", i)
		}
	}
	grant, e := os.OpenRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer grant.Close()
	for _, line := range after {
		r, e := record.Decode(line)
		if e != nil {
			t.Fatal(e)
		}
		if e = record.VerifyExtent(context.Background(), grant, r.CaptureEvent.Artifact); e != nil {
			t.Fatal("reference", e)
		}
	}
	large := append([]byte("multi-megabyte-"), bytes.Repeat([]byte{'x'}, 5<<20)...)
	ref, e := store.PayloadBytes(large)
	if e != nil {
		t.Fatal(e)
	}
	wire, _ := json.Marshal(ref)
	value, _ := rawjson.Decode(wire)
	if _, e = store.Emit("attachment", map[string]any{"source": "fixture", "payload": value}, "attachment"); e != nil {
		t.Fatal(e)
	}
	restored, e := store.ReadPayload(ref)
	if e != nil || !bytes.Equal(restored, large) {
		t.Fatal("large attachment", e)
	}
	files, _ := filepath.Glob(filepath.Join(path, "journal", "*"))
	payloads, _ := filepath.Glob(filepath.Join(path, "payload", "*"))
	collections, _ := filepath.Glob(filepath.Join(mount, "fixture/registry-v2/*/@events"))
	if len(files) != 157 || len(collections) != 157 {
		t.Fatal("file growth", len(files), len(collections))
	}
	var rawBytes, registryBytes int64
	for _, p := range payloads {
		info, e := os.Stat(p)
		if e != nil {
			t.Fatal(e)
		}
		rawBytes += info.Size()
	}
	for _, p := range collections {
		info, e := os.Stat(p)
		if e != nil {
			t.Fatal(e)
		}
		registryBytes += info.Size()
	}
	result := map[string]any{"result": "PASS", "events": 10002, "rawJournalFiles": len(files), "rawPayloadFiles": len(payloads), "eventRegistryFiles": len(collections), "rawPayloadBytes": rawBytes, "eventRegistryBytes": registryBytes, "multiMegabytePayloadBytes": len(large), "restartReplayExact": true, "allReferencesVerified": true, "elapsedSeconds": time.Since(started).Seconds()}
	b, _ := json.Marshal(result)
	t.Log(string(b))
}

func TestMountedBatchReplayRefusesConflictsAndRepairsMissingSuffix(t *testing.T) {
	mount, _ := mounted(t)
	p, e := Open(mount, "batch", testCodec{})
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	all := []record.Record{}
	for n := int64(1); n <= 70; n++ {
		all = append(all, testRow(n))
	}
	if e = p.Replay(mustWires(t, all[:3])); e != nil {
		t.Fatal("initial partial publication", e)
	}
	if e = p.Replay(mustWires(t, all)); e != nil {
		t.Fatal("missing suffix repair", e)
	}
	if e = p.Replay(mustWires(t, all)); e != nil {
		t.Fatal("duplicate replay", e)
	}
	corrupted := append([]record.Record(nil), all...)
	changed := *corrupted[20].CaptureEvent
	changed.EventType = "changed"
	corrupted[20].CaptureEvent = &changed
	if e = p.Replay(mustWires(t, corrupted)); e == nil {
		t.Fatal("conflict replay accepted")
	}
	if e = p.Replay(mustWires(t, all)); e != nil {
		t.Fatal("conflicting replay damaged original", e)
	}
	if e = p.Replay(mustWires(t, all[:64])); e == nil {
		t.Fatal("whole trailing collection omitted")
	}
	if e = p.Replay(mustWires(t, all[:3])); e == nil {
		t.Fatal("truncated history silently accepted")
	}
}

func TestMountedLiveAliasRejectsSymlinkParentAndChangedTarget(t *testing.T) {
	mount, _ := mounted(t)
	p, e := Open(mount, "host/date/run", testCodec{})
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	if e = p.Publish(mustWire(t, testRow(1))); e != nil {
		t.Fatal(e)
	}
	cleanup, e := p.LiveAlias("live/owned")
	if e != nil {
		t.Fatal(e)
	}
	if info, e := os.Stat(filepath.Join(mount, "live/owned")); e != nil || !info.IsDir() {
		t.Fatal("alias unavailable", e)
	}
	if e = cleanup(); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Lstat(filepath.Join(mount, "live/owned")); !os.IsNotExist(e) {
		t.Fatal("owned alias retained", e)
	}
	if e = os.Symlink("live", filepath.Join(mount, "redirect")); e != nil {
		t.Fatal(e)
	}
	if _, e = p.LiveAlias("redirect/unsafe"); e == nil {
		t.Fatal("symlink parent accepted")
	}
	cleanup, e = p.LiveAlias("live/changed")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(filepath.Join(mount, "live/changed")); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink("../host", filepath.Join(mount, "live/changed")); e != nil {
		t.Fatal(e)
	}
	if e = cleanup(); e == nil {
		t.Fatal("replacement alias removed")
	}
	if _, e = os.Lstat(filepath.Join(mount, "live/changed")); e != nil {
		t.Fatal("replacement lost", e)
	}
}

func TestMountedHistoricalProjectionRefusesBeforeNewWrite(t *testing.T) {
	mount, _ := mounted(t)
	if err := os.MkdirAll(filepath.Join(mount, "old-run", "registry"), 0700); err != nil {
		t.Fatal(err)
	}
	publisher, err := Open(mount, "old-run", testCodec{})
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	if err = publisher.Publish(mustWire(t, testRow(1))); err == nil {
		t.Fatal("old projection adopted")
	}
	if err = publisher.Replay([][]byte{mustWire(t, testRow(1))}); err == nil {
		t.Fatal("old projection repaired")
	}
	if _, err = os.Stat(filepath.Join(mount, "old-run", "registry-v2")); !os.IsNotExist(err) {
		t.Fatal("new format written beside old", err)
	}
}

// A mount that carries no codec cannot identify a row; it must refuse rather
// than dereference a nil interface. `Open` binds the codec, and the mounted
// tests exercise that binding end to end.
func TestAConstructedMountWithNoCodecRefusesRatherThanPanicking(t *testing.T) {
	var mount Mount
	if _, err := mount.identify([]byte(`{}`)); err == nil {
		t.Fatal("a mount with no codec accepted a row")
	}
}
