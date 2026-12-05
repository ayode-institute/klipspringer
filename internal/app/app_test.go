// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/testutil"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func instructionFixture(t *testing.T) (string, []byte) {
	t.Helper()
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "files/policy"), 0700)
	body := []byte("# Instructions\nExact bytes.\n")
	sum := sha256.Sum256(body)
	_ = os.WriteFile(filepath.Join(root, "files/policy/role.md"), body, 0600)
	m := map[string]any{"version": 1, "role": "reviewer", "sources": []any{map[string]any{"id": "policy"}}, "files": []any{map[string]any{"id": "role", "source": "policy", "path": "role.md", "stored_sha256": hex.EncodeToString(sum[:])}}, "entrypoints": []string{"role"}, "order": []string{"role"}, "references": []any{}}
	raw, _ := json.MarshalIndent(m, "", "  ")
	raw = append(raw, '\n')
	path := filepath.Join(root, "manifest.json")
	_ = os.WriteFile(path, raw, 0600)
	return path, raw
}
func TestCompiledPrepareAndReplayWithoutPython(t *testing.T) {
	binary := os.Getenv("KLIP_BINARY")
	if !filepath.IsAbs(binary) {
		t.Skip("requires compiled Go CLI")
	}
	mount, _ := testutil.Mount(t)
	root := t.TempDir()
	_ = os.Chmod(root, 0700)
	state := filepath.Join(root, "new-state")
	ready := filepath.Join(root, "ready.json")
	target := t.TempDir()
	snapshot, raw := instructionFixture(t)
	cmd := exec.Command(binary, "prepare-coordinator", "--instruction-snapshot", snapshot, "--target-directory", target, "--role", "reviewer", "--state-root", state, "--sassaby-root", mount, "--ready-file", ready)
	cmd.Env = []string{"PATH=/no-interpreters", "HOME=" + root}
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal(e, string(output))
	}
	b, e := os.ReadFile(ready)
	if e != nil {
		t.Fatal(e)
	}
	var receipt map[string]any
	if json.Unmarshal(b, &receipt) != nil {
		t.Fatal("invalid readiness")
	}
	if receipt["targetDirectory"] != target || receipt["role"] != "reviewer" {
		t.Fatal("wrong immutable binding")
	}
	copied, e := os.ReadFile(receipt["instructionManifest"].(string))
	if e != nil || !bytes.Equal(copied, raw) {
		t.Fatal("snapshot modified", e)
	}
	cmd = exec.Command(binary, "replay", "--run-dir", receipt["runDir"].(string), "--sassaby-root", mount)
	cmd.Env = []string{"PATH=/no-interpreters", "HOME=" + root}
	if b, e = cmd.CombinedOutput(); e != nil {
		t.Fatal("Go-only replay", e, string(b))
	}
}
func TestPrepareRefusesTargetStateAndExtraInstructions(t *testing.T) {
	root := t.TempDir()
	_ = os.Chmod(root, 0700)
	snapshot, _ := instructionFixture(t)
	ready := filepath.Join(root, "ready.json")
	_ = os.WriteFile(ready, []byte("stale"), 0600)
	a := cli.Args{"instruction_snapshot": snapshot, "target_directory": root, "role": "reviewer", "state_root": filepath.Join(root, "state"), "sassaby_root": root, "ready_file": ready}
	if e := Prepare(context.Background(), a); e == nil {
		t.Fatal("state within target accepted")
	}
	if _, e := os.Stat(ready); !os.IsNotExist(e) {
		t.Fatal("stale readiness retained")
	}
	a["target_directory"] = t.TempDir()
	_ = os.WriteFile(filepath.Join(filepath.Dir(snapshot), "files/policy/extra.md"), []byte("unlisted"), 0600)
	if e := Prepare(context.Background(), a); e == nil {
		t.Fatal("unmanifested instructions accepted")
	}
	if _, e := os.Stat(filepath.Join(root, "state")); !os.IsNotExist(e) {
		t.Fatal("invalid snapshot allocated state")
	}
}

func TestPrepareProjectionFailureNeverPublishesReadiness(t *testing.T) {
	mount, detach := testutil.Mount(t)
	root := t.TempDir()
	if e := os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	snapshot, _ := instructionFixture(t)
	ready := filepath.Join(root, "ready.json")
	a := cli.Args{"instruction_snapshot": snapshot, "target_directory": t.TempDir(), "role": "reviewer", "state_root": filepath.Join(root, "state"), "sassaby_root": mount, "ready_file": ready}
	if e := Prepare(context.Background(), a); e != nil {
		t.Fatal("valid mounted twin", e)
	}
	before, _ := filepath.Glob(filepath.Join(root, "state/raw/*/*/*"))
	detach()
	if e := Prepare(context.Background(), a); e == nil {
		t.Fatal("detached mount accepted")
	}
	if _, e := os.Stat(ready); !os.IsNotExist(e) {
		t.Fatal("readiness survived failed publication", e)
	}
	after, _ := filepath.Glob(filepath.Join(root, "state/raw/*/*/*"))
	if len(after) != len(before) {
		t.Fatal("detached mount allocated raw run")
	}
}
