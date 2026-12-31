// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// permissionRule is one ordered OpenCode permission rule. Rules are evaluated
// last-match-wins, so base rules come first and the role's restrictions come
// after them.
type permissionRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

// mcpAllowlist is one role MCP allowance: the named server and the exact tools
// the role may call. An empty allowlist denies every tool on that server.
type mcpAllowlist struct {
	Server       string   `json:"server"`
	AllowedTools []string `json:"allowedTools"`
}

var (
	// OpenCode sanitizes a tool namespace and tool name only for its installed
	// core action form; the mcp__ action form uses the literal configured names.
	validMCPServer = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	validMCPTool   = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// openCodeDefaultPermissions is the agent ruleset OpenCode applies when an
// agent supplies no permissions of its own. Supplying generated permissions
// would otherwise replace these defaults, widening reads of .env files.
func openCodeDefaultPermissions() []permissionRule {
	return []permissionRule{
		{Action: "*", Resource: "*", Effect: "allow"},
		{Action: "read", Resource: "*.env", Effect: "ask"},
		{Action: "read", Resource: "*.env.*", Effect: "ask"},
		{Action: "read", Resource: "*.env.example", Effect: "allow"},
	}
}

// parseExternalPermissions decodes an explicit --permissions JSON array. An
// absent flag keeps OpenCode's default rules; an explicit empty array keeps an
// empty base, preserving the previous external-permissions behavior.
func parseExternalPermissions(value any, provided bool) ([]permissionRule, error) {
	if !provided {
		return openCodeDefaultPermissions(), nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("permissions must be a JSON array of rules")
	}
	rules := make([]permissionRule, 0, len(items))
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("permissions rule must be an object")
		}
		action, actionOK := entry["action"].(string)
		resource, resourceOK := entry["resource"].(string)
		effect, effectOK := entry["effect"].(string)
		if !actionOK || action == "" || !resourceOK || resource == "" ||
			!effectOK || (effect != "allow" && effect != "deny" && effect != "ask") {
			return nil, fmt.Errorf("permissions rule needs string action, resource and effect (allow, deny or ask)")
		}
		rules = append(rules, permissionRule{Action: action, Resource: resource, Effect: effect})
	}
	return rules, nil
}

// roleMCPAllowlist reads the selected role's mcp object entries from the
// effective configuration. An absent role or mcp property is an empty
// allowlist: the role may use no MCP tool. Legacy string entries and malformed
// allowlists are refused rather than interpreted permissively.
func roleMCPAllowlist(cfg map[string]any, role string) ([]mcpAllowlist, error) {
	agents, ok := cfg["agents"].(map[string]any)
	if !ok {
		return nil, nil
	}
	rawRole, exists := agents[role]
	if !exists || rawRole == nil {
		return nil, nil
	}
	roleConfig, ok := rawRole.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("role %q configuration must be an object", role)
	}
	rawMCP, exists := roleConfig["mcp"]
	if !exists || rawMCP == nil {
		return nil, nil
	}
	items, ok := rawMCP.([]any)
	if !ok {
		return nil, fmt.Errorf("role %q mcp must be an array of {server, allowedTools} entries", role)
	}
	return parseMCPAllowlistEntries(items, role)
}

// parseMCPAllowlistEntries validates one role's object-form mcp entries.
func parseMCPAllowlistEntries(items []any, role string) ([]mcpAllowlist, error) {
	seen := map[string]bool{}
	entries := make([]mcpAllowlist, 0, len(items))
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("role %q mcp entry must be an object with server and allowedTools", role)
		}
		for key := range entry {
			if key != "server" && key != "allowedTools" {
				return nil, fmt.Errorf("role %q mcp entry has unknown field %q", role, key)
			}
		}
		server, ok := entry["server"].(string)
		if !ok || server == "" || len(server) > 128 || !validMCPServer.MatchString(server) || strings.Contains(server, "__") {
			return nil, fmt.Errorf("role %q mcp entry has an invalid server name", role)
		}
		if seen[server] {
			return nil, fmt.Errorf("role %q lists MCP server %q more than once", role, server)
		}
		seen[server] = true
		rawTools, ok := entry["allowedTools"].([]any)
		if !ok || len(rawTools) == 0 {
			return nil, fmt.Errorf("role %q MCP server %q needs a non-empty allowedTools array", role, server)
		}
		tools := make([]string, 0, len(rawTools))
		seenTools := map[string]bool{}
		for _, rawTool := range rawTools {
			tool, ok := rawTool.(string)
			if !ok || tool == "" || len(tool) > 256 {
				return nil, fmt.Errorf("role %q MCP server %q has an invalid tool name", role, server)
			}
			if tool == "*" {
				if len(rawTools) != 1 {
					return nil, fmt.Errorf("role %q MCP server %q must use [\"*\"] alone or exact tool names", role, server)
				}
			} else if !validMCPTool.MatchString(tool) {
				return nil, fmt.Errorf("role %q MCP server %q has an invalid tool name %q", role, server, tool)
			}
			if seenTools[tool] {
				return nil, fmt.Errorf("role %q MCP server %q lists tool %q more than once", role, server, tool)
			}
			seenTools[tool] = true
			tools = append(tools, tool)
		}
		entries = append(entries, mcpAllowlist{Server: server, AllowedTools: tools})
	}
	return entries, nil
}

