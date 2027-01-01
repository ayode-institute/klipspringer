// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ayode-institute/klipspringer/internal/collector"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/rawjson"
)

// toolsEvery is how often an open tool input is sampled. It is a variable so a
// test can observe the cadence without waiting ten seconds for it.
var toolsEvery = 10 * time.Second

// toolLivenessFresh bounds how old the @liveness row may be before its counter
// is treated as unavailable. Three liveness samples: one missed write is not a
// verdict, and a row from a stopped instance must not become the next
// instance's baseline.
var toolLivenessFresh = 30 * time.Second

// payloadJournal is the part of the run journal the tools projection reads: the
// payload of one sequence, and the digest of the bytes the journal retained for
// it. *journal.Store is the production implementation.
type payloadJournal interface {
	Read(int64) (any, error)
	PayloadDigest(int64) (string, error)
}

// toolsIdentity is the launch identity every row carries. It is supplied, never
// derived from the leaf: one writer implements the address, and this is not it.
type toolsIdentity struct {
	Issue    string
	Agent    string
	Step     string
	Instance string
	Run      string
	Host     string
}

// toolsLog projects tool lifecycle events into one append-only collection. In
// legacy mode the collection is <leaf>/@tools; in storage-v2 mode it is the
// local JSONL file named by the constructor.
//
// The file is ONE append-only collection for the run, not a segment per sample:
// one row per call phase, carrying the sequence and digest of the journal row it
// projects. The in-flight rows are the reason this exists — an input that is
// still being generated is where an agent looks dead while it is working, and
// the event stream publishes nothing between input.started and input.ended. Those
// rows therefore take their growth from the @liveness record in the same leaf
// (the one source that does advance during an input) and carry no srcSeq: they
// are not the projection of a journal row.
type toolsLog struct {
	mu             sync.Mutex
	leaf           string
	path           string
	livenessFile   string
	journal        payloadJournal
	identity       toolsIdentity
	every          time.Duration
	executionLimit time.Duration
	now            func() time.Time
	appendRow      func(string, any) error
	calls          map[string]*toolCall
	lastCall       string
	failures       int
}

type toolCall struct {
	id            string
	tool          string
	startedAt     time.Time
	execStarted   time.Time
	baseline      int64
	baselineKnown bool
	lastChars     int64
	// grownAt is when the arguments last moved: the start of the call, then each
	// time the streamed character count rose. A call in its input phase is alive
	// while it is moving, however long the command it is describing.
	grownAt      time.Time
	startWritten bool
	inputEnded   bool
	executing    bool
	ended        bool
	inputBytes   *int64
	inputSHA256  string
	summary      string
}

// toolsRow is the shared shape of all three phases. Fields that do not apply
// are omitted, so each row states its own phase and nothing else. No input body,
// output body, credential or prompt text is ever part of this shape.
type toolsRow struct {
	V         int    `json:"v"`
	SrcSeq    int64  `json:"srcSeq,omitempty"`
	SrcDigest string `json:"srcDigest,omitempty"`
	TS        string `json:"ts"`
	Issue     string `json:"issue"`
	Agent     string `json:"agent"`
	Step      string `json:"step"`
	Instance  string `json:"instance"`
	Run       string `json:"run"`
	Host      string `json:"host"`
	CallID    string `json:"callId"`
	Tool      string `json:"tool,omitempty"`
	Phase     string `json:"phase"`

	InputBytes  *int64 `json:"inputBytes,omitempty"`
	InputSHA256 string `json:"inputSha256,omitempty"`
	Summary     string `json:"summary,omitempty"`

	InputCharsSoFar *int64 `json:"inputCharsSoFar,omitempty"`
	ElapsedMs       *int64 `json:"elapsedMs,omitempty"`
	Source          string `json:"source,omitempty"`

	Status      string `json:"status,omitempty"`
	DurationMs  *int64 `json:"durationMs,omitempty"`
	OutputBytes *int64 `json:"outputBytes,omitempty"`
	Truncated   *bool  `json:"truncated,omitempty"`
	// ExitCode is a number when the tool reported one and an explicit null when
	// it did not: a reader distinguishing "no process" from "exit 0" needs the
	// difference, and omitting the field would erase it.
	ExitCode any `json:"exitCode,omitempty"`
}

