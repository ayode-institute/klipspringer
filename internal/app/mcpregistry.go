// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// mcpRegistryMaxAge bounds how old a leaf's `@mcp` snapshot may be. Eland
// refreshes it on its scan interval; a snapshot older than this means the
// owner stopped and its servers may be gone.
const mcpRegistryMaxAge = 5 * time.Minute

// mcpRegistry is the `@mcp` snapshot Eland publishes to an issue leaf.
type mcpRegistry struct {
	Version   int    `json:"version"`
	Owner     string `json:"owner,omitempty"`
	UpdatedAt string `json:"updatedAt"`
	Servers   []struct {
		Name      string `json:"name"`
		URL       string `json:"url"`
		Transport string `json:"transport"`
		Silo      string `json:"silo,omitempty"`
		Partition string `json:"partition,omitempty"`
		Health    string `json:"health"`
	} `json:"servers"`
}

// registryServers reads the leaf's `@mcp` snapshot and returns the opencode
// `mcp.servers` entries an agent session may use. Only ready development
// servers from a fresh snapshot are selected: a stale or down entry is worse
// than no entry, and production is never offered to an agent.
func registryServers(leaf string, now time.Time) (map[string]any, error) {
	file, err := os.Open(filepath.Join(leaf, "@mcp"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var registry mcpRegistry
	found := false
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var candidate mcpRegistry
		if json.Unmarshal(line, &candidate) != nil {
			continue
		}
		// The Sassaby trailer is a `_metadata` object; only a row with servers
		// is the registry.
		if candidate.Version == 0 && len(candidate.Servers) == 0 {
			continue
		}
		registry = candidate
		found = true
		break
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%s carries no MCP registry row", leaf)
	}
	updated, err := time.Parse(time.RFC3339Nano, registry.UpdatedAt)
	if err != nil || now.Sub(updated) > mcpRegistryMaxAge || updated.After(now.Add(time.Minute)) {
		return nil, fmt.Errorf("%s MCP registry is stale", leaf)
	}
	servers := map[string]any{}
	for _, server := range registry.Servers {
		if server.Health != "ready" || server.URL == "" {
			continue
		}
		if server.Silo != "" && server.Silo != "development" {
			continue
		}
		transport := server.Transport
		if transport == "" {
			transport = "http"
		}
		if transport != "http" {
			continue
		}
		servers[server.Name] = map[string]any{"type": "remote", "url": server.URL}
	}
	return servers, nil
}

// registryServerNames lists the selected servers in stable order, for the
// launch log.
func registryServerNames(servers map[string]any) []string {
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
