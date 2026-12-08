// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ayode-institute/klipspringer/internal/cli"
)

// storageLayout is the storage-v2 destination set. When every field is zero the
// caller keeps the legacy Sassaby leaf behavior: @tools and @supervision are
// appended to the issue leaf. When enabled, Klipspringer writes only local files
// and never creates a registry-v2 directory.
type storageLayout struct {
	Enabled  bool
	Root     string
	IssueDir string
	StateDir string
	// LogDir is an explicit --log-dir. When empty, LogDirFor derives the
	// per-run telemetry directory under the issue's logs tree.
	LogDir string
}

// leafAddress is the project and issue a Sassaby issue leaf names. The leaf
// basename is <sanitized-project>-<eight decimal digits>; the issue number is
// the decimal value.
var leafAddress = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_-]{0,127})-([0-9]{8})$`)

// storageLayoutFor applies the contract's flag rules. No storage flag preserves
// the legacy Sassaby leaf behavior. Any storage flag enables the local layout;
// --storage-root is then required, and absent directory flags are derived from
// the storage root and the registry leaf.
func storageLayoutFor(a cli.Args, leaf string) (storageLayout, error) {
	root := strings.TrimSpace(a.String("storage_root"))
	stateDir := strings.TrimSpace(a.String("state_dir"))
	logDir := strings.TrimSpace(a.String("log_dir"))
	if root == "" && stateDir == "" && logDir == "" {
		return storageLayout{}, nil
	}
	if root == "" {
		return storageLayout{}, errors.New("--storage-root is required with --state-dir or --log-dir")
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return storageLayout{}, errors.New("--storage-root must be a clean absolute path")
	}
	for name, path := range map[string]string{"--state-dir": stateDir, "--log-dir": logDir} {
		if path != "" && (!filepath.IsAbs(path) || filepath.Clean(path) != path) {
			return storageLayout{}, fmt.Errorf("%s must be a clean absolute path", name)
		}
	}
	layout := storageLayout{Enabled: true, Root: root, StateDir: stateDir, LogDir: logDir}
	if stateDir != "" && logDir != "" {
		return layout, nil
	}
	project, issue, err := leafIssue(leaf)
	if err != nil {
		return storageLayout{}, err
	}
	layout.IssueDir = filepath.Join(root, project, strconv.FormatInt(issue, 10))
	if layout.StateDir == "" {
		layout.StateDir = filepath.Join(layout.IssueDir, "state")
	}
	return layout, nil
}

// LogDirFor is the telemetry directory for one run. An explicit --log-dir wins;
// otherwise the contract's <issue>/logs/<run-id>/telemetry path is used.
func (s storageLayout) LogDirFor(runID string) string {
	if s.LogDir != "" {
		return s.LogDir
	}
	return filepath.Join(s.IssueDir, "logs", runID, "telemetry")
}

// leafIssue reads the sanitized project and decimal issue from the canonical
// leaf basename.
func leafIssue(leaf string) (string, int64, error) {
	base := filepath.Base(filepath.Clean(leaf))
	match := leafAddress.FindStringSubmatch(base)
	if match == nil {
		return "", 0, fmt.Errorf("--registry-leaf %q does not end in <project>-<eight digits>", leaf)
	}
	issue, err := strconv.ParseInt(match[2], 10, 64)
	if err != nil || issue < 1 {
		return "", 0, fmt.Errorf("--registry-leaf %q names no positive issue number", leaf)
	}
	return match[1], issue, nil
}
