// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package redact

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/rawjson"
)

// TestProbeRealRecords is a manual corpus probe, not a gate: it walks real blesbok
// journal buckets and reports every line the redactor refuses. It is how the
// klipspringer#4 defect was measured — 10,814 of 10,814 lines of a live run
// refused before the collector stopped decoding with encoding/json, and 0 of
// 10,952 after. Run it with:
//
//	PROBE_ROOT=<run>/steps/<step>/klipspringer/raw/<host>/<date> //	  go test ./internal/redact/ -run TestProbeRealRecords -v
func TestProbeRealRecords(t *testing.T) {
	root := os.Getenv("PROBE_ROOT")
	if root == "" {
		t.Skip("no PROBE_ROOT")
	}
	files, _ := filepath.Glob(filepath.Join(root, "*", "journal", "s*.jsonl"))
	r := NewRedactor(nil)
	lines, failures := 0, 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			value, err := rawjson.Decode([]byte(strings.TrimSpace(line)))
			if err != nil {
				continue
			}
			lines++
			if _, err := r.Clean(value); err != nil {
				failures++
				if failures <= 3 {
					t.Logf("REFUSED %s: %v", filepath.Base(f), err)
					reportRefusal(t, value, r)
				}
			}
		}
	}
	t.Logf("lines=%d refused=%d files=%d", lines, failures, len(files))
	if failures == 0 {
		t.Log("no refusals found in this corpus")
	}
}

func reportRefusal(t *testing.T, value any, r *Redactor) {
	var walk func(v any, path string) bool
	walk = func(v any, path string) bool {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				if walk(child, path+"."+k) {
					return true
				}
			}
		case []any:
			for n, child := range x {
				if walk(child, fmt.Sprintf("%s[%d]", path, n)) {
					return true
				}
			}
		case string:
			if _, err := r.Clean(x); err != nil {
				head := x
				if len(head) > 200 {
					head = head[:200]
				}
				t.Logf("  at %s (%d bytes): %q", path, len(x), head)
				return true
			}
		}
		return false
	}
	walk(value, "$")
}