// newToolsLog builds the legacy writer: rows are appended to <leaf>/@tools and
// the in-flight growth is read from the same leaf's @liveness collection. An
// empty leaf is the off state: an instance that was not told where to write must
// not invent an address.
func newToolsLog(leaf string, journal payloadJournal, identity toolsIdentity, every time.Duration) *toolsLog {
	if strings.TrimSpace(leaf) == "" || journal == nil {
		return nil
	}
	if every <= 0 {
		every = toolsEvery
	}
	return &toolsLog{leaf: leaf, path: filepath.Join(leaf, "@tools"), livenessFile: "", journal: journal, identity: identity, every: every, executionLimit: toolExecutionLimit(), now: time.Now, appendRow: appendAgentRow, calls: map[string]*toolCall{}}
}

// newToolsLogFile builds the storage-v2 writer: rows are appended to one local
// JSONL file and the in-flight growth is read from Blesbok's state/liveness.json.
// A missing liveness file is not fatal; only the input-growth rows depend on it.
func newToolsLogFile(path, livenessFile string, journal payloadJournal, identity toolsIdentity, every time.Duration) *toolsLog {
	if strings.TrimSpace(path) == "" || journal == nil {
		return nil
	}
	if every <= 0 {
		every = toolsEvery
	}
	return &toolsLog{path: path, livenessFile: livenessFile, journal: journal, identity: identity, every: every, executionLimit: toolExecutionLimit(), now: time.Now, appendRow: appendJSONL, calls: map[string]*toolCall{}}
}

