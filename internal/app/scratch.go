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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ayode-institute/klipspringer/internal/cli"
)

// defaultTmpRoot is the tmpfs the launch scratch has always used. A local
// configuration may point tmpdir-root at a disk-backed path instead; the
// per-run directory keeps that choice isolated per run.
const defaultTmpRoot = "/dev/shm"

const scratchPrefix = "klipspringer-"

// resolveTmpRoot validates the configured scratch root and creates it.
func resolveTmpRoot(value string) (string, error) {
	root := strings.TrimSpace(value)
	if root == "" {
		root = defaultTmpRoot
	}
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("%w: tmpdir-root must be an absolute path: %q", cli.ErrArguments, value)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	return root, nil
}

// diskGuard refuses to start when the scratch root has less than a gigabyte
// free. A compile that fills the root takes the whole step with it; the guard
// is best-effort (an unsupported filesystem is not a refusal).
func diskGuard(root string) error {
	var stats syscall.Statfs_t
	if err := syscall.Statfs(root, &stats); err != nil {
		return nil
	}
	free := uint64(stats.Bavail) * uint64(stats.Bsize)
	if free < 1<<30 {
		return fmt.Errorf("%w: %s has %d MiB free (need 1024 MiB); clear stale scratch directories", cli.ErrArguments, root, free>>20)
	}
	return nil
}

// sweepStaleScratch removes scratch directories from runs that no longer own
// them. A live run writes its PID to <dir>/owner; a directory older than an
// hour whose owner is gone is a killed run's residue.
func sweepStaleScratch(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-time.Hour)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), scratchPrefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if ownerAlive(dir) {
			continue
		}
		_ = os.RemoveAll(dir)
	}
}

func ownerAlive(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "owner"))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}
