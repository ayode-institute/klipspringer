// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ayode-institute/klipspringer/internal/cli"
)

// externalAgentIdentity is what the external gateway declared for the agent this
// capture or collect process observes. The leaf's @session ready row is the
// source; the command-line leaf and step are the address, not a second identity.
type externalAgentIdentity struct {
	Agent    string
	Step     string
	Instance string
	Issue    string
}

// externalAgent resolves the leaf and step the caller supplied and reads the
// external instance's @session ready row. Capture and collect have no issue of
// their own: refusing an unaddressed launch is the same rule run applies, in the
// flow where the agent is owned by someone else.
func externalAgent(a cli.Args, mount string) (string, externalAgentIdentity, error) {
	leaf := strings.TrimSpace(a.String("registry_leaf"))
	step := strings.TrimSpace(a.String("step"))
	if leaf == "" {
		return "", externalAgentIdentity{}, errors.New("--registry-leaf is required: the external agent's logs are addressed, not inferred")
	}
	if step == "" {
		return "", externalAgentIdentity{}, errors.New("--step is required with --registry-leaf")
	}
	if !filepath.IsAbs(leaf) || filepath.Clean(leaf) != leaf {
		return "", externalAgentIdentity{}, errors.New("--registry-leaf must be a clean absolute path")
	}
	if leaf == mount || !within(leaf, mount) {
		return "", externalAgentIdentity{}, errors.New("--registry-leaf must lie inside --sassaby-root")
	}
	identity, ok := readExternalAgent(leaf, step)
	if !ok {
		return "", externalAgentIdentity{}, fmt.Errorf("the leaf %s has no @session ready row for step %q; the external gateway must run in agent-log mode", leaf, step)
	}
	if identity.Agent == "" || identity.Instance == "" {
		return "", externalAgentIdentity{}, fmt.Errorf("the @session ready row for step %q names no agent or instance", step)
	}
	if !issueRefPattern.MatchString(identity.Issue) {
		return "", externalAgentIdentity{}, fmt.Errorf("the @session ready row for step %q names no canonical issue (owner/repository#number)", step)
	}
	return leaf, identity, nil
}

// readExternalAgent selects the newest ready row of one step from the shared
// @session collection. The leaf may hold several instances' rows; the step the
// caller named selects the instance being observed.
func readExternalAgent(leaf, step string) (externalAgentIdentity, bool) {
	data, err := readCollectionTail(filepath.Join(leaf, "@session"))
	if err != nil {
		return externalAgentIdentity{}, false
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		var row struct {
			Kind     string `json:"kind"`
			Agent    string `json:"agent"`
			Step     string `json:"step"`
			Instance string `json:"instance"`
			Issue    string `json:"issue"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(lines[index])), &row) != nil {
			continue
		}
		if row.Kind != "ready" || row.Step != step || row.Instance == "" {
			continue
		}
		return externalAgentIdentity{Agent: row.Agent, Step: row.Step, Instance: row.Instance, Issue: row.Issue}, true
	}
	return externalAgentIdentity{}, false
}

// readCollectionTail reads the bounded end of a Sassaby collection. The ready
// row a capture/collect process needs is the newest row of its step, not the
// whole history of the issue.
func readCollectionTail(path string) ([]byte, error) {
	const window = 64 << 10
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	start := info.Size() - window
	if start < 0 {
		start = 0
	}
	if _, err = file.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(file, window))
}