// appendJSONL appends one row to a local telemetry file. The parent is opened as
// a pinned private directory and the file is refused if it is a symlink, so a
// replaced pathname cannot redirect telemetry outside the log directory.
func appendJSONL(path string, row any) error {
	encoded, err := json.Marshal(row)
	if err != nil {
		return err
	}
	dir, err := owned.OpenDirectory(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	file, err := dir.OpenFile(filepath.Base(path), os.O_WRONLY|os.O_APPEND|os.O_CREATE)
	if err != nil {
		return err
	}
	n, writeErr := file.Write(append(encoded, '\n'))
	if writeErr == nil && n != len(encoded)+1 {
		writeErr = io.ErrShortWrite
	}
	return errors.Join(writeErr, file.Close())
}

// Wrap observes every event the collector acknowledges. The observation happens
// after the journal write succeeded, so a row with srcSeq always names a durable
// journal record. A failed emit writes nothing here.
func (t *toolsLog) Wrap(next collector.Sink) collector.Sink {
	if t == nil {
		return next
	}
	return toolsSink{next: next, log: t}
}

type toolsSink struct {
	next collector.Sink
	log  *toolsLog
}

func (s toolsSink) Emit(kind string, data any, id string) (int64, error) {
	sequence, err := s.next.Emit(kind, data, id)
	if err == nil && s.log.relevant(kind, data) {
		s.log.Observe(kind, sequence)
	}
	return sequence, err
}

// relevant is the hot-path filter. The live stream carries every provider delta;
// only the three tool-input frames can become a row, so the writer must not read
// and decode the journal for the text and reasoning frames that dominate it. The
// filter reads the frame the caller passed (its type is not secret) and only a
// bounded prefix of it; the row itself is still projected from the journaled,
// redacted payload.
func (t *toolsLog) relevant(kind string, data any) bool {
	if t == nil {
		return false
	}
	switch kind {
	case "tool.execute.before", "tool.execute.after":
		return true
	case "live.event":
		payload, ok := data.(map[string]any)
		if !ok {
			return false
		}
		raw, _ := payload["sse"].(string)
		return toolInputFrame(raw)
	}
	return false
}

// toolInputFrame recognizes the three envelope types that open, close or fix a
// tool input. It matches the exact type strings in a bounded head and tail of the
// frame rather than decoding it: the filter runs on every streamed delta, and a
// nested "type" field in the payload must not be mistaken for the envelope's own.
// The envelope places its type first or last, so either window sees it even when
// a completed input body is megabytes long.
func toolInputFrame(raw string) bool {
	data := sseData(raw)
	if data == "" {
		return false
	}
	const window = 2048
	head, tail := data, ""
	if len(head) > window {
		head = head[:window]
	}
	if len(data) > window {
		tail = data[len(data)-window:]
	}
	for _, marker := range []string{
		`"type":"session.tool.input.started"`,
		`"type":"session.tool.input.ended"`,
		`"type":"session.tool.called"`,
	} {
		if strings.Contains(head, marker) || strings.Contains(tail, marker) {
			return true
		}
	}
	return false
}

// Observe projects one journaled event. It is deliberately total: a malformed or
// unrelated event is not an error, because the capture stream is the provider's
// and this projection must not fail the run for a row it cannot interpret.
func (t *toolsLog) Observe(kind string, sequence int64) {
	if t == nil || sequence <= 0 {
		return
	}
	switch kind {
	case "live.event", "tool.execute.before", "tool.execute.after":
	default:
		return
	}
	value, err := t.journal.Read(sequence)
	if err != nil {
		t.fail()
		return
	}
	payload, ok := value.(map[string]any)
	if !ok {
		return
	}
	switch kind {
	case "live.event":
		t.observeLive(sequence, payload)
	case "tool.execute.before":
		t.observeBefore(sequence, payload)
	case "tool.execute.after":
		t.observeAfter(sequence, payload)
	}
}

func (t *toolsLog) observeLive(sequence int64, payload map[string]any) {
	raw, _ := payload["sse"].(string)
	event, ok := sseEvent(raw)
	if !ok {
		return
	}
	kind, _ := event["type"].(string)
	data, _ := event["data"].(map[string]any)
	if data == nil {
		return
	}
	switch kind {
	case "session.tool.input.started":
		// The start of the generation, which is the moment the incident could
		// not see. The name is known here; the size and digest are not, and this
		// row must never pretend they are.
		t.begin(rowText(data, "id"), rowText(data, "name"), sequence, nil, "", t.now())
	case "session.tool.input.ended":
		t.endInput(rowText(data, "id"))
	case "session.tool.called":
		// The model has finished the arguments and the tool is about to run. If
		// the started frame was lost, this is the first complete identity; it is
		// still a start, and it can carry the input size and digest.
		id := rowText(data, "id")
		t.mu.Lock()
		t.beginLocked(id, "", sequence, data["input"], "", t.now())
		if call := t.calls[id]; call != nil {
			call.inputEnded = true
		}
		t.mu.Unlock()
	}
}

func (t *toolsLog) observeBefore(sequence int64, payload map[string]any) {
	id := rowText(payload, "id")
	tool := rowText(payload, "tool")
	summary := toolSummary(payload["info"])
	at := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.beginLocked(id, tool, sequence, payload["input"], summary, at)
	if call := t.calls[id]; call != nil {
		call.executing = true
		call.inputEnded = true
		call.execStarted = at
	}
}

func (t *toolsLog) observeAfter(sequence int64, payload map[string]any) {
	id := rowText(payload, "id")
	if id == "" {
		return
	}
	at := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	call := t.calls[id]
	if call != nil && call.ended {
		// A retry is the same call, not a second end. The store returns the same
		// sequence for the same event id, and the plugin retries with that id, so
		// this is the normal path after a lost acknowledgement.
		return
	}
	if call == nil {
		// An end without its start would otherwise leave the call invisible. The
		// after payload carries the input, so the start can still be truthful.
		t.beginLocked(id, rowText(payload, "tool"), sequence, payload["input"], "", at)
		call = t.calls[id]
	}
	if call == nil {
		return
	}
	if call.tool == "" {
		call.tool = rowText(payload, "tool")
	}
	if call.inputSHA256 == "" {
		call.inputBytes, call.inputSHA256 = inputIdentity(payload["input"])
	}
	status := rowText(payload, "status")
	if status == "completed" {
		status = "ok"
	}
	if status == "" {
		status = "error"
	}
	row := t.row("end", id, call.tool, at)
	row.SrcSeq, row.SrcDigest = sequence, t.digest(sequence)
	row.Status = status
	if !call.execStarted.IsZero() {
		duration := at.Sub(call.execStarted).Milliseconds()
		row.DurationMs = &duration
	}
	output := resultBytes(payload["result"])
	row.OutputBytes = &output
	truncated := toolTruncated(payload["result"])
	row.Truncated = &truncated
	row.ExitCode = json.RawMessage("null")
	if code, ok := toolExitCode(payload["result"]); ok {
		row.ExitCode = code
	}
	row.InputBytes, row.InputSHA256 = call.inputBytes, call.inputSHA256
	row.Summary = call.summary
	t.appendLocked(row)
	// Keep the tombstone, not the call: a retried after hook must find the call
	// already ended rather than project a second start and end.
	call.ended = true
	t.pruneLocked()
}

// pruneLocked bounds the tombstone set. Completed calls are kept only long enough
// to absorb a retry; a run with tens of thousands of calls must not accumulate
// them forever.
func (t *toolsLog) pruneLocked() {
	const bound = 4096
	if len(t.calls) <= bound {
		return
	}
	for id, call := range t.calls {
		if call.ended {
			delete(t.calls, id)
		}
	}
}

// Sample writes one in-flight row for the single open input. With more than one
// open input the growth cannot be attributed, so the sample is skipped rather
// than assigned to a guess.
func (t *toolsLog) Sample() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var open *toolCall
	for _, call := range t.calls {
		if !call.startWritten || call.inputEnded || call.executing {
			continue
		}
		if open != nil {
			return
		}
		open = call
	}
	if open == nil {
		return
	}
	chars, ok := t.livenessLocked()
	if !ok {
		return
	}
	if !open.baselineKnown {
		// The counter was not readable when the call started. Taking the first
		// readable sample as the baseline is the honest option: the alternative
		// would attribute every earlier character of the run to this tool. A
		// resumed call keeps the chars it already published, so the baseline is
		// shifted by them: the next growth continues from that value rather than
		// restarting at zero.
		open.baseline = chars - open.lastChars
		if open.baseline < 0 {
			open.baseline, open.lastChars = chars, 0
		}
		open.baselineKnown = true
		return
	}
	difference := chars - open.baseline
	if difference <= open.lastChars {
		// Strictly increasing is the acceptance shape: a sample that repeats the
		// previous value is not growth and must not be written as if it were.
		return
	}
	at := t.now()
	elapsed := at.Sub(open.startedAt).Milliseconds()
	row := t.row("input", open.id, open.tool, at)
	row.InputCharsSoFar = &difference
	row.ElapsedMs = &elapsed
	row.Source = "@liveness"
	open.lastChars = difference
	open.grownAt = at
	t.appendLocked(row)
}

