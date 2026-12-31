// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package cli preserves supported public commands independently of runtime effects.
package cli

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

var ErrArguments = errors.New("invalid command arguments")
var ErrHelp = errors.New("help requested")

type Spec struct {
	Name, Key, Kind string
	Required        bool
	OmitUnset       bool
	Default         any
	Choices         []string
}
type Args map[string]any

func (a Args) String(key string) string { s, _ := a[key].(string); return s }
func (a Args) Strings(key string) []string {
	s, _ := a[key].([]string)
	return append([]string(nil), s...)
}
func (a Args) Int(key string) int64 {
	switch n := a[key].(type) {
	case int:
		return int64(n)
	case int64:
		return n
	}
	return 0
}
func (a Args) Float(key string) float64 {
	switch n := a[key].(type) {
	case int:
		return float64(n)
	case float64:
		return n
	}
	return 0
}
func (a Args) Bool(key string) bool { v, _ := a[key].(bool); return v }

var specs = map[string][]Spec{
	"read-configuration": {{Name: "reference", Key: "reference", Kind: "string", Required: true}},
	"steer": {
		{Name: "ready-file", Key: "ready_file", Kind: "string", Required: true},
		{Name: "text", Key: "text", Kind: "string", Required: true},
		{Name: "interrupt", Key: "interrupt", Kind: "bool", Required: false, Default: false},
		{Name: "redact-env", Key: "redact_env", Kind: "string", Required: false, Default: "", Choices: nil},
	},
	"pause": {
		{Name: "ready-file", Key: "ready_file", Kind: "string", Required: true},
		{Name: "redact-env", Key: "redact_env", Kind: "string", Required: false, Default: "", Choices: nil},
	},
	"status": {
		{Name: "ready-file", Key: "ready_file", Kind: "string", Required: true},
		{Name: "redact-env", Key: "redact_env", Kind: "string", Required: false, Default: "", Choices: nil},
	},
	"resume": {
		{Name: "ready-file", Key: "ready_file", Kind: "string", Required: true},
		{Name: "redact-env", Key: "redact_env", Kind: "string", Required: false, Default: "", Choices: nil},
	},
	"validate-launch-spec": {
		{Name: "file", Key: "file", Kind: "string", Required: true},
	},
	"run": {
		{Name: "review-id", Key: "review_id", Kind: "string", Default: ""},
		{Name: "review-segment-id", Key: "review_segment_id", Kind: "string", Default: ""},
		{Name: "config", Key: "config", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "instructions", Key: "instructions", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "state-root", Key: "state_root", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "sassaby-root", Key: "sassaby_root", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "cwd", Key: "cwd", Kind: "string", Required: false, Default: "$CWD", Choices: nil},
		{Name: "project-directory", Key: "project_directory", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "tmpdir", Key: "tmpdir", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "tmpdir-root", Key: "tmpdir_root", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "child-environment", Key: "child_environment", Kind: "append", Required: false, Default: []string{}, Choices: nil},
		{Name: "opencode", Key: "opencode", Kind: "string", Required: false, Default: "opencode", Choices: nil},
		{Name: "blesbok", Key: "blesbok", Kind: "string", Required: false, Default: "blesbok", Choices: nil},
		{Name: "provider-id", Key: "provider_id", Kind: "string", Required: false, Default: "blesbok", Choices: []string{"blesbok", "modelrouter"}},
		{Name: "mcp-config", Key: "mcp_config", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "mcp-worktree", Key: "mcp_worktree", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "mcp-allowlist", Key: "mcp_allowlist", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "parent-pid", Key: "parent_pid", Kind: "int", Required: false, Default: 0, Choices: nil},
		{Name: "report", Key: "report", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "attribution-issue", Key: "attribution_issue", Kind: "int", Required: false, Default: 0, Choices: nil},
		{Name: "attribution-entry-point", Key: "attribution_entry_point", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "attribution-work-path", Key: "attribution_work_path", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "attribution-run-id", Key: "attribution_run_id", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "permissions", Key: "permissions", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "redact-env", Key: "redact_env", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "capture-root", Key: "capture_root", Kind: "append", Required: false, Default: []string{}, Choices: nil},
		{Name: "storage-root", Key: "storage_root", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "state-dir", Key: "state_dir", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "log-dir", Key: "log_dir", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "registry-leaf", Key: "registry_leaf", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "issue-ref", Key: "issue_ref", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "step", Key: "step", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "agent-observer", Key: "agent_observer", Kind: "bool", Required: false, Default: false, Choices: nil},
		{Name: "prompt-file", Key: "prompt_file", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "ready-file", Key: "ready_file", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "duration", Key: "duration", Kind: "float", Required: false, Default: 0, Choices: nil},
		{Name: "offline-test", Key: "offline_test", Kind: "bool", Required: false, Default: false, Choices: nil},
		{Name: "live-links", Key: "live_links", Kind: "bool", Required: false, Default: false, Choices: nil},
	},
	"env": {
		{Name: "run-config", Key: "run_config", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "json", Key: "json", Kind: "bool", Required: false, Default: false, Choices: nil},
	},
	"prepare-coordinator": {
		{Name: "instruction-snapshot", Key: "instruction_snapshot", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "target-directory", Key: "target_directory", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "role", Key: "role", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "state-root", Key: "state_root", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "sassaby-root", Key: "sassaby_root", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "ready-file", Key: "ready_file", Kind: "string", Required: true, Default: nil, Choices: nil},
	},
	"capture": {
		{Name: "review-id", Key: "review_id", Kind: "string", Default: ""},
		{Name: "review-segment-id", Key: "review_segment_id", Kind: "string", Default: ""},
		{Name: "state-root", Key: "state_root", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "sassaby-root", Key: "sassaby_root", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "role", Key: "role", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "gateway-ready-file", Key: "gateway_ready_file", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "ready-file", Key: "ready_file", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "opencode-ready-file", Key: "opencode_ready_file", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "parent-pid", Key: "parent_pid", Kind: "int", Required: true, Default: nil, Choices: nil},
		{Name: "capture-root", Key: "capture_root", Kind: "append", Required: false, Default: []string{}, Choices: nil},
		{Name: "reader-config", Key: "reader_config", Kind: "string", Default: nil, OmitUnset: true},
		{Name: "capture-inputs", Key: "capture_inputs", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "instruction-snapshot", Key: "instruction_snapshot", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "runtime-directory", Key: "runtime_directory", Kind: "string", Default: nil},
		{Name: "storage-root", Key: "storage_root", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "state-dir", Key: "state_dir", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "log-dir", Key: "log_dir", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "registry-leaf", Key: "registry_leaf", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "step", Key: "step", Kind: "string", Required: false, Default: "", Choices: nil},
	},
	"verify": {
		{Name: "run-dir", Key: "run_dir", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "redact-env", Key: "redact_env", Kind: "string", Required: false, Default: "", Choices: nil},
	},
	"collect": {
		{Name: "run-dir", Key: "run_dir", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "sassaby-root", Key: "sassaby_root", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "opencode-url", Key: "opencode_url", Kind: "string", Required: true, Default: nil, Choices: nil},
		{Name: "port", Key: "port", Kind: "int", Required: true, Default: nil, Choices: nil},
		{Name: "capture-root", Key: "capture_root", Kind: "append", Required: false, Default: []string{}, Choices: nil},
		{Name: "redact-env", Key: "redact_env", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "storage-root", Key: "storage_root", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "state-dir", Key: "state_dir", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "log-dir", Key: "log_dir", Kind: "string", Required: false, Default: "", Choices: nil},
		{Name: "registry-leaf", Key: "registry_leaf", Kind: "string", Required: false, Default: nil, Choices: nil},
		{Name: "step", Key: "step", Kind: "string", Required: false, Default: "", Choices: nil},
	},
}

