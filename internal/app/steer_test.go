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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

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
	command.Env = append(os.Environ(), "KLIP_OPENCODE_PASSWORD=fixture-password")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _, _ = command.Process.Wait() })
	return command.Process.Pid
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