// toolsResumeRow is the slice of an existing @tools row a restart needs to
// reconstruct an open call.
type toolsResumeRow struct {
	Instance        string `json:"instance"`
	CallID          string `json:"callId"`
	Tool            string `json:"tool"`
	Phase           string `json:"phase"`
	TS              string `json:"ts"`
	InputBytes      *int64 `json:"inputBytes"`
	InputSHA256     string `json:"inputSha256"`
	Summary         string `json:"summary"`
	InputCharsSoFar *int64 `json:"inputCharsSoFar"`
}

// ActiveCalls returns the tool calls that have started and have not ended.
// It is the observer's in-memory view of the same lifecycle feed status reads.
func (t *toolsLog) ActiveCalls() []ActiveToolCall {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	calls := make([]ActiveToolCall, 0, len(t.calls))
	now := time.Now
	if t.now != nil {
		now = t.now
	}
	for _, call := range t.calls {
		if call == nil || call.ended || !call.startWritten || call.startedAt.IsZero() {
			continue
		}
		phase := "start"
		if !call.grownAt.IsZero() {
			phase = "input"
		}
		if call.executing || (call.inputEnded && call.inputBytes != nil) {
			phase = "run"
		}
		active := ActiveToolCall{
			CallID: call.id, Tool: call.tool, Phase: phase,
			TS: call.startedAt.UTC().Format(time.RFC3339Nano),
		}
		if age := now().Sub(call.startedAt); age > 0 {
			ms := age.Milliseconds()
			active.AgeMs = &ms
		}
		calls = append(calls, active)
	}
	return sortedActiveCalls(calls)
}

