// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ayode-institute/klipspringer/internal/cli"
)

// fakeSession records the exact bodies a steer sends. The delivery mode is the
// whole contract: a prompt without it waits for the current work to finish,
// which is the behaviour a steer exists to avoid.
type fakeSession struct {
	mu       sync.Mutex
	requests []string
	body     string
}

func (f *fakeSession) handler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		payload, _ := io.ReadAll(request.Body)
		f.mu.Lock()
		f.requests = append(f.requests, request.Method+" "+request.URL.Path+"?"+request.URL.RawQuery)
		if request.URL.Path == "/api/session/ses_1/prompt" {
			f.body = string(payload)
		}
		f.mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(request.URL.Path, "/interrupt") {
			_, _ = writer.Write([]byte(`{"interrupted":true}`))
			return
		}
		_, _ = writer.Write([]byte(`{"data":{"id":"msg_steer","sessionID":"ses_1","type":"user"}}`))
	})
}

// instance starts a process that carries the session password, which is where a
// steer reads it from: never from the ready file, which outlives the instance.
func instance(t *testing.T) int {
	t.Helper()
	command := exec.Command("sleep", "30")
	command.Env = append(os.Environ(), "KLIP_OPENCODE_PASSWORD=fixture-password", "KLIP_COLLECTOR_TOKEN=fixture-collector-token")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _, _ = command.Process.Wait() })
	// /proc/<pid>/environ is populated by exec, which can land after Start
	// returns. Wait for the fixture password rather than racing the kernel.
	pid := command.Process.Pid
	deadline := time.Now().Add(2 * time.Second)
	for {
		body, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		if err == nil && strings.Contains(string(body), "KLIP_OPENCODE_PASSWORD=fixture-password") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d never published KLIP_OPENCODE_PASSWORD", pid)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return pid
}

func readyFileWithCollector(t *testing.T, url, collectorURL string, pid int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ready.json")
	document := map[string]any{"url": url, "collectorURL": collectorURL, "sessionID": "ses_1", "pid": pid}
	body, _ := json.Marshal(document)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readyFile(t *testing.T, url string, pid int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ready.json")
	document := map[string]any{"url": url, "sessionID": "ses_1", "pid": pid}
	body, _ := json.Marshal(document)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runSteer(t *testing.T, args cli.Args) (error, string) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	steerErr := Steer(context.Background(), args)
	os.Stdout = original
	writer.Close()
	output, _ := io.ReadAll(reader)
	return steerErr, string(output)
}

func TestSteerPostsASteerDelivery(t *testing.T) {
	session := &fakeSession{}
	server := httptest.NewServer(session.handler())
	defer server.Close()

	steerErr, output := runSteer(t, cli.Args{
		"ready_file": readyFile(t, server.URL, instance(t)),
		"text":       "write the plan now",
	})
	if steerErr != nil {
		t.Fatalf("steer refused: %v", steerErr)
	}
	if len(session.requests) != 1 || session.requests[0] != "POST /api/session/ses_1/prompt?" {
		t.Fatalf("requests: %v", session.requests)
	}
	if !strings.Contains(session.body, `"delivery":"steer"`) {
		t.Fatalf("the prompt body does not carry the steer delivery: %s", session.body)
	}
	if !strings.Contains(output, "msg_steer") {
		t.Fatalf("the inbox item was not reported: %s", output)
	}
}

// The item must be posted before the interrupt: interrupting first resumes with
// an empty queue, which looks exactly like success.
func TestSteerInterruptsAfterPosting(t *testing.T) {
	session := &fakeSession{}
	server := httptest.NewServer(session.handler())
	defer server.Close()

	steerErr, _ := runSteer(t, cli.Args{
		"ready_file": readyFile(t, server.URL, instance(t)),
		"text":       "write the plan now",
		"interrupt":  true,
	})
	if steerErr != nil {
		t.Fatalf("steer refused: %v", steerErr)
	}
	if len(session.requests) != 2 {
		t.Fatalf("requests: %v", session.requests)
	}
	if !strings.HasPrefix(session.requests[0], "POST /api/session/ses_1/prompt") {
		t.Fatalf("the prompt was not posted first: %v", session.requests)
	}
	if session.requests[1] != "POST /api/session/ses_1/interrupt?resume=true" {
		t.Fatalf("the interrupt did not ask to resume: %v", session.requests)
	}
}

func TestSteerRefusesAReadyFileWithoutAnInstance(t *testing.T) {
	session := &fakeSession{}
	server := httptest.NewServer(session.handler())
	defer server.Close()

	steerErr, _ := runSteer(t, cli.Args{
		"ready_file": readyFile(t, server.URL, 999999999),
		"text":       "write the plan now",
	})
	if !errors.Is(steerErr, ErrOperation) {
		t.Fatalf("a dead instance was accepted: %v", steerErr)
	}
	if len(session.requests) != 0 {
		t.Fatalf("a dead instance still received requests: %v", session.requests)
	}
}

func TestSteerRefusesEmptyText(t *testing.T) {
	steerErr, _ := runSteer(t, cli.Args{"ready_file": "unused", "text": "   "})
	if !errors.Is(steerErr, ErrOperation) {
		t.Fatalf("empty text was accepted: %v", steerErr)
	}
}

func TestInboxIDsReadsPendingItems(t *testing.T) {
	value := map[string]any{"data": []any{
		map[string]any{"id": "msg_1", "type": "user", "delivery": "steer"},
		map[string]any{"id": "msg_2", "type": "user", "delivery": "queue"},
		map[string]any{"type": "user"},
	}}
	if got := inboxIDs(value); len(got) != 2 || got[0] != "msg_1" || got[1] != "msg_2" {
		t.Fatalf("inbox ids: %v", got)
	}
	if got := inboxIDs(map[string]any{}); got != nil {
		t.Fatalf("an empty inbox produced ids: %v", got)
	}
}

// fakeCollector records what a steer reports to the run's own capture. The record
// is what makes an out-of-band intervention visible: without it, "delivered" and
// "never issued" are the same absence.
type fakeCollector struct {
	mu     sync.Mutex
	kinds  []string
	bodies []string
	auth   []string
}

func (f *fakeCollector) handler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		payload, _ := io.ReadAll(request.Body)
		var envelope struct {
			Kind string `json:"kind"`
		}
		_ = json.Unmarshal(payload, &envelope)
		f.mu.Lock()
		f.kinds = append(f.kinds, envelope.Kind)
		f.bodies = append(f.bodies, string(payload))
		f.auth = append(f.auth, request.Header.Get("Authorization"))
		f.mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusAccepted)
		_, _ = writer.Write([]byte(`{"run":"run-fixture","sequence":1}`))
	})
}

