// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"os"
	"path/filepath"
	"testing"
)

// The operator's identity file becomes the step's environment; a fleet without
// one yields nothing rather than an error.
func TestIdentityEnvironment(t *testing.T) {
	root := t.TempDir()
	if got := identityEnvironment(root); len(got) != 0 {
		t.Fatalf("a fleet without an identity file produced %v", got)
	}
	dir := filepath.Join(root, ".config")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"github":{"implementation-username":"A","review-username":"B","merge-username":"A","issue-management-username":"A"}}`
	if err := os.WriteFile(filepath.Join(dir, "identity.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got := identityEnvironment(root)
	if got["IDENTITY_IMPLEMENTATION_USERNAME"] != "A" || got["IDENTITY_REVIEW_USERNAME"] != "B" {
		t.Fatalf("identity environment = %v", got)
	}
	if _, present := got["IDENTITY_COMMIT_EMAIL"]; present {
		t.Fatalf("an undeclared value was invented: %v", got)
	}
}
