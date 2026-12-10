// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// worktreeFixture is a git repository holding one small Go tool.
func worktreeFixture(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not available")
	}
	root := t.TempDir()
	tool := filepath.Join(root, "tool")
	if err := os.MkdirAll(tool, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(tool, "go.mod"), "module example.com/tool\n\ngo 1.21\n")
	write(filepath.Join(tool, "main.go"), `package main

func main() {}
`)
	run := func(args ...string) {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", root}, args...)...)
		command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	run("init", "-q")
	run("add", "-A")
	run("commit", "-q", "-m", "fixture")
	return root
}

// The tool is built from the worktree's head into its own .build directory, and
// the build is stamped: a second call at the same head does not rebuild.
func TestEnsureWorktreeBinaryBuildsAtHead(t *testing.T) {
	root := worktreeFixture(t)
	server := worktreeServer{
		Name: "tool", Path: "tool",
		Build: []string{"go", "build", "-o", ".build/tool", "."},
	}
	binary, head, err := ensureWorktreeBinary(context.Background(), root, server, os.Environ())
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if len(head) != 40 {
		t.Fatalf("head = %q", head)
	}
	info, err := os.Stat(binary)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("binary %s: %v", binary, err)
	}
	stamp, err := os.ReadFile(binary + ".stamp")
	if err != nil || strings.TrimSpace(string(stamp)) != head {
		t.Fatalf("stamp = %q, %v", stamp, err)
	}
}

// A tool with uncommitted work is refused: the binary a step runs is the code
// the candidate committed.
func TestEnsureWorktreeBinaryRefusesADirtyTool(t *testing.T) {
	root := worktreeFixture(t)
	if err := os.WriteFile(filepath.Join(root, "tool", "extra.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := worktreeServer{
		Name: "tool", Path: "tool",
		Build: []string{"go", "build", "-o", ".build/tool", "."},
	}
	_, _, err := ensureWorktreeBinary(context.Background(), root, server, os.Environ())
	if err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("ensure = %v, want a dirty-tree refusal", err)
	}
}
