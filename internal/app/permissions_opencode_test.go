// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestInstalledOpenCodeEnforcesGeneratedRolePermissions exercises the generated
// private config with the pinned OpenCode runtime. It uses only loopback MCP,
// model and API listeners and skips when the exact supported runtime is not
// installed.
func TestInstalledOpenCodeEnforcesGeneratedRolePermissions(t *testing.T) {
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("opencode is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	version, versionErr := exec.CommandContext(ctx, binary, "--version").Output()
	cancel()
	if versionErr != nil || strings.TrimSpace(string(version)) != "opencode v"+SupportedOpenCode {
		t.Skipf("OpenCode v%s is required (installed version unavailable or different)", SupportedOpenCode)
	}
	helpCtx, helpCancel := context.WithTimeout(context.Background(), 5*time.Second)
	help, helpErr := exec.CommandContext(helpCtx, binary, "serve", "--help").CombinedOutput()
	helpCancel()
	if helpErr != nil || !strings.Contains(string(help), "--hostname") {
		t.Skipf("OpenCode serve is unavailable: %v %s", helpErr, help)
	}

	cfg := testRoleConfig(t, `{
	  "agents": {
	    "agent-delivery": {"mcp": [{"server": "ops-console", "allowedTools": ["deploy_stacks"]}]},
	    "agent-builder": {"mcp": [
	      {"server": "ops-console", "allowedTools": ["build_stacks"]},
	      {"server": "puku", "allowedTools": ["*"]}
	    ]}
	  }
	}`)
	declared := []string{"ops-console", "puku"}

	for _, tt := range []struct {
		name    string
		role    string
		allowed string
		denied  string
		extra   []string
		absent  []string
	}{
		{
			name: "delivery may deploy only", role: "agent-delivery",
			allowed: "ops-console_deploy_stacks", denied: "ops-console_build_stacks",
			absent: []string{"ops-console_build_stacks", "puku_search", "puku_code_graph_affected", "subagent"},
		},
		{
			name: "builder may build and wildcard puku", role: "agent-builder",
			allowed: "ops-console_build_stacks", denied: "ops-console_deploy_stacks",
			extra:  []string{"puku_search", "puku_code_graph_affected"},
			absent: []string{"ops-console_deploy_stacks", "subagent"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			allowEntries, err := roleMCPAllowlist(cfg, tt.role)
			if err != nil {
				t.Fatal(err)
			}
			allow := make([]any, 0, len(allowEntries))
			for _, entry := range allowEntries {
				tools := make([]any, 0, len(entry.AllowedTools))
				for _, tool := range entry.AllowedTools {
					tools = append(tools, tool)
				}
				allow = append(allow, map[string]any{"server": entry.Server, "allowedTools": tools})
			}
			documentEntries, err := parseMCPAllowlistDocument(map[string]any{
				"version": json.Number("1"), "role": tt.role, "allow": allow,
			}, tt.role)
			if err != nil {
				t.Fatal(err)
			}
			rules, err := buildRolePermissionsFromAllowlist(documentEntries, openCodeDefaultPermissions(), declared)
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			modelTools := []string{}
			modelRequests := 0
			mcpCalls := []string{}
			mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				var message map[string]any
				body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
				if err := json.Unmarshal(body, &message); err != nil {
					http.Error(w, "bad json", http.StatusBadRequest)
					return
				}
				method, _ := message["method"].(string)
				params, _ := message["params"].(map[string]any)
				if method == "tools/call" {
					name, _ := params["name"].(string)
					mu.Lock()
					mcpCalls = append(mcpCalls, name)
					mu.Unlock()
				}
				if _, hasID := message["id"]; !hasID {
					w.WriteHeader(http.StatusAccepted)
					return
				}
				var result any
				switch method {
				case "initialize":
					result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "fixture", "version": "1"}}
				case "tools/list":
					if strings.HasSuffix(r.URL.Path, "/puku") {
						result = map[string]any{"tools": []any{
							map[string]any{"name": "search", "description": "search", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
							map[string]any{"name": "code_graph_affected", "description": "affected", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
						}}
					} else {
						result = map[string]any{"tools": []any{
							map[string]any{"name": "build_stacks", "description": "build", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
							map[string]any{"name": "deploy_stacks", "description": "deploy", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
						}}
					}
				case "tools/call":
					name, _ := params["name"].(string)
					result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "called " + name}}, "isError": false}
				default:
					data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": message["id"], "error": map[string]any{"code": -32601, "message": "not found"}})
					w.Header().Set("Content-Type", "application/json")
					w.Write(data)
					return
				}
				data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": result})
				w.Header().Set("Content-Type", "application/json")
				w.Write(data)
			}))
			defer mcp.Close()

			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"data":[{"id":"fixture-model"}]}`)
					return
				}
				var body map[string]any
				_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
				tools := []string{}
				if rows, ok := body["tools"].([]any); ok {
					for _, row := range rows {
						entry, _ := row.(map[string]any)
						fn, _ := entry["function"].(map[string]any)
						name, _ := fn["name"].(string)
						if name != "" {
							tools = append(tools, name)
						}
					}
				}
				hasToolResult := false
				if rows, ok := body["messages"].([]any); ok {
					for _, row := range rows {
						entry, _ := row.(map[string]any)
						if entry["role"] == "tool" {
							hasToolResult = true
						}
					}
				}
				mu.Lock()
				modelRequests++
				if len(tools) > 0 {
					modelTools = append([]string(nil), tools...)
				}
				requestNumber := modelRequests
				mu.Unlock()
				delta := map[string]any{"role": "assistant", "content": "fixture complete"}
				finish := "stop"
				if requestNumber == 1 && !hasToolResult && containsString(tools, tt.allowed) {
					delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
						"index": 0, "id": "call_fixture", "type": "function",
						"function": map[string]any{"name": tt.allowed, "arguments": "{}"},
					}}}
					finish = "tool_calls"
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, frame := range []any{
					map[string]any{"id": "fixture", "object": "chat.completion.chunk", "created": 1, "model": "fixture-model", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}}},
					map[string]any{"id": "fixture", "object": "chat.completion.chunk", "created": 1, "model": "fixture-model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}},
				} {
					data, _ := json.Marshal(frame)
					fmt.Fprintf(w, "data: %s\n\n", data)
				}
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer model.Close()

			root := t.TempDir()
			for _, name := range []string{"home", "data", "config", "state", "cache", "proj"} {
				if err := os.MkdirAll(filepath.Join(root, name), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			configDir := filepath.Join(root, "config")
			private := map[string]any{
				"default_agent": tt.role,
				"model":         "fixture/fixture-model",
				"providers": map[string]any{"fixture": map[string]any{
					"name": "Fixture", "env": []string{}, "package": "@ai-sdk/openai-compatible",
					"settings": map[string]any{"baseURL": model.URL + "/v1"},
					"models":   map[string]any{"fixture-model": map[string]any{"name": "fixture-model", "limit": map[string]any{"context": 262144, "output": 8192}}},
				}},
				"agents": map[string]any{tt.role: map[string]any{
					"model": "fixture/fixture-model", "mode": "primary", "system": "fixture", "permissions": rules,
				}},
				"mcp": map[string]any{"servers": map[string]any{
					"ops-console": map[string]any{"type": "remote", "url": mcp.URL + "/mcp/ops-console", "codemode": false},
					"puku":        map[string]any{"type": "remote", "url": mcp.URL + "/mcp/puku", "codemode": false},
				}},
				"plugins":   []string{},
				"snapshots": false, "lsp": false, "formatter": false, "websearch": false, "warming": false,
			}
			configJSON, err := json.Marshal(private)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(configDir, "opencode.json"), configJSON, 0o600); err != nil {
				t.Fatal(err)
			}

			runCtx, runCancel := context.WithCancel(context.Background())
			defer runCancel()
			command := exec.CommandContext(runCtx, binary, "serve", "--hostname", "127.0.0.1", "--port", "0")
			command.Dir = filepath.Join(root, "proj")
			command.Env = []string{
				"PATH=" + os.Getenv("PATH"),
				"HOME=" + filepath.Join(root, "home"),
				"XDG_DATA_HOME=" + filepath.Join(root, "data"),
				"XDG_CONFIG_HOME=" + configDir,
				"XDG_STATE_HOME=" + filepath.Join(root, "state"),
				"XDG_CACHE_HOME=" + filepath.Join(root, "cache"),
				"OPENCODE_CONFIG_DIR=" + configDir,
				"OPENCODE_DB=" + filepath.Join(root, "state", "opencode.db"),
				"OPENCODE_PASSWORD=" + "fixture-password",
				"OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_DISABLE_MODELS_FETCH=1",
				"OPENCODE_DISABLE_FREE_MODELS=1", "OPENCODE_DISABLE_PROJECT_CONFIG=1",
				"OPENCODE_DISABLE_CLAUDE_CODE=1",
				"LANG=C", "TZ=UTC",
			}
			stdout, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			command.Stderr = &stderr
			if err := command.Start(); err != nil {
				t.Fatalf("start opencode: %v", err)
			}
			t.Cleanup(func() {
				runCancel()
				_ = command.Process.Kill()
				_ = command.Wait()
			})
			serverURL := make(chan string, 1)
			go func() {
				scanner := bufio.NewScanner(stdout)
				for scanner.Scan() {
					line := strings.TrimSpace(scanner.Text())
					if strings.HasPrefix(line, "server listening on http://") {
						serverURL <- strings.TrimPrefix(line, "server listening on ")
						return
					}
				}
			}()
			var base string
			select {
			case base = <-serverURL:
			case <-time.After(15 * time.Second):
				t.Fatalf("opencode did not report its URL: %s", stderr.String())
			}
			client := &http.Client{Timeout: 5 * time.Second}
			auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:fixture-password"))
			apiCall := func(method, path string, body any) (map[string]any, error) {
				var reader io.Reader
				if body != nil {
					data, _ := json.Marshal(body)
					reader = bytes.NewReader(data)
				}
				request, err := http.NewRequest(method, base+path, reader)
				if err != nil {
					return nil, err
				}
				request.Header.Set("Authorization", auth)
				if body != nil {
					request.Header.Set("Content-Type", "application/json")
				}
				response, err := client.Do(request)
				if err != nil {
					return nil, err
				}
				defer response.Body.Close()
				var decoded map[string]any
				_ = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&decoded)
				if response.StatusCode < 200 || response.StatusCode >= 300 {
					return nil, fmt.Errorf("status %d", response.StatusCode)
				}
				return decoded, nil
			}
			projectDir := filepath.Join(root, "proj")
			location := url.Values{"location[directory]": []string{projectDir}}.Encode()
			deadline := time.Now().Add(10 * time.Second)
			connected := false
			for time.Now().Before(deadline) {
				payload, err := apiCall("GET", "/api/mcp?"+location, nil)
				if err == nil {
					if rows, ok := payload["data"].([]any); ok && len(rows) == 2 {
						connected = true
						for _, row := range rows {
							entry, _ := row.(map[string]any)
							status, _ := entry["status"].(map[string]any)
							if status["status"] != "connected" {
								connected = false
							}
						}
					}
				}
				if connected {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if !connected {
				t.Fatalf("MCP servers did not connect: %s", stderr.String())
			}
			created, err := apiCall("POST", "/api/session", map[string]any{
				"title": "permission fixture", "agent": tt.role,
				"model":    map[string]any{"providerID": "fixture", "id": "fixture-model"},
				"location": map[string]any{"directory": projectDir},
			})
			if err != nil {
				t.Fatalf("create session: %v %s", err, stderr.String())
			}
			data, _ := created["data"].(map[string]any)
			sessionID, _ := data["id"].(string)
			if sessionID == "" {
				t.Fatalf("session id missing: %v", created)
			}
			if _, err := apiCall("POST", "/api/session/"+url.PathEscape(sessionID)+"/prompt", map[string]any{"text": "Use the allowed MCP tool once, then finish."}); err != nil {
				t.Fatalf("prompt: %v %s", err, stderr.String())
			}
			deadline = time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				mu.Lock()
				requests, calls := modelRequests, len(mcpCalls)
				mu.Unlock()
				if requests >= 2 && calls >= 1 {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			mu.Lock()
			capturedTools := append([]string(nil), modelTools...)
			capturedCalls := append([]string(nil), mcpCalls...)
			requests := modelRequests
			mu.Unlock()
			if requests < 2 || len(capturedCalls) == 0 {
				t.Fatalf("fixture tool turn incomplete: requests=%d mcpCalls=%v tools=%v stderr=%s", requests, capturedCalls, capturedTools, stderr.String())
			}
			for _, required := range append([]string{tt.allowed}, tt.extra...) {
				if !containsString(capturedTools, required) {
					t.Errorf("allowed tool %s absent from OpenCode tools: %v", required, capturedTools)
				}
			}
			for _, forbidden := range tt.absent {
				if containsString(capturedTools, forbidden) {
					t.Errorf("forbidden tool %s was offered by OpenCode: %v", forbidden, capturedTools)
				}
				for _, call := range capturedCalls {
					if call == strings.TrimPrefix(forbidden, "ops-console_") && strings.HasPrefix(forbidden, "ops-console_") {
						t.Errorf("forbidden MCP tool %s was called: %v", forbidden, capturedCalls)
					}
				}
			}
			if capturedCalls[0] != strings.TrimPrefix(tt.allowed, "ops-console_") {
				t.Errorf("MCP calls = %v, want first %s", capturedCalls, strings.TrimPrefix(tt.allowed, "ops-console_"))
			}
		})
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
