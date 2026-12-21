// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"testing"

	"github.com/ayode-institute/klipspringer/internal/cli"
)

// `klipspringer env` is the inspectable effective environment. It must show the
// launcher's callback and arbiter facts, with the callback token redacted, or an
// operator diagnosing a route sees a different environment from the one the
// agent runs in.
func TestExplainIncludesLauncherEnvironment(t *testing.T) {
	t.Setenv("KLIP_HARTEBEEST_SOCKET", "/var/tmp/eland/hartebeest-question-fixture.sock")
	t.Setenv("KLIP_HARTEBEEST_TOKEN", "fixture-callback-token")
	t.Setenv("KLIP_QUESTION_TIMEOUT_MS", "330000")
	t.Setenv("KLIP_ARBITER", "1")
	t.Setenv("KLIP_QUESTION_DISABLED", "1")
	t.Setenv("KLIP_ARBITER_READ_PATHS", `["/run","/evidence"]`)

	rows, err := Explain(cli.Args{"tmpdir_root": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, row := range rows {
		got[row.Name] = row.Value
	}
	if got["KLIP_HARTEBEEST_SOCKET"] != "/var/tmp/eland/hartebeest-question-fixture.sock" {
		t.Fatalf("socket = %q", got["KLIP_HARTEBEEST_SOCKET"])
	}
	if got["KLIP_HARTEBEEST_TOKEN"] != "[redacted]" {
		t.Fatalf("token = %q, want [redacted]", got["KLIP_HARTEBEEST_TOKEN"])
	}
	for name, want := range map[string]string{
		"KLIP_QUESTION_TIMEOUT_MS": "330000",
		"KLIP_ARBITER":             "1",
		"KLIP_QUESTION_DISABLED":   "1",
		"KLIP_ARBITER_READ_PATHS":  `["/run","/evidence"]`,
	} {
		if got[name] != want {
			t.Fatalf("%s = %q, want %q", name, got[name], want)
		}
	}
}

// An environment without a callback must not invent one. The nonexistence of
// the fact is the signal that the plugin escalates.
func TestExplainOmitsAbsentLauncherEnvironment(t *testing.T) {
	for _, name := range launcherEnvironment {
		t.Setenv(name, "")
	}
	rows, err := Explain(cli.Args{"tmpdir_root": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		for _, name := range launcherEnvironment {
			if row.Name == name {
				t.Fatalf("absent launcher fact %q was invented: %q", name, row.Value)
			}
		}
	}
}