func TestSteerRecordsTheIssuedIntervention(t *testing.T) {
	session := &fakeSession{}
	server := httptest.NewServer(session.handler())
	defer server.Close()
	collector := &fakeCollector{}
	collectorServer := httptest.NewServer(collector.handler())
	defer collectorServer.Close()

	steerErr, output := runSteer(t, cli.Args{
		"ready_file": readyFileWithCollector(t, server.URL, collectorServer.URL, instance(t)),
		"text":       "write the plan now",
	})
	if steerErr != nil {
		t.Fatalf("steer refused: %v %s", steerErr, output)
	}
	if len(collector.kinds) != 1 || collector.kinds[0] != "steer.issued" {
		t.Fatalf("kinds = %v", collector.kinds)
	}
	body := collector.bodies[0]
	for _, want := range []string{`"inboxID":"msg_steer"`, `"textDigest":`, `"excerpt":"write the plan now"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("the record does not carry %s: %s", want, body)
		}
	}
	if collector.auth[0] != "Bearer fixture-collector-token" {
		t.Fatalf("the record did not carry the collector token: %q", collector.auth[0])
	}
}

// A refused steer is recorded too, with the reason: an attempt that leaves nothing
// behind is indistinguishable from one never made.
func TestSteerRecordsARefusal(t *testing.T) {
	refusing := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "session refused", http.StatusInternalServerError)
	}))
	defer refusing.Close()
	collector := &fakeCollector{}
	collectorServer := httptest.NewServer(collector.handler())
	defer collectorServer.Close()

	steerErr, _ := runSteer(t, cli.Args{
		"ready_file": readyFileWithCollector(t, refusing.URL, collectorServer.URL, instance(t)),
		"text":       "write the plan now",
	})
	if steerErr == nil {
		t.Fatal("a refused steer reported success")
	}
	if len(collector.kinds) != 1 || collector.kinds[0] != "steer.refused" {
		t.Fatalf("kinds = %v", collector.kinds)
	}
	for _, want := range []string{`"outcome":"refused"`, `"reason":`} {
		if !strings.Contains(collector.bodies[0], want) {
			t.Fatalf("the refusal record does not carry %s: %s", want, collector.bodies[0])
		}
	}
}
