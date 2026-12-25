// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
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
	Server       string
	AllowedTools []string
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

// openCodeCoreAction is the action name OpenCode 2.4.2's core MCP tool plugin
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
// installed 2.4.2 core <server>_<tool> action are emitted so the same
// restriction is visible to the documented parser and enforced at runtime.
func buildRolePermissions(cfg map[string]any, role string, base []permissionRule, declaredServers []string) ([]permissionRule, error) {
	entries, err := roleMCPAllowlist(cfg, role)
	if err != nil {
		return nil, err
	}
	rules := append([]permissionRule(nil), base...)
	rules = append(rules, permissionRule{Action: "mcp__*", Resource: "*", Effect: "deny"})
	allowedServers := map[string]bool{}
	for _, entry := range entries {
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