// Resume reconstructs open calls from the leaf's existing @tools rows. Capture
// and collect can restart while an input is open; a fresh map would write a
// second start row or lose the growth already published. Ended calls are not
// restored: a retry of one is far older than the restart window, and keeping
// every historical call would make the map grow with the issue.
func (t *toolsLog) Resume() {
	if t == nil {
		return
	}
	data, err := readCollectionTail(t.path)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var row toolsResumeRow
		decoder := json.NewDecoder(strings.NewReader(strings.TrimSpace(line)))
		decoder.UseNumber()
		if decoder.Decode(&row) != nil || row.Instance != t.identity.Instance || row.CallID == "" {
			continue
		}
		switch row.Phase {
		case "start":
			started, err := time.Parse(time.RFC3339Nano, row.TS)
			if err != nil {
				started = t.now()
			}
			t.calls[row.CallID] = &toolCall{
				id: row.CallID, tool: row.Tool, startedAt: started, startWritten: true,
				inputBytes: row.InputBytes, inputSHA256: row.InputSHA256, summary: row.Summary,
			}
		case "input":
			if call := t.calls[row.CallID]; call != nil && row.InputCharsSoFar != nil {
				call.lastChars = *row.InputCharsSoFar
				call.inputEnded = false
				// The row's time is when the arguments last moved, so a resumed
				// call is measured for movement from there rather than from a
				// start that may be many minutes old.
				if grown, err := time.Parse(time.RFC3339Nano, row.TS); err == nil {
					call.grownAt = grown
				}
			}
		case "end":
			delete(t.calls, row.CallID)
		}
	}
	for _, call := range t.calls {
		if chars, ok := t.livenessLocked(); ok {
			call.baseline = chars - call.lastChars
			if call.baseline < 0 {
				call.baseline, call.lastChars = chars, 0
			}
			call.baselineKnown = true
		}
	}
}

// Run samples on the supervisor's own timer, independent of the agent's turn
// loop: a wedged turn must not stop the samples that reveal it.
func (t *toolsLog) Run(ctx context.Context) {
	if t == nil {
		return
	}
	ticker := time.NewTicker(t.every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.Sample()
		}
	}
}

// begin records a call and writes its start row once. Seeing the same call
// twice is identity, not content: the second sighting updates what it can and
// never writes a second start.
func (t *toolsLog) begin(id, tool string, sequence int64, input any, summary string, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.beginLocked(id, tool, sequence, input, summary, at)
}

func (t *toolsLog) beginLocked(id, tool string, sequence int64, input any, summary string, at time.Time) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	call := t.calls[id]
	if call != nil && call.ended {
		// The call is already closed; a late or retried start cannot reopen it.
		return
	}
	if call == nil {
		call = &toolCall{id: id, tool: tool, startedAt: at, grownAt: at}
		t.lastCall = id
		if chars, ok := t.livenessLocked(); ok {
			call.baseline, call.baselineKnown = chars, true
		}
		t.calls[id] = call
	}
	if call.tool == "" {
		call.tool = tool
	}
	if summary != "" && call.summary == "" {
		call.summary = summary
	}
	if call.inputSHA256 == "" {
		call.inputBytes, call.inputSHA256 = inputIdentity(input)
	}
	if call.startWritten {
		return
	}
	call.startWritten = true
	row := t.row("start", id, call.tool, at)
	row.SrcSeq, row.SrcDigest = sequence, t.digest(sequence)
	row.InputBytes, row.InputSHA256, row.Summary = call.inputBytes, call.inputSHA256, call.summary
	t.appendLocked(row)
}

func (t *toolsLog) endInput(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if call := t.calls[id]; call != nil {
		call.inputEnded = true
	}
}

func (t *toolsLog) row(phase, id, tool string, at time.Time) toolsRow {
	return toolsRow{
		V:        1,
		TS:       at.UTC().Format(time.RFC3339Nano),
		Issue:    t.identity.Issue,
		Agent:    t.identity.Agent,
		Step:     t.identity.Step,
		Instance: t.identity.Instance,
		Run:      t.identity.Run,
		Host:     t.identity.Host,
		CallID:   id,
		Tool:     tool,
		Phase:    phase,
	}
}

func (t *toolsLog) digest(sequence int64) string {
	digest, err := t.journal.PayloadDigest(sequence)
	if err != nil {
		t.failures++
		return ""
	}
	return digest
}

