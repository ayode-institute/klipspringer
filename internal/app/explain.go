// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ayode-institute/klipspringer/internal/cli"
)

// EnvRow is one effective environment value and where it came from.
type EnvRow struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Source string `json:"source"`
}

// Explain computes the environment a launch with these arguments would give its
// child, without launching anything. The run-scoped directory is rendered as
// klipspringer-<run> because the real name is random; every rule that shapes the
// value is the one run itself uses.
func Explain(args cli.Args) ([]EnvRow, error) {
	root, err := resolveTmpRoot(args.String("tmpdir_root"))
	if err != nil {
		return nil, err
	}
	working := filepath.Join(root, "klipspringer-<run>")
	scratch := args.String("tmpdir")
	if scratch == "" {
		scratch = filepath.Join(working, "tmp")
	}
	env := cleanEnv()
	env["TMPDIR"] = scratch
	env["XDG_DATA_HOME"] = filepath.Join(working, "data")
	env["XDG_CONFIG_HOME"] = filepath.Join(working, "config")
	env["XDG_STATE_HOME"] = filepath.Join(working, "state")
	env["XDG_CACHE_HOME"] = filepath.Join(working, "cache")
	env["OPENCODE_DB"] = filepath.Join(working, "state/opencode.db")
	env["OPENCODE_PASSWORD"] = "[runtime]"
	for _, name := range []string{"OPENCODE_DISABLE_AUTOUPDATE", "OPENCODE_DISABLE_MODELS_FETCH", "OPENCODE_DISABLE_FREE_MODELS", "OPENCODE_DISABLE_PROJECT_CONFIG", "OPENCODE_DISABLE_CLAUDE_CODE"} {
		env[name] = "1"
	}
	entries, err := parseChildEnvironment(args.Strings("child_environment"))
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	if err := applyChildEnvironment(env, entries, map[string]string{
		"home":             home,
		"projectDirectory": projectDirectory(args),
		"scratchDirectory": scratch,
	}); err != nil {
		return nil, err
	}
	injectLauncherEnvironment(env, os.Getenv)
	policy := make(map[string]bool, len(entries))
	for _, entry := range entries {
		policy[entry.Name] = true
	}
	rows := make([]EnvRow, 0, len(env))
	for name, value := range env {
		source := "computed"
		if policy[name] {
			source = "policy"
		} else if name == "PATH" || name == "HOME" || name == "LANG" || name == "TERM" {
			source = "host"
		}
		if strings.HasSuffix(name, "_TOKEN") || strings.HasSuffix(name, "_SECRET") ||
			strings.HasSuffix(name, "_PASSWORD") || strings.HasSuffix(name, "_API_KEY") {
			if value != "[runtime]" {
				value = "[redacted]"
			}
		}
		rows = append(rows, EnvRow{Name: name, Value: value, Source: source})
	}
	sort.Slice(rows, func(left, right int) bool { return rows[left].Name < rows[right].Name })
	return rows, nil
}

// RenderEnv prints rows as NAME<TAB>SOURCE<TAB>VALUE.
func RenderEnv(rows []EnvRow, out *os.File) error {
	for _, row := range rows {
		if _, err := fmt.Fprintf(out, "%s\t%s\t%s\n", row.Name, row.Source, row.Value); err != nil {
			return err
		}
	}
	return nil
}
