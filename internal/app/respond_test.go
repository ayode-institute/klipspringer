// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The responder answers from the record it is given. The run journal's completed
// decisions are part of that record (#8341): without them it could not name the
// predecessor review's verdict or the implementation that addressed a finding.
func TestJournalDecisionTextIsTheCompletedChronology(t *testing.T) {
	runDir := t.TempDir()
	journal := strings.Join([]string{
		`{"stepId":"feature-reviewed-3","state":"feature-reviewed","outcome":"completed","decision":"verdict=blocked findings=[VER-1-4117]","at":"2026-12-11T02:32:00Z"}`,
		`{"stepId":"disposition-3","state":"disposition","outcome":"completed","decision":"outcome=accepted VER-1-4117=Dismiss","at":"2026-12-11T02:49:00Z"}`,
		`{"stepId":"implemented-2","state":"implemented","outcome":"completed","decision":"addressed=[VER-1-4117]","at":"2026-12-11T02:10:00Z"}`,
		`{"stepId":"planned-2","state":"planned","outcome":"completed","at":"2026-12-11T01:00:00Z"}`,
		`{"stepId":"feature-reviewed-4","state":"feature-reviewed","outcome":"progress","decision":"verdict=blocked","at":"2026-12-11T02:58:00Z"}`,
		`not json`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(runDir, "journal.jsonl"), []byte(journal+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := journalDecisionText(runDir)
	for _, want := range []string{
		"feature-reviewed-3 [feature-reviewed]: verdict=blocked findings=[VER-1-4117]",
		"disposition-3 [disposition]: outcome=accepted VER-1-4117=Dismiss",
		"implemented-2 [implemented]: addressed=[VER-1-4117]",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("journal text does not contain %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "planned-2") {
		t.Fatalf("a completed row with no decision was included:\n%s", text)
	}
	if strings.Contains(text, "feature-reviewed-4") {
		t.Fatalf("a non-completed row was included:\n%s", text)
	}
}

func TestJournalDecisionTextNamesAnAbsentJournal(t *testing.T) {
	if got := journalDecisionText(t.TempDir()); !strings.Contains(got, "absent") {
		t.Fatalf("absent journal = %q", got)
	}
}