// parseMCPAllowlistDocument reads the minimal per-step allowlist document
// Hartebeest writes from the frozen authored configuration:
//
//	{"version":1,"role":"<role>","allow":[{"server":"...","allowedTools":[...]}]}
//
// The role must match the selected agent and the document must carry exactly
// those three fields.
func parseMCPAllowlistDocument(value any, role string) ([]mcpAllowlist, error) {
	document, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("mcp allowlist document must be an object")
	}
	if len(document) != 3 {
		return nil, fmt.Errorf("mcp allowlist document must have exactly version, role and allow")
	}
	for _, key := range []string{"version", "role", "allow"} {
		if _, exists := document[key]; !exists {
			return nil, fmt.Errorf("mcp allowlist document is missing %q", key)
		}
	}
	if document["version"] != json.Number("1") {
		return nil, fmt.Errorf("mcp allowlist version must be 1")
	}
	documentRole, ok := document["role"].(string)
	if !ok || documentRole == "" || documentRole != role {
		return nil, fmt.Errorf("mcp allowlist role %q does not match selected role %q", documentRole, role)
	}
	items, ok := document["allow"].([]any)
	if !ok {
		return nil, fmt.Errorf("mcp allowlist allow must be an array")
	}
	return parseMCPAllowlistEntries(items, role)
}

// openCodeCoreAction is the action name OpenCode 2.7.0's core MCP tool plugin
// asserts for a server tool. Its namespace sanitizer replaces characters
// outside [A-Za-z0-9_-] with underscore; configured names with hyphens keep
// them.
func openCodeCoreAction(server, tool string) string {
	sanitize := func(value string) string {
		var b strings.Builder
		for _, r := range value {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
				b.WriteRune(r)
			} else {
				b.WriteByte('_')
			}
		}
		return b.String()
	}
	if tool == "*" {
		return sanitize(server) + "_*"
	}
	return sanitize(server) + "_" + sanitize(tool)
}

// buildRolePermissions merges the base rules with the selected role's MCP
// allowlist, subagent deny and MCP resource-action denies. Rules stay ordered
// last-match-wins: base rules first, then broad MCP denies, then each server's
// explicit tool allows, then the native denials that must never be widened by
// an allow rule. Both the OpenCode V2 mcp__<server>__<tool> contract and the
// installed 2.7.0 core <server>_<tool> action are emitted so the same
// restriction is visible to the documented parser and enforced at runtime.
func buildRolePermissions(cfg map[string]any, role string, base []permissionRule, declaredServers []string) ([]permissionRule, error) {
	entries, err := roleMCPAllowlist(cfg, role)
	if err != nil {
		return nil, err
	}
	return buildRolePermissionsFromAllowlist(entries, base, declaredServers)
}

// buildRolePermissionsFromAllowlist merges base rules with the supplied MCP
// allowlist intersected with the servers this step actually starts. An entry
// for an undeclared server grants nothing: the server is not supplied to the
// runtime, and a broad MCP deny still closes the path.
func buildRolePermissionsFromAllowlist(entries []mcpAllowlist, base []permissionRule, declaredServers []string) ([]permissionRule, error) {
	declared := map[string]bool{}
	for _, server := range declaredServers {
		if server != "" && validMCPServer.MatchString(server) {
			declared[server] = true
		}
	}
	rules := append([]permissionRule(nil), base...)
	rules = append(rules, permissionRule{Action: "mcp__*", Resource: "*", Effect: "deny"})
	allowedServers := map[string]bool{}
	for _, entry := range entries {
		if !declared[entry.Server] {
			continue
		}
		allowedServers[entry.Server] = true
		rules = append(rules,
			permissionRule{Action: "mcp__" + entry.Server + "__*", Resource: "*", Effect: "deny"},
			permissionRule{Action: openCodeCoreAction(entry.Server, "*"), Resource: "*", Effect: "deny"},
		)
		for _, tool := range entry.AllowedTools {
			if tool == "*" {
				rules = append(rules,
					permissionRule{Action: "mcp__" + entry.Server + "__*", Resource: "*", Effect: "allow"},
					permissionRule{Action: openCodeCoreAction(entry.Server, "*"), Resource: "*", Effect: "allow"},
				)
				continue
			}
			rules = append(rules,
				permissionRule{Action: "mcp__" + entry.Server + "__" + tool, Resource: "*", Effect: "allow"},
				permissionRule{Action: openCodeCoreAction(entry.Server, tool), Resource: "*", Effect: "allow"},
			)
		}
	}
	// A declared server that the role does not list is denied in the runtime's
	// core action form too; the mcp__* deny above already covers its V2 form.
	extra := map[string]bool{}
	for _, server := range declaredServers {
		if server != "" && !allowedServers[server] && validMCPServer.MatchString(server) {
			extra[server] = true
		}
	}
	extras := make([]string, 0, len(extra))
	for server := range extra {
		extras = append(extras, server)
	}
	sort.Strings(extras)
	for _, server := range extras {
		rules = append(rules,
			permissionRule{Action: "mcp__" + server + "__*", Resource: "*", Effect: "deny"},
			permissionRule{Action: openCodeCoreAction(server, "*"), Resource: "*", Effect: "deny"},
		)
	}
	rules = append(rules,
		permissionRule{Action: "subagent", Resource: "*", Effect: "deny"},
		permissionRule{Action: "opencode_list_mcp_resources", Resource: "*", Effect: "deny"},
		permissionRule{Action: "opencode_read_mcp_resource", Resource: "*", Effect: "deny"},
	)
	return rules, nil
}

