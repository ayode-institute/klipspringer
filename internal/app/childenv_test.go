// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseChildEnvironmentModes(t *testing.T) {
	entries, err := parseChildEnvironment([]string{
		"PATH=prepend:/worktree/bin",
		"PATH=append:/usr/local/bin",
		"TMPDIR=replace:/var/tmp/eland/run",
		"DROP_ME=unset",
		"PASS_ME=pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 || entries[0].Mode != "prepend" || entries[2].Value != "/var/tmp/eland/run" {
		t.Fatalf("parsed = %+v", entries)
	}
	if _, err := parseChildEnvironment([]string{"lower=replace:x"}); err == nil {
		t.Fatal("a lowercase name was accepted")
	}
	if _, err := parseChildEnvironment([]string{"ONLY_NAME"}); err == nil {
		t.Fatal("an entry without a mode was accepted")
	}
}

// The protected set is the point: a tracked configuration must not be able to
// shadow credentials, the runtime identity, a loader hook, or the AWS
// authority markers.
func TestParseChildEnvironmentRefusesProtectedNames(t *testing.T) {
	for _, value := range []string{
		"OPENCODE_PASSWORD=replace:x",
		"OPENCODE_DB=replace:/tmp/x",
		"AWS_SECRET_ACCESS_KEY=replace:x",
		"AWS_PROFILE=replace:development",
		"CMA_SUPERVISOR_TOOL_ROLE_ASSUMED=replace:1",
		"KLIPSPRINGER_TOKEN=replace:x",
		"LD_PRELOAD=replace:/tmp/x.so",
		"NODE_OPTIONS=replace:--require=/tmp/x",
		"GITHUB_TOKEN=replace:x",
	} {
		if _, err := parseChildEnvironment([]string{value}); err == nil {
			t.Fatalf("%s was accepted", value)
		} else if !strings.Contains(err.Error(), "refused") {
			t.Fatalf("%s: unexpected error %v", value, err)
		}
	}
}

func TestApplyChildEnvironmentComposes(t *testing.T) {
	t.Setenv("PASS_ME", "inherited")
	env := map[string]string{"PATH": "/usr/bin", "TMPDIR": "/dev/shm/x", "DROP_ME": "present"}
	entries, err := parseChildEnvironment([]string{
		"PATH=prepend:/worktree/bin",
		"PATH=append:/opt/bin",
		"TMPDIR=replace:/var/tmp/eland/run",
		"DROP_ME=unset",
		"PASS_ME=pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := applyChildEnvironment(env, entries, nil); err != nil {
		t.Fatal(err)
	}
	if env["PATH"] != "/worktree/bin:/usr/bin:/opt/bin" {
		t.Fatalf("PATH = %q", env["PATH"])
	}
	if env["TMPDIR"] != "/var/tmp/eland/run" {
		t.Fatalf("TMPDIR = %q", env["TMPDIR"])
	}
	if _, ok := env["DROP_ME"]; ok {
		t.Fatal("DROP_ME survived unset")
	}
	if env["PASS_ME"] != "inherited" {
		t.Fatalf("PASS_ME = %q", env["PASS_ME"])
	}
	record := environmentRecord(entries, env)
	if len(record) != len(entries) {
		t.Fatalf("record = %v", record)
	}
}

func TestSweepStaleScratchRemovesDeadOwners(t *testing.T) {
	root := t.TempDir()
	stale := root + "/klipspringer-dead"
	live := root + "/klipspringer-live"
	for _, dir := range []string{stale, live} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(stale+"/owner", []byte("999999"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live+"/owner", []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	// Age both directories past the sweep cutoff without changing the PID files.
	old := timeHoursAgo(2)
	for _, dir := range []string{stale, live} {
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	sweepStaleScratch(root)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("a dead owner's scratch survived")
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("a live owner's scratch was removed: %v", err)
	}
}

func timeHoursAgo(hours int) time.Time {
	return time.Now().Add(-time.Duration(hours) * time.Hour)
}

// The token vocabulary is the launch's own values, not the host shell.
func TestApplyChildEnvironmentExpandsTokens(t *testing.T) {
	env := map[string]string{}
	entries, err := parseChildEnvironment([]string{
		"GOTMPDIR=replace:{{home}}/.cache/gotmp",
		"PWD_COPY=replace:{{projectDirectory}}",
		"TMP=replace:{{scratchDirectory}}/work",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := applyChildEnvironment(env, entries, map[string]string{
		"home": "/home/u", "projectDirectory": "/worktree", "scratchDirectory": "/var/tmp/run",
	}); err != nil {
		t.Fatal(err)
	}
	if env["GOTMPDIR"] != "/home/u/.cache/gotmp" || env["PWD_COPY"] != "/worktree" || env["TMP"] != "/var/tmp/run/work" {
		t.Fatalf("env = %v", env)
	}
	bad, err := parseChildEnvironment([]string{"X=replace:{{runDirectory}}"})
	if err != nil {
		t.Fatal(err)
	}
	if err := applyChildEnvironment(env, bad, map[string]string{"home": "/home/u"}); err == nil {
		t.Fatal("an unknown token was accepted")
	}
}