// appendLocked writes one row. A leaf that cannot be written is counted, never
// fatal: the run's evidence is the journal, and the agent must not stop working
// because a projection file failed.
func (t *toolsLog) appendLocked(row toolsRow) {
	if err := t.appendRow(t.path, row); err != nil {
		t.failures++
	}
}

func (t *toolsLog) fail() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failures++
}

// Failures reports how many rows this projection lost. It is read by tests; a
// run does not turn a lost projection into a failed capture.
func (t *toolsLog) Failures() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.failures
}

// livenessLocked reads the progress counter from the same run's liveness
// record. The record is Blesbok's: this writer consumes it and never recomputes
// its source. In storage-v2 mode it is the atomic state/liveness.json; in legacy
// mode it is the leaf's @liveness collection.
func (t *toolsLog) livenessLocked() (int64, bool) {
	if t.livenessFile != "" {
		return readLivenessFile(t.livenessFile, t.identity.Instance, t.now())
	}
	return readToolLiveness(filepath.Join(t.leaf, "@liveness"), t.identity.Instance, t.now())
}

// toolLiveness is the slice of a liveness row this writer needs. The instance is
// not optional: worker and observer instances share the leaf, and a row that
// cannot name its instance cannot be attributed to this call.
type toolLiveness struct {
	TS             string `json:"ts"`
	Verdict        string `json:"verdict"`
	Instance       string `json:"instance"`
	LastProgressAt string `json:"lastProgressAt"`
	SinceStart     struct {
		ToolArgChars json.Number `json:"toolArgChars"`
	} `json:"sinceStart"`
}

// moved reports when the instance last produced anything, from the same record
// the argument counter comes from. This is the turn-level signal: while it
// advances the model is streaming reasoning, content or arguments, and the
// stream that will feed an open call is still open.
func (row toolLiveness) moved(instance string, now time.Time) (time.Time, bool) {
	if row.Instance != instance || row.Verdict == "dead" || row.LastProgressAt == "" {
		return time.Time{}, false
	}
	stamped, err := time.Parse(time.RFC3339Nano, row.LastProgressAt)
	if err != nil {
		stamped, err = time.Parse(time.RFC3339, row.LastProgressAt)
		if err != nil {
			return time.Time{}, false
		}
	}
	if stamped.After(now.Add(5 * time.Second)) {
		return time.Time{}, false
	}
	return stamped, true
}

// progressLocked reads when the instance last moved. The record is the one the
// argument samples come from; an unreadable record is not evidence of silence,
// so a missing time says nothing and the call is judged on its own growth.
func (t *toolsLog) progressLocked() (time.Time, bool) {
	path := t.livenessFile
	if path == "" {
		path = filepath.Join(t.leaf, "@liveness[_last]")
	}
	file, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	decoder.UseNumber()
	var row toolLiveness
	if err := decoder.Decode(&row); err != nil {
		return time.Time{}, false
	}
	return row.moved(t.identity.Instance, t.now())
}

func (row toolLiveness) chars(instance string, now time.Time) (int64, bool) {
	if row.Instance != instance || row.Verdict == "dead" {
		return 0, false
	}
	if row.TS == "" || row.SinceStart.ToolArgChars == "" {
		return 0, false
	}
	stamped, err := time.Parse(time.RFC3339Nano, row.TS)
	if err != nil {
		stamped, err = time.Parse(time.RFC3339, row.TS)
		if err != nil {
			return 0, false
		}
	}
	age := now.Sub(stamped)
	if age > toolLivenessFresh || age < -5*time.Second {
		return 0, false
	}
	chars, err := row.SinceStart.ToolArgChars.Int64()
	if err != nil || chars < 0 {
		return 0, false
	}
	return chars, true
}

func readToolLiveness(path, instance string, now time.Time) (int64, bool) {
	// `@liveness[_last]` is Sassaby's native boundary read: one row followed by
	// the collection's version trailer. Decode the first JSON value and stop; the
	// trailer is the file's version, not a row, and is deliberately left unread.
	if chars, ok := readLivenessView(path+"[_last]", instance, now); ok {
		return chars, true
	}
	// The leaf is shared by the worker and its observers. `[_last]` names the
	// newest row of the COLLECTION, not of this instance, so when it belongs to
	// another instance read a bounded tail of the same collection and take the
	// newest row that names this one. This is not a plain-file fallback: it is
	// the same Sassaby collection, filtered by the identity the selector cannot
	// express.
	return scanLiveness(path, instance, now)
}

