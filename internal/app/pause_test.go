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

type fakeGatewayControl struct {
	mu       sync.Mutex
	requests []string
	auth     []string
	refuse   bool
}

func (f *fakeGatewayControl) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		refuse := f.refuse
		f.mu.Unlock()
		if refuse {
			http.Error(w, "refused", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func pauseInstance(t *testing.T) int {
	t.Helper()
	command := exec.Command("sleep", "30")
	command.Env = append(os.Environ(),
		"KLIP_AGENT_TOKEN=fixture-agent-token",
		"KLIP_COLLECTOR_TOKEN=fixture-collector-token",
		"KLIP_OPENCODE_PASSWORD=fixture-password")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _, _ = command.Process.Wait() })
	pid := command.Process.Pid
	deadline := time.Now().Add(2 * time.Second)
	for {
		body, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		if err == nil && strings.Contains(string(body), "KLIP_AGENT_TOKEN=fixture-agent-token") {
			return pid
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d never published KLIP_AGENT_TOKEN", pid)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func pauseReadyFile(t *testing.T, gatewayURL, collectorURL, pauseFile string, pid int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ready.json")
	document := map[string]any{
		"url": "http://127.0.0.1:1", "sessionID": "ses_1", "pid": pid,
		"collectorURL": collectorURL, "pauseFile": pauseFile,
		"gateway": map[string]any{"url": gatewayURL, "pid": pid},
	}
	body, _ := json.Marshal(document)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runPauseCommand(t *testing.T, fn func(context.Context, cli.Args) error, args cli.Args) (error, string) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	commandErr := fn(context.Background(), args)
	os.Stdout = original
	writer.Close()
	output, _ := io.ReadAll(reader)
	return commandErr, string(output)
}

func TestPauseAndResumeControlTheGatewayAndGateFile(t *testing.T) {
	gateway := &fakeGatewayControl{}
	gatewayServer := httptest.NewServer(gateway.handler())
	defer gatewayServer.Close()
	collector := &fakeCollector{}
	collectorServer := httptest.NewServer(collector.handler())
	defer collectorServer.Close()
	pid := pauseInstance(t)
	dir, err := os.MkdirTemp("/tmp/opencode", "klipspringer-pause-")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	pauseFile := filepath.Join(dir, "pause")
	ready := pauseReadyFile(t, gatewayServer.URL, collectorServer.URL, pauseFile, pid)

	if err, out := runPauseCommand(t, Pause, cli.Args{"ready_file": ready}); err != nil {
		t.Fatalf("pause refused: %v %s", err, out)
	} else if !strings.Contains(out, `"paused":true`) {
		t.Fatalf("pause output = %q", out)
	}
	if _, err := os.Stat(pauseFile); err != nil {
		t.Fatalf("pause gate was not written: %v", err)
	}
	if len(gateway.requests) != 1 || gateway.requests[0] != "POST /v1/agent/pause" ||
		gateway.auth[0] != "Bearer fixture-agent-token" {
		t.Fatalf("gateway requests = %v auth = %v", gateway.requests, gateway.auth)
	}
	if len(collector.kinds) != 1 || collector.kinds[0] != "pause.issued" {
		t.Fatalf("collector kinds = %v", collector.kinds)
	}

	if err, out := runPauseCommand(t, Resume, cli.Args{"ready_file": ready}); err != nil {
		t.Fatalf("resume refused: %v %s", err, out)
	} else if !strings.Contains(out, `"paused":false`) {
		t.Fatalf("resume output = %q", out)
	}
	if _, err := os.Lstat(pauseFile); !os.IsNotExist(err) {
		t.Fatalf("resume gate still exists: %v", err)
	}
	if len(gateway.requests) != 2 || gateway.requests[1] != "POST /v1/agent/resume" {
		t.Fatalf("gateway requests = %v", gateway.requests)
	}
	if len(collector.kinds) != 2 || collector.kinds[1] != "resume.issued" {
		t.Fatalf("collector kinds = %v", collector.kinds)
	}
	// Repeating either command is idempotent.
	if err, _ := runPauseCommand(t, Resume, cli.Args{"ready_file": ready}); err != nil {
		t.Fatalf("repeated resume refused: %v", err)
	}
}

func TestPauseRefusalDoesNotPublishTheGate(t *testing.T) {
	gateway := &fakeGatewayControl{refuse: true}
	gatewayServer := httptest.NewServer(gateway.handler())
	defer gatewayServer.Close()
	collector := &fakeCollector{}
	collectorServer := httptest.NewServer(collector.handler())
	defer collectorServer.Close()
	pid := pauseInstance(t)
	pauseFile := filepath.Join(t.TempDir(), "pause")
	ready := pauseReadyFile(t, gatewayServer.URL, collectorServer.URL, pauseFile, pid)

	err, _ := runPauseCommand(t, Pause, cli.Args{"ready_file": ready})
	if !errors.Is(err, ErrOperation) {
		t.Fatalf("pause refusal = %v, want ErrOperation", err)
	}
	if _, statErr := os.Lstat(pauseFile); !os.IsNotExist(statErr) {
		t.Fatalf("a refused pause published the gate: %v", statErr)
	}
	if len(collector.kinds) != 1 || collector.kinds[0] != "pause.refused" {
		t.Fatalf("collector kinds = %v", collector.kinds)
	}
}

func TestPauseCommandParsing(t *testing.T) {
	for _, command := range []string{"pause", "resume"} {
		parsed, err := cli.Parse([]string{command, "--ready-file", "/tmp/ready.json"}, "/")
		if err != nil || parsed.String("command") != command || parsed.String("ready_file") != "/tmp/ready.json" {
			t.Fatalf("%s parsed = %+v err=%v", command, parsed, err)
		}
	}
}

func TestActiveElapsedExcludesPauses(t *testing.T) {
	started := time.Unix(1000, 0)
	if got := activeElapsed(started.Add(10*time.Second), started, time.Time{}, 0); got != 10*time.Second {
		t.Fatalf("unpaused elapsed = %s, want 10s", got)
	}
	pausedSince := started.Add(10 * time.Second)
	if got := activeElapsed(started.Add(70*time.Second), started, pausedSince, 0); got != 10*time.Second {
		t.Fatalf("actively paused elapsed = %s, want 10s", got)
	}
	resumedAt := started.Add(70 * time.Second)
	if got := activeElapsed(resumedAt.Add(5*time.Second), started, time.Time{}, resumedAt.Sub(pausedSince)); got != 15*time.Second {
		t.Fatalf("post-resume elapsed = %s, want 15s", got)
	}
}
