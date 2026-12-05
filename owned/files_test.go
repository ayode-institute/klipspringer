// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package owned

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestIdentityMismatchAndExactProcess(t *testing.T) {
	i, e := Current()
	if e != nil || !i.Matches() {
		t.Fatal("positive process identity", e)
	}
	for _, changed := range []Identity{{i.PID, i.TicksSinceBoot + "0", i.BootID}, {i.PID, i.TicksSinceBoot, "different-boot"}, {-1, i.TicksSinceBoot, i.BootID}} {
		if changed.Matches() {
			t.Fatal("mismatched identity accepted")
		}
	}
}
func TestAtomicPrivatePublicationAndSymlinkRefusal(t *testing.T) {
	root := t.TempDir()
	if e := os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "manifest.json")
	for _, value := range []string{"first", "second"} {
		if e := Atomic(path, []byte(value)); e != nil {
			t.Fatal(e)
		}
		b, e := os.ReadFile(path)
		if e != nil || string(b) != value {
			t.Fatal("bad publication")
		}
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("public file")
	}
	other := filepath.Join(root, "other")
	if e := os.Symlink(path, other); e != nil {
		t.Fatal(e)
	}
	if e := Atomic(other, []byte("bad")); e == nil {
		t.Fatal("symlink overwrite")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "second" {
		t.Fatal("source changed")
	}
	pending, _ := filepath.Glob(filepath.Join(root, ".pending-*"))
	if len(pending) > 0 {
		t.Fatal("temporary files left")
	}
	if e := os.Chmod(root, 0755); e != nil {
		t.Fatal(e)
	}
	if e := Atomic(path, []byte("public")); e == nil {
		t.Fatal("public directory accepted")
	}
}
func TestExclusiveWriterAndLockSymlinkRefusal(t *testing.T) {
	root := t.TempDir()
	if e := os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, ".lock")
	first, e := Lock(path)
	if e != nil {
		t.Fatal(e)
	}
	if second, e := Lock(path); e == nil {
		second.Close()
		t.Fatal("concurrent writer accepted")
	}
	first.Close()
	next, e := Lock(path)
	if e != nil {
		t.Fatal("reopen after release", e)
	}
	next.Close()
	alias := filepath.Join(root, "alias")
	if e = os.Symlink(path, alias); e != nil {
		t.Fatal(e)
	}
	if f, e := Lock(alias); e == nil {
		f.Close()
		t.Fatal("lock alias accepted")
	}
}

func TestPinnedParentReplacementRefusesAndCannotEscape(t *testing.T) {
	for _, symlink := range []bool{false, true} {
		t.Run(map[bool]string{false: "replacement-directory", true: "replacement-symlink"}[symlink], func(t *testing.T) {
			base := t.TempDir()
			parent := filepath.Join(base, "owned")
			outside := filepath.Join(base, "outside")
			for _, p := range []string{parent, outside} {
				if e := os.Mkdir(p, 0700); e != nil {
					t.Fatal(e)
				}
			}
			d, e := OpenDirectory(parent)
			if e != nil {
				t.Fatal(e)
			}
			defer d.Close()
			if e = d.Atomic("record", []byte("before")); e != nil {
				t.Fatal("positive pinned write", e)
			}
			if e = os.Rename(parent, parent+"-moved"); e != nil {
				t.Fatal(e)
			}
			if symlink {
				e = os.Symlink(outside, parent)
			} else {
				e = os.Mkdir(parent, 0700)
			}
			if e != nil {
				t.Fatal(e)
			}
			if e = d.Atomic("record", []byte("bad")); e == nil {
				t.Fatal("replacement acknowledged")
			}
			if f, e := d.Lock("lock"); e == nil {
				f.Close()
				t.Fatal("replacement lock accepted")
			}
			for _, p := range []string{parent, outside} {
				if _, e := os.Lstat(filepath.Join(p, "record")); !os.IsNotExist(e) {
					t.Fatal("write escaped", p, e)
				}
			}
			b, e := os.ReadFile(filepath.Join(parent+"-moved", "record"))
			if e != nil || string(b) != "before" {
				t.Fatal("pinned content changed", e)
			}
		})
	}
}
func TestPinnedDirectoryRejectsTraversal(t *testing.T) {
	p := t.TempDir()
	if e := os.Chmod(p, 0700); e != nil {
		t.Fatal(e)
	}
	d, e := OpenDirectory(p)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	for _, name := range []string{"", ".", "..", "../escape", "/escape", "nested/file"} {
		if e := d.Atomic(name, []byte("bad")); e == nil {
			t.Fatal("traversal accepted", name)
		}
		if f, e := d.Lock(name); e == nil {
			f.Close()
			t.Fatal("lock traversal accepted", name)
		}
	}
}

func TestPinnedTreeCleanupRefusesReplacementAndPreservesOutside(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		t.Run(map[bool]string{false: "owned", true: "replaced"}[replaced], func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "owned")
			outside := filepath.Join(base, "outside")
			for _, p := range []string{root, outside} {
				if e := os.Mkdir(p, 0700); e != nil {
					t.Fatal(e)
				}
			}
			sentinel := filepath.Join(outside, "sentinel")
			if e := os.WriteFile(sentinel, []byte("preserve"), 0600); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink(outside, filepath.Join(root, "link")); e != nil {
				t.Fatal(e)
			}
			d, e := OpenDirectory(root)
			if e != nil {
				t.Fatal(e)
			}
			defer d.Close()
			if replaced {
				if e = os.Rename(root, root+"-old"); e != nil {
					t.Fatal(e)
				}
				if e = os.Symlink(outside, root); e != nil {
					t.Fatal(e)
				}
			}
			e = d.RemoveTree()
			if replaced && e == nil {
				t.Fatal("replacement removed")
			}
			if !replaced && e != nil {
				t.Fatal(e)
			}
			if b, e := os.ReadFile(sentinel); e != nil || string(b) != "preserve" {
				t.Fatal("outside changed", e)
			}
		})
	}
}

func TestAliveRejectsUnreapedExitedProcess(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "read value")
	input, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer cmd.Wait()
	id, e := ReadIdentity(cmd.Process.Pid)
	if e != nil || !id.Alive() {
		t.Fatal("live twin", e)
	}
	if _, e = input.Write([]byte("done\n")); e != nil {
		t.Fatal(e)
	}
	input.Close()
	deadline := time.Now().Add(2 * time.Second)
	for id.Alive() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if id.Alive() {
		cmd.Process.Kill()
		t.Fatal("exited process still reported live")
	}
	if !id.Matches() {
		t.Fatal("fixture did not retain unreaped process identity")
	}
}
