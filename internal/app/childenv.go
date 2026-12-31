// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// ErrChildEnvironment classifies every child-environment refusal.
var ErrChildEnvironment = errors.New("child environment refused")

var childEnvName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// refusedChildEnvironment names the variables a launch configuration may never
// write. Each is either runtime-owned identity the running process must match,
// a loader hook that turns any later tool call into arbitrary code, a
// credential that must never come from a tracked file, or an authority marker
// that decides how the AWS CLI resolves credentials (the SSO failure class).
var refusedChildEnvironment = map[string]bool{
	"LD_PRELOAD": true, "LD_LIBRARY_PATH": true, "LD_AUDIT": true,
	"DYLD_INSERT_LIBRARIES": true, "DYLD_LIBRARY_PATH": true,
	"NODE_OPTIONS": true, "PYTHONPATH": true, "PYTHONSTARTUP": true,
	"PERL5OPT": true, "RUBYOPT": true, "BASH_ENV": true, "ENV": true,
	"GIT_SSH_COMMAND": true, "GIT_EXTERNAL_DIFF": true, "SSH_ASKPASS": true,
	"AWS_ACCESS_KEY_ID": true, "AWS_SECRET_ACCESS_KEY": true, "AWS_SESSION_TOKEN": true,
	"AWS_PROFILE": true, "AWS_SHARED_CREDENTIALS_FILE": true, "AWS_CONFIG_FILE": true,
	"AWS_WEB_IDENTITY_TOKEN_FILE": true,
	"AI_GATEWAY_API_KEY":          true, "OPENAI_API_KEY": true, "ANTHROPIC_API_KEY": true,
	"GITHUB_TOKEN": true, "GH_TOKEN": true,
}

// refusedChildEnvironmentPrefix refuses whole families: runtime internals,
// provider gateway state, runtime-owned KLIP_* plugin configuration and the
// tool-role authority markers.
var refusedChildEnvironmentPrefix = []string{"OPENCODE_", "KLIPSPRINGER_", "KLIP_", "BLESBOK_", "SASSABY_", "CMA_"}

// childEnvironmentEntry is one parsed `NAME=mode:value` declaration.
type childEnvironmentEntry struct {
	Name  string
	Mode  string
	Value string
}

// parseChildEnvironment decodes the `NAME=mode:value` form the launch envelope
// carries (the parser accepts flat strings only). Value may contain ':', so it
// is split once, after the mode.
func parseChildEnvironment(values []string) ([]childEnvironmentEntry, error) {
	entries := make([]childEnvironmentEntry, 0, len(values))
	for _, raw := range values {
		name, rest, ok := strings.Cut(strings.TrimSpace(raw), "=")
		if !ok || !childEnvName.MatchString(name) {
			return nil, fmt.Errorf("%w: %q is not NAME=mode:value", ErrChildEnvironment, raw)
		}
		if err := refuseChildName(name); err != nil {
			return nil, err
		}
		mode, value, _ := strings.Cut(rest, ":")
		switch mode {
		case "replace", "prepend", "append":
			if value == "" {
				return nil, fmt.Errorf("%w: %s=%s needs a value", ErrChildEnvironment, name, mode)
			}
		case "unset", "pass":
			if value != "" {
				return nil, fmt.Errorf("%w: %s=%s takes no value", ErrChildEnvironment, name, mode)
			}
		default:
			return nil, fmt.Errorf("%w: %s has unknown mode %q (replace, prepend, append, unset, pass)", ErrChildEnvironment, name, mode)
		}
		entries = append(entries, childEnvironmentEntry{Name: name, Mode: mode, Value: value})
	}
	return entries, nil
}

// refuseChildName refuses a key no configuration may write.
func refuseChildName(name string) error {
	if refusedChildEnvironment[name] {
		return fmt.Errorf("%w: %s is runtime-owned or credential-bearing", ErrChildEnvironment, name)
	}
	for _, prefix := range refusedChildEnvironmentPrefix {
		if strings.HasPrefix(name, prefix) {
			return fmt.Errorf("%w: %s is runtime-owned (%s*)", ErrChildEnvironment, name, prefix)
		}
	}
	if strings.HasSuffix(name, "_TOKEN") || strings.HasSuffix(name, "_SECRET") ||
		strings.HasSuffix(name, "_PASSWORD") || strings.HasSuffix(name, "_API_KEY") {
		return fmt.Errorf("%w: %s names a secret; use the env-policy declaration instead", ErrChildEnvironment, name)
	}
	return nil
}

// applyChildEnvironment applies the declarations in order to the child
// environment map. A later entry for the same name wins over the earlier one.
// Tokens are expanded from the launch's own values, never from the host shell.
func applyChildEnvironment(env map[string]string, entries []childEnvironmentEntry, tokens map[string]string) error {
	for _, entry := range entries {
		value, err := expandChildTokens(entry.Value, tokens)
		if err != nil {
			return err
		}
		switch entry.Mode {
		case "replace":
			env[entry.Name] = value
		case "prepend":
			if current := env[entry.Name]; current != "" {
				env[entry.Name] = value + ":" + current
			} else {
				env[entry.Name] = value
			}
		case "append":
			if current := env[entry.Name]; current != "" {
				env[entry.Name] = current + ":" + value
			} else {
				env[entry.Name] = value
			}
		case "unset":
			delete(env, entry.Name)
		case "pass":
			if value, ok := os.LookupEnv(entry.Name); ok {
				env[entry.Name] = value
			}
		default:
			return fmt.Errorf("%w: %s has unknown mode %q", ErrChildEnvironment, entry.Name, entry.Mode)
		}
	}
	return nil
}

// environmentRecord is the effective-environment row a run emits. Values are
// included so a stuck run can be diagnosed from the run record; a secret-named
// key is recorded as a hash instead.
func environmentRecord(entries []childEnvironmentEntry, env map[string]string) []map[string]string {
	record := make([]map[string]string, 0, len(entries))
	for _, entry := range entries {
		value := env[entry.Name]
		if strings.HasSuffix(entry.Name, "_TOKEN") || strings.HasSuffix(entry.Name, "_SECRET") ||
			strings.HasSuffix(entry.Name, "_PASSWORD") || strings.HasSuffix(entry.Name, "_API_KEY") {
			value = "[redacted]"
		}
		record = append(record, map[string]string{
			"name": entry.Name, "mode": entry.Mode, "value": value,
		})
	}
	return record
}

// expandChildTokens resolves the small, closed token vocabulary a declaration
// may use. Unknown tokens are refused rather than left as literal text: a
// value that quietly keeps "{{...}}" is a misconfiguration, not a path.
func expandChildTokens(value string, tokens map[string]string) (string, error) {
	for {
		start := strings.Index(value, "{{")
		if start < 0 {
			return value, nil
		}
		end := strings.Index(value[start+2:], "}}")
		if end < 0 {
			return "", fmt.Errorf("%w: unterminated token in %q", ErrChildEnvironment, value)
		}
		end += start + 2
		name := value[start+2 : end]
		replacement, ok := tokens[name]
		if !ok {
			return "", fmt.Errorf("%w: unknown token {{%s}} in %q", ErrChildEnvironment, name, value)
		}
		value = value[:start] + replacement + value[end+2:]
	}
}
