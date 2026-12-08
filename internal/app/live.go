// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/ayode-institute/klipspringer/owned"
)

// createLiveAlias publishes one live symlink under the local state root. The
// target is a local run directory, not a Sassaby projection: there is no
// registry-v2 tree to point at, and a mount cannot express a link outside its
// own namespace. The cleanup removes only the exact link this call created.
func createLiveAlias(root, name, target string) (func() error, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return nil, errors.New("live alias root must be a clean absolute path")
	}
	if !filepath.IsAbs(target) || filepath.Clean(target) != target {
		return nil, errors.New("live alias target must be a clean absolute path")
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(root, name)
	}
	if filepath.Clean(name) != name || name == root || !strings.HasPrefix(name, root+string(os.PathSeparator)) {
		return nil, errors.New("live alias must stay inside its state root")
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return nil, errors.New("live alias target must be an existing directory")
	}
	parent := filepath.Dir(name)
	if err := owned.EnsurePrivate(parent); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(name); err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return nil, errors.New("live alias path is not a symlink")
		}
		if existing, err := os.Readlink(name); err != nil || existing != target {
			return nil, errors.New("live alias path names another target")
		}
		return func() error { return removeLiveAlias(name, target) }, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.Symlink(target, name); err != nil {
		return nil, err
	}
	if err := verifyLiveAlias(name, target); err != nil {
		_ = os.Remove(name)
		return nil, err
	}
	return func() error { return removeLiveAlias(name, target) }, nil
}

func verifyLiveAlias(name, target string) error {
	info, err := os.Lstat(name)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return errors.New("live alias is not a symlink")
	}
	link, err := os.Readlink(name)
	if err != nil || link != target {
		return errors.New("live alias target changed")
	}
	if info, err := os.Stat(name); err != nil || !info.IsDir() {
		return errors.New("live alias target is not a directory")
	}
	return nil
}

func removeLiveAlias(name, target string) error {
	if err := verifyLiveAlias(name, target); err != nil {
		return err
	}
	return os.Remove(name)
}
