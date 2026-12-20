// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ayode-institute/klipspringer/internal/process"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/journal"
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
	binary, head, err := ensureWorktreeBinary(context.Background(), root, server, os.Environ(), "")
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
	_, _, err := ensureWorktreeBinary(context.Background(), root, server, os.Environ(), "")
	if err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("ensure = %v, want a dirty-tree refusal", err)
	}
}

// TestWorktreeServerStartsAndServes exercises the whole path against a real
// supervisor: build from HEAD, start under a guardian, wait for readiness, and
// hand the session a URL. It is opt-in because it needs a built Klipspringer:
//
//	KLIP_BINARY=/path/to/klipspringer go test -run TestWorktreeServerStartsAndServes ./internal/app
func TestWorktreeServerStartsAndServes(t *testing.T) {
	supervisor := os.Getenv("KLIP_BINARY")
	if !filepath.IsAbs(supervisor) {
		t.Skip("requires KLIP_BINARY to an absolute Klipspringer binary")
	}
	root := worktreeFixture(t)
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "tool", "main.go"), `package main

import (
	"flag"
	"fmt"
	"net/http"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:0", "address")
	flag.Parse()
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	http.ListenAndServe(*listen, nil)
}
`)
	commit := exec.Command("git", "-C", root, "commit", "-qam", "serve")
	commit.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if output, err := commit.CombinedOutput(); err != nil {
		t.Fatalf("commit: %v: %s", err, output)
	}

	declaration := filepath.Join(root, "declaration.json")
	write(declaration, `{"servers":[{"name":"probe","path":"tool","build":["go","build","-o",".build/probe","."],"ready":"/"}]}`)

	raw := filepath.Join(root, "capture")
	if err := os.Mkdir(raw, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := journal.Create(raw, "worktree-1", "probe", "fixture-host", redact.NewRedactor(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var processes []*process.Process
	t.Cleanup(func() {
		for index := len(processes) - 1; index >= 0; index-- {
			stop, done := context.WithTimeout(context.Background(), 25*time.Second)
			_ = processes[index].Stop(stop)
			done()
		}
	})
	servers, err := startWorktreeServers(ctx, supervisor, declaration, root, store, os.Environ(), "lease-test-1", nil, &processes)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	server, ok := servers["probe"].(map[string]any)
	if !ok || server["type"] != "remote" {
		t.Fatalf("servers = %+v", servers)
	}
	if headers, ok := server["headers"].(map[string]string); !ok || headers["X-Kudu-Lease-Id"] != "lease-test-1" {
		t.Fatalf("server headers = %+v, want the step's lease id", server["headers"])
	}
	url, _ := server["url"].(string)
	response, err := http.Get(strings.TrimSuffix(url, "/mcp") + "/")
	if err != nil {
		t.Fatalf("probe %s: %v", url, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("probe status = %d", response.StatusCode)
	}
}

// Every MCP server connection carries the step's Kudu lease id when the step
// holds one, so a protected service can verify it without the agent copying it.
func TestMCPServerConfigCarriesTheLeaseID(t *testing.T) {
	entry := mcpServerConfig("http://127.0.0.1:1234/mcp", "lease-abc", nil)
	headers, ok := entry["headers"].(map[string]string)
	if !ok || headers["X-Kudu-Lease-Id"] != "lease-abc" {
		t.Fatalf("headers = %+v, want X-Kudu-Lease-Id=lease-abc", entry["headers"])
	}
	plain := mcpServerConfig("http://127.0.0.1:1234/mcp", "", nil)
	if _, present := plain["headers"]; present {
		t.Fatalf("a step with no lease sent a lease header: %+v", plain)
	}
}

// Every MCP server connection also carries the route's attribution headers: an
// MCP call does not pass through the model gateway, and a lease gate compares
// the lease subject with X-Modelrouter-Issue.
func TestMCPServerConfigCarriesAttributionHeaders(t *testing.T) {
	entry := mcpServerConfig("http://127.0.0.1:1234/mcp", "lease-abc", map[string]string{
		"X-Modelrouter-Issue": "ayode-institute/codermerlin.academy-backend#8540",
		"X-Modelrouter-Run":   "20261217T070507Z-abc",
	})
	headers, ok := entry["headers"].(map[string]string)
	if !ok {
		t.Fatalf("headers = %+v", entry["headers"])
	}
	if headers["X-Kudu-Lease-Id"] != "lease-abc" ||
		headers["X-Modelrouter-Issue"] != "ayode-institute/codermerlin.academy-backend#8540" ||
		headers["X-Modelrouter-Run"] != "20261217T070507Z-abc" {
		t.Fatalf("headers = %+v, want lease, issue and run", headers)
	}
	plain := mcpServerConfig("http://127.0.0.1:1234/mcp", "", map[string]string{"X-Modelrouter-Issue": "owner/repo#1"})
	plainHeaders, ok := plain["headers"].(map[string]string)
	if !ok || plainHeaders["X-Modelrouter-Issue"] != "owner/repo#1" {
		t.Fatalf("attribution without a lease was dropped: %+v", plain)
	}
	if _, present := plainHeaders["X-Kudu-Lease-Id"]; present {
		t.Fatalf("a step with no lease sent a lease header: %+v", plainHeaders)
	}
}

// A git query's failure is its stderr. Returning the exit status alone hides
// the reason from the step's launch log and the route's permanent ledger.
func TestGitLineCarriesGitStderr(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not available")
	}
	_, err := gitLine(context.Background(), t.TempDir(), "status", "--porcelain")
	if err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("the git failure discarded stderr: %v", err)
	}
}
