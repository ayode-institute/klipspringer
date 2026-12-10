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
	"strings"
)

// identityNames maps the operator's identity file onto the environment a step
// receives. The file is fleet configuration — declared once, read by every step —
// so a precheck can compare against a fact rather than infer one from a commit.
var identityNames = map[string]string{
	"implementation-username":   "IDENTITY_IMPLEMENTATION_USERNAME",
	"commit-username":           "IDENTITY_COMMIT_USERNAME",
	"commit-email":              "IDENTITY_COMMIT_EMAIL",
	"review-username":           "IDENTITY_REVIEW_USERNAME",
	"merge-username":            "IDENTITY_MERGE_USERNAME",
	"issue-management-username": "IDENTITY_ISSUE_MANAGEMENT_USERNAME",
}

// identityEnvironment reads <storage-root>/.config/identity.json. A missing file
// yields no variables: a fleet that has not declared its identities is not a step
// refusing its own environment.
func identityEnvironment(storageRoot string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(storageRoot) == "" {
		return out
	}
	body, err := os.ReadFile(filepath.Join(storageRoot, ".config", "identity.json"))
	if err != nil {
		return out
	}
	var document struct {
		GitHub map[string]string `json:"github"`
	}
	if json.Unmarshal(body, &document) != nil {
		return out
	}
	for key, name := range identityNames {
		if value := strings.TrimSpace(document.GitHub[key]); value != "" {
			out[name] = value
		}
	}
	return out
}
