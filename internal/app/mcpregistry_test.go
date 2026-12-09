// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The leaf snapshot selects ready development servers only: a production
// entry, a down entry and an unready transport are never offered to an agent.
func TestRegistryServersSelectsReadyDevelopmentEntries(t *testing.T) {
	leaf := t.TempDir()
	now := time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)
	row := map[string]any{
		"version": 1, "owner": "host/1", "updatedAt": now.Add(-time.Minute).Format(time.RFC3339Nano),
		"servers": []any{
			map[string]any{"name": "ops-console", "url": "http://127.0.0.1:18087/mcp", "transport": "http", "silo": "development", "health": "ready"},
			map[string]any{"name": "infra-blue", "url": "http://127.0.0.1:18083/mcp", "transport": "http", "silo": "development", "partition": "blue", "health": "ready"},
			map[string]any{"name": "production", "url": "http://127.0.0.1:19999/mcp", "transport": "http", "silo": "production", "health": "ready"},
			map[string]any{"name": "dead", "url": "http://127.0.0.1:18000/mcp", "transport": "http", "silo": "development", "health": "down"},
			map[string]any{"name": "stdio", "url": "http://127.0.0.1:18001/mcp", "transport": "stdio", "silo": "development", "health": "ready"},
		},
	}
	data, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	// The mount appends a _metadata trailer; the reader must skip it.
	body := append(data, []byte("\n{\"_metadata\":{\"fileVersion\":\"x\"}}\n")...)
	if err = os.WriteFile(filepath.Join(leaf, "@mcp"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	servers, err := registryServers(leaf, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 2 {
		t.Fatalf("servers = %v, want ops-console and infra-blue", servers)
	}
	if _, ok := servers["ops-console"]; !ok {
		t.Fatalf("ops-console missing: %v", servers)
	}
	if _, ok := servers["infra-blue"]; !ok {
		t.Fatalf("infra-blue missing: %v", servers)
	}
}

// A snapshot older than the freshness bound is not used: its owner may have
// stopped and its ports may now belong to another Eland.
func TestRegistryServersRefuseAStaleSnapshot(t *testing.T) {
	leaf := t.TempDir()
	now := time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)
	data, _ := json.Marshal(map[string]any{
		"version": 1, "updatedAt": now.Add(-10 * time.Minute).Format(time.RFC3339Nano),
		"servers": []any{map[string]any{"name": "ops-console", "url": "http://127.0.0.1:18087/mcp", "health": "ready"}},
	})
	if err := os.WriteFile(filepath.Join(leaf, "@mcp"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := registryServers(leaf, now); err == nil {
		t.Fatal("a stale snapshot was accepted")
	}
}
