// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ayode-institute/klipspringer/internal/process"
	"github.com/ayode-institute/klipspringer/journal"
)

const (
	// mcpBuildTimeout bounds one tool's build. A cold module cache is the slow
	// case; the tool's own compilation is seconds.
	mcpBuildTimeout = 5 * time.Minute
	// mcpReadyTimeout bounds one server's startup, as it does for Eland.
	mcpReadyTimeout = 30 * time.Second
)

// worktreeServer is one MCP server a step declared: the tool inside the route's
// worktree, how it is built at the checked-out head, and the arguments it is
// started with. The route names servers; this file names the command.
type worktreeServer struct {
	Name  string   `json:"name"`
	Path  string   `json:"path"`
	Build []string `json:"build"`
	Args  []string `json:"args,omitempty"`
	Ready string   `json:"ready,omitempty"`
}

type worktreeDeclaration struct {
	Servers []worktreeServer `json:"servers"`
}

// startWorktreeServers builds each declared server from the worktree's head and
// starts it for this session, returning the opencode `mcp.servers` map. Every
// server is owned by the step: it is stopped with the rest of the tree, and a
// failure here refuses the step rather than starting it without its tools.
//
// The declaration is read before opencode starts because an MCP server cannot be
// added to an agent's turn after it has begun.
func startWorktreeServers(ctx context.Context, supervisor, declarationPath, project string, store *journal.Store, env []string, leaseID string, attribution map[string]string, processes *[]*process.Process) (map[string]any, error) {
	body, err := os.ReadFile(declarationPath)
	if err != nil {
		return nil, fmt.Errorf("read the MCP declaration: %w", err)
	}
	var declaration worktreeDeclaration
	if err := json.Unmarshal(body, &declaration); err != nil {
		return nil, fmt.Errorf("decode the MCP declaration: %w", err)
	}
	servers := make(map[string]any, len(declaration.Servers))
	launched := make([]launchedServer, 0, len(declaration.Servers))
	for _, server := range declaration.Servers {
		url, pid, commit, err := startWorktreeServer(ctx, supervisor, project, server, store, env, processes, filepath.Dir(declarationPath))
		if err != nil {
			return nil, err
		}
		servers[server.Name] = mcpServerConfig(url, leaseID, attribution)
		launched = append(launched, launchedServer{Name: server.Name, Path: server.Path, Commit: commit, PID: pid, URL: url})
	}
	// The step directory records what it launched, so a reader — Oribi, an
	// operator, a reviewer — can see which binary served the step and whether it
	// is doing work, without decoding the run journal.
	if err := writeLaunched(filepath.Join(filepath.Dir(declarationPath), "mcp.json"), launched); err != nil {
		return nil, fmt.Errorf("record the launched MCP servers: %w", err)
	}
	return servers, nil
}

// mcpServerConfig is the opencode entry for one started server. When the step
// holds a Kudu lease, every server connection carries the lease id as a header:
// the protected service verifies it and the agent never has to copy it. The
// connection also carries the route's attribution headers: an MCP call does not
// pass through the model gateway, and a lease gate compares the lease subject
// with X-Modelrouter-Issue.
func mcpServerConfig(url, leaseID string, attribution map[string]string) map[string]any {
	entry := map[string]any{"type": "remote", "url": url}
	headers := map[string]string{}
	if lease := strings.TrimSpace(leaseID); lease != "" {
		headers["X-Kudu-Lease-Id"] = lease
	}
	for name, value := range attribution {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			headers[name] = trimmed
		}
	}
	if len(headers) > 0 {
		entry["headers"] = headers
	}
	return entry
}

// launchedServer is one server a step started: its provenance and the process
// that serves it.
type launchedServer struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Commit string `json:"commit"`
	PID    int    `json:"pid"`
	URL    string `json:"url"`
}

// writeLaunched records the step's servers beside its declaration.
func writeLaunched(path string, servers []launchedServer) error {
	body, err := json.MarshalIndent(map[string]any{"servers": servers}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o600)
}

