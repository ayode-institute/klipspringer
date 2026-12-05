// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute
package app

import (
	"bytes"
	"encoding/json"
	"github.com/ayode-institute/klipspringer/internal/record"
	"github.com/ayode-institute/klipspringer/journal"
	"os"
	"path/filepath"
	"testing"
)

func verifyNativeReviewCorrelation(t *testing.T, store *journal.Store, gateway string) {
	t.Helper()
	history, err := store.History()
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]record.Correlation{}
	joins := map[string]string{}
	failed := map[string]bool{}
	for _, event := range history {
		if event.Kind != "model.http.request" && event.Kind != "model.http.response" && event.Kind != "model.gateway.request" && event.Kind != "model.gateway.response" && event.Kind != "model.gateway.error" {
			continue
		}
		value, err := store.Read(event.Sequence)
		if err != nil {
			t.Fatal(err)
		}
		row := value.(map[string]any)
		t.Logf("native join observation kind=%s caller=%v gateway=%v", event.Kind, row["callID"], row["blesbokRequestID"])
		wire, err := json.Marshal(row["correlation"])
		if err != nil {
			t.Fatal(err)
		}
		c, err := record.DecodeCorrelation(wire)
		if err != nil {
			t.Fatalf("native correlation: %v: %s", err, wire)
		}
		call, ok := row["callID"].(string)
		if !ok || c.CallerRequestID != call || c.ReviewID != "review-native" || c.SegmentID != "segment-native" {
			t.Fatalf("native correlation mismatch: %v", c)
		}
		if event.Kind == "model.http.request" || event.Kind == "model.gateway.request" {
			if previous, ok := calls[call]; ok && previous != c {
				t.Fatal("same caller ID changed correlation")
			}
			calls[call] = c
		} else if event.Kind == "model.gateway.error" {
			if calls[call] != c {
				t.Fatal("gateway error lost caller correlation")
			}
			failed[call] = true
		} else {
			req, ok := row["blesbokRequestID"].(string)
			if !ok || req == "" {
				t.Fatal("native response has no Blesbok join")
			}
			if calls[call] != c {
				t.Fatal("native request/response mismatch")
			}
			joins[req] = call
		}
	}
	if len(joins) < 3 {
		t.Fatalf("incomplete native joins: calls=%d responses=%d", len(calls), len(joins))
	}
	paths, err := filepath.Glob(filepath.Join(gateway, "journal", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	observed := map[string]map[string]bool{}
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range bytes.Split(b, []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			var event struct {
				Collection string
				Data       struct {
					RequestID   string `json:"req_id"`
					RequestIDGo string `json:"RequestID"`
					Kind        string
					Outcome     string
					Category    string
					Parent      json.RawMessage `json:"parent_context"`
					Correlation json.RawMessage
				}
			}
			if err = json.Unmarshal(line, &event); err != nil {
				t.Fatal(err)
			}
			if len(event.Data.Correlation) == 0 {
				continue
			}
			if event.Data.RequestID == "" {
				event.Data.RequestID = event.Data.RequestIDGo
			}
			c, err := record.DecodeCorrelation(event.Data.Correlation)
			if err != nil || c != calls[c.CallerRequestID] {
				t.Fatalf("Blesbok correlation has no matching native request: collection=%s id=%s correlation=%s error=%v", event.Collection, event.Data.RequestID, event.Data.Correlation, err)
			}
			call, ok := joins[event.Data.RequestID]
			if ok && call != c.CallerRequestID {
				t.Fatal("gateway/caller join conflict")
			}
			if !ok {
				// Cancellation may prevent response headers from reaching the proxy.
				// Require both the durable caller relation and its captured failure.
				if !failed[c.CallerRequestID] {
					t.Fatalf("request %s has neither gateway response nor captured failure", c.CallerRequestID)
				}
				joins[event.Data.RequestID] = c.CallerRequestID
			}
			kind := event.Data.Kind
			if event.Data.Outcome != "" || (event.Collection == "errors" && event.Data.Category != "") {
				kind = "terminal"
				if len(event.Data.Parent) > 0 || event.Collection == "providers" {
					kind = "attempt"
				}
			}
			if observed[event.Data.RequestID] == nil {
				observed[event.Data.RequestID] = map[string]bool{}
			}
			observed[event.Data.RequestID][kind] = true
		}
	}
	for id := range joins {
		for _, kind := range []string{"correlated", "attempt", "terminal"} {
			if !observed[id][kind] {
				t.Errorf("native call %s missing Blesbok %s record", id, kind)
			}
		}
	}
	t.Logf("verified %d native model requests through Blesbok call/attempt correlation", len(joins))
}

// Read the operator-facing mounted collections after raw reopening and replay.
// Raw journal evidence alone does not prove the registry kept the relationship.
func verifyProjectedNativeCorrelation(t *testing.T, store *journal.Store, projection string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(projection, "registry-v2", "*", "@events"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("projected collections absent: %v", err)
	}
	projected := map[int64]record.Correlation{}
	original := map[string][]byte{}
	for _, path := range paths {
		wire, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		original[path] = wire
		lines := bytes.Split(bytes.TrimSpace(wire), []byte("\n"))
		if len(lines) < 2 {
			t.Fatal("registry collection has no data")
		}
		for _, line := range lines[:len(lines)-1] {
			row, err := record.Decode(line)
			if err != nil || row.CaptureEvent == nil {
				t.Fatalf("invalid capture projection: %v", err)
			}
			event := row.CaptureEvent
			if event.Correlation.Mode == "review" {
				projected[row.Sequence] = event.Correlation
			}
		}
	}
	history, err := store.History()
	if err != nil {
		t.Fatal(err)
	}
	wanted := 0
	for _, event := range history {
		switch event.Kind {
		case "model.http.request", "model.http.response", "model.gateway.request", "model.gateway.response", "model.gateway.error":
		default:
			continue
		}
		body, err := store.Read(event.Sequence)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(body.(map[string]any)["correlation"])
		if err != nil {
			t.Fatal(err)
		}
		c, err := record.DecodeCorrelation(wire)
		if err != nil || c.Mode != "review" || projected[event.Sequence] != c {
			t.Fatalf("registry/raw correlation differs at %d: %v", event.Sequence, err)
		}
		wanted++
	}
	if wanted == 0 || wanted != len(projected) {
		t.Fatalf("projection coverage: expected=%d actual=%d", wanted, len(projected))
	}
	if err = store.Replay(); err != nil {
		t.Fatal(err)
	}
	for path, before := range original {
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("replay changed projected identities: %s: %v", path, err)
		}
	}
	t.Logf("verified %d shared correlation records through mounted Sassaby and idempotent replay", wanted)
}
