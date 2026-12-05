// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assets

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedAssetCannotBeReplacedByAdjacentPlugin(t *testing.T) {
	root := t.TempDir()
	_ = os.Chmod(root, 0700)
	if e := os.WriteFile(filepath.Join(root, "server.mjs"), []byte("untrusted adjacent asset"), 0600); e != nil {
		t.Fatal(e)
	}
	u, e := Materialize(root)
	if e != nil || u == "" {
		t.Fatal(u, e)
	}
	actual, e := os.ReadFile(filepath.Join(root, "capture-plugin/server.mjs"))
	want, _ := files.ReadFile("server.mjs")
	if e != nil || !bytes.Equal(actual, want) {
		t.Fatal("asset escaped binary binding", e)
	}
	if _, e = Materialize(root); e == nil {
		t.Fatal("existing asset directory adopted")
	}
}
