// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"testing"

	"github.com/ayode-institute/klipspringer/plugin"
)

func TestSupportedOpenCodeAdmission(t *testing.T) {
	if SupportedOpenCode != "2.7.0" {
		t.Fatalf("SupportedOpenCode = %q, want %q", SupportedOpenCode, "2.7.0")
	}
	source, err := plugin.Files.ReadFile("server.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(source, []byte("version: '"+SupportedOpenCode+"'")) {
		t.Fatalf("embedded plugin does not report version %s", SupportedOpenCode)
	}
	for _, accepted := range []string{"opencode v2.7.0\n", "opencode v2.7.0"} {
		if !acceptsOpenCodeVersion(accepted) {
			t.Fatalf("version %q was refused", accepted)
		}
	}
	for _, refused := range []string{"opencode v2.4.2\n", "opencode v2.7.1\n", "opencode v2.70.0\n", "2.7.0\n", ""} {
		if acceptsOpenCodeVersion(refused) {
			t.Fatalf("version %q was accepted", refused)
		}
	}
}
