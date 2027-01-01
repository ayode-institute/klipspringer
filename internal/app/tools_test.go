// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/internal/testutil"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/rawjson"
)

type toolsJournal struct {
	payloads map[int64]any
	digests  map[int64]string
	reads    int
}

func (j *toolsJournal) Read(sequence int64) (any, error) {
	j.reads++
	payload, ok := j.payloads[sequence]
	if !ok {
		return nil, errors.New("no such sequence")
	}
	return payload, nil
}

func (j *toolsJournal) PayloadDigest(sequence int64) (string, error) {
	digest, ok := j.digests[sequence]
	if !ok {
		return "", errors.New("no such sequence")
	}
	return digest, nil
}

type toolsClock struct{ current time.Time }

func (c *toolsClock) Now() time.Time          { return c.current }
func (c *toolsClock) Advance(d time.Duration) { c.current = c.current.Add(d) }
func newToolsClock() *toolsClock {
	return &toolsClock{current: time.Date(2026, 12, 7, 4, 42, 33, 0, time.UTC)}
}

func toolsFixture(t *testing.T) (string, *toolsJournal, *toolsClock, *toolsLog) {
	t.Helper()
	leaf := t.TempDir()
	records := &toolsJournal{payloads: map[int64]any{}, digests: map[int64]string{}}
	clock := newToolsClock()
	log := newToolsLog(leaf, records, toolsIdentity{
		Issue: "ayode-institute/klipspringer#2", Agent: "agent-plan-reviewer", Step: "plan-reviewed-4", Instance: "034659s212925Z-513796",
		Run: "host/20261207/034659s212925Z-513796", Host: "host",
	}, time.Second)
	if log == nil {
		t.Fatal("a leaf did not enable the tool log")
	}
	log.now = clock.Now
	log.appendRow = appendPlainRow
	return leaf, records, clock, log
}

func readTools(t *testing.T, leaf string) []map[string]any {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(leaf, "@tools"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	rows := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		value, err := rawjson.Decode([]byte(line))
		if err != nil {
			t.Fatalf("a @tools row is not readable JSON (%v): %s", err, line)
		}
		row, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("a @tools row is not an object: %s", line)
		}
		rows = append(rows, row)
	}
	return rows
}

