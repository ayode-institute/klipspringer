// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ayode-institute/klipspringer/internal/cli"
)

// Capture and collect learn the external agent's identity from the leaf's own
// @session ready row; the command-line leaf and step are the address.
func TestExternalAgentReadsTheSessionReadyRow(t *testing.T) {
	mount := t.TempDir()
	leaf := filepath.Join(mount, "project", "00", "00", "00", "01", "project-00000001")
	if err := os.MkdirAll(leaf, 0o700); err != nil {
		t.Fatal(err)
	}
	row, err := json.Marshal(map[string]any{
		"kind": "ready", "agent": "reviewer", "step": "step-1",
		"instance": "instance-1", "issue": "owner/project#1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leaf, "@session"), append(row, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	gotLeaf, identity, err := externalAgent(cli.Args{"registry_leaf": leaf, "step": "step-1"}, mount)
	if err != nil {
		t.Fatalf("a complete external identity was refused: %v", err)
	}
	if gotLeaf != leaf || identity.Agent != "reviewer" || identity.Instance != "instance-1" || identity.Issue != "owner/project#1" {
		t.Fatalf("external identity = %q %+v", gotLeaf, identity)
	}
	// The address is required, the step is required, and a leaf outside the
	// mount or with no ready row is refused rather than publishing unattributed.
	for name, args := range map[string]cli.Args{
		"no leaf":    {"step": "step-1"},
		"no step":    {"registry_leaf": leaf},
		"outside":    {"registry_leaf": t.TempDir(), "step": "step-1"},
		"no session": {"registry_leaf": filepath.Join(mount, "other", "00", "00", "00", "02", "other-00000002"), "step": "step-1"},
	} {
		if _, _, err := externalAgent(args, mount); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}
