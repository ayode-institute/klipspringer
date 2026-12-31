// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/rawjson"
)

func testRoleConfig(t *testing.T, body string) map[string]any {
	t.Helper()
	value, err := rawjson.Decode([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	cfg, ok := value.(map[string]any)
	if !ok {
		t.Fatal("role config is not an object")
	}
	return cfg
}

func globMatch(pattern, value string) bool {
	escaped := regexp.QuoteMeta(pattern)
	escaped = strings.ReplaceAll(escaped, `\*`, `.*`)
	escaped = strings.ReplaceAll(escaped, `\?`, `.`)
	matched, _ := regexp.MatchString("^"+escaped+"$", value)
	return matched
}

// evalPermission mirrors OpenCode 2.7.0's ordered permission evaluation:
// rules are matched by action and resource, last match wins, and no match
// defaults to ask.
func evalPermission(rules []permissionRule, action, resource string) string {
	for index := len(rules) - 1; index >= 0; index-- {
		rule := rules[index]
		if globMatch(rule.Action, action) && globMatch(rule.Resource, resource) {
			return rule.Effect
		}
	}
	return "ask"
}

func TestRolePermissionsEnforceMCPAllowlists(t *testing.T) {
	cfg := testRoleConfig(t, `{
	  "agents": {
	    "agent-delivery": {"mcp": [{"server": "ops-console", "allowedTools": ["deploy_stacks"]}]},
	    "agent-builder": {"mcp": [
	      {"server": "ops-console", "allowedTools": ["build_stacks"]},
	      {"server": "puku", "allowedTools": ["*"]}
	    ]},
	    "agent-plan-reviewer": {"mcp": [{"server": "puku", "allowedTools": ["*"]}]},
	    "agent-no-mcp": {}
	  }
	}`)
	declared := []string{"ops-console", "puku"}
	for _, tt := range []struct {
		name    string
		role    string
		allowed []string
		denied  []string
	}{
		{
			name: "delivery may deploy only",
			role: "agent-delivery",
			allowed: []string{
				"mcp__ops-console__deploy_stacks",
				"ops-console_deploy_stacks",
			},
			denied: []string{
				"mcp__ops-console__build_stacks",
				"mcp__ops-console__deploy_stacks_extra",
				"mcp__puku__search",
				"mcp__unlisted__run",
				"ops-console_build_stacks",
				"puku_search",
			},
		},
		{
			name: "builder may build and use wildcard server",
			role: "agent-builder",
			allowed: []string{
				"mcp__ops-console__build_stacks",
				"ops-console_build_stacks",
				"mcp__puku__search",
				"mcp__puku__code_graph_affected",
				"puku_search",
				"puku_code_graph_affected",
			},
			denied: []string{
				"mcp__ops-console__deploy_stacks",
				"ops-console_deploy_stacks",
				"mcp__unlisted__run",
			},
		},
		{
			name: "plan reviewer retains wildcard puku only",
			role: "agent-plan-reviewer",
			allowed: []string{
				"mcp__puku__search",
				"mcp__puku__anything",
				"puku_anything",
			},
			denied: []string{
				"mcp__ops-console__build_stacks",
				"ops-console_build_stacks",
			},
		},
		{
			name:    "role without allowlist gets no MCP tools",
			role:    "agent-no-mcp",
			denied:  []string{"mcp__ops-console__build_stacks", "mcp__puku__search", "ops-console_build_stacks", "puku_search"},
			allowed: nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rules, err := buildRolePermissions(cfg, tt.role, openCodeDefaultPermissions(), declared)
			if err != nil {
				t.Fatal(err)
			}
			for _, action := range tt.allowed {
				if got := evalPermission(rules, action, "*"); got != "allow" {
					t.Errorf("%s: effect = %s, want allow", action, got)
				}
			}
			for _, action := range tt.denied {
				if got := evalPermission(rules, action, "*"); got != "deny" {
					t.Errorf("%s: effect = %s, want deny", action, got)
				}
			}
			for _, action := range []string{"subagent"} {
				if got := evalPermission(rules, action, "builder"); got != "deny" {
					t.Errorf("%s: effect = %s, want deny", action, got)
				}
			}
			for _, action := range []string{"opencode_list_mcp_resources", "opencode_read_mcp_resource"} {
				if got := evalPermission(rules, action, "server"); got != "deny" {
					t.Errorf("%s: effect = %s, want deny", action, got)
				}
			}
			// OpenCode's default behavior for non-MCP tools is preserved ahead
			// of the role restrictions.
			if got := evalPermission(rules, "shell", "*"); got != "allow" {
				t.Errorf("shell effect = %s, want allow", got)
			}
			if got := evalPermission(rules, "read", "config/.env"); got != "ask" {
				t.Errorf("protected read effect = %s, want ask", got)
			}
			if got := evalPermission(rules, "read", "config/.env.example"); got != "allow" {
				t.Errorf("example read effect = %s, want allow", got)
			}
		})
	}
}

func TestRolePermissionsEmitTheContractRuleShape(t *testing.T) {
	cfg := testRoleConfig(t, `{"agents":{"agent-delivery":{"mcp":[{"server":"ops-console","allowedTools":["deploy_stacks"]}]}}}`)
	rules, err := buildRolePermissions(cfg, "agent-delivery", openCodeDefaultPermissions(), []string{"ops-console"})
	if err != nil {
		t.Fatal(err)
	}
	contains := func(action, effect string) bool {
		for _, rule := range rules {
			if rule.Action == action && rule.Resource == "*" && rule.Effect == effect {
				return true
			}
		}
		return false
	}
	for _, expected := range []struct{ action, effect string }{
		{"mcp__ops-console__*", "deny"},
		{"mcp__ops-console__deploy_stacks", "allow"},
		{"mcp__*", "deny"},
		{"subagent", "deny"},
		{"opencode_list_mcp_resources", "deny"},
		{"opencode_read_mcp_resource", "deny"},
	} {
		if !contains(expected.action, expected.effect) {
			t.Errorf("missing %s %s rule in %+v", expected.effect, expected.action, rules)
		}
	}
	// Each server deny must precede its explicit allow so last-match-wins lets
	// the listed tool through.
	denyIndex, allowIndex := -1, -1
	for index, rule := range rules {
		if rule.Action == "mcp__ops-console__*" && rule.Effect == "deny" {
			denyIndex = index
		}
		if rule.Action == "mcp__ops-console__deploy_stacks" && rule.Effect == "allow" {
			allowIndex = index
		}
	}
	if denyIndex < 0 || allowIndex < 0 || denyIndex >= allowIndex {
		t.Fatalf("deny/allow order wrong: deny=%d allow=%d rules=%+v", denyIndex, allowIndex, rules)
	}
}

func TestRolePermissionsPreserveExternalBaseRules(t *testing.T) {
	cfg := testRoleConfig(t, `{"agents":{"agent-builder":{"mcp":[{"server":"ops-console","allowedTools":["build_stacks"]}]}}}`)
	base := []permissionRule{
		{Action: "*", Resource: "*", Effect: "allow"},
		{Action: "shell", Resource: "*", Effect: "deny"},
	}
	rules, err := buildRolePermissions(cfg, "agent-builder", base, []string{"ops-console"})
	if err != nil {
		t.Fatal(err)
	}
	if got := evalPermission(rules, "shell", "*"); got != "deny" {
		t.Errorf("base shell deny lost: %s", got)
	}
	if got := evalPermission(rules, "mcp__ops-console__build_stacks", "*"); got != "allow" {
		t.Errorf("role allow missing: %s", got)
	}
	if got := evalPermission(rules, "mcp__ops-console__deploy_stacks", "*"); got != "deny" {
		t.Errorf("role restriction missing: %s", got)
	}
	if len(rules) < len(base) || rules[0] != base[0] || rules[1] != base[1] {
		t.Errorf("base rules were not preserved first: %+v", rules)
	}
}

func TestRolePermissionsRefuseMalformedAllowlists(t *testing.T) {
	for _, tt := range []struct {
		name string
		mcp  string
	}{
		{"legacy string entry", `["puku"]`},
		{"not an array", `{"server":"puku","allowedTools":["*"]}`},
		{"entry not object", `["puku"]`},
		{"missing server", `[{"allowedTools":["*"]}]`},
		{"invalid server", `[{"server":"bad server","allowedTools":["*"]}]`},
		{"server with separator", `[{"server":"bad__name","allowedTools":["*"]}]`},
		{"duplicate server", `[{"server":"puku","allowedTools":["*"]},{"server":"puku","allowedTools":["search"]}]`},
		{"empty allowedTools", `[{"server":"puku","allowedTools":[]}]`},
		{"missing allowedTools", `[{"server":"puku"}]`},
		{"mixed wildcard and name", `[{"server":"puku","allowedTools":["*","search"]}]`},
		{"duplicate tool", `[{"server":"puku","allowedTools":["search","search"]}]`},
		{"invalid tool", `[{"server":"puku","allowedTools":["bad tool"]}]`},
		{"unknown field", `[{"server":"puku","allowedTools":["*"],"mode":"allow"}]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testRoleConfig(t, `{"agents":{"role":{"mcp":`+tt.mcp+`}}}`)
			if _, err := buildRolePermissions(cfg, "role", openCodeDefaultPermissions(), nil); err == nil {
				t.Fatal("malformed allowlist was accepted")
			}
		})
	}
}

func TestParseExternalPermissions(t *testing.T) {
	rules, err := parseExternalPermissions(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 4 || rules[0].Action != "*" || rules[0].Effect != "allow" {
		t.Fatalf("defaults changed: %+v", rules)
	}
	empty, err := parseExternalPermissions([]any{}, true)
	if err != nil || len(empty) != 0 {
		t.Fatalf("explicit empty base not preserved: %+v %v", empty, err)
	}
	value, err := rawjson.Decode([]byte(`[{"action":"*","resource":"*","effect":"ask"},{"action":"read","resource":"*","effect":"allow"}]`))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseExternalPermissions(value, true)
	if err != nil || len(parsed) != 2 || parsed[1].Action != "read" || parsed[1].Effect != "allow" {
		t.Fatalf("external rules not decoded: %+v %v", parsed, err)
	}
	for _, invalid := range []any{
		map[string]any{"action": "*"},
		[]any{map[string]any{"action": "*", "resource": "*"}},
		[]any{map[string]any{"action": "*", "resource": "*", "effect": "maybe"}},
	} {
		if _, err := parseExternalPermissions(invalid, true); err == nil {
			t.Errorf("invalid permissions accepted: %#v", invalid)
		}
	}
}

func TestDeclaredMCPServers(t *testing.T) {
	config := map[string]any{
		"mcp": map[string]any{
			"servers": map[string]any{"puku": map[string]any{}, "ops-console": map[string]any{}},
		},
	}
	names := declaredMCPServers(config)
	if len(names) != 2 || names[0] != "ops-console" || names[1] != "puku" {
		t.Fatalf("unexpected declared servers: %v", names)
	}
	if got := declaredMCPServers(map[string]any{}); len(got) != 0 {
		t.Fatalf("empty config declared servers: %v", got)
	}
}

func decodeAllowlistDocument(t *testing.T, body string) any {
	t.Helper()
	value, err := rawjson.Decode([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestParseMCPAllowlistDocument(t *testing.T) {
	value := decodeAllowlistDocument(t, `{"version":1,"role":"agent-builder","allow":[{"server":"ops-console","allowedTools":["build_stacks"]},{"server":"puku","allowedTools":["*"]}]}`)
	entries, err := parseMCPAllowlistDocument(value, "agent-builder")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Server != "ops-console" || strings.Join(entries[0].AllowedTools, ",") != "build_stacks" ||
		entries[1].Server != "puku" || strings.Join(entries[1].AllowedTools, ",") != "*" {
		t.Fatalf("entries = %+v", entries)
	}
	empty, err := parseMCPAllowlistDocument(decodeAllowlistDocument(t, `{"version":1,"role":"agent-builder","allow":[]}`), "agent-builder")
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty allow = %+v, err=%v", empty, err)
	}
	for _, tt := range []struct {
		name string
		body string
		role string
	}{
		{"not an object", `[]`, "agent-builder"},
		{"wrong version", `{"version":2,"role":"agent-builder","allow":[]}`, "agent-builder"},
		{"role mismatch", `{"version":1,"role":"agent-builder","allow":[]}`, "agent-delivery"},
		{"missing field", `{"version":1,"role":"agent-builder"}`, "agent-builder"},
		{"extra field", `{"version":1,"role":"agent-builder","allow":[],"extra":true}`, "agent-builder"},
		{"allow not array", `{"version":1,"role":"agent-builder","allow":{}}`, "agent-builder"},
		{"duplicate server", `{"version":1,"role":"agent-builder","allow":[{"server":"puku","allowedTools":["*"]},{"server":"puku","allowedTools":["search"]}]}`, "agent-builder"},
		{"malformed entry", `{"version":1,"role":"agent-builder","allow":[{"server":"bad server","allowedTools":["*"]}]}`, "agent-builder"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseMCPAllowlistDocument(decodeAllowlistDocument(t, tt.body), tt.role); err == nil {
				t.Fatal("malformed allowlist document was accepted")
			}
		})
	}
}

func TestRunMCPAllowlistDocumentIsAuthoritative(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.allowlist.json")
	body, err := json.Marshal(map[string]any{
		"version": 1, "role": "agent-builder",
		"allow": []any{
			map[string]any{"server": "ops-console", "allowedTools": []string{"build_stacks"}},
			map[string]any{"server": "puku", "allowedTools": []string{"*"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	projection := testRoleConfig(t, `{"agents":{"agent-builder":{"selection":"price","choices":[]}}}`)
	entries, err := runMCPAllowlist(context.Background(), cli.Args{"mcp_allowlist": path}, projection, "agent-builder")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Server != "ops-console" || entries[1].Server != "puku" {
		t.Fatalf("entries = %+v", entries)
	}
	// Only the declared ops-console server is supplied; the undeclared puku
	// allowlist grants nothing.
	rules, err := buildRolePermissionsFromAllowlist(entries, openCodeDefaultPermissions(), []string{"ops-console"})
	if err != nil {
		t.Fatal(err)
	}
	if got := evalPermission(rules, "mcp__ops-console__build_stacks", "*"); got != "allow" {
		t.Fatalf("build_stacks effect = %s, want allow", got)
	}
	if got := evalPermission(rules, "ops-console_build_stacks", "*"); got != "allow" {
		t.Fatalf("core build_stacks effect = %s, want allow", got)
	}
	if got := evalPermission(rules, "mcp__ops-console__deploy_stacks", "*"); got != "deny" {
		t.Fatalf("deploy_stacks effect = %s, want deny", got)
	}
	if got := evalPermission(rules, "mcp__puku__search", "*"); got != "deny" {
		t.Fatalf("undeclared puku effect = %s, want deny", got)
	}
	supplied := suppliedMCPTools(entries, []string{"ops-console"})
	if len(supplied) != 1 || supplied[0].Server != "ops-console" || strings.Join(supplied[0].AllowedTools, ",") != "build_stacks" {
		t.Fatalf("supplied tools = %+v", supplied)
	}
	text := suppliedMCPToolsText(entries, []string{"ops-console"})
	for _, want := range []string{"## Supplied MCP tools", "ops-console.build_stacks", "mcp__ops-console__build_stacks", "ops-console_build_stacks", "Do not use curl"} {
		if !strings.Contains(text, want) {
			t.Fatalf("inventory lacks %q: %s", want, text)
		}
	}
	if strings.Contains(text, "puku") {
		t.Fatalf("inventory names an undeclared server: %s", text)
	}
	if none := suppliedMCPToolsText(entries, nil); !strings.Contains(none, "No MCP tools are supplied to this step") {
		t.Fatalf("empty inventory = %s", none)
	}
}

func TestRunMCPAllowlistFallbackAndRefusals(t *testing.T) {
	projection := testRoleConfig(t, `{"agents":{"agent-builder":{"selection":"price","choices":[]}}}`)
	entries, err := runMCPAllowlist(context.Background(), cli.Args{}, projection, "agent-builder")
	if err != nil || len(entries) != 0 {
		t.Fatalf("projection fallback = %+v err=%v, want no allowed tools", entries, err)
	}
	legacy := testRoleConfig(t, `{"agents":{"agent-builder":{"mcp":[{"server":"ops-console","allowedTools":["build_stacks"]}]}}}`)
	entries, err = runMCPAllowlist(context.Background(), cli.Args{}, legacy, "agent-builder")
	if err != nil || len(entries) != 1 || entries[0].Server != "ops-console" {
		t.Fatalf("legacy fallback = %+v err=%v", entries, err)
	}
	dir := t.TempDir()
	mismatch := filepath.Join(dir, "mismatch.json")
	if err := os.WriteFile(mismatch, []byte(`{"version":1,"role":"other","allow":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runMCPAllowlist(context.Background(), cli.Args{"mcp_allowlist": mismatch}, projection, "agent-builder"); err == nil {
		t.Fatal("role-mismatched allowlist was accepted")
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runMCPAllowlist(context.Background(), cli.Args{"mcp_allowlist": bad}, projection, "agent-builder"); err == nil {
		t.Fatal("malformed allowlist file was accepted")
	}
}

func TestValidateDeclaredMCPAllowlistRefusesUnusableDeclarations(t *testing.T) {
	entries := []mcpAllowlist{{Server: "ops-console", AllowedTools: []string{"build_stacks"}}}
	if err := validateDeclaredMCPAllowlist(entries, nil, "allowlist.json"); err != nil {
		t.Fatalf("no declared servers: %v", err)
	}
	if err := validateDeclaredMCPAllowlist(entries, []string{"ops-console"}, "allowlist.json"); err != nil {
		t.Fatalf("covered declaration: %v", err)
	}
	if err := validateDeclaredMCPAllowlist(entries, []string{"ops-console", "puku"}, "/step/mcp.allowlist.json"); err == nil ||
		!strings.Contains(err.Error(), "puku") || !strings.Contains(err.Error(), "/step/mcp.allowlist.json") {
		t.Fatalf("missing puku allowance = %v, want refusal naming server and source", err)
	}
	if err := validateDeclaredMCPAllowlist([]mcpAllowlist{{Server: "ops-console"}}, []string{"ops-console"}, "effective role configuration"); err == nil ||
		!strings.Contains(err.Error(), "ops-console") || !strings.Contains(err.Error(), "effective role configuration") {
		t.Fatalf("empty tools allowance = %v, want refusal naming server and source", err)
	}
}

func TestSuppliedMCPToolsEventRecordsOnlyDeliveredTools(t *testing.T) {
	entries := []mcpAllowlist{
		{Server: "ops-console", AllowedTools: []string{"build_stacks"}},
		{Server: "puku", AllowedTools: []string{"*"}},
	}
	event := suppliedMCPToolsEvent("agent-builder", "/step/mcp.allowlist.json", entries, []string{"ops-console"})
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["version"] != float64(1) || decoded["role"] != "agent-builder" || decoded["source"] != "/step/mcp.allowlist.json" {
		t.Fatalf("event header = %s", body)
	}
	servers, ok := decoded["servers"].([]any)
	if !ok || len(servers) != 1 {
		t.Fatalf("servers = %s", body)
	}
	entry, _ := servers[0].(map[string]any)
	if entry["server"] != "ops-console" {
		t.Fatalf("server entry = %s", body)
	}
	if strings.Contains(string(body), "puku") {
		t.Fatalf("event records an undeclared server: %s", body)
	}
}