func rowsWithPhase(rows []map[string]any, phase string) []map[string]any {
	filtered := []map[string]any{}
	for _, row := range rows {
		if row["phase"] == phase {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

func rowString(t *testing.T, row map[string]any, key string) string {
	t.Helper()
	value, ok := row[key].(string)
	if !ok {
		t.Fatalf("%q = %v, want a string in %v", key, row[key], row)
	}
	return value
}

func rowNumber(t *testing.T, row map[string]any, key string) int64 {
	t.Helper()
	value, ok := row[key].(json.Number)
	if !ok {
		t.Fatalf("%q = %v, want a number in %v", key, row[key], row)
	}
	number, err := value.Int64()
	if err != nil {
		t.Fatalf("%q = %v: %v", key, value, err)
	}
	return number
}

func liveEvent(t *testing.T, eventType string, data map[string]any) map[string]any {
	t.Helper()
	encoded, err := rawjson.Encode(map[string]any{"type": eventType, "data": data})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"sse": "data: " + string(encoded) + "\n"}
}

func writeLiveness(t *testing.T, leaf string, at time.Time, chars int64) {
	t.Helper()
	writeLivenessFor(t, leaf, "034659s212925Z-513796", at, chars)
}

func writeLivenessFor(t *testing.T, leaf, instance string, at time.Time, chars int64) {
	t.Helper()
	row, err := rawjson.Encode(map[string]any{
		"v":        json.Number("1"),
		"ts":       at.UTC().Format(time.RFC3339Nano),
		"pid":      json.Number("513796"),
		"verdict":  "working",
		"instance": instance,
		"sinceStart": map[string]any{
			"reasoningChars": json.Number("10963"),
			"contentChars":   json.Number("0"),
			"toolArgChars":   json.Number(strconv.FormatInt(chars, 10)),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	meta, err := rawjson.Encode(map[string]any{"_metadata": map[string]any{"fileVersion": "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	body := append(append(row, '\n'), append(meta, '\n')...)
	if err := os.WriteFile(filepath.Join(leaf, "@liveness[_last]"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(filepath.Join(leaf, "@liveness"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(append(row, '\n')); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

// A completed call has exactly one start and one end with the same call id, the
// wall time between them, and the sizes of the bodies it must not retain.
func TestToolsLogProjectsACompletedCallWithoutItsBodies(t *testing.T) {
	leaf, records, clock, log := toolsFixture(t)
	input := map[string]any{"pattern": "NEEDLE-SECRET", "path": "/workspace"}
	records.payloads[1] = map[string]any{
		"id": "call_1", "tool": "grep", "input": input,
		"info": map[string]any{"description": "Search file contents.\nSecond line."},
	}
	records.digests[1] = "digest-before"
	log.Observe("tool.execute.before", 1)

	clock.Advance(812 * time.Millisecond)
	output := strings.Repeat("o", 4096)
	records.payloads[2] = map[string]any{
		"id": "call_1", "tool": "grep", "status": "completed",
		"result": map[string]any{
			"content":  []any{map[string]any{"type": "text", "text": output}},
			"metadata": map[string]any{"truncated": false},
		},
	}
	records.digests[2] = "digest-after"
	log.Observe("tool.execute.after", 2)

	rows := readTools(t, leaf)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want one start and one end: %v", len(rows), rows)
	}
	start, end := rows[0], rows[1]
	if start["phase"] != "start" || end["phase"] != "end" {
		t.Fatalf("phases = %v, %v", start["phase"], end["phase"])
	}
	for _, row := range []map[string]any{start, end} {
		if rowString(t, row, "callId") != "call_1" || rowString(t, row, "tool") != "grep" {
			t.Fatalf("the call identity is not stable: %v", row)
		}
		if rowString(t, row, "agent") != "agent-plan-reviewer" || rowString(t, row, "step") != "plan-reviewed-4" || rowString(t, row, "instance") != "034659s212925Z-513796" {
			t.Fatalf("the row does not identify the instance: %v", row)
		}
		if rowString(t, row, "issue") != "ayode-institute/klipspringer#2" || rowString(t, row, "run") != "host/20261207/034659s212925Z-513796" || rowString(t, row, "host") != "host" {
			t.Fatalf("the row does not identify its issue and writer: %v", row)
		}
	}
	if rowNumber(t, start, "srcSeq") != 1 || rowString(t, start, "srcDigest") != "digest-before" {
		t.Fatalf("the start row does not cite its journal entry: %v", start)
	}
	if rowNumber(t, end, "srcSeq") != 2 || rowString(t, end, "srcDigest") != "digest-after" {
		t.Fatalf("the end row does not cite its journal entry: %v", end)
	}
	encoded, err := rawjson.Encode(input)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(encoded)
	if rowNumber(t, start, "inputBytes") != int64(len(encoded)) || rowString(t, start, "inputSha256") != hex.EncodeToString(sum[:]) {
		t.Fatalf("the start row does not describe the exact input: %v", start)
	}
	if rowString(t, start, "summary") != "Search file contents. Second line." {
		t.Fatalf("summary = %q, want the tool's one-line description", rowString(t, start, "summary"))
	}
	if rowString(t, end, "status") != "ok" {
		t.Fatalf("status = %q, want ok", rowString(t, end, "status"))
	}
	if rowNumber(t, end, "durationMs") != 812 {
		t.Fatalf("durationMs = %d, want the wall time from the start hook", rowNumber(t, end, "durationMs"))
	}
	if rowNumber(t, end, "outputBytes") != int64(len(output)) {
		t.Fatalf("outputBytes = %d, want %d", rowNumber(t, end, "outputBytes"), len(output))
	}
	if truncated, ok := end["truncated"].(bool); !ok || truncated {
		t.Fatalf("truncated = %v, want false", end["truncated"])
	}
	if code, present := end["exitCode"]; !present || code != nil {
		t.Fatalf("exitCode = %v, want an explicit null", code)
	}

	body, err := os.ReadFile(filepath.Join(leaf, "@tools"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "NEEDLE-SECRET") {
		t.Fatal("the tool input body was retained")
	}
	if strings.Contains(string(body), strings.Repeat("o", 32)) {
		t.Fatal("the tool output body was retained")
	}
}

// The incident shape: an input held open for three liveness windows. The samples
// must grow, and the absence of an end row is the assertion that matters — a
// convenient "every start has an end" check would hide exactly this failure.
func TestToolsLogSamplesAnOpenInputAndNeverInventsAnEnd(t *testing.T) {
	leaf, records, clock, log := toolsFixture(t)
	writeLiveness(t, leaf, clock.Now(), 1000)
	records.payloads[1] = liveEvent(t, "session.tool.input.started", map[string]any{"id": "call_2", "name": "patch"})
	records.digests[1] = "digest-start"
	log.Observe("live.event", 1)

	for _, chars := range []int64{1216, 1500, 1900} {
		clock.Advance(10 * time.Second)
		writeLiveness(t, leaf, clock.Now(), chars)
		log.Sample()
	}
	// A further sample with no growth must not write a row that repeats the value.
	clock.Advance(10 * time.Second)
	writeLiveness(t, leaf, clock.Now(), 1900)
	log.Sample()

	rows := readTools(t, leaf)
	if ends := rowsWithPhase(rows, "end"); len(ends) != 0 {
		t.Fatalf("an input that never completed grew an end row: %v", ends)
	}
	starts := rowsWithPhase(rows, "start")
	if len(starts) != 1 {
		t.Fatalf("starts = %d, want exactly one", len(starts))
	}
	if rowString(t, starts[0], "callId") != "call_2" || rowString(t, starts[0], "tool") != "patch" {
		t.Fatalf("the start row lost the identity carried by the frame: %v", starts[0])
	}
	if rowNumber(t, starts[0], "srcSeq") != 1 || rowString(t, starts[0], "srcDigest") != "digest-start" {
		t.Fatalf("the start row does not cite the frame that opened the input: %v", starts[0])
	}
	samples := rowsWithPhase(rows, "input")
	if len(samples) != 3 {
		t.Fatalf("input rows = %d, want three growth samples: %v", len(samples), samples)
	}
	wanted := []int64{216, 500, 900}
	previous := int64(0)
	for index, row := range samples {
		if rowString(t, row, "source") != "@liveness" {
			t.Fatalf("input row source = %q, want @liveness", rowString(t, row, "source"))
		}
		if _, present := row["srcSeq"]; present {
			t.Fatalf("an @liveness sample must not claim a journal sequence: %v", row)
		}
		got := rowNumber(t, row, "inputCharsSoFar")
		if got != wanted[index] {
			t.Fatalf("inputCharsSoFar[%d] = %d, want %d", index, got, wanted[index])
		}
		if got <= previous {
			t.Fatalf("inputCharsSoFar is not strictly increasing: %d after %d", got, previous)
		}
		previous = got
		if rowNumber(t, row, "elapsedMs") != int64(index+1)*10000 {
			t.Fatalf("elapsedMs[%d] = %d, want %d", index, rowNumber(t, row, "elapsedMs"), (index+1)*10000)
		}
	}
}

// Once the arguments are complete there is no input left to sample, even though
// the call is still open for execution.
func TestToolsLogStopsSamplingACompletedInput(t *testing.T) {
	leaf, records, clock, log := toolsFixture(t)
	writeLiveness(t, leaf, clock.Now(), 1000)
	records.payloads[1] = liveEvent(t, "session.tool.input.started", map[string]any{"id": "call_3", "name": "patch"})
	records.digests[1] = "digest-start"
	log.Observe("live.event", 1)
	records.payloads[2] = liveEvent(t, "session.tool.input.ended", map[string]any{"id": "call_3"})
	records.digests[2] = "digest-ended"
	log.Observe("live.event", 2)

	clock.Advance(10 * time.Second)
	writeLiveness(t, leaf, clock.Now(), 5000)
	log.Sample()

	if samples := rowsWithPhase(readTools(t, leaf), "input"); len(samples) != 0 {
		t.Fatalf("a completed input was still sampled: %v", samples)
	}
}

// A repeated frame is the same call, not a second one: dedupe by identity.
func TestToolsLogDeduplicatesByCallIdentity(t *testing.T) {
	leaf, records, _, log := toolsFixture(t)
	start := liveEvent(t, "session.tool.input.started", map[string]any{"id": "call_4", "name": "patch"})
	records.payloads[1] = start
	records.payloads[2] = start
	records.digests[1] = "one"
	records.digests[2] = "two"
	log.Observe("live.event", 1)
	log.Observe("live.event", 2)

	starts := rowsWithPhase(readTools(t, leaf), "start")
	if len(starts) != 1 {
		t.Fatalf("starts = %d, want one row for one call identity", len(starts))
	}
}

// With no @liveness record there is no source for in-flight growth. The writer
// must leave the samples out rather than invent a counter, and the missing
// source must not be reported as a lost projection: Blesbok may not be in
// agent-log mode, which is a configuration, not a failure of this writer.
func TestToolsLogDoesNotInventGrowthWithoutLiveness(t *testing.T) {
	leaf, records, clock, log := toolsFixture(t)
	records.payloads[1] = liveEvent(t, "session.tool.input.started", map[string]any{"id": "call_5", "name": "patch"})
	records.digests[1] = "digest-start"
	log.Observe("live.event", 1)
	clock.Advance(10 * time.Second)
	log.Sample()

	if samples := rowsWithPhase(readTools(t, leaf), "input"); len(samples) != 0 {
		t.Fatalf("a sample was written without a liveness source: %v", samples)
	}
	if failures := log.Failures(); failures != 0 {
		t.Fatalf("a missing optional source counted as %d lost writes", failures)
	}
}

// A liveness row from a stopped instance is not this instance's counter.
func TestToolsLogIgnoresAStaleLivenessRecord(t *testing.T) {
	leaf, records, clock, log := toolsFixture(t)
	records.payloads[1] = liveEvent(t, "session.tool.input.started", map[string]any{"id": "call_6", "name": "patch"})
	records.digests[1] = "digest-start"
	log.Observe("live.event", 1)
	writeLiveness(t, leaf, clock.Now().Add(-2*toolLivenessFresh), 1000)
	clock.Advance(10 * time.Second)
	log.Sample()

	if samples := rowsWithPhase(readTools(t, leaf), "input"); len(samples) != 0 {
		t.Fatalf("a stale liveness row was used as a live counter: %v", samples)
	}
}

// Worker and observer instances share the leaf. `[_last]` names the newest row
// of the collection, so a reader must select its own instance rather than the
// row that happens to be last.
func TestToolLivenessSelectsTheInstancesNewestRow(t *testing.T) {
	leaf := t.TempDir()
	now := time.Date(2026, 12, 7, 5, 2, 30, 0, time.UTC)
	writeLivenessFor(t, leaf, "worker-instance", now.Add(-time.Second), 100)
	writeLivenessFor(t, leaf, "observer-instance", now, 9000)

	chars, ok := readToolLiveness(filepath.Join(leaf, "@liveness"), "worker-instance", now)
	if !ok || chars != 100 {
		t.Fatalf("worker liveness = (%d, %v), want (100, true)", chars, ok)
	}
	chars, ok = readToolLiveness(filepath.Join(leaf, "@liveness"), "observer-instance", now)
	if !ok || chars != 9000 {
		t.Fatalf("observer liveness = (%d, %v), want (9000, true)", chars, ok)
	}
}

// The schema's stamp is "ts"; a row that only carries the old "at" name is not
// a liveness row of this contract. A dead row is never a counter source either.
func TestToolLivenessStampAndVerdict(t *testing.T) {
	leaf := t.TempDir()
	now := time.Date(2026, 12, 7, 5, 2, 30, 0, time.UTC)
	write := func(stampField, verdict string) {
		row, err := rawjson.Encode(map[string]any{
			"v":        json.Number("1"),
			stampField: now.Add(-time.Second).Format(time.RFC3339),
			"verdict":  verdict,
			"instance": "instance-fixture",
			"sinceStart": map[string]any{
				"toolArgChars": json.Number("2216"),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(leaf, "@liveness[_last]"), append(row, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ts", "working")
	if chars, ok := readToolLiveness(filepath.Join(leaf, "@liveness"), "instance-fixture", now); !ok || chars != 2216 {
		t.Fatalf("the ts form read as (%d, %v), want (2216, true)", chars, ok)
	}
	write("at", "working")
	if _, ok := readToolLiveness(filepath.Join(leaf, "@liveness"), "instance-fixture", now); ok {
		t.Fatal("a row without the declared ts member supplied a counter")
	}
	write("ts", "dead")
	if _, ok := readToolLiveness(filepath.Join(leaf, "@liveness"), "instance-fixture", now); ok {
		t.Fatal("a dead instance supplied a counter")
	}
}

// An after hook without a before hook still names a call: the start is derived
// from the same payload rather than leaving the end unexplained.
func TestToolsLogSynthesizesAMissingStartFromTheEnd(t *testing.T) {
	leaf, records, _, log := toolsFixture(t)
	records.payloads[7] = map[string]any{
		"id": "call_7", "tool": "grep", "status": "error",
		"input": map[string]any{"pattern": "x"},
		"error": map[string]any{"message": "failed"},
	}
	records.digests[7] = "digest-after"
	log.Observe("tool.execute.after", 7)

	rows := readTools(t, leaf)
	if len(rows) != 2 || rows[0]["phase"] != "start" || rows[1]["phase"] != "end" {
		t.Fatalf("an end without a start did not produce both rows: %v", rows)
	}
	if rowString(t, rows[1], "status") != "error" {
		t.Fatalf("status = %q, want error", rowString(t, rows[1], "status"))
	}
}

// The input frame knows the tool's name but not its description; the before hook
// does. A start row cannot be amended, so the end row carries what the start
// could not: the tool's own one-line description and the completed input's size.
func TestToolsLogCarriesTheDescriptionForwardToTheEnd(t *testing.T) {
	leaf, records, _, log := toolsFixture(t)
	records.payloads[1] = liveEvent(t, "session.tool.input.started", map[string]any{"id": "call_9", "name": "grep"})
	records.digests[1] = "start"
	records.payloads[2] = map[string]any{
		"id": "call_9", "tool": "grep", "input": map[string]any{"pattern": "x"},
		"info": map[string]any{"description": "Search file contents."},
	}
	records.digests[2] = "before"
	records.payloads[3] = map[string]any{"id": "call_9", "tool": "grep", "status": "completed", "result": map[string]any{}}
	records.digests[3] = "after"
	log.Observe("live.event", 1)
	log.Observe("tool.execute.before", 2)
	log.Observe("tool.execute.after", 3)

	rows := readTools(t, leaf)
	starts, ends := rowsWithPhase(rows, "start"), rowsWithPhase(rows, "end")
	if len(starts) != 1 || len(ends) != 1 {
		t.Fatalf("rows = %v, want one start and one end", rows)
	}
	if _, present := starts[0]["summary"]; present {
		t.Fatalf("the start row claimed a description the frame did not carry: %v", starts[0])
	}
	if rowString(t, ends[0], "summary") != "Search file contents." {
		t.Fatalf("the end row lost the description: %v", ends[0])
	}
	encoded, err := rawjson.Encode(map[string]any{"pattern": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if rowNumber(t, ends[0], "inputBytes") != int64(len(encoded)) {
		t.Fatalf("the end row lost the input size: %v", ends[0])
	}
}

type sequenceSink struct{ next int64 }

func (s *sequenceSink) Emit(string, any, string) (int64, error) {
	s.next++
	return s.next, nil
}

// The live stream is mostly text and reasoning deltas. The projection must not
// read the journal for those: only the tool-input frames can become a row.
func TestToolsSinkFiltersTheHotStreamBeforeReadingTheJournal(t *testing.T) {
	leaf, records, _, log := toolsFixture(t)
	sink := log.Wrap(&sequenceSink{})
	if _, err := sink.Emit("live.event", liveEvent(t, "session.text.delta", map[string]any{"delta": "x"}), "text"); err != nil {
		t.Fatal(err)
	}
	if records.reads != 0 {
		t.Fatalf("an unrelated live frame was read %d times", records.reads)
	}
	records.payloads[2] = liveEvent(t, "session.tool.input.started", map[string]any{"id": "call_10", "name": "grep"})
	records.digests[2] = "digest"
	if _, err := sink.Emit("live.event", records.payloads[2], "tool"); err != nil {
		t.Fatal(err)
	}
	rows := readTools(t, leaf)
	if len(rowsWithPhase(rows, "start")) != 1 {
		t.Fatalf("the tool frame did not become a row: %v", rows)
	}
	if rowNumber(t, rowsWithPhase(rows, "start")[0], "srcSeq") != 2 {
		t.Fatalf("the row cited the wrong sequence: %v", rows)
	}
}

// The envelope's type may come after a body that is megabytes long. The filter
// must still recognize the frame without decoding it.
func TestToolInputFrameSeesATypeAfterALargeBody(t *testing.T) {
	body := strings.Repeat("x", 5000)
	ended := `data: {"data":{"id":"call_big","text":"` + body + `"},"type":"session.tool.input.ended"}` + "\n"
	if !toolInputFrame(ended) {
		t.Fatal("an input.ended frame with its type after a large body was not recognized")
	}
	delta := `data: {"data":{"delta":"` + body + `"},"type":"session.text.delta"}` + "\n"
	if toolInputFrame(delta) {
		t.Fatal("a text delta was mistaken for a tool-input frame")
	}
}

// A retried hook is the same call, not a second one. The plugin retries with the
// same event id and the store returns the same sequence; the observation must not
// project a second start or a second end.
func TestToolsLogDoesNotDuplicateACompletedCallOnRetry(t *testing.T) {
	leaf, records, _, log := toolsFixture(t)
	before := map[string]any{"id": "call_8", "tool": "grep", "input": map[string]any{"pattern": "x"}}
	after := map[string]any{"id": "call_8", "tool": "grep", "status": "completed", "result": map[string]any{"content": []any{}}}
	records.payloads[1] = before
	records.digests[1] = "before"
	records.payloads[2] = after
	records.digests[2] = "after"
	records.payloads[3] = after
	records.digests[3] = "after-again"
	log.Observe("tool.execute.before", 1)
	log.Observe("tool.execute.after", 2)
	log.Observe("tool.execute.after", 2)
	log.Observe("tool.execute.after", 3)

	rows := readTools(t, leaf)
	if len(rowsWithPhase(rows, "start")) != 1 {
		t.Fatalf("a retry produced a second start: %v", rows)
	}
	if len(rowsWithPhase(rows, "end")) != 1 {
		t.Fatalf("a retry produced a second end: %v", rows)
	}
}

// A projecting row must cite the journal it was actually written from, including
// its redaction. This drives the real store through the sink wrapper: the row's
// digest is the digest of the retained bytes, not of the caller's unredacted map.
func TestToolsSinkCitesTheRealJournalEntry(t *testing.T) {
	leaf := t.TempDir()
	state := t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := journal.Create(state, "run-1", "reviewer", "host-1", redact.NewRedactor([]string{"fixture-secret-value"}))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	log := newToolsLog(leaf, store, toolsIdentity{
		Issue: "ayode-institute/klipspringer#2", Agent: "agent", Step: "step", Instance: "instance",
		Run: "host/router/1", Host: "host",
	}, time.Second)
	if log == nil {
		t.Fatal("a leaf did not enable the tool log")
	}
	log.appendRow = appendPlainRow
	sink := log.Wrap(store)
	payload := map[string]any{"id": "call_real", "tool": "grep", "input": map[string]any{"pattern": "fixture-secret-value"}}
	sequence, err := sink.Emit("tool.execute.before", payload, "tool-before-real")
	if err != nil {
		t.Fatal(err)
	}
	rows := readTools(t, leaf)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want one start", len(rows))
	}
	if rowNumber(t, rows[0], "srcSeq") != sequence {
		t.Fatalf("srcSeq = %d, want the acknowledged sequence %d", rowNumber(t, rows[0], "srcSeq"), sequence)
	}
	digest, err := store.PayloadDigest(sequence)
	if err != nil {
		t.Fatal(err)
	}
	if rowString(t, rows[0], "srcDigest") != digest {
		t.Fatalf("srcDigest = %q, want %q", rowString(t, rows[0], "srcDigest"), digest)
	}
	body, err := os.ReadFile(filepath.Join(leaf, "@tools"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "fixture-secret-value") {
		t.Fatal("the redacted input reached the leaf row")
	}
}

// Without a leaf there is no address to write to.
func TestToolsLogWritesNothingWithoutALeaf(t *testing.T) {
	if log := newToolsLog("", &toolsJournal{}, toolsIdentity{}, time.Second); log != nil {
		t.Fatal("an empty leaf enabled the tool log")
	}
	var log *toolsLog
	log.Observe("tool.execute.before", 1) // a nil receiver must be inert
	log.Sample()
	if failures := log.Failures(); failures != 0 {
		t.Fatalf("a disabled log counted %d failures", failures)
	}
}

// A leaf lives inside the Sassaby mount in production. The collection is a plain
// append into that leaf, so the writer must work through the mounted namespace,
// not only against a temporary directory.
func TestToolsLogAppendsIntoARealSassabyLeaf(t *testing.T) {
	mount, _ := testutil.Mount(t)
	leaf := filepath.Join(mount, "fixture-project", "00", "00", "00", "02", "fixture-project-00000002")
	if err := os.MkdirAll(leaf, 0o700); err != nil {
		t.Fatalf("the mount did not accept the issue leaf: %v", err)
	}
	records := &toolsJournal{payloads: map[int64]any{}, digests: map[int64]string{}}
	log := newToolsLog(leaf, records, toolsIdentity{Agent: "agent", Step: "step", Instance: "instance"}, time.Second)
	if log == nil {
		t.Fatal("a leaf did not enable the tool log")
	}
	records.payloads[1] = map[string]any{"id": "call_mount", "tool": "grep", "input": map[string]any{"pattern": "x"}}
	records.digests[1] = "digest"
	records.payloads[2] = map[string]any{"id": "call_mount", "tool": "grep", "status": "completed", "result": map[string]any{"content": []any{}}}
	records.digests[2] = "digest-end"
	log.Observe("tool.execute.before", 1)
	log.Observe("tool.execute.after", 2)
	body, err := os.ReadFile(filepath.Join(leaf, "@tools"))
	if err != nil {
		t.Fatalf("the mounted collection is not readable: %v", err)
	}
	// Two appends through `[_count]` must leave two rows, followed by Sassaby's
	// own version trailer.
	if strings.Count(string(body), `"callId":"call_mount"`) != 2 || !strings.Contains(string(body), `"phase":"start"`) || !strings.Contains(string(body), `"phase":"end"`) {
		t.Fatalf("the mounted collection did not retain both appends:\n%s", body)
	}
	if failures := log.Failures(); failures != 0 {
		t.Fatalf("the mounted append lost %d rows", failures)
	}
}

func writeToolRow(t *testing.T, leaf string, row map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(filepath.Join(leaf, "@tools"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(append(encoded, '\n')); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

// A capture or collect restart must continue an open call, not write a second
// start or forget the characters already published.
func TestToolsLogResumesAnOpenCall(t *testing.T) {
	leaf, records, clock, log := toolsFixture(t)
	instance := "034659s212925Z-513796"
	stamped := clock.Now().UTC().Format(time.RFC3339Nano)
	writeToolRow(t, leaf, map[string]any{
		"v": 1, "instance": instance, "callId": "call_resume", "tool": "patch",
		"phase": "start", "ts": stamped,
	})
	writeToolRow(t, leaf, map[string]any{
		"v": 1, "instance": instance, "callId": "call_resume", "tool": "patch",
		"phase": "input", "ts": stamped, "inputCharsSoFar": 100, "elapsedMs": 10000, "source": "@liveness",
	})
	writeLivenessFor(t, leaf, instance, clock.Now(), 150)
	log.Resume()

	clock.Advance(10 * time.Second)
	writeLivenessFor(t, leaf, instance, clock.Now(), 180)
	log.Sample()

	rows := readTools(t, leaf)
	if starts := rowsWithPhase(rows, "start"); len(starts) != 1 {
		t.Fatalf("a resumed call wrote a second start: %v", starts)
	}
	inputs := rowsWithPhase(rows, "input")
	if len(inputs) != 2 {
		t.Fatalf("input rows = %d, want the historical row and the resumed one: %v", len(inputs), inputs)
	}
	if got := rowNumber(t, inputs[1], "inputCharsSoFar"); got != 130 {
		t.Fatalf("resumed inputCharsSoFar = %d, want 130 (history 100 + growth 30)", got)
	}
	_ = records
}

// Storage-v2 reads the progress counter from Blesbok's atomic liveness.json,
// not from a @liveness collection in the Sassaby leaf.
func TestToolsLogReadsTheLocalLivenessSnapshot(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(dir, "liveness.json")
	write := func(chars int64) {
		body, _ := json.Marshal(map[string]any{
			"v": 1, "ts": time.Now().UTC().Format(time.RFC3339Nano), "instance": "instance-1",
			"verdict": "working", "sinceStart": map[string]any{"toolArgChars": chars},
		})
		if err := os.WriteFile(livePath, append(body, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(100)
	records := &toolsJournal{payloads: map[int64]any{}, digests: map[int64]string{}}
	log := newToolsLogFile(filepath.Join(dir, "tools.jsonl"), livePath, records, toolsIdentity{
		Issue: "ayode-institute/klipspringer#2", Agent: "agent", Step: "step", Instance: "instance-1",
		Run: "host/date/run", Host: "host",
	}, time.Second)
	if log == nil {
		t.Fatal("local tools log did not start")
	}
	log.begin("call_1", "shell", 0, nil, "", time.Now())
	write(140)
	log.Sample()
	body, err := os.ReadFile(filepath.Join(dir, "tools.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"phase":"input"`) || !strings.Contains(string(body), `"inputCharsSoFar":40`) {
		t.Fatalf("local liveness growth was not projected: %s", body)
	}
}

// A call whose arguments never finished is reported; one that is running, one
// that ended, and one still inside the limit are not.
func TestStalledReportsACallWhoseArgumentsNeverFinished(t *testing.T) {
	now := time.Now()
	entry := func(id string, started time.Time, inputEnded, executing, ended bool) *toolCall {
		return &toolCall{id: id, tool: "api-check_run_specs", startedAt: started,
			inputEnded: inputEnded, executing: executing, ended: ended}
	}
	log := &toolsLog{calls: map[string]*toolCall{
		"old":      entry("old", now.Add(-4*time.Minute), false, false, false),
		"running":  entry("running", now.Add(-20*time.Minute), true, true, false),
		"finished": entry("finished", now.Add(-20*time.Minute), true, true, true),
		"fresh":    entry("fresh", now.Add(-30*time.Second), false, false, false),
	}, lastCall: "old"}
	tool, phase, age, ok := log.stalled(now)
	if !ok || tool != "api-check_run_specs" || phase != "start" {
		t.Fatalf("stalled = %q %q %v %v", tool, phase, age, ok)
	}
	if age < 4*time.Minute {
		t.Fatalf("age = %v", age)
	}

	// An input phase that stopped growing is a broken stream...
	quiet := &toolCall{id: "input", tool: "api-check_run_specs", startedAt: now.Add(-10 * time.Minute),
		grownAt: now.Add(-5 * time.Minute), inputEnded: true}
	log.calls = map[string]*toolCall{"input": quiet}
	log.lastCall = "input"
	if _, phase, _, ok := log.stalled(now); !ok || phase != "input" {
		t.Fatalf("an input-phase stall = %q %v", phase, ok)
	}

	// ... but a long command that is still streaming characters is not: the call
	// has been open far past the limit, and it is moving.
	streaming := &toolCall{id: "streaming", tool: "shell", startedAt: now.Add(-10 * time.Minute),
		grownAt: now.Add(-2 * time.Second), inputEnded: false}
	log.calls = map[string]*toolCall{"streaming": streaming}
	log.lastCall = "streaming"
	if _, _, _, ok := log.stalled(now); ok {
		t.Fatal("a call that is still streaming was reported as a broken stream")
	}

	log.calls = map[string]*toolCall{"running": entry("running", now.Add(-20*time.Minute), true, true, false)}
	log.lastCall = "running"
	if _, _, _, ok := log.stalled(now); ok {
		t.Fatal("a running tool was reported as a broken stream")
	}
}

// A command is not stalled while anything is streaming. The call's own growth
// is one clock; the instance's progress record is the other, and it advances for
// reasoning and for another call's arguments, so a quiet call under a live
// stream must not be stopped.
func TestStalledMeasuresSilenceNotAge(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	path := filepath.Join(dir, "liveness.json")
	publish := func(lastProgress time.Time) {
		body := `{"ts":"` + now.UTC().Format(time.RFC3339Nano) + `","verdict":"working","instance":"inst","lastProgressAt":"` +
			lastProgress.UTC().Format(time.RFC3339Nano) + `"}`
		if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entry := &toolCall{id: "c", tool: "shell", startedAt: now.Add(-20 * time.Minute),
		grownAt: now.Add(-5 * time.Minute), inputEnded: false}
	log := &toolsLog{path: filepath.Join(dir, "tools.jsonl"), livenessFile: path,
		identity: toolsIdentity{Instance: "inst"}, now: func() time.Time { return now },
		calls: map[string]*toolCall{"c": entry}, lastCall: "c"}

	// The call has not grown for five minutes, but the instance moved 30s ago.
	publish(now.Add(-30 * time.Second))
	if _, _, _, ok := log.stalled(now); ok {
		t.Fatal("a call under a streaming instance was reported as stalled")
	}

	// The instance itself went quiet four minutes ago: the silence is the stall,
	// and it is measured from the last movement, not from the call's start.
	publish(now.Add(-4 * time.Minute))
	tool, phase, age, ok := log.stalled(now)
	if !ok || tool != "shell" || phase != "input" {
		t.Fatalf("stalled = %q %q %v", tool, phase, ok)
	}
	if age < 3*time.Minute+50*time.Second || age > 4*time.Minute+10*time.Second {
		t.Fatalf("silence = %v, want about 4m", age)
	}
}

// A call whose arguments completed belongs to the tool: a suite may run for
// many minutes, and the record itself says the input was submitted.
func TestStalledSparesACallWhoseInputCompleted(t *testing.T) {
	now := time.Now()
	bytes := int64(1076)
	call := &toolCall{id: "c", tool: "api-check_run_specs", startedAt: now.Add(-20 * time.Minute),
		inputEnded: true, inputBytes: &bytes}
	log := &toolsLog{calls: map[string]*toolCall{"c": call}, lastCall: "c"}
	if _, _, _, ok := log.stalled(now); ok {
		t.Fatal("a submitted call was reported as a broken stream")
	}
}

// Executing calls are bounded by the configured tool execution limit. A call
// that is still streaming arguments has its own silence window, while a call
// already handed to its tool may run up to the execution budget and no longer.
func TestStalledBoundsExecutingCallsByTheExecutionLimit(t *testing.T) {
	now := time.Now()
	bytes := int64(1076)
	executing := &toolCall{id: "c", tool: "puppeteer_puku", startedAt: now.Add(-3 * time.Hour),
		execStarted: now.Add(-2*time.Hour - time.Second), inputEnded: true, inputBytes: &bytes, executing: true}
	log := &toolsLog{executionLimit: 2 * time.Hour, calls: map[string]*toolCall{"c": executing}, lastCall: "c"}
	tool, phase, age, ok := log.stalled(now)
	if !ok || tool != "puppeteer_puku" || phase != "run" || age < 2*time.Hour {
		t.Fatalf("stalled = %q %q %v %v", tool, phase, age, ok)
	}
	// Inside the execution budget a long suite is legitimate work.
	executing.execStarted = now.Add(-35 * time.Minute)
	if _, _, _, ok := log.stalled(now); ok {
		t.Fatal("a tool inside its execution budget was reported as stalled")
	}
	// A submitted call whose before hook was lost is still bounded by the
	// execution limit once the session.tool.called identity recorded its input.
	submitted := &toolCall{id: "c", tool: "api-check_run_specs", startedAt: now.Add(-3 * time.Hour),
		inputEnded: true, inputBytes: &bytes}
	log.calls = map[string]*toolCall{"c": submitted}
	if _, phase, _, ok := log.stalled(now); !ok || phase != "run" {
		t.Fatalf("a submitted call beyond the limit = %q %v", phase, ok)
	}
}

// ActiveCalls exposes the executing phase and the call's age so status and
// diagnostics can distinguish a long legitimate tool from a wedged one.
func TestActiveCallsReportsExecutingPhaseAndAge(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	log := &toolsLog{now: func() time.Time { return now }, calls: map[string]*toolCall{
		"c1": {id: "c1", tool: "shell", startedAt: now.Add(-90 * time.Second), grownAt: now.Add(-80 * time.Second),
			execStarted: now.Add(-70 * time.Second), startWritten: true, inputEnded: true, executing: true},
	}}
	calls := log.ActiveCalls()
	if len(calls) != 1 || calls[0].Phase != "run" || calls[0].AgeMs == nil || *calls[0].AgeMs != 90000 {
		t.Fatalf("active calls = %+v", calls)
	}
}
