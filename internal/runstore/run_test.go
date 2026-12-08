// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package runstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/ayode-institute/klipspringer/internal/instructions"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunHierarchyAndExactInstructionBinding(t *testing.T) {
	state := t.TempDir()
	_ = os.Chmod(state, 0700)
	r, e := Create(state, "reviewer", redact.NewRedactor(nil))
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	parts := strings.Split(r.Relative, string(os.PathSeparator))
	if len(parts) != 3 || parts[0] != r.Host || len(parts[1]) != 8 || r.Path != filepath.Join(state, "raw", r.Relative) {
		t.Fatal("layout changed", r.Relative, r.Path)
	}
	input := t.TempDir()
	content := []byte("# Instructions\nRead exactly this file.\n")
	sum := sha256.Sum256(content)
	if e = os.MkdirAll(filepath.Join(input, "files", "policy"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(input, "files/policy/role.md"), content, 0600); e != nil {
		t.Fatal(e)
	}
	manifest := map[string]any{"version": 1, "role": "reviewer", "sources": []any{map[string]any{"id": "policy", "root": "/provenance-only"}}, "files": []any{map[string]any{"id": "role", "source": "policy", "path": "role.md", "stored_sha256": hex.EncodeToString(sum[:])}}, "entrypoints": []string{"role"}, "order": []string{"role"}, "references": []any{}}
	raw, _ := json.MarshalIndent(manifest, "", "  ")
	raw = append(raw, '\n')
	if e = os.WriteFile(filepath.Join(input, "manifest.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	snapshot, e := instructions.Read(filepath.Join(input, "manifest.json"), "reviewer")
	if e != nil {
		t.Fatal(e)
	}
	output, e := r.CopyInstructions(snapshot)
	if e != nil {
		t.Fatal(e)
	}
	copied, e := os.ReadFile(output)
	if e != nil || !bytes.Equal(copied, raw) {
		t.Fatal("original manifest bytes changed", e)
	}
	target := t.TempDir()
	if !Outside(state, target) || Outside(target, target) || Outside(filepath.Join(target, "state"), target) {
		t.Fatal("target/state boundary")
	}
	binding, e := r.Bind(target, output, raw)
	if e != nil || binding["runDir"] != r.Path || binding["instructionManifestSHA256"] != hash(raw) {
		t.Fatal("binding", binding, e)
	}
	rows, e := r.Store.History()
	if e != nil || len(rows) != 3 {
		t.Fatal("durable binding events", rows, e)
	}
	if _, e = r.Store.Emit("ready", map[string]any{"safe": true}, "ready"); e != nil {
		t.Fatal("raw journal stopped without a registry mount", e)
	}
	// No registry-v2 tree may be written by a run. Walk the state root and the
	// journal's own manifest to prove the capture is raw-only.
	if e = filepath.WalkDir(state, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "registry-v2" {
			t.Errorf("registry-v2 written under %s", path)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	body, e := os.ReadFile(filepath.Join(r.Path, "manifest.json"))
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(body), "registryProjectionVersion") {
		t.Fatalf("run manifest still declares a registry projection: %s", body)
	}
}
func TestRunRefusesAPublicStateRoot(t *testing.T) {
	state := t.TempDir()
	if e := os.Chmod(state, 0755); e != nil {
		t.Fatal(e)
	}
	if r, e := Create(state, "reviewer", redact.NewRedactor(nil)); e == nil {
		r.Close()
		t.Fatal("public state root accepted")
	}
	names, e := os.ReadDir(state)
	if e != nil || len(names) != 0 {
		t.Fatal("raw created before state admission", names, e)
	}
}
