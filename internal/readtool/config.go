// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package readtool

import (
	"encoding/json"
	"github.com/ayode-institute/klipspringer/rawjson"
)

// DecodeConfig refuses incomplete policy documents rather than accepting zero
// values that weaken the originating process's permission authority.
func DecodeConfig(data []byte) (Policy, []Grant, error) {
	var policy Policy
	if len(data) > 8<<20 {
		return policy, nil, ErrRead
	}
	v, err := rawjson.Decode(data)
	if err != nil {
		return policy, nil, ErrRead
	}
	m, ok := v.(map[string]any)
	if !ok || len(m) != 3 || m["version"] != json.Number("1") {
		return policy, nil, ErrRead
	}
	p, ok := m["policy"].(map[string]any)
	if !ok || len(p) != 6 {
		return policy, nil, ErrRead
	}
	for _, key := range []string{"version", "root", "originalHome", "protectedRoots", "disabled", "rules"} {
		if _, ok := p[key]; !ok {
			return policy, nil, ErrRead
		}
	}
	if _, ok := p["disabled"].(bool); !ok {
		return policy, nil, ErrRead
	}
	if _, ok := p["protectedRoots"].([]any); !ok {
		return policy, nil, ErrRead
	}
	rules, ok := p["rules"].([]any)
	if !ok {
		return policy, nil, ErrRead
	}
	for _, r := range rules {
		rule, ok := r.(map[string]any)
		if !ok || len(rule) != 3 {
			return policy, nil, ErrRead
		}
	}
	files, ok := m["files"].([]any)
	if !ok || len(files) > 16384 {
		return policy, nil, ErrRead
	}
	for _, f := range files {
		file, ok := f.(map[string]any)
		if !ok || len(file) != 3 {
			return policy, nil, ErrRead
		}
	}
	var document struct {
		Version int     `json:"version"`
		Policy  Policy  `json:"policy"`
		Files   []Grant `json:"files"`
	}
	if json.Unmarshal(data, &document) != nil || document.Policy.validate() != nil {
		return policy, nil, ErrRead
	}
	return document.Policy, document.Files, nil
}
