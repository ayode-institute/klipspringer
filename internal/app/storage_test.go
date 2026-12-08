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
	"strings"
	"testing"
	"time"

	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/owned"
)

func TestStorageLayoutDerivesIssueStateAndTelemetryPaths(t *testing.T) {
	root := t.TempDir()
	leaf := filepath.Join(t.TempDir(), "fixture-project", "00", "00", "00", "02", "fixture-project-00000002")
	layout, err := storageLayoutFor(cli.Args{"storage_root": root, "registry_leaf": leaf}, leaf)
	if err != nil {
		t.Fatal(err)
	}
	issueDir := filepath.Join(root, "fixture-project", "2")
	if !layout.Enabled || layout.Root != root || layout.IssueDir != issueDir || layout.StateDir != filepath.Join(issueDir, "state") {
		t.Fatalf("derived layout = %+v", layout)
	}
	if got := layout.LogDirFor("klip-run-1"); got != filepath.Join(issueDir, "logs", "klip-run-1", "telemetry") {
		t.Fatalf("derived log dir = %q", got)
	}
}

func TestStorageLayoutUsesExplicitDirectories(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	logs := filepath.Join(root, "logs")
	layout, err := storageLayoutFor(cli.Args{"storage_root": root, "state_dir": state, "log_dir": logs}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !layout.Enabled || layout.StateDir != state || layout.LogDirFor("klip-run-1") != logs {
		t.Fatalf("explicit layout = %+v", layout)
	}
}

func TestStorageLayoutFlagsRequireARootAndAGoodLeaf(t *testing.T) {
	if layout, err := storageLayoutFor(cli.Args{}, ""); err != nil || layout.Enabled {
		t.Fatalf("no flags must keep legacy behavior: %+v %v", layout, err)
	}
	if _, err := storageLayoutFor(cli.Args{"state_dir": "/tmp/state"}, ""); err == nil {
		t.Fatal("state-dir without storage-root accepted")
	}
	if _, err := storageLayoutFor(cli.Args{"storage_root": "/tmp/eland"}, "/tmp/registry/not-an-issue"); err == nil {
		t.Fatal("leaf without issue address accepted")
	}
}

// The storage-v2 flags must keep both writers out of the Sassaby leaf. This test
// supplies a fake registry leaf and asserts the only outputs are the local
// supervision snapshot and the append-only telemetry file, with no registry-v2.
func TestStorageV2WritesLocalStateAndTelemetryOnly(t *testing.T) {
	root := t.TempDir()
	registry := t.TempDir()
	leaf := filepath.Join(registry, "fixture-project", "00", "00", "00", "02", "fixture-project-00000002")
	if err := os.MkdirAll(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	layout, err := storageLayoutFor(cli.Args{"storage_root": root, "registry_leaf": leaf}, leaf)
	if err != nil {
		t.Fatal(err)
	}
	if err := owned.EnsurePrivate(layout.StateDir); err != nil {
		t.Fatal(err)
	}
	logDir := layout.LogDirFor("klip-run-1")
	if err := owned.EnsurePrivate(logDir); err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	if err := os.Chmod(runDir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := journal.Create(runDir, "storage-v2-run", "reviewer", "fixture-host", redact.NewRedactor(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tools := newToolsLogFile(filepath.Join(logDir, "tools.jsonl"), filepath.Join(layout.StateDir, "liveness.json"), store, toolsIdentity{
		Issue: "ayode-institute/fixture-project#2", Agent: "reviewer", Step: "step-1",
		Instance: "instance-1", Run: "host/20261208/run", Host: "host",
	}, time.Second)
	if tools == nil {
		t.Fatal("local tools log did not start")
	}
	sink := tools.Wrap(store)
	if _, err = sink.Emit("tool.execute.before", map[string]any{"id": "call_1", "tool": "shell", "input": map[string]any{"command": "true"}}, "before-1"); err != nil {
		t.Fatal(err)
	}
	if _, err = sink.Emit("tool.execute.after", map[string]any{"id": "call_1", "tool": "shell", "status": "completed", "result": map[string]any{"output": "ok"}}, "after-1"); err != nil {
		t.Fatal(err)
	}
	if tools.Failures() != 0 {
		t.Fatalf("telemetry lost %d rows", tools.Failures())
	}

	previous := supervisionEvery
	supervisionEvery = 10 * time.Millisecond
	t.Cleanup(func() { supervisionEvery = previous })
	ctx, cancel := context.WithCancel(context.Background())
	stop := startSuperviseState(ctx, layout.StateDir, t.TempDir(), superviseIdentity{
		Issue: "ayode-institute/fixture-project#2", Run: "host/20261208/run", Host: "host",
		Agent: "reviewer", Step: "step-1", Instance: "instance-1",
	}, func() int { return os.Getpid() })
	waitUntil(t, func() bool {
		_, err := os.Stat(filepath.Join(layout.StateDir, "supervision.json"))
		return err == nil
	})
	cancel()
	stop()

	state, err := os.ReadFile(filepath.Join(layout.StateDir, "supervision.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record supervisionRecord
	decoder := json.NewDecoder(strings.NewReader(string(state)))
	decoder.UseNumber()
	if err := decoder.Decode(&record); err != nil {
		t.Fatalf("supervision.json is not one JSON object: %v\n%s", err, state)
	}
	if record.Step != "step-1" || record.Instance != "instance-1" || !record.Alive {
		t.Fatalf("supervision.json lost identity: %+v", record)
	}
	if strings.Count(strings.TrimSpace(string(state)), "\n") != 0 {
		t.Fatalf("supervision.json is not a single object: %s", state)
	}
	telemetry, err := os.ReadFile(filepath.Join(logDir, "tools.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(telemetry), `"callId":"call_1"`) || !strings.Contains(string(telemetry), `"phase":"start"`) || !strings.Contains(string(telemetry), `"phase":"end"`) {
		t.Fatalf("telemetry rows missing:\n%s", telemetry)
	}
	for _, legacy := range []string{"@tools", "@supervision"} {
		if _, err := os.Stat(filepath.Join(leaf, legacy)); !os.IsNotExist(err) {
			t.Fatalf("storage v2 wrote %s into the Sassaby leaf: %v", legacy, err)
		}
	}
	if err := filepath.WalkDir(registry, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "registry-v2" {
			t.Errorf("registry-v2 written under %s", path)
		}
		if !d.IsDir() {
			t.Errorf("a registry file was written under %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
