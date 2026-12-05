// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const runDocument = `{"version":1,"options":{"config":"/fixture/agents.json","instructions":"/fixture/manifest.json","state-root":"/fixture/state","sassaby-root":"/fixture/registry","duration":1.5,"capture-root":["/fixture/repo"]},"parameters":{"application":"synthetic","nested":{"limit":17}}}`

func TestRunConfigurationSharesCLIValidationAndKeepsOpaqueParameters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launch.json")
	if err := os.WriteFile(path, []byte(runDocument), 0600); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{{"run", "--run-config", path}, {"run", "--run-config=" + path}} {
		a, err := Parse(argv, "/fixture/repo")
		if err != nil || a.Float("duration") != 1.5 || a.String("cwd") != "/fixture/repo" || len(a.Strings("capture_root")) != 1 || a["parameters"].(map[string]any)["application"] != "synthetic" {
			t.Fatalf("JSON launch: %#v %v", a, err)
		}
	}
	if _, err := Parse([]string{"run", "--run-config", path, "--duration", "1"}, "/fixture"); err == nil {
		t.Fatal("ambiguous mixed configuration admitted")
	}
}

func TestRunConfigurationRefusesMalformedTypesVersionsAndPaths(t *testing.T) {
	for _, body := range []string{
		strings.Replace(runDocument, `"version":1`, `"version":true`, 1),
		strings.Replace(runDocument, `"version":1`, `"version":1.0`, 1),
		strings.Replace(runDocument, `"version":1`, `"version":1,"version":1`, 1),
		strings.Replace(runDocument, `"duration":1.5`, `"duration":"1.5"`, 1),
		strings.Replace(runDocument, `"duration":1.5`, `"duration":true`, 1),
		strings.Replace(runDocument, `"duration":1.5`, `"parent-pid":1.5`, 1),
		strings.Replace(runDocument, `"duration":1.5`, `"dur":1.5`, 1),
		strings.Replace(runDocument, `"duration":1.5`, `"live-links":"true"`, 1),
		strings.Replace(runDocument, `["/fixture/repo"]`, `"/fixture/repo"`, 1),
		strings.Replace(runDocument, `/fixture/agents.json`, `relative.json`, 1),
		strings.Replace(runDocument, `"application":"synthetic"`, `"application":"synthetic","application":"duplicate"`, 1),
		strings.Replace(runDocument, `"duration":1.5`, `"run-config":"/fixture/recursive"`, 1),
	} {
		path := filepath.Join(t.TempDir(), "launch.json")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Parse([]string{"run", "--run-config", path}, "/fixture"); err == nil {
			t.Fatal("invalid JSON configuration accepted")
		}
	}
}

func TestRunConfigurationRefusesOversizedInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launch.json")
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", ConfigurationBytes+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse([]string{"run", "--run-config", path}, "/fixture"); err == nil {
		t.Fatal("oversized configuration accepted")
	}
}
