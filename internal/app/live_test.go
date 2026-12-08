// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCreateLiveAliasPointsAtTheLocalRunAndRemovesOnlyItsOwnLink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "raw", "host", "date", "run")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join("live", "host", "123-assistant")
	cleanup, err := createLiveAlias(root, name, target)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, name)
	link, err := os.Readlink(path)
	if err != nil || link != target {
		t.Fatalf("alias target = %q, want %q: %v", link, target, err)
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("alias does not resolve to a directory", err)
	}
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("owned alias retained")
	}
}

func TestCreateLiveAliasRefusesAnEscapingNameAndAChangedTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "raw", "run")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := createLiveAlias(root, filepath.Join("..", "outside"), target); err == nil {
		t.Fatal("escaping alias name accepted")
	}
	name := filepath.Join("live", "host", "123-assistant")
	cleanup, err := createLiveAlias(root, name, target)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, name)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "raw", "other")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Fatal(err)
	}
	if err := cleanup(); err == nil {
		t.Fatal("replacement alias removed")
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("replacement alias lost")
	}
}

func TestCreateLiveAliasRefusesARelativeTarget(t *testing.T) {
	if _, err := createLiveAlias(t.TempDir(), filepath.Join("live", "host", "alias"), "raw/run"); err == nil {
		t.Fatal("relative target accepted")
	}
}
