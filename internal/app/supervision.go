// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ayode-institute/klipspringer/owned"
)

// supervisionEvery is how often the supervisor states what it sees. It is a
// variable so a test can observe the cadence without waiting ten seconds for it.
var supervisionEvery = 10 * time.Second

// supervisionRecord is one @supervision row.
//
// It is written by the supervisor, never by the agent's own loop, and `alive` is
// answered from the process table rather than from a heartbeat the agent sends: an
// instance that is wedged cannot be the only witness to its own liveness. That is
// the whole point of the record — the one observer the agent cannot influence.
type supervisionRecord struct {
	V                int    `json:"v"`
	TS               string `json:"ts"`
	Issue            string `json:"issue"`
	Run              string `json:"run"`
	Host             string `json:"host"`
	Agent            string `json:"agent"`
	Step             string `json:"step"`
	Instance         string `json:"instance"`
	PID              int    `json:"pid"`
	Alive            bool   `json:"alive"`
	RSSBytes         int64  `json:"rssBytes"`
	CPUTicks         int64  `json:"cpuTicks"`
	LastJournalSeq   int64  `json:"lastJournalSeq"`
	LastJournalAgeMs int64  `json:"lastJournalAgeMs"`
	OpenFiles        int    `json:"openFiles"`
}

// superviseIdentity is the identity every row of one instance's supervision
// carries: the canonical issue, the writer's run and host, and the instance the
// observed process belongs to.
type superviseIdentity struct {
	Issue    string
	Run      string
	Host     string
	Agent    string
	Step     string
	Instance string
}

// startSupervise starts the independent observer on the supervisor's own timer
// and returns a stop function that writes the closing row and waits for it.
//
// The caller invokes stop AFTER the instance tree has been stopped. That order is
// the point: a closing row written before the kill says alive:true, and a reader
// would then have to infer the end from silence — exactly the inference this
// record exists to remove.
func startSupervise(parent context.Context, leaf, traceDir string, identity superviseIdentity, pid func() int, appendRow func(string, any) error) func() {
	if strings.TrimSpace(leaf) == "" {
		return func() {}
	}
	return startSupervisor(parent, traceDir, identity, pid, func(record supervisionRecord) error {
		return appendRow(filepath.Join(leaf, "@supervision"), record)
	})
}

// startSuperviseState writes the supervision snapshot atomically to
// <stateDir>/supervision.json. The file is replaced as one JSON object, so a
// reader never sees a partial row or a growing collection.
func startSuperviseState(parent context.Context, stateDir, traceDir string, identity superviseIdentity, pid func() int) func() {
	if strings.TrimSpace(stateDir) == "" {
		return func() {}
	}
	path := filepath.Join(stateDir, "supervision.json")
	return startSupervisor(parent, traceDir, identity, pid, func(record supervisionRecord) error {
		encoded, err := json.Marshal(record)
		if err != nil {
			return err
		}
		return owned.Atomic(path, append(encoded, '\n'))
	})
}

func startSupervisor(parent context.Context, traceDir string, identity superviseIdentity, pid func() int, write func(supervisionRecord) error) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		superviseTo(ctx, traceDir, identity, pid, write)
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}

// appendAgentRow appends one row to one agent collection through Sassaby's
// `[_count]` selector. That selector is the append operation: a mount treats the
// write as one record append and owns the durability and version. A collection is
// ONE file per issue leaf — no segment per run and no read-modify-write. The mode
// is owner-only because the row names the instance, its process and its progress.
func appendAgentRow(path string, row any) error {
	encoded, err := json.Marshal(row)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path+"[_count]", os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(encoded, '\n'))
	return errors.Join(writeErr, file.Close())
}

