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
	"github.com/ayode-institute/klipspringer/internal/testutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMountedRunHierarchyAndExactInstructionBinding(t *testing.T) {
	mount, detach := testutil.Mount(t)
	state := t.TempDir()
	_ = os.Chmod(state, 0700)
	r, e := Create(state, mount, "reviewer", redact.NewRedactor(nil))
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
	if _, e = os.Stat(filepath.Join(mount, r.Relative, "registry-v2", "s00000000000000000001", "@events")); e != nil {
		t.Fatal("shared projection missing", e)
	}
	detach()
	if _, e = r.Store.Emit("ready", map[string]any{"safe": true}, "ready"); e == nil {
		t.Fatal("unmounted projection acknowledged")
	}
}
func TestRunRefusesPlainDirectoryBeforeAllocating(t *testing.T) {
	state := t.TempDir()
	_ = os.Chmod(state, 0700)
	if r, e := Create(state, t.TempDir(), "reviewer", redact.NewRedactor(nil)); e == nil {
		r.Close()
		t.Fatal("plain registry directory accepted")
	}
	names, e := os.ReadDir(state)
	if e != nil || len(names) != 0 {
		t.Fatal("raw created before mount admission", names, e)
	}
}