// startWorktreeServer builds one tool at the worktree's head and starts it on a
// loopback port. A tool whose path carries uncommitted work is refused: the
// binary a step runs is the code the candidate committed, which is the only
// version a review of that tool could mean.
func startWorktreeServer(ctx context.Context, supervisor, project string, server worktreeServer, store *journal.Store, env []string, processes *[]*process.Process, buildRoot string) (string, int, string, error) {
	if strings.TrimSpace(server.Name) == "" {
		return "", 0, "", fmt.Errorf("an MCP declaration names no server")
	}
	if strings.TrimSpace(server.Path) == "" || filepath.IsAbs(server.Path) {
		return "", 0, "", fmt.Errorf("MCP server %s: path must be relative to the worktree", server.Name)
	}
	if len(server.Build) == 0 {
		return "", 0, "", fmt.Errorf("MCP server %s: no build command", server.Name)
	}
	binary, head, err := ensureWorktreeBinary(ctx, project, server, env, buildRoot)
	if err != nil {
		return "", 0, "", err
	}
	dir := filepath.Join(project, server.Path)

	port, err := freeLoopbackPort()
	if err != nil {
		return "", 0, "", fmt.Errorf("MCP server %s: %w", server.Name, err)
	}
	address := fmt.Sprintf("127.0.0.1:%d", port)
	argv := append([]string{binary}, append(append([]string(nil), server.Args...), "--listen", address)...)
	started, err := process.Start(supervisor, server.Name, argv, env, dir, store)
	if err != nil {
		return "", 0, "", fmt.Errorf("MCP server %s: start: %w", server.Name, err)
	}
	*processes = append(*processes, started)

	ready := server.Ready
	if ready == "" {
		ready = "/"
	}
	if err := waitServerReady(ctx, port, ready); err != nil {
		return "", 0, "", fmt.Errorf("MCP server %s did not become ready: %w", server.Name, err)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	_, _ = store.Emit("mcp.worktree", map[string]any{
		"name": server.Name, "path": server.Path, "commit": head, "binary": binary, "url": url,
	}, "mcp.worktree:"+server.Name)
	fmt.Fprintf(os.Stderr, "klipspringer: mcp %s from %s@%s on %s\n", server.Name, server.Path, head[:min(8, len(head))], url)
	return url, started.Child().PID, head, nil
}

// ensureWorktreeBinary returns the tool's binary, building it when the stamped
// head is not the worktree's. It refuses a tool whose path carries uncommitted
// work: the binary a step runs is the code the candidate committed, which is the
// only version a review of that tool could mean.
func ensureWorktreeBinary(ctx context.Context, project string, server worktreeServer, env []string, buildRoot string) (string, string, error) {
	dir := filepath.Join(project, server.Path)
	if !within(dir, project) {
		return "", "", fmt.Errorf("MCP server %s: path %q leaves the worktree", server.Name, server.Path)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", "", fmt.Errorf("MCP server %s: %s is not a directory in the worktree", server.Name, server.Path)
	}

	head, err := gitLine(ctx, project, "rev-parse", "HEAD")
	if err != nil {
		return "", "", fmt.Errorf("MCP server %s: read the worktree head: %w", server.Name, err)
	}
	dirty, err := gitLine(ctx, project, "status", "--porcelain", "--", server.Path)
	if err != nil {
		return "", "", fmt.Errorf("MCP server %s: read the worktree status: %w", server.Name, err)
	}
	if dirty != "" {
		return "", "", fmt.Errorf("MCP server %s: %s has uncommitted changes, and a step runs the tool at HEAD; commit them first", server.Name, server.Path)
	}

	// The build output is a development artefact, not part of the project: it is
	// written under the step's own directory, outside the worktree, so a build
	// never leaves a file in the tree it was built from. A build command that
	// names an output is redirected there too; one that does not is run as
	// configured.
	binary := filepath.Join(buildRoot, "mcp-build", server.Name, server.Name)
	if buildRoot == "" {
		binary = filepath.Join(dir, ".build", server.Name)
	}
	if err := os.MkdirAll(filepath.Dir(binary), 0o700); err != nil {
		return "", "", fmt.Errorf("MCP server %s: build directory: %w", server.Name, err)
	}
	stamp := binary + ".stamp"
	recorded, _ := os.ReadFile(stamp)
	if strings.TrimSpace(string(recorded)) != head {
		argv := outputRedirected(server.Build, binary)
		if err := buildTool(ctx, dir, argv, env); err != nil {
			return "", "", fmt.Errorf("MCP server %s: build: %w", server.Name, err)
		}
		if err := os.WriteFile(stamp, []byte(head+"\n"), 0o600); err != nil {
			return "", "", fmt.Errorf("MCP server %s: record the build: %w", server.Name, err)
		}
	}

	return binary, head, nil
}

// outputRedirected points a build command's output at the step's build
// directory. A command with no -o keeps its own behaviour: the launcher does not
// guess where a tool writes.
func outputRedirected(argv []string, binary string) []string {
	out := append([]string(nil), argv...)
	for index := 0; index < len(out)-1; index++ {
		if out[index] == "-o" {
			out[index+1] = binary
			return out
		}
	}
	return out
}

// buildTool runs the tool's own build in its directory.
func buildTool(ctx context.Context, dir string, argv []string, env []string) error {
	built, cancel := context.WithTimeout(ctx, mcpBuildTimeout)
	defer cancel()
	command := exec.CommandContext(built, argv[0], argv[1:]...)
	command.Dir = dir
	command.Env = env
	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message != "" {
			return fmt.Errorf("%w: %s", err, message)
		}
		return err
	}
	return nil
}

// gitLine runs one git query against the worktree and returns its trimmed first
// line.
func gitLine(ctx context.Context, dir string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("%w%s", err, commandDetail(err))
	}
	return strings.TrimSpace(string(output)), nil
}

// commandDetail is a failed child's own words. Output() keeps the child's stderr
// on the ExitError, and a git query that fails because the directory is not a
// repository says so there; returning the exit status alone hides the reason
// from the step's launch log and the route's permanent ledger.
func commandDetail(err error) string {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return ""
	}
	const limit = 2000
	text := strings.TrimSpace(string(exit.Stderr))
	if text == "" {
		return ""
	}
	if len(text) > limit {
		text = "…" + text[len(text)-limit:]
	}
	text = strings.ReplaceAll(text, "\r", "")
	return ": " + strings.ReplaceAll(text, "\n", " | ")
}

// freeLoopbackPort reserves one free loopback port for a server.
func freeLoopbackPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

// waitReady polls the server's health path until it answers 200, as Eland does
// for the servers it owns.
func waitServerReady(ctx context.Context, port int, path string) error {
	deadline := time.Now().Add(mcpReadyTimeout)
	client := &http.Client{Timeout: time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d%s", port, path)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		response, err := client.Get(url)
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no 200 from %s within %s", url, mcpReadyTimeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