// supervise appends one row to <leaf>/@supervision every interval until ctx ends.
//
// The pid is resolved on every write, not captured once: the guardian reports the
// child's identity asynchronously, so the observer starts with the process and
// has nothing to say until the identity exists. A row naming pid 0 would say
// "dead" about a process that was never looked up.
//
// A run with no leaf writes nothing: the record is addressed, and an instance that
// does not know its address must not invent one. The last row is written on the way
// out, so a reader always learns that the instance stopped rather than inferring it
// from silence.
func supervise(ctx context.Context, leaf, traceDir string, identity superviseIdentity, pid func() int, appendRow func(string, any) error) {
	// A run with no leaf writes nothing. The guard lives here as well as at the
	// caller: filepath.Join("", "@supervision") is a relative path, and a test or
	// a misconfigured launch must not append into whatever directory it happens
	// to be running in.
	if strings.TrimSpace(leaf) == "" {
		return
	}
	superviseTo(ctx, traceDir, identity, pid, func(record supervisionRecord) error {
		return appendRow(filepath.Join(leaf, "@supervision"), record)
	})
}

// superviseTo samples the process table until ctx ends and hands each snapshot
// to write. The writer owns the destination; this observer owns the cadence and
// the facts it reports.
func superviseTo(ctx context.Context, traceDir string, identity superviseIdentity, pid func() int, write func(supervisionRecord) error) {
	sample := func() {
		target := pid()
		if target <= 0 {
			return
		}
		row := supervisionRecord{
			V:        1,
			TS:       time.Now().UTC().Format(time.RFC3339Nano),
			Issue:    identity.Issue,
			Run:      identity.Run,
			Host:     identity.Host,
			Agent:    identity.Agent,
			Step:     identity.Step,
			Instance: identity.Instance,
			PID:      target,
		}
		row.RSSBytes, row.CPUTicks, row.Alive = processStats(target)
		row.LastJournalSeq, row.LastJournalAgeMs = journalProgress(traceDir)
		row.OpenFiles = openFileCount(target)
		_ = write(row)
	}
	// The guardian reports the child's identity asynchronously. Wait for it in
	// short steps so the record starts with the instance rather than ten seconds
	// after it: the first row is the one that proves the observer was watching.
	for pid() <= 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	sample()
	ticker := time.NewTicker(supervisionEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			sample()
			return
		case <-ticker.C:
			sample()
		}
	}
}

// processStats answers from the process table. A missing process is not an error:
// it is the answer.
func processStats(pid int) (rssBytes, cpuTicks int64, alive bool) {
	body, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, false
	}
	text := string(body)
	// The command name is parenthesised and may itself contain spaces and
	// parentheses, so the fields begin after the last ')'.
	if end := strings.LastIndex(text, ")"); end >= 0 {
		text = text[end+1:]
	}
	fields := strings.Fields(text)
	if len(fields) < 22 {
		return 0, 0, true
	}
	// After the command name, field N of proc(5) is fields[N-3].
	utime, _ := strconv.ParseInt(fields[11], 10, 64)
	stime, _ := strconv.ParseInt(fields[12], 10, 64)
	resident, _ := strconv.ParseInt(fields[21], 10, 64)
	return resident * int64(os.Getpagesize()), utime + stime, true
}

func openFileCount(pid int) int {
	entries, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		return 0
	}
	return len(entries)
}

// journalProgress reports the newest sequence the gateway recorded and how long ago
// it recorded it. A stalled agent shows a growing age here even while its process
// persists, which is the reading a heartbeat sent by the agent could never give.
func journalProgress(traceDir string) (sequence, ageMs int64) {
	journalDir := filepath.Join(traceDir, "journal")
	entries, err := os.ReadDir(journalDir)
	if err != nil {
		return 0, 0
	}
	segments := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jsonl") {
			segments = append(segments, entry.Name())
		}
	}
	if len(segments) == 0 {
		return 0, 0
	}
	sort.Strings(segments)
	newest := filepath.Join(journalDir, segments[len(segments)-1])
	info, err := os.Stat(newest)
	if err == nil {
		ageMs = time.Since(info.ModTime()).Milliseconds()
	}
	body, err := os.ReadFile(newest)
	if err != nil {
		return 0, ageMs
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if line == "" {
			continue
		}
		var probe struct {
			Sequence int64 `json:"sequence"`
		}
		if json.Unmarshal([]byte(line), &probe) == nil && probe.Sequence > 0 {
			return probe.Sequence, ageMs
		}
	}
	return 0, ageMs
}
