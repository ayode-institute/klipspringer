// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package sourcecheck

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicHeaders(t *testing.T) {
	root, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	required := []string{"© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.", "SPDX-License-Identifier: MIT", "Licensed under the MIT License. See LICENSE in the repository root.", "https://ayode.institute"}
	e = filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == ".build" || d.Name() == "bin" || d.Name() == "coordinator" {
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(path) {
		case ".go", ".js", ".mjs", ".sh", ".md":
		default:
			return nil
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if len(b) > 1000 {
			b = b[:1000]
		}
		for _, text := range required {
			if !bytes.Contains(b, []byte(text)) {
				t.Errorf("%s: missing public notice %q", path, text)
			}
		}
		for _, text := range []string{"confidential and proprietary", "All rights reserved."} {
			if strings.Contains(string(b), text) {
				t.Errorf("%s: incompatible public header", path)
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(root, "LICENSE"))
	if e != nil || !bytes.Contains(b, []byte("Permission is hereby granted, free of charge")) {
		t.Fatal("MIT license absent", e)
	}
}