func readLivenessView(path, instance string, now time.Time) (int64, bool) {
	file, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	decoder.UseNumber()
	var row toolLiveness
	if err := decoder.Decode(&row); err != nil {
		return 0, false
	}
	return row.chars(instance, now)
}

// readLivenessFile reads Blesbok's single-object state/liveness.json.
func readLivenessFile(path, instance string, now time.Time) (int64, bool) {
	file, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	decoder.UseNumber()
	var row toolLiveness
	if err := decoder.Decode(&row); err != nil {
		return 0, false
	}
	return row.chars(instance, now)
}

func scanLiveness(path, instance string, now time.Time) (int64, bool) {
	file, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, false
	}
	const window = 64 << 10
	start := info.Size() - window
	if start < 0 {
		start = 0
	}
	if _, err = file.Seek(start, io.SeekStart); err != nil {
		return 0, false
	}
	body, err := io.ReadAll(io.LimitReader(file, window))
	if err != nil {
		return 0, false
	}
	lines := strings.Split(string(body), "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if line == "" {
			continue
		}
		var row toolLiveness
		decoder := json.NewDecoder(strings.NewReader(line))
		decoder.UseNumber()
		if decoder.Decode(&row) != nil || row.Instance != instance {
			continue
		}
		// The newest row naming this instance decides; an older row must not
		// revive a sample the instance has already stopped publishing.
		return row.chars(instance, now)
	}
	return 0, false
}

// sseData returns the data payload of one captured SSE frame. The frame is stored
// as it crossed the wire, so the payload may span data lines.
func sseData(raw string) string {
	lines := []string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		lines = append(lines, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
	}
	return strings.Join(lines, "\n")
}

// sseEvent returns the JSON object one captured SSE frame carried.
func sseEvent(raw string) (map[string]any, bool) {
	data := sseData(raw)
	if data == "" {
		return nil, false
	}
	value, err := rawjson.Decode([]byte(data))
	if err != nil {
		return nil, false
	}
	event, ok := value.(map[string]any)
	return event, ok
}

func rowText(value map[string]any, key string) string {
	text, _ := value[key].(string)
	return strings.TrimSpace(text)
}

// inputIdentity hashes the complete tool input without retaining it. The size
// and digest are the only things a leaf row is allowed to know about the body.
func inputIdentity(input any) (*int64, string) {
	if input == nil {
		return nil, ""
	}
	encoded, err := rawjson.Encode(input)
	if err != nil {
		return nil, ""
	}
	sum := sha256.Sum256(encoded)
	size := int64(len(encoded))
	return &size, hex.EncodeToString(sum[:])
}

// toolSummary keeps the tool's own one-line description. It is schema text, not
// prompt text, but it is still bounded and collapsed so a multi-line description
// cannot smuggle a body into the row.
func toolSummary(info any) string {
	definition, ok := info.(map[string]any)
	if !ok {
		return ""
	}
	description, _ := definition["description"].(string)
	description = strings.Join(strings.Fields(description), " ")
	runes := []rune(description)
	if len(runes) > 160 {
		description = string(runes[:160])
	}
	return description
}

// textBytes counts the bytes a tool result carries, not the JSON around them. It
// never returns the bytes themselves.
func textBytes(value any) int64 {
	switch item := value.(type) {
	case string:
		return int64(len(item))
	case []any:
		var total int64
		for _, entry := range item {
			total += textBytes(entry)
		}
		return total
	case map[string]any:
		var total int64
		for _, entry := range item {
			total += textBytes(entry)
		}
		return total
	default:
		return 0
	}
}

// resultBytes sizes the output body, not the carrier: the content parts' text
// and the tool's own output. A result with no textual body still has a size, so
// its encoded form is the fallback.
func resultBytes(result any) int64 {
	value, ok := result.(map[string]any)
	if !ok {
		return textBytes(result)
	}
	var total int64
	if output, present := value["output"]; present {
		total += textBytes(output)
	}
	if content, ok := value["content"].([]any); ok {
		for _, entry := range content {
			part, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := part["text"].(string); ok {
				total += int64(len(text))
			}
		}
	}
	if total == 0 {
		if encoded, err := rawjson.Encode(value); err == nil {
			total = int64(len(encoded))
		}
	}
	return total
}