func Parse(argv []string, cwd string) (Args, error) {
	if path, selected, err := runConfigurationPath(argv); selected {
		if err != nil {
			return nil, err
		}
		return RunConfiguration(path, cwd)
	}
	if len(argv) == 0 {
		return nil, ErrArguments
	}
	if argv[0] == "--help" || argv[0] == "-h" {
		return nil, ErrHelp
	}
	fields, ok := specs[argv[0]]
	if !ok {
		return nil, ErrArguments
	}
	result := Args{"command": argv[0]}
	byName := map[string]Spec{}
	seen := map[string]bool{}
	for _, f := range fields {
		byName[f.Name] = f
		value := f.Default
		if value == "$CWD" {
			value = cwd
		}
		if f.Kind == "append" {
			value = []string{}
		}
		if !f.OmitUnset {
			result[f.Key] = value
		}
	}
	for i := 1; i < len(argv); i++ {
		text := argv[i]
		if text == "-h" || text == "--help" {
			return nil, ErrHelp
		}
		if !strings.HasPrefix(text, "--") || text == "--" {
			return nil, ErrArguments
		}
		name, value, inline := strings.Cut(text[2:], "=")
		field, ok := byName[name]
		if !ok {
			matches := []Spec{}
			for key, f := range byName {
				if strings.HasPrefix(key, name) {
					matches = append(matches, f)
				}
			}
			if len(matches) != 1 {
				return nil, ErrArguments
			}
			field = matches[0]
		}
		if field.Kind == "bool" {
			if inline {
				return nil, ErrArguments
			}
			result[field.Key] = true
			seen[field.Key] = true
			continue
		}
		if !inline {
			i++
			if i >= len(argv) {
				return nil, ErrArguments
			}
			value = argv[i]
			if strings.HasPrefix(value, "--") {
				return nil, ErrArguments
			}
		}
		var parsed any = value
		switch field.Kind {
		case "int":
			n, e := strconv.ParseInt(value, 10, 64)
			if e != nil {
				return nil, ErrArguments
			}
			parsed = n
		case "float":
			n, e := strconv.ParseFloat(value, 64)
			if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, ErrArguments
			}
			parsed = n
		case "append":
			parsed = append(result[field.Key].([]string), value)
		}
		if len(field.Choices) > 0 {
			valid := false
			for _, v := range field.Choices {
				valid = valid || v == value
			}
			if !valid {
				return nil, ErrArguments
			}
		}
		result[field.Key] = parsed
		seen[field.Key] = true
	}
	for _, f := range fields {
		if f.Required && !seen[f.Key] {
			return nil, ErrArguments
		}
	}
	return result, nil
}
func Usage(command string) string {
	fields, ok := specs[command]
	if !ok {
		names := []string{}
		for n := range specs {
			names = append(names, n)
		}
		sort.Strings(names)
		return "Usage: klipspringer {" + strings.Join(names, ",") + "} [options]\n"
	}
	var b strings.Builder
	if command == "run" {
		b.WriteString("Alternatively: klipspringer run --run-config /absolute/configuration.json\n")
	}
	fmt.Fprintf(&b, "Usage: klipspringer %s [options]\n", command)
	for _, f := range fields {
		required := ""
		if f.Required {
			required = " (required)"
		}
		fmt.Fprintf(&b, "  --%s%s\n", f.Name, required)
	}
	return b.String()
}
