// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package cli

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func TestRecordedPythonParserBehavior(t *testing.T) {
	b, e := os.ReadFile("testdata/parser-baseline.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases []struct {
		Name   string
		Argv   []string
		Exit   int
		Parsed map[string]any
	}
	if json.Unmarshal(b, &cases) != nil {
		t.Fatal("fixture")
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			result, e := Parse(c.Argv, "$CWD")
			if c.Exit == 2 {
				if !errors.Is(e, ErrArguments) {
					t.Fatal("invalid arguments accepted", e)
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			delete(result, "runtime_directory")
			// The registry leaf was added after this baseline was recorded; it is
			// asserted in config_test.go, and removing it here keeps the fixture
			// a record of the parser it captured rather than of every later field.
			delete(result, "registry_leaf")
			// The step an instance declares was added with the per-agent logs, for
			// the same reason: the baseline records the parser it captured.
			delete(result, "step")
			// The canonical issue the rows carry was added with the row-schema
			// conformance pass, for the same reason.
			delete(result, "issue_ref")
			// The observer flag was added with the per-agent logs, for the same
			// reason: the baseline records the parser it captured.
			delete(result, "agent_observer")
			// Storage-v2 destinations were added with the local state/log split,
			// for the same reason: the baseline records the parser it captured.
			delete(result, "storage_root")
			delete(result, "state_dir")
			delete(result, "log_dir")
			// The scratch root and child environment are new launch options;
			// the baseline records the parser it captured.
			delete(result, "tmpdir_root")
			delete(result, "child_environment")
			delete(result, "project_directory")
			// The worktree MCP declaration is a new launch option; the baseline
			// records the parser it captured.
			delete(result, "mcp_worktree")
			// The per-step MCP allowlist document is a new launch option; the
			// baseline records the parser it captured.
			delete(result, "mcp_allowlist")
			// New explicit review binding is tested separately; retain the
			// historical parser fixture's unchanged field-by-field assertion.
			if result.String("review_id") != "" || result.String("review_segment_id") != "" {
				t.Fatal("unbound baseline acquired review IDs")
			}
			delete(result, "review_id")
			delete(result, "review_segment_id")
			actual, _ := json.Marshal(result)
			expected, _ := json.Marshal(c.Parsed)
			if string(actual) != string(expected) {
				t.Fatalf("parser behavior changed\n%s\n%s", actual, expected)
			}
		})
	}
}
func TestParserNewRuntimeDirectoryAndFiniteDuration(t *testing.T) {
	args := []string{"capture", "--state-root=s", "--sassaby-root=m", "--role=r", "--gateway-ready-file=g", "--ready-file=r", "--opencode-ready-file=o", "--parent-pid=123", "--instruction-snapshot=i", "--runtime-directory=/owned"}
	parsed, e := Parse(args, "/cwd")
	if e != nil || parsed.String("runtime_directory") != "/owned" {
		t.Fatal(parsed, e)
	}
	for _, v := range []string{"NaN", "Inf", "-Inf"} {
		_, e = Parse([]string{"run", "--duration=" + v}, "/cwd")
		if !errors.Is(e, ErrArguments) {
			t.Fatal("nonfinite duration accepted")
		}
	}
}

func TestParserExplicitReviewBinding(t *testing.T) {
	args := []string{"run", "--config=c", "--instructions=i", "--state-root=s", "--sassaby-root=m", "--review-id=review-1", "--review-segment-id=segment-2"}
	parsed, err := Parse(args, "/cwd")
	if err != nil || parsed.String("review_id") != "review-1" || parsed.String("review_segment_id") != "segment-2" {
		t.Fatal(parsed, err)
	}
}

func TestParserMCPAllowlist(t *testing.T) {
	args := []string{"run", "--config=c", "--instructions=i", "--state-root=s", "--sassaby-root=m", "--mcp-allowlist=/tmp/mcp.allowlist.json"}
	parsed, err := Parse(args, "/cwd")
	if err != nil || parsed.String("mcp_allowlist") != "/tmp/mcp.allowlist.json" {
		t.Fatal(parsed, err)
	}
}

func TestParserStorageV2Destinations(t *testing.T) {
	args := []string{"run", "--config=c", "--instructions=i", "--state-root=s", "--sassaby-root=m", "--storage-root=/eland", "--state-dir=/eland/project/2/state", "--log-dir=/eland/project/2/logs/run/telemetry"}
	parsed, err := Parse(args, "/cwd")
	if err != nil || parsed.String("storage_root") != "/eland" || parsed.String("state_dir") != "/eland/project/2/state" || parsed.String("log_dir") != "/eland/project/2/logs/run/telemetry" {
		t.Fatal(parsed, err)
	}
}

// The snapshot and query commands are gone with the reader that served them: a
// command that reads a format nobody writes is a maintenance surface with no user.
// An unknown command is refused rather than accepted silently.
func TestRetiredRegistryCommandsAreRefused(t *testing.T) {
	for _, argv := range [][]string{
		{"registry-query", "--snapshot=a", "--as-of=2026-11-30T00:00:00Z"},
		{"registry-snapshot", "--collections-file=a", "--output=b"},
	} {
		if _, err := Parse(argv, "/"); !errors.Is(err, ErrArguments) {
			t.Fatalf("retired command %v accepted: %v", argv, err)
		}
	}
}