func toolTruncated(result any) bool {
	value, ok := result.(map[string]any)
	if !ok {
		return false
	}
	metadata, _ := value["metadata"].(map[string]any)
	if truncated, ok := metadata["truncated"].(bool); ok {
		return truncated
	}
	output, _ := value["output"].(map[string]any)
	truncated, _ := output["truncated"].(bool)
	return truncated
}

func toolExitCode(result any) (int64, bool) {
	value, ok := result.(map[string]any)
	if !ok {
		return 0, false
	}
	for _, holder := range []map[string]any{value, nestedMap(value, "metadata"), nestedMap(value, "output")} {
		for _, key := range []string{"exitCode", "exit_code"} {
			number, ok := holder[key].(json.Number)
			if !ok {
				continue
			}
			code, err := number.Int64()
			if err == nil {
				return code, true
			}
		}
	}
	return 0, false
}

func nestedMap(value map[string]any, key string) map[string]any {
	nested, _ := value[key].(map[string]any)
	return nested
}

// toolOpenLimit bounds a tool call that has been opened but has not started
// running. The model streams a call's arguments in one turn; a call still
// waiting for them minutes later is a broken stream, not work.
const toolOpenLimit = 3 * time.Minute

// toolExecuteLimit is the default hard bound for a tool call that was handed to
// its tool and has not ended. A bounded execution is the difference between a
// legitimate long suite and a wedged MCP server that leaves the model waiting
// forever. It is configurable through KLIP_TOOL_EXEC_TIMEOUT for a deliberate
// per-tool or per-state budget.
const toolExecuteLimit = 2 * time.Hour

func toolExecutionLimit() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("KLIP_TOOL_EXEC_TIMEOUT")); raw != "" {
		if parsed, err := time.ParseDuration(raw); err == nil && parsed > 0 {
			return parsed
		}
	}
	return toolExecuteLimit
}

// stalled reports a call whose arguments never finished or whose execution
// outlived the configured limit. Waiting cannot complete the step, and a wake
// cannot reach a turn that is blocked on the call, so the run has to stop and
// name which call it was.
func (t *toolsLog) stalled(now time.Time) (tool, phase string, age time.Duration, ok bool) {
	if t == nil {
		return "", "", 0, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// Only the newest call can be the one the turn is blocked on: an earlier
	// call the model abandoned when it chose another is not a broken stream, and
	// the turn that followed it has moved on.
	call := t.calls[t.lastCall]
	if call == nil || call.ended || call.startedAt.IsZero() {
		return "", "", 0, false
	}
	// A call whose arguments completed was handed to the tool: it is bounded by
	// the execution limit, not by argument silence. This includes a call whose
	// before hook was lost but whose input digest/size was recorded by the
	// session.tool.called frame.
	if call.executing || (call.inputEnded && call.inputBytes != nil) {
		started := call.execStarted
		if started.IsZero() {
			started = call.grownAt
		}
		if started.IsZero() {
			started = call.startedAt
		}
		age = now.Sub(started)
		limit := t.executionLimit
		if limit <= 0 {
			limit = toolExecuteLimit
		}
		if age < limit {
			return "", "", 0, false
		}
		return call.tool, "run", age, true
	}
	// A command is not stalled while anything is streaming. Two clocks say so:
	// the call's own argument growth, and the instance's progress record, which
	// also advances for reasoning and for another call's arguments — the stream
	// that will feed this call can be open while this call is quiet. The clock
	// therefore measures silence, not age, and it starts at the latest movement.
	moved := call.startedAt
	if !call.grownAt.IsZero() {
		moved = call.grownAt
	}
	if at, ok := t.progressLocked(); ok && at.After(moved) {
		moved = at
	}
	age = now.Sub(moved)
	if age < toolOpenLimit {
		return "", "", 0, false
	}
	phase = "start"
	if !call.grownAt.IsZero() {
		phase = "input"
	}
	return call.tool, phase, age, true
}
