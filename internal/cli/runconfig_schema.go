// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package cli

import (
	"encoding/json"
	"sort"
)

// RunConfigSchema renders the published JSON Schema for the run-config
// envelope.
//
// It is generated from specs["run"] — the same table Parse enforces — rather
// than written by hand, so the published document cannot describe an option the
// binary refuses, or omit one it accepts. The checked-in copy is compared
// against this function by a test, which is what keeps the two from drifting.
//
// The document declares only keywords the runtime's own schema validator
// enforces, so the published contract is one the code can actually check.
func RunConfigSchema() ([]byte, error) {
	properties := map[string]any{}
	required := []string{}
	for _, field := range specs["run"] {
		name := jsonName(field.Name)
		property := map[string]any{}
		if field.Kind == "append" {
			property["type"] = "array"
			property["items"] = map[string]any{"type": "string"}
		} else {
			property["type"] = jsonType(field.Kind)
		}
		if len(field.Choices) > 0 {
			property["enum"] = field.Choices
		}
		// A consumer reading the published contract should not have to read the
		// Go to learn what omitting an option means.
		if field.Default != nil {
			property["default"] = field.Default
		}
		properties[name] = property
		if field.Required {
			required = append(required, name)
		}
	}
	sort.Strings(required)
	document := map[string]any{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"$id":                  "https://ayode.institute/schemas/klipspringer/run-config/v1.schema.json",
		"title":                "klipspringer run-config v1",
		"description":          "The document accepted by `klipspringer run --run-config`. Generated from the flag table Parse enforces; do not edit by hand.",
		"type":                 "object",
		"required":             []string{"version", "options", "parameters"},
		"additionalProperties": false,
		"properties": map[string]any{
			"version": map[string]any{"const": 1},
			"options": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             required,
				"properties":           properties,
			},
			"parameters": map[string]any{"type": "object"},
		},
	}
	return json.MarshalIndent(document, "", "  ")
}

// jsonName is the document's key for a flag: the flag keeps kebab-case, except
// the project directory, whose envelope key is camelCase and predates the flag.
func jsonName(flag string) string {
	if flag == "project-directory" {
		return "projectDirectory"
	}
	return flag
}

func jsonType(kind string) any {
	switch kind {
	case "bool":
		return "boolean"
	case "int":
		return "integer"
	case "float":
		return "number"
	default:
		return "string"
	}
}
