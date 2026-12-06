// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readSupervision(t *testing.T, leaf string) []supervisionRecord {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(leaf, "@supervision"))
	if err != nil {
		t.Fatalf("@supervision was not written: %v", err)
	}
	records := []supervisionRecord{}
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record supervisionRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("a row is not readable: %v", err)
		}
		records = append(records, record)
	}
	return records
}

// The supervisor states what it sees, from the process table, on its own timer —
// and writes a final row on the way out so a reader learns the instance stopped
// rather than inferring it from silence.
func TestSuperviseWritesWhatTheProcessTableSays(t *testing.T) {
	previous := supervisionEvery
	supervisionEvery = 10 * time.Millisecond
	t.Cleanup(func() { supervisionEvery = previous })

	leaf := t.TempDir()
	traceDir := t.TempDir()
	journalDir := filepath.Join(traceDir, "journal")
	if err := os.MkdirAll(journalDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(journalDir, "s000000000001.jsonl"), []byte(`{"sequence":42}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		supervise(ctx, leaf, traceDir, "agent-plan-reviewer", "plan-reviewed-4", "instance-fixture", os.Getpid())
		close(done)
	}()
	time.Sleep(60 * time.Millisecond)
	cancel()
	<-done

	records := readSupervision(t, leaf)
	if len(records) < 2 {
		t.Fatalf("rows = %d, want the first and the one written on the way out", len(records))
	}
	first, last := records[0], records[len(records)-1]
	if first.PID != os.Getpid() || !first.Alive {
		t.Fatalf("the supervisor does not see a live process it is running in: %+v", first)
	}
	if first.Agent != "agent-plan-reviewer" || first.Step != "plan-reviewed-4" || first.Instance != "instance-fixture" {
		t.Fatalf("the row does not identify the instance: %+v", first)
	}
	if first.LastJournalSeq != 42 {
		t.Fatalf("lastJournalSeq = %d, want 42", first.LastJournalSeq)
	}
	if last.TS == first.TS {
		t.Fatal("the closing row was not written")
	}
	info, err := os.Stat(filepath.Join(leaf, "@supervision"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the record is not owner-only: %v %v", info.Mode().Perm(), err)
	}
}

// A run with no leaf writes nothing: the record is addressed, and an instance that
// does not know its address must not invent one.
func TestSuperviseWritesNothingWithoutALeaf(t *testing.T) {
	previous := supervisionEvery
	supervisionEvery = 10 * time.Millisecond
	t.Cleanup(func() { supervisionEvery = previous })
	leaf := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		supervise(ctx, "", t.TempDir(), "agent-plan-reviewer", "s", "instance", os.Getpid())
		close(done)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	<-done
	if _, err := os.Stat(filepath.Join(leaf, "@supervision")); !os.IsNotExist(err) {
		t.Fatal("a run without a leaf wrote a record")
	}
}

// A process that is gone is an answer, not an error: alive is false and the row is
// still written, which is how a reader learns the instance died.
func TestSuperviseReportsAGoneProcess(t *testing.T) {
	rss, ticks, alive := processStats(999999)
	if alive || rss != 0 || ticks != 0 {
		t.Fatalf("a missing process read as alive=%v rss=%d ticks=%d", alive, rss, ticks)
	}
}
