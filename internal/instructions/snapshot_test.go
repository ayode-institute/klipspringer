// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package instructions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) (string, map[string]any) {
	t.Helper()
	root := t.TempDir()
	if e := os.MkdirAll(filepath.Join(root, "files", "role"), 0700); e != nil {
		t.Fatal(e)
	}
	content := []byte("Exact instruction bytes.\n")
	sum := sha256.Sum256(content)
	if e := os.WriteFile(filepath.Join(root, "files", "role", "role.md"), content, 0600); e != nil {
		t.Fatal(e)
	}
	m := map[string]any{"version": 1, "role": "reviewer", "sources": []any{map[string]any{"id": "role", "root": "/source-must-not-be-read"}}, "files": []any{map[string]any{"id": "role", "source": "role", "path": "role.md", "stored_sha256": hex.EncodeToString(sum[:])}}, "entrypoints": []string{"role"}, "order": []string{"role"}, "references": []any{}}
	return filepath.Join(root, "manifest.json"), m
}
func writeManifest(t *testing.T, path string, m map[string]any) []byte {
	t.Helper()
	b, e := json.MarshalIndent(m, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	b = append(b, '\n')
	if e = os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	return b
}
func TestExactSnapshotAndSourceProvenanceOnly(t *testing.T) {
	p, m := fixture(t)
	raw := writeManifest(t, p, m)
	s, e := Read(p, "reviewer")
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(s.Raw, raw) || string(s.Files["role"]) != "Exact instruction bytes.\n" {
		t.Fatal("instruction bytes changed")
	}
}
func TestSnapshotMismatchRefusesWithValidTwin(t *testing.T) {
	for _, kind := range []string{"version", "role", "hash", "extra", "missing", "symlink", "traversal", "closure", "order", "duplicate-source", "duplicate-file", "invalid-unicode"} {
		t.Run(kind, func(t *testing.T) {
			p, m := fixture(t)
			writeManifest(t, p, m)
			if _, e := Read(p, "reviewer"); e != nil {
				t.Fatal("valid twin", e)
			}
			f := m["files"].([]any)[0].(map[string]any)
			root := filepath.Dir(p)
			switch kind {
			case "version":
				m["version"] = 2
			case "role":
				m["role"] = "other"
			case "hash":
				f["stored_sha256"] = hex.EncodeToString(make([]byte, 32))
			case "extra":
				if e := os.WriteFile(filepath.Join(root, "files", "extra.md"), []byte("extra"), 0600); e != nil {
					t.Fatal(e)
				}
			case "missing":
				if e := os.Remove(filepath.Join(root, "files", "role", "role.md")); e != nil {
					t.Fatal(e)
				}
			case "symlink":
				file := filepath.Join(root, "files", "role", "role.md")
				if e := os.Rename(file, file+".real"); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink(file+".real", file); e != nil {
					t.Fatal(e)
				}
			case "traversal":
				f["path"] = "../role.md"
			case "closure":
				m["entrypoints"] = []string{"absent"}
			case "order":
				m["order"] = []string{"role", "role"}
			case "duplicate-source":
				m["sources"] = append(m["sources"].([]any), m["sources"].([]any)[0])
			case "duplicate-file":
				m["files"] = append(m["files"].([]any), m["files"].([]any)[0])
			case "invalid-unicode":
				data := []byte{0xff}
				sum := sha256.Sum256(data)
				f["stored_sha256"] = hex.EncodeToString(sum[:])
				if e := os.WriteFile(filepath.Join(root, "files", "role", "role.md"), data, 0600); e != nil {
					t.Fatal(e)
				}
			}
			writeManifest(t, p, m)
			if _, e := Read(p, "reviewer"); e == nil {
				t.Fatal("invalid snapshot accepted")
			}
		})
	}
}
