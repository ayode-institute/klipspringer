// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package readtool

// A cursor past the end of the file is the caller's mistake, not a
// refusal, and it must be distinguishable so the reader can say so.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func rangeTestReader(t *testing.T) (*Reader, string) {
	t.Helper()
	root := t.TempDir()
	source := filepath.Join(root, "input.txt")
	if err := os.WriteFile(source, []byte("one\ntwo\nthree\n"), 0600); err != nil {
		t.Fatal(err)
	}
	reader, err := New(Policy{Version: 1, Root: root, OriginalHome: t.TempDir(), ProtectedRoots: []string{}, Rules: []Rule{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	return reader, source
}

func TestReadPastTheEndReportsRangeNotRefusal(t *testing.T) {
	reader, source := rangeTestReader(t)
	_, err := reader.Read(context.Background(), Request{Path: source, Offset: 99, Limit: 2})
	if err == nil {
		t.Fatal("an offset past the end was accepted")
	}
	if !errors.Is(err, ErrRange) {
		t.Fatalf("offset past the end = %v; want ErrRange so it is not read as a refusal", err)
	}
	if errors.Is(err, ErrRead) {
		t.Fatal("a range error is still indistinguishable from a refusal")
	}
}

func TestReadWithinTheFileStillSucceeds(t *testing.T) {
	reader, source := rangeTestReader(t)
	page, err := reader.Read(context.Background(), Request{Path: source, Offset: 1, Limit: 2})
	if err != nil {
		t.Fatalf("valid read refused: %v", err)
	}
	if page.Text == "" {
		t.Fatal("valid read returned no text")
	}
}
