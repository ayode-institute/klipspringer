// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ayode-institute/klipspringer/internal/artifact"
	"github.com/ayode-institute/klipspringer/rawjson"
)

const ConfigurationBytes = 8 << 20

// RunConfiguration accepts a closed versioned envelope and translates only
// known options through the same CLI validator. Parameters are opaque data.
func RunConfiguration(path, cwd string) (Args, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, ErrArguments
	}
	g, err := artifact.Open(nil, []string{path})
	if err != nil {
		return nil, ErrArguments
	}
	defer g.Close()
	b, err := g.Read(context.Background(), path, ConfigurationBytes)
	if err != nil {
		return nil, ErrArguments
	}
	value, err := rawjson.Decode(b)
	if err != nil {
		return nil, ErrArguments
	}
	doc, ok := value.(map[string]any)
	if !ok || len(doc) != 3 || doc["version"] != json.Number("1") {
		return nil, ErrArguments
	}
	options, ok := doc["options"].(map[string]any)
	if !ok {
		return nil, ErrArguments
	}
	parameters, ok := doc["parameters"].(map[string]any)
	if !ok {
		return nil, ErrArguments
	}
	fields := map[string]Spec{}
	for _, field := range specs["run"] {
		fields[field.Name] = field
	}
	names := make([]string, 0, len(options))
	for name := range options {
		names = append(names, name)
	}
	sort.Strings(names)
	argv := []string{"run"}
	for _, name := range names {
		// The project directory's standard name is the JSON field
		// projectDirectory; the CLI flag remains --project-directory. cwd is
		// the deprecated key an older envelope carries. The value is read by
		// the ORIGINAL key: the envelope is keyed projectDirectory, while the
		// flag spec is named project-directory.
		original := name
		if name == "projectDirectory" {
			name = "project-directory"
		}
		field, ok := fields[name]
		if !ok || name == "run-config" {
			return nil, ErrArguments
		}
		value := options[original]
		if field.Kind == "bool" {
			on, ok := value.(bool)
			if !ok {
				return nil, ErrArguments
			}
			if on {
				argv = append(argv, "--"+name)
			}
			continue
		}
		values := []any{value}
		if field.Kind == "append" {
			values, ok = value.([]any)
			if !ok {
				return nil, ErrArguments
			}
		}
		for _, v := range values {
			var text string
			switch field.Kind {
			case "string", "append":
				text, ok = v.(string)
			case "int", "float":
				n, isNumber := v.(json.Number)
				ok = isNumber
				text = string(n)
			default:
				ok = false
			}
			if !ok {
				return nil, ErrArguments
			}
			argv = append(argv, "--"+name+"="+text)
		}
	}
	args, err := Parse(argv, cwd)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"config", "instructions", "report", "mcp_config", "permissions", "prompt_file", "registry_leaf", "cwd", "project_directory", "state_root", "sassaby_root", "tmpdir", "ready_file", "storage_root", "state_dir", "log_dir"} {
		if path := args.String(key); path != "" && !filepath.IsAbs(path) {
			return nil, ErrArguments
		}
	}
	for _, path := range args.Strings("capture_root") {
		if !filepath.IsAbs(path) {
			return nil, ErrArguments
		}
	}
	args["parameters"] = parameters
	return args, nil
}

func runConfigurationPath(argv []string) (string, bool, error) {
	if len(argv) == 0 || argv[0] != "run" {
		return "", false, nil
	}
	for _, arg := range argv[1:] {
		if arg != "--run-config" && !strings.HasPrefix(arg, "--run-config=") {
			continue
		}
		if len(argv) == 3 && argv[1] == "--run-config" && argv[2] != "" {
			return argv[2], true, nil
		}
		if len(argv) == 2 && strings.HasPrefix(argv[1], "--run-config=") && strings.TrimPrefix(argv[1], "--run-config=") != "" {
			return strings.TrimPrefix(argv[1], "--run-config="), true, nil
		}
		return "", true, ErrArguments
	}
	return "", false, nil
}
