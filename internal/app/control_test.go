// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func controlFixture(t *testing.T) (*controlJournal, controlIdentity, string, *fakeGatewayControl) {
	t.Helper()
	root := t.TempDir()
	leaf := filepath.Join(root, "leaf")
	if err := os.MkdirAll(leaf, 0o700); err != nil {
		t.Fatal(err)
	}
	identity := controlIdentity{
		Issue: "owner/project#1", Run: "host/run", Host: "host", Step: "planned-1",
		Instance: "inst-1", Agent: "agent", Leaf: leaf,
		AuditPath: filepath.Join(root, "control-events.jsonl"),
	}
	journal := newControlJournal(identity, filepath.Join(root, "control.lock"))
	journal.now = func() time.Time { return time.Date(2026, 12, 27, 2, 0, 0, 0, time.UTC) }
	return journal, identity, root, nil
}

func readControlRows(t *testing.T, identity controlIdentity) ([]ControlEvent, []ControlEvent) {
	t.Helper()
	read := func(path string) []ControlEvent {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var rows []ControlEvent
		for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
			if line == "" {
				continue
			}
			var row ControlEvent
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatal(err)
			}
			rows = append(rows, row)
		}
		return rows
	}
	return read(filepath.Join(identity.Leaf, "@control")), read(identity.AuditPath)
}

func TestControlObserverTracksRequestedEffectiveResumeAndRunning(t *testing.T) {
	journal, identity, root, _ := controlFixture(t)
	if err := initializeControl(journal); err != nil {
		t.Fatal(err)
	}
	activeRequests := 0
	paused := true
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentStatusPath || r.Header.Get("Authorization") != "Bearer fixture-agent-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"activeRequests": activeRequests, "paused": paused, "alive": true})
	}))
	defer gateway.Close()
	pauseFile := filepath.Join(root, "pause")
	// The command marks the requested state in Sassaby; an active model request keeps it pending.
	if err := journal.withLock(func() error {
		return journal.emitLocked(ControlEvent{Event: controlEventPauseRequested, State: controlStatePauseRequested, PreviousState: controlStateRunning, Source: "command"})
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pauseFile, []byte("paused\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	activeRequests = 1
	if err := observeControlTick(context.Background(), journal, nil, pauseFile, gateway.URL, "fixture-agent-token"); err != nil {
		t.Fatal(err)
	}
	registry, _ := readControlRows(t, identity)
	if len(registry) != 2 || registry[1].State != controlStatePauseRequested {
		t.Fatalf("model-active rows = %+v", registry)
	}
	activeRequests = 0
	if err := observeControlTick(context.Background(), journal, nil, pauseFile, gateway.URL, "fixture-agent-token"); err != nil {
		t.Fatal(err)
	}
	registry, audit := readControlRows(t, identity)
	if len(registry) != 3 || registry[2].State != controlStatePauseEffective || registry[2].PreviousState != controlStatePauseRequested || registry[2].PendingOn != nil {
		t.Fatalf("effective rows = %+v", registry)
	}
	if len(audit) != 3 || audit[2].Event != controlEventPauseEffective {
		t.Fatalf("effective audit = %+v", audit)
	}
	// Resume command marks resume-requested; the observer records running once the gate is gone and Blesbok is unpaused.
	if err := journal.withLock(func() error {
		return journal.emitLocked(ControlEvent{Event: controlEventResumeRequested, State: controlStateResumeRequested, PreviousState: controlStatePauseEffective, Source: "command"})
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pauseFile); err != nil {
		t.Fatal(err)
	}
	paused = false
	if err := observeControlTick(context.Background(), journal, nil, pauseFile, gateway.URL, "fixture-agent-token"); err != nil {
		t.Fatal(err)
	}
	registry, audit = readControlRows(t, identity)
	if len(registry) != 5 || registry[3].State != controlStateResumeRequested || registry[4].State != controlStateRunning {
		t.Fatalf("resumed rows = %+v", registry)
	}
	if len(audit) != 5 || audit[4].Event != controlEventRunning || audit[4].PreviousState != controlStateResumeRequested {
		t.Fatalf("resumed audit = %+v", audit)
	}
}

func TestControlObserverWaitsForActiveToolThenHaltsOnRegistryFailure(t *testing.T) {
	journal, identity, root, _ := controlFixture(t)
	if err := initializeControl(journal); err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"activeRequests":0,"paused":true,"alive":true}`))
	}))
	defer gateway.Close()
	pauseFile := filepath.Join(root, "pause")
	if err := os.WriteFile(pauseFile, []byte("paused\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := journal.withLock(func() error {
		return journal.emitLocked(ControlEvent{Event: controlEventPauseRequested, State: controlStatePauseRequested, PreviousState: controlStateRunning, Source: "command"})
	}); err != nil {
		t.Fatal(err)
	}
	calls := &toolsLog{calls: map[string]*toolCall{"c1": {id: "c1", tool: "shell", startedAt: time.Now(), grownAt: time.Now(), startWritten: true}}}
	if err := observeControlTick(context.Background(), journal, calls, pauseFile, gateway.URL, "fixture-agent-token"); err != nil {
		t.Fatal(err)
	}
	registry, _ := readControlRows(t, identity)
	if len(registry) != 2 {
		t.Fatalf("an active tool produced a transition: %+v", registry)
	}
	// A registry failure is returned so the supervisor can halt the instance.
	calls.calls["c1"].ended = true
	journal.appendRegistry = func(controlIdentity, ControlEvent) error { return ErrOperation }
	if err := observeControlTick(context.Background(), journal, calls, pauseFile, gateway.URL, "fixture-agent-token"); err == nil {
		t.Fatal("a Sassaby append failure did not halt observation")
	}
}

func TestControlInitializationHaltsWhenSassabyIsUnavailable(t *testing.T) {
	root := t.TempDir()
	journal := newControlJournal(controlIdentity{
		Issue: "owner/project#1", Run: "host/run", Host: "host", Step: "planned-1",
		Instance: "inst-1", Agent: "agent", Leaf: filepath.Join(root, "missing"),
		AuditPath: filepath.Join(root, "control-events.jsonl"),
	}, filepath.Join(root, "control.lock"))
	if err := initializeControl(journal); err == nil {
		t.Fatal("initialization succeeded without a Sassaby leaf")
	}
}

func TestControlEventWriteLockSerialisesAcrossWriters(t *testing.T) {
	journal, identity, _, _ := controlFixture(t)
	var wg sync.WaitGroup
	for index := 0; index < 4; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = journal.withLock(func() error {
				return journal.emitLocked(ControlEvent{Event: controlEventPauseRequested, State: controlStatePauseRequested, PreviousState: controlStateRunning, Source: "test"})
			})
		}()
	}
	wg.Wait()
	registry, audit := readControlRows(t, identity)
	if len(registry) != 4 || len(audit) != 4 {
		t.Fatalf("concurrent writes = registry %d audit %d", len(registry), len(audit))
	}
}
