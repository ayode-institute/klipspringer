// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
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

// supervise appends one row to <leaf>/@supervision every interval until ctx ends.
//
// A run with no leaf writes nothing: the record is addressed, and an instance that
// does not know its address must not invent one. The last row is written on the way
// out, so a reader always learns that the instance stopped rather than inferring it
// from silence.
func supervise(ctx context.Context, leaf, traceDir, role, step, instance string, pid int) {
	path := filepath.Join(leaf, "@supervision")
	write := func() {
		record := supervisionRecord{
			V:        1,
			TS:       time.Now().UTC().Format(time.RFC3339Nano),
			Agent:    role,
			Step:     step,
			Instance: instance,
			PID:      pid,
		}
		record.RSSBytes, record.CPUTicks, record.Alive = processStats(pid)
		record.LastJournalSeq, record.LastJournalAgeMs = journalProgress(traceDir)
		record.OpenFiles = openFileCount(pid)
		encoded, err := json.Marshal(record)
		if err != nil {
			return
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		defer file.Close()
		_, _ = file.Write(append(encoded, '\n'))
	}
	write()
	ticker := time.NewTicker(supervisionEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			write()
			return
		case <-ticker.C:
			write()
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
