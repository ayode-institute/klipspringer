// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// shellPolicyEnvironment carries the operator's resolved shell-command deny
// policy to the in-process plugin. It is runtime-owned and injected after the
// step's child environment, so a step declaration cannot redirect it.
const shellPolicyEnvironment = "KLIP_SHELL_POLICY"

// shellLimitsPathEnvironment is a runtime-owned test/operator override for the
// operator limits file. It is read by the launcher, never copied from the step
// child environment.
const shellLimitsPathEnvironment = "KLIP_SERVER_LIMITS_PATH"

const shellLimitsVersion = 1

// shellPolicy is the generic subset of operator server limits that applies to
// direct shell-command execution.
type shellPolicy struct {
	BlockedPrograms []string `json:"blockedPrograms"`
	Message         string   `json:"message"`
}

// shellLimitsDocument is the closed version-1 server-limits shape this runtime
// reads. Unknown fields are refused rather than silently ignored.
type shellLimitsDocument struct {
	Version         int                 `json:"version"`
	Host            json.RawMessage     `json:"host,omitempty"`
	Step            json.RawMessage     `json:"step,omitempty"`
	WorkloadCGroups json.RawMessage     `json:"workloadCGroups,omitempty"`
	GoCheck         json.RawMessage     `json:"goCheck,omitempty"`
	Concurrency     json.RawMessage     `json:"concurrency,omitempty"`
	Shell           *shellLimitsSection `json:"shell"`
}

type shellLimitsSection struct {
	BlockedPrograms []string `json:"blockedPrograms"`
	Message         string   `json:"message"`
}

type shellPolicyEnvelope struct {
	Version         int      `json:"version"`
	BlockedPrograms []string `json:"blockedPrograms"`
	Message         string   `json:"message"`
}

// defaultShellLimitsPath resolves the optional operator config path. $HOME is
// resolved by os.UserHomeDir, with the runtime-owned override available for
// isolated tests and unusual deployments.
func defaultShellLimitsPath() string {
	if override := strings.TrimSpace(os.Getenv(shellLimitsPathEnvironment)); override != "" {
		return override
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".config", "server-limits.json")
}

// loadShellPolicy reads the optional server-limits file. An absent file means
// no blocked programs; a present but malformed file is refused before launch.
func loadShellPolicy(path string) (shellPolicy, error) {
	empty := shellPolicy{BlockedPrograms: []string{}}
	if path == "" {
		return empty, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, fmt.Errorf("server-limits: read %s: %w", path, err)
	}
	policy, err := parseShellPolicy(data)
	if err != nil {
		return empty, fmt.Errorf("server-limits %s: %w", path, err)
	}
	return policy, nil
}

func parseShellPolicy(data []byte) (shellPolicy, error) {
	empty := shellPolicy{BlockedPrograms: []string{}}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var document shellLimitsDocument
	if err := decoder.Decode(&document); err != nil {
		return empty, fmt.Errorf("invalid server-limits document: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return empty, errors.New("trailing content after the server-limits document")
	}
	if document.Version != shellLimitsVersion {
		return empty, fmt.Errorf("version must be %d", shellLimitsVersion)
	}
	policy := empty
	if document.Shell == nil {
		return policy, nil
	}
	seen := map[string]bool{}
	for _, name := range document.Shell.BlockedPrograms {
		if err := validateBlockedProgramName(name); err != nil {
			return empty, err
		}
		if seen[name] {
			return empty, fmt.Errorf("blocked program %q is listed more than once", name)
		}
		seen[name] = true
		policy.BlockedPrograms = append(policy.BlockedPrograms, name)
	}
	policy.Message = document.Shell.Message
	return policy, nil
}

func validateBlockedProgramName(name string) error {
	if name == "" {
		return errors.New("blocked program name must not be empty")
	}
	if name == "." || name == ".." {
		return fmt.Errorf("blocked program %q is not a simple program name", name)
	}
	if strings.ContainsAny(name, "/\\") {
		return fmt.Errorf("blocked program %q must not contain path separators", name)
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("blocked program %q must not contain whitespace or control characters", name)
		}
	}
	return nil
}

func (p shellPolicy) environmentValue() (string, error) {
	programs := p.BlockedPrograms
	if programs == nil {
		programs = []string{}
	}
	encoded, err := json.Marshal(shellPolicyEnvelope{
		Version:         shellLimitsVersion,
		BlockedPrograms: programs,
		Message:         p.Message,
	})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// injectShellPolicyEnvironment writes the runtime-owned shell policy into the
// native OpenCode environment. Callers invoke it after applying child
// environment declarations so a step cannot overwrite the resolved policy.
func injectShellPolicyEnvironment(env map[string]string, policy shellPolicy) error {
	value, err := policy.environmentValue()
	if err != nil {
		return err
	}
	env[shellPolicyEnvironment] = value
	return nil
}