// validateDeclaredMCPAllowlist refuses a step whose declared MCP servers do not
// each have a usable allowance in the supplied per-step allowlist. A server
// that launches with every tool denied is indistinguishable to the agent from
// no server at all, and invites it to curl the endpoint or read server source;
// stop the step before OpenCode starts instead.
func validateDeclaredMCPAllowlist(entries []mcpAllowlist, declaredServers []string, source string) error {
	allowed := make(map[string][]string, len(entries))
	for _, entry := range entries {
		if entry.Server == "" {
			continue
		}
		allowed[entry.Server] = entry.AllowedTools
	}
	for _, server := range declaredServers {
		if !validMCPServer.MatchString(server) {
			return fmt.Errorf("declared MCP server %q is not a valid server name (allowlist source: %s)", server, source)
		}
		tools, ok := allowed[server]
		if !ok || len(tools) == 0 {
			return fmt.Errorf("declared MCP server %q has no allowed tools in %s; refusing to launch a step with unusable MCP tools", server, source)
		}
	}
	return nil
}

// suppliedMCPToolsEvent is the journal payload recording the per-step supplied
// MCP tool inventory. It carries only servers the step declares and tools the
// role allowlist actually grants.
func suppliedMCPToolsEvent(role, source string, entries []mcpAllowlist, declaredServers []string) map[string]any {
	return map[string]any{
		"version": 1,
		"role":    role,
		"source":  source,
		"servers": suppliedMCPTools(entries, declaredServers),
	}
}

// suppliedMCPTools returns the role's allowed tools restricted to the MCP
// servers this step actually supplies, sorted for a stable runtime inventory.
func suppliedMCPTools(entries []mcpAllowlist, declaredServers []string) []mcpAllowlist {
	declared := map[string]bool{}
	for _, server := range declaredServers {
		if server != "" && validMCPServer.MatchString(server) {
			declared[server] = true
		}
	}
	supplied := make([]mcpAllowlist, 0, len(entries))
	for _, entry := range entries {
		if !declared[entry.Server] {
			continue
		}
		tools := append([]string(nil), entry.AllowedTools...)
		sort.Strings(tools)
		supplied = append(supplied, mcpAllowlist{Server: entry.Server, AllowedTools: tools})
	}
	sort.Slice(supplied, func(left, right int) bool { return supplied[left].Server < supplied[right].Server })
	return supplied
}

// suppliedMCPToolsText is the generated runtime inventory injected into the
// agent's system context. It names only tools this step supplies and forbids
// discovering or calling the MCP endpoint outside the runtime tool interface.
func suppliedMCPToolsText(entries []mcpAllowlist, declaredServers []string) string {
	supplied := suppliedMCPTools(entries, declaredServers)
	var builder strings.Builder
	builder.WriteString("## Supplied MCP tools\n\n")
	if len(supplied) == 0 {
		builder.WriteString("No MCP tools are supplied to this step. If your task requires an MCP tool, record the blocker in your evidence and stop; do not call an MCP HTTP endpoint directly or read server source to reproduce its protocol.")
		return builder.String()
	}
	builder.WriteString("The runtime supplies these MCP tools to this step through the tool interface:\n")
	for _, entry := range supplied {
		if len(entry.AllowedTools) == 1 && entry.AllowedTools[0] == "*" {
			fmt.Fprintf(&builder, "- %s: all tools\n", entry.Server)
			continue
		}
		for _, tool := range entry.AllowedTools {
			fmt.Fprintf(&builder, "- %s.%s (runtime name mcp__%s__%s or %s_%s)\n", entry.Server, tool, entry.Server, tool, entry.Server, tool)
		}
	}
	builder.WriteString("\nCall these tools through the runtime tool interface. Do not use curl, shell HTTP/JSON-RPC calls, or server source inspection to reproduce their protocol. If a tool your task requires is not listed here, record that blocker in your evidence and stop.")
	return builder.String()
}

// declaredMCPServers returns the configured MCP server names from the private
// opencode config. It accepts the shape written by this runtime and the
// explicit --mcp-config file.
func declaredMCPServers(config map[string]any) []string {
	mcp, ok := config["mcp"].(map[string]any)
	if !ok {
		return nil
	}
	servers, ok := mcp["servers"].(map[string]any)
	if !ok || len(servers) == 0 {
		return nil
	}
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
