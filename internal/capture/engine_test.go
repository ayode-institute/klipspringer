// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package capture

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/ayode-institute/klipspringer/internal/artifact"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/journal"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type publication struct {
	mu           sync.Mutex
	failSequence int64
	rows         map[int64]string
}

func (p *publication) Publish(r journal.Projection) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.Event.Sequence == p.failSequence {
		return journal.ErrProjection
	}
	if p.rows == nil {
		p.rows = map[int64]string{}
	}
	if old, ok := p.rows[r.Event.Sequence]; ok && old != r.Reference.SHA256 {
		return journal.ErrConflict
	}
	p.rows[r.Event.Sequence] = r.Reference.SHA256
	return nil
}
func fixture(t *testing.T, base string) (*Engine, *journal.Store, *publication, *artifact.Grants, string) {
	t.Helper()
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	root := t.TempDir()
	_ = os.Chmod(root, 0700)
	g, e := artifact.Open([]string{root}, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { g.Close() })
	p := &publication{}
	s, e := journal.Create(dir, "run-1", "reviewer", "host-1", redact.NewRedactor([]string{"fixture-secret"}), p)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	engine, e := New(context.Background(), s, g, base, "password")
	if e != nil {
		t.Fatal(e)
	}
	return engine, s, p, g, dir
}
func TestReconciliationRestoresHistoryAndShellCursor(t *testing.T) {
	var mu sync.Mutex
	outputStarts := []int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var v any
		switch r.URL.Path {
		case "/api/session":
			v = map[string]any{"data": []any{map[string]any{"id": "session-1"}}}
		case "/api/shell":
			v = map[string]any{"data": []any{map[string]any{"id": "shell-1"}}}
		case "/api/shell/shell-1/output":
			start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
			mu.Lock()
			outputStarts = append(outputStarts, start)
			mu.Unlock()
			end := start + 3
			if end > 6 {
				end = 6
			}
			v = map[string]any{"data": map[string]any{"cursor": end, "size": 6, "output": strings.Repeat("x", end-start)}}
		default:
			v = map[string]any{"body": "fixture-secret", "integer": json.Number("9007199254740993"), "shellID": "shell-1"}
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	defer server.Close()
	e, s, p, g, dir := fixture(t, server.URL)
	if err := e.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	snapshot := e.SnapshotBytes("/api/session/session-1/context")
	if strings.Contains(string(snapshot), "fixture-secret") || !strings.Contains(string(snapshot), "9007199254740993") {
		t.Fatal("snapshot redaction or number corrupted")
	}
	_ = s.Close()
	again, err := journal.Open(dir, redact.NewRedactor([]string{"fixture-secret"}), p)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	resumed, err := New(context.Background(), again, g, server.URL, "password")
	if err != nil {
		t.Fatal(err)
	}
	if resumed.cursors["shell-1"] != 6 {
		t.Fatal("shell cursor lost", resumed.cursors)
	}
	if err = resumed.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(outputStarts) != 3 || outputStarts[0] != 0 || outputStarts[1] != 3 || outputStarts[2] != 6 {
		t.Fatal("output replayed or skipped", outputStarts)
	}
}
func TestSessionCursorCycleRefused(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next := "a"
		if r.URL.Query().Get("cursor") == "a" {
			next = "b"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}, "cursor": map[string]any{"next": next}})
	}))
	defer server.Close()
	e, _, _, _, _ := fixture(t, server.URL)
	if err := e.Reconcile(context.Background()); !errors.Is(err, ErrHistory) {
		t.Fatal("cursor cycle accepted", err)
	}
}
func TestShellCursorRegressionAndStallRefused(t *testing.T) {
	for _, end := range []int{0, -1, 5} {
		t.Run(strconv.Itoa(end), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var v any
				switch r.URL.Path {
				case "/api/session":
					v = map[string]any{"data": []any{}}
				case "/api/shell":
					v = map[string]any{"data": []any{map[string]any{"id": "sh"}}}
				case "/api/shell/sh":
					v = map[string]any{}
				default:
					v = map[string]any{"data": map[string]any{"cursor": end, "size": 3, "output": "x"}}
				}
				_ = json.NewEncoder(w).Encode(v)
			}))
			defer server.Close()
			e, _, _, _, _ := fixture(t, server.URL)
			if err := e.Reconcile(context.Background()); !errors.Is(err, ErrHistory) {
				t.Fatal("bad shell cursor accepted", err)
			}
		})
	}
}
func TestAttachmentRetryRepairsBeforeSuccess(t *testing.T) {
	file := filepath.Join(t.TempDir(), "output")
	if err := os.WriteFile(file, []byte("retained fixture-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	g, err := artifact.Open(nil, []string{file})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	e, s, p, _, _ := fixture(t, "http://127.0.0.1:1")
	e.grants = g
	p.failSequence = 2
	data := map[string]any{"outputPath": file}
	if _, err = e.Emit("tool.result", data, "tool-1"); !errors.Is(err, journal.ErrProjection) {
		t.Fatal("attachment failure acknowledged", err)
	}
	p.failSequence = 0
	if _, err = e.Emit("tool.result", data, "tool-1"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.History()
	if err != nil || len(rows) != 2 || len(p.rows) != 2 {
		t.Fatal("retry duplicated evidence", rows, err)
	}
	if rows[1].Kind != "attachment" {
		t.Fatal("attachment missing")
	}
	// An adjacent file is not granted by the exact-file grant.
	adjacent := filepath.Join(filepath.Dir(file), "neighbor")
	_ = os.WriteFile(adjacent, []byte("outside"), 0600)
	if _, err = e.Emit("tool.result", map[string]any{"path": adjacent}, "tool-2"); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.History()
	if rows[len(rows)-1].Kind != "attachment.unavailable" {
		t.Fatal("exact grant broadened")
	}
}
func TestConcurrentHooksAndSnapshots(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
	}))
	defer server.Close()
	e, s, _, _, _ := fixture(t, server.URL)
	var wg sync.WaitGroup
	for n := 0; n < 20; n++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if _, err := e.Emit("hook", map[string]any{"message": "safe"}, "hook-"+strconv.Itoa(n)); err != nil {
				t.Error(err)
			}
		}(n)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := e.Reconcile(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	rows, err := s.History()
	if err != nil || len(rows) != 22 {
		t.Fatal("lost concurrent evidence", len(rows), err)
	}
}

