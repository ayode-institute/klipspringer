// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package cli

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the published run-config schema")

const publishedSchema = "runconfig.schema.json"

// The published document and the flag table are two views of one contract. This
// test is what keeps them the same thing: the checked-in file must equal a fresh
// render, it must parse under the validator the runtime uses, and its property
// set must equal the options Parse accepts — in both directions, so neither a
// missing option nor an invented one can pass.
func TestPublishedRunConfigSchemaMatchesTheFlagTable(t *testing.T) {
	rendered, err := RunConfigSchema()
	if err != nil {
		t.Fatalf("RunConfigSchema: %v", err)
	}
	path := filepath.Join(publishedSchema)
	if *update {
		if err := os.WriteFile(path, rendered, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read published schema: %v", err)
	}
	if string(onDisk) != string(rendered) {
		t.Fatalf("%s is stale: run `go test ./internal/cli -run PublishedRunConfig -update`", publishedSchema)
	}

	var document struct {
		Properties struct {
			Options struct {
				Required   []string                  `json:"required"`
				Properties map[string]map[string]any `json:"properties"`
			} `json:"options"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(onDisk, &document); err != nil {
		t.Fatalf("decode published schema: %v", err)
	}

	want := map[string]bool{}
	wantRequired := map[string]bool{}
	for _, field := range specs["run"] {
		want[jsonName(field.Name)] = true
		if field.Required {
			wantRequired[jsonName(field.Name)] = true
		}
	}
	got := map[string]bool{}
	for name := range document.Properties.Options.Properties {
		got[name] = true
	}
	missing, invented := difference(want, got), difference(got, want)
	if len(missing) > 0 {
		t.Fatalf("the published schema omits options Parse accepts: %v", missing)
	}
	if len(invented) > 0 {
		t.Fatalf("the published schema declares options Parse refuses: %v", invented)
	}
	gotRequired := map[string]bool{}
	for _, name := range document.Properties.Options.Required {
		gotRequired[name] = true
	}
	if missing, invented := difference(wantRequired, gotRequired), difference(gotRequired, wantRequired); len(missing) > 0 || len(invented) > 0 {
		t.Fatalf("required set disagrees: omitted %v, invented %v", missing, invented)
	}
}

func difference(left, right map[string]bool) []string {
	only := []string{}
	for name := range left {
		if !right[name] {
			only = append(only, name)
		}
	}
	sort.Strings(only)
	return only
}

// A consumer reading the published contract must be able to learn what omitting
// an option means without reading the Go.
func TestPublishedSchemaCarriesDefaults(t *testing.T) {
	var document struct {
		Properties struct {
			Options struct {
				Properties map[string]map[string]any `json:"properties"`
			} `json:"options"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(renderedSchemaForTest(t)), &document); err != nil {
		t.Fatalf("decode published schema: %v", err)
	}
	for name, want := range map[string]any{
		"provider-id": "blesbok",
		"opencode":    "opencode",
		"duration":    float64(0),
	} {
		property, ok := document.Properties.Options.Properties[name]
		if !ok {
			t.Fatalf("published schema does not declare %q", name)
		}
		if got, ok := property["default"]; !ok || got != want {
			t.Fatalf("%q default = %v (declared=%v), want %v", name, got, ok, want)
		}
	}
}

func renderedSchemaForTest(t *testing.T) string {
	t.Helper()
	rendered, err := RunConfigSchema()
	if err != nil {
		t.Fatalf("RunConfigSchema: %v", err)
	}
	return string(rendered)
}
