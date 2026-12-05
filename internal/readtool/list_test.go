// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package readtool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func listed(t *testing.T, page ListResponse) []Entry {
	t.Helper()
	_, body, ok := strings.Cut(page.Text, "\n--\n")
	var entries []Entry
	if !ok || json.Unmarshal([]byte(body), &entries) != nil || len(page.Text) > MaxPageBytes {
		t.Fatal("invalid bounded discovery page")
	}
	return entries
}

func TestDirectoryPagesAreSortedCompleteAndBounded(t *testing.T) {
	r, source := fixture(t, "source\n")
	root := filepath.Dir(source)
	want := []string{"source.txt"}
	for index := 0; index < 623; index++ {
		name := fmt.Sprintf("%04d-😀-file", index)
		if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
		want = append(want, name)
	}
	sort.Strings(want)
	for _, limit := range []int{1, 37, 200} {
		var got []string
		after := ""
		for {
			page, err := r.List(t.Context(), ListRequest{Path: ".", After: after, Limit: limit})
			if err != nil {
				t.Fatal(err)
			}
			entries := listed(t, page)
			if len(entries) > limit || page.Metadata.Entries != len(entries) {
				t.Fatal("entry bound")
			}
			for _, entry := range entries {
				got = append(got, entry.Name)
			}
			if page.Metadata.Next == "" {
				break
			}
			if len(entries) == 0 || page.Metadata.Next != entries[len(entries)-1].Name || page.Metadata.Next <= after {
				t.Fatal("nonadvancing cursor")
			}
			after = page.Metadata.Next
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("limit %d lost or reordered names: %d != %d", limit, len(got), len(want))
		}
	}
	page, err := r.List(t.Context(), ListRequest{Path: ".", After: "9999", Limit: 1})
	if err != nil || len(listed(t, page)) != 1 || listed(t, page)[0].Name != "source.txt" {
		t.Fatal("deep cursor does not use lexical order")
	}
}

func TestDirectoryDiscoveryRefusesEscapesAndChangedGeneration(t *testing.T) {
	r, source := fixture(t, "source\n")
	root := filepath.Dir(source)
	external := t.TempDir()
	if err := os.Symlink(external, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	r.policy.Rules = append(r.policy.Rules, Rule{"read", "*secret*", "deny"})
	page, err := r.List(t.Context(), ListRequest{Path: "."})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page.Text, "escape") || strings.Contains(page.Text, "secret") {
		t.Fatal("discovery leaked a forbidden name")
	}
	for _, q := range []ListRequest{{Path: external}, {Path: "escape"}, {Path: "source.txt"}, {Path: ".", After: "../escape"}, {Path: ".", Limit: 201}} {
		if _, err := r.List(t.Context(), q); err == nil {
			t.Fatal("invalid discovery accepted")
		}
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.List(t.Context(), ListRequest{Path: ".", After: "source.txt"}); err == nil {
		t.Fatal("changed directory continued as the same listing")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.List(ctx, ListRequest{Path: "."}); err == nil {
		t.Fatal("cancelled scan succeeded")
	}
}

func TestDirectoryLongNamesRespectCompleteResponseBound(t *testing.T) {
	r, source := fixture(t, "")
	root := filepath.Dir(source)
	for index := 0; index < 220; index++ {
		name := fmt.Sprintf("%03d-", index) + strings.Repeat("x", 245)
		if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	page, err := r.List(t.Context(), ListRequest{Path: ".", Limit: 200})
	if err != nil || len(page.Text) > MaxPageBytes || page.Metadata.Next == "" || len(listed(t, page)) >= 200 {
		t.Fatal("long directory page exceeded its byte bound or lost its continuation")
	}
}