func TestSlowPollingDoesNotBlockDurableHook(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/session" {
			once.Do(func() { close(entered) })
			<-release
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
	}))
	defer server.Close()
	e, _, _, _, _ := fixture(t, server.URL)
	reconciled := make(chan error, 1)
	go func() { reconciled <- e.Reconcile(context.Background()) }()
	<-entered
	done := make(chan error, 1)
	go func() { _, err := e.Emit("hook", map[string]any{"value": "durable"}, "hook-1"); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(time.Second):
		t.Error("slow API request blocked hook acknowledgement")
	}
	close(release)
	if err := <-reconciled; err != nil {
		t.Fatal(err)
	}
}

type countingGrant struct {
	real  *artifact.Grants
	calls int
}

func (g *countingGrant) Read(ctx context.Context, path string, limit int64) ([]byte, error) {
	g.calls++
	return g.real.Read(ctx, path, limit)
}
func TestContextHistoryReadsAttachmentOncePerEvent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(file, []byte(strings.Repeat("x", 3371165)), 0600); err != nil {
		t.Fatal(err)
	}
	grants, err := artifact.Open(nil, []string{file})
	if err != nil {
		t.Fatal(err)
	}
	defer grants.Close()
	e, s, _, _, _ := fixture(t, "http://127.0.0.1:1")
	count := &countingGrant{real: grants}
	e.grants = count
	messages := []any{}
	for n := 0; n < 28; n++ {
		messages = append(messages, map[string]any{"tool": map[string]any{"filePath": file}})
	}
	history := map[string]any{"messages": messages}
	if _, err = e.Emit("session.context", history, "context-1"); err != nil {
		t.Fatal(err)
	}
	if count.calls != 1 {
		t.Fatal("attachment repeatedly read", count.calls)
	}
	if err = os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = e.Emit("session.context", history, "context-2"); err != nil {
		t.Fatal(err)
	}
	if count.calls != 2 {
		t.Fatal("new event did not re-read once", count.calls)
	}
	rows, err := s.History()
	if err != nil {
		t.Fatal(err)
	}
	attachments := 0
	for _, r := range rows {
		if r.Kind == "attachment" {
			attachments++
			v, err := s.Read(r.Sequence)
			if err != nil {
				t.Fatal(err)
			}
			wire, _ := json.Marshal(v.(map[string]any)["payload"])
			var p journal.Payload
			if err = json.Unmarshal(wire, &p); err != nil {
				t.Fatal(err)
			}
			b, err := s.ReadPayload(p)
			if err != nil {
				t.Fatal(err)
			}
			if attachments == 2 && string(b) != "changed" {
				t.Fatal("changed attachment not retained")
			}
		}
	}
	if attachments != 2 {
		t.Fatal("attachment versions missing", attachments)
	}
	if err = s.Replay(); err != nil {
		t.Fatal(err)
	}
}
