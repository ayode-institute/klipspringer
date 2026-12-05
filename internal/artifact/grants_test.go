// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package artifact

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestExactFileGrantDoesNotGrantItsParent(t *testing.T) {
	root := t.TempDir()
	allowed, other := filepath.Join(root, "allowed"), filepath.Join(root, "other")
	os.WriteFile(allowed, []byte("allowed"), 0600)
	os.WriteFile(other, []byte("other"), 0600)
	grants, e := Open(nil, []string{allowed})
	if e != nil {
		t.Fatal(e)
	}
	defer grants.Close()
	if b, e := grants.Read(context.Background(), allowed, 100); e != nil || string(b) != "allowed" {
		t.Fatal("positive file read", e)
	}
	if _, e := grants.Read(context.Background(), other, 100); e == nil {
		t.Fatal("parent implicitly granted")
	}
	alias := filepath.Join(root, "alias")
	os.Symlink(allowed, alias)
	if _, e := grants.Read(context.Background(), alias, 100); e == nil {
		t.Fatal("alias accepted")
	}
}
func TestRootGrantRefusesSymlinkFIFOAndOversize(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	os.WriteFile(file, []byte("content"), 0600)
	grants, e := Open([]string{root}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer grants.Close()
	os.Symlink(file, filepath.Join(root, "alias"))
	if e := syscall.Mkfifo(filepath.Join(root, "fifo"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"alias", "fifo"} {
		if _, e := grants.Read(context.Background(), filepath.Join(root, name), 100); e == nil {
			t.Fatal("special input accepted", name)
		}
	}
	if _, e := grants.Read(context.Background(), file, 3); e == nil {
		t.Fatal("oversized file accepted")
	}
	if b, e := grants.Read(context.Background(), file, 7); e != nil || string(b) != "content" {
		t.Fatal("exact limit", e)
	}
}
func TestReplacementAfterOpenRefuses(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	os.WriteFile(file, []byte("content"), 0600)
	grants, e := Open([]string{root}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer grants.Close()
	grants.afterOpen = func(*os.File) {
		if e := os.Rename(file, file+"-moved"); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte("replacement"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := grants.Read(context.Background(), file, 100); e == nil {
		t.Fatal("replaced path accepted")
	}
	grants.afterOpen = nil
	if b, e := grants.Read(context.Background(), file, 100); e != nil || string(b) != "replacement" {
		t.Fatal("later valid version", e)
	}
}
func TestReplacedGrantRootRefuses(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	os.Mkdir(root, 0700)
	file := filepath.Join(root, "file")
	os.WriteFile(file, []byte("content"), 0600)
	grants, e := Open([]string{root}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer grants.Close()
	os.Rename(root, root+"-moved")
	os.Mkdir(root, 0700)
	os.WriteFile(file, []byte("replacement"), 0600)
	if _, e := grants.Read(context.Background(), file, 100); e == nil {
		t.Fatal("replaced root accepted")
	}
}

func TestExactInputSymlinkBeforeInitializationRefused(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	alias := filepath.Join(root, "alias")
	if e := os.WriteFile(file, []byte("content"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(file, alias); e != nil {
		t.Fatal(e)
	}
	if g, e := Open(nil, []string{alias}); e == nil {
		g.Close()
		t.Fatal("initial symlink accepted")
	}
	if g, e := Open(nil, []string{file}); e != nil {
		t.Fatal(e)
	} else {
		g.Close()
	}
}
func TestExactInputParentSwapDuringReadRefused(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	if e := os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(root, "file")
	if e := os.WriteFile(file, []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	g, e := Open(nil, []string{file})
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	g.afterOpen = func(*os.File) {
		if e := os.Rename(root, root+"-moved"); e != nil {
			t.Fatal(e)
		}
		if e := os.Mkdir(root, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte("replacement"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = g.Read(context.Background(), file, 100); e == nil {
		t.Fatal("swapped parent accepted")
	}
	b, e := os.ReadFile(filepath.Join(root+"-moved", "file"))
	if e != nil || string(b) != "original" {
		t.Fatal("original damaged", e)
	}
}

func TestExactInputParentSwapDuringInitializationRefused(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	if e := os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(root, "file")
	if e := os.WriteFile(file, []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	swap := func() {
		if e := os.Rename(root, root+"-moved"); e != nil {
			t.Fatal(e)
		}
		if e := os.Mkdir(root, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte("replacement"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if g, e := openObserved(nil, []string{file}, swap); e == nil {
		g.Close()
		t.Fatal("parent replaced during initialization accepted")
	}
	if g, e := Open(nil, []string{file}); e != nil {
		t.Fatal("later stable file refused", e)
	} else {
		g.Close()
	}
}
