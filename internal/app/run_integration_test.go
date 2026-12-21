// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/configuration"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/internal/runstore"
	"github.com/ayode-institute/klipspringer/internal/testutil"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestRealOwnedRuntimeCapturesAndDrains(t *testing.T) {
	testRealOwnedRuntimeCapturesAndDrains(t, false, false, false)
}

func TestRealJSONConfigurationCapturesAndDrains(t *testing.T) {
	testRealOwnedRuntimeCapturesAndDrains(t, true, false, false)
}

func TestRealStorageV2CapturesAndDrains(t *testing.T) {
	testRealOwnedRuntimeCapturesAndDrains(t, false, true, false)
}

// The real launch must carry Hartebeest's question callback into OpenCode. The
// plugin tests prove the callback works when the environment is present; this
// test proves the runtime actually puts it there, rather than only in the
// Blesbok gateway or in a unit-test map.
func TestRealRuntimeReceivesLauncherEnvironment(t *testing.T) {
	testRealOwnedRuntimeCapturesAndDrains(t, false, false, true)
}

func testRealOwnedRuntimeCapturesAndDrains(t *testing.T, jsonLaunch, storageV2, launcherEnv bool) {
	binary, blesbok, native := os.Getenv("KLIP_BINARY"), os.Getenv("BLESBOK"), os.Getenv("OPENCODE")
	if binary == "" || blesbok == "" || native == "" {
		t.Skip("requires compiled Go supervisor and real dependencies")
	}
	mount, _ := testutil.Mount(t)
	root := t.TempDir()
	if e := os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	// Every run serves one issue. The leaf is the agent-log address, not a
	// test-only decoration: it is what makes @session and the legacy per-agent
	// collections exist.
	leaf := filepath.Join(mount, "fixture-project", "00", "00", "00", "02", "fixture-project-00000002")
	if e := os.MkdirAll(leaf, 0700); e != nil {
		t.Fatal(e)
	}
	var calls atomic.Int64
	var parameterSeen atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			fmt.Fprint(w, `{"data":[{"id":"fixture-model"}]}`)
			return
		}
		var body map[string]any
		if e := json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&body); e != nil {
			http.Error(w, "bad", 400)
			return
		}
		calls.Add(1)
		bodyWire, _ := json.Marshal(body)
		if bytes.Contains(bodyWire, []byte("configuration-parameter-fixture")) {
			parameterSeen.Store(true)
		}
		stateless := bytes.Contains(bodyWire, []byte("Stateless fixture note."))
		answer := "Fixture complete."
		if stateless {
			answer = "Stateless fixture response."
		}
		toolName := ""
		hasResult := false
		if rows, ok := body["tools"].([]any); ok {
			for _, v := range rows {
				m, _ := v.(map[string]any)
				f, _ := m["function"].(map[string]any)
				n, _ := f["name"].(string)
				if strings.Contains(n, "shell") {
					toolName = n
				}
			}
		}
		if rows, ok := body["messages"].([]any); ok {
			for _, v := range rows {
				m, _ := v.(map[string]any)
				if m["role"] == "tool" {
					hasResult = true
				}
			}
		}
		delta := map[string]any{"role": "assistant", "content": answer}
		finish := "stop"
		if toolName != "" && !hasResult {
			args, _ := json.Marshal(map[string]any{"command": "head -c 200000 /dev/zero | tr '\\000' x; printf 'fixture-stdout\\n'; printf 'fixture-stderr\\n' >&2", "description": "deterministic fixture shell"})
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call_fixture", "type": "function", "function": map[string]any{"name": toolName, "arguments": string(args)}}}}
			finish = "tool_calls"
		}
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			for _, frame := range []any{map[string]any{"id": "fixture", "object": "chat.completion.chunk", "created": 1, "model": "fixture-model", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}}}, map[string]any{"id": "fixture", "object": "chat.completion.chunk", "created": 1, "model": "fixture-model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}}} {
				b, _ := json.Marshal(frame)
				fmt.Fprintf(w, "data: %s\n\n", b)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		} else {
			w.Header().Set("Content-Type", "application/json")
			reply := "Fixture title"
			if stateless {
				reply = answer
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "fixture", "object": "chat.completion", "created": 1, "model": "fixture-model", "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": reply}, "finish_reason": "stop"}}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}})
		}
	}))
	defer provider.Close()
	write := func(name string, v any) {
		t.Helper()
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(root, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("agents.json", map[string]any{"providers": map[string]any{"fixture": map[string]any{"api": "chat-completions", "base_url": provider.URL + "/v1", "api_key_env": "FIXTURE_API_KEY", "models": map[string]any{"default": map[string]any{"id": "fixture-model", "context_window_tokens": 262144}}}}, "agents": map[string]any{"assistant": map[string]any{"selection": "preferred", "choices": []any{map[string]any{"provider": "fixture", "model": "default"}}}}})
	role := []byte("Use the shell tool once, then finish. Synthetic secret: unit-secret-2468.\n")
	sum := sha256.Sum256(role)
	if e := os.WriteFile(filepath.Join(root, "role.md"), role, 0600); e != nil {
		t.Fatal(e)
	}
	write("manifest.json", map[string]any{"version": 1, "role": "assistant", "sources": []any{map[string]any{"id": "project", "root": "."}}, "entrypoints": []string{"role"}, "order": []string{"role"}, "references": []any{}, "files": []any{map[string]any{"id": "role", "source": "project", "path": "role.md", "sha256": hex.EncodeToString(sum[:])}}})
	if e := os.WriteFile(filepath.Join(root, "prompt.txt"), []byte("Use the shell tool to print fixture output and finish."), 0600); e != nil {
		t.Fatal(e)
	}
	readyPath := filepath.Join(root, "ready.json")
	state := filepath.Join(root, "state")
	storageRoot := filepath.Join(root, "eland")
	log, e := os.Create(filepath.Join(root, "runner.log"))
	if e != nil {
		t.Fatal(e)
	}
	defer log.Close()
	runArgs := []string{binary, "run", "--config", filepath.Join(root, "agents.json"), "--instructions", filepath.Join(root, "manifest.json"), "--state-root", state, "--sassaby-root", mount, "--cwd", root, "--blesbok", blesbok, "--opencode", native, "--offline-test", "--live-links", "--registry-leaf", leaf, "--issue-ref", "ayode-institute/fixture-project#2", "--step", "fixture-step-3", "--ready-file", readyPath, "--prompt-file", filepath.Join(root, "prompt.txt"), "--duration", "0"}
	if storageV2 {
		runArgs = append(runArgs, "--storage-root", storageRoot)
	}
	cmd := exec.Command(runArgs[0], runArgs[1:]...)
	if os.Getenv("KLIP_TEST_REVIEW_BINDING") == "1" {
		cmd.Args = append(cmd.Args, "--review-id", "review-native", "--review-segment-id", "segment-native")
	}
	if jsonLaunch {
		options := map[string]any{"config": filepath.Join(root, "agents.json"), "instructions": filepath.Join(root, "manifest.json"), "state-root": state, "sassaby-root": mount, "cwd": root, "blesbok": blesbok, "opencode": native, "offline-test": true, "live-links": true, "registry-leaf": leaf, "issue-ref": "ayode-institute/fixture-project#2", "step": "fixture-step-3", "ready-file": readyPath, "prompt-file": filepath.Join(root, "prompt.txt"), "duration": 0}
		if storageV2 {
			options["storage-root"] = storageRoot
		}
		if os.Getenv("KLIP_TEST_REVIEW_BINDING") == "1" {
			options["review-id"], options["review-segment-id"] = "review-native", "segment-native"
		}
		write("run.json", map[string]any{"version": 1, "options": options, "parameters": map[string]any{"task": "configuration-parameter-fixture", "note": "unit-secret-2468", "maxTokens": 2468}})
		cmd.Args = []string{binary, "run", "--run-config", filepath.Join(root, "run.json")}
	}
	cmd.Env = append(os.Environ(), "FIXTURE_API_KEY=unit-secret-2468", "KLIP_OPENCODE_PASSWORD=fixture-password-2468", "QWEN_CODE_MAX_OUTPUT_TOKENS=2468")
	launcherFacts := map[string]string{}
	if launcherEnv {
		launcherFacts = map[string]string{
			"KLIP_HARTEBEEST_SOCKET":   filepath.Join(root, "question.sock"),
			"KLIP_HARTEBEEST_TOKEN":    "fixture-callback-token",
			"KLIP_QUESTION_TIMEOUT_MS": "330000",
		}
		for name, value := range launcherFacts {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.Stdout = log
	cmd.Stderr = log
	startTime := time.Now()
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	var peakRSS atomic.Int64
	sampleStop := make(chan struct{})
	sampleDone := make(chan struct{})
	go func() {
		defer close(sampleDone)
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-sampleStop:
				return
			case <-tick.C:
				raw, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", cmd.Process.Pid))
				for _, line := range strings.Split(string(raw), "\n") {
					if strings.HasPrefix(line, "VmRSS:") {
						fields := strings.Fields(line)
						if len(fields) > 1 {
							n, _ := strconv.ParseInt(fields[1], 10, 64)
							if n > peakRSS.Load() {
								peakRSS.Store(n)
							}
						}
					}
				}
			}
		}
	}()
	defer func() { close(sampleStop); <-sampleDone }()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finished := false
	t.Cleanup(func() {
		if !finished {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(60 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		}
	})
	fail := func(message string, e error) {
		t.Helper()
		b, _ := os.ReadFile(filepath.Join(root, "runner.log"))
		_ = filepath.WalkDir(filepath.Join(state, "raw"), func(path string, d os.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() && strings.HasSuffix(path, ".jsonl") {
				raw, _ := os.ReadFile(path)
				if len(raw) > 32000 {
					raw = raw[len(raw)-32000:]
				}
				t.Logf("retained %s: %s", path, raw)
			}
			return nil
		})
		t.Fatalf("%s: %v\n%s", message, e, b)
	}
	var ready map[string]any
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		b, e := os.ReadFile(readyPath)
		if e == nil && json.Unmarshal(b, &ready) == nil {
			break
		}
		select {
		case e := <-done:
			finished = true
			fail("runtime exited before readiness", e)
		default:
		}
		time.Sleep(100 * time.Millisecond)
	}
	if ready == nil {
		fail("readiness absent", nil)
	}
	if launcherEnv {
		opencode, ok := ready["opencode"].(map[string]any)
		if !ok {
			fail("OpenCode identity absent from readiness", nil)
		}
		pid, ok := opencode["pid"].(float64)
		if !ok || pid <= 0 {
			fail("OpenCode pid absent from readiness", nil)
		}
		environment, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", int(pid)))
		if err != nil {
			fail("OpenCode environment unavailable", err)
		}
		for name, want := range launcherFacts {
			if !strings.Contains(string(environment), name+"="+want) {
				t.Fatalf("OpenCode did not receive %s", name)
			}
		}
	}
	refWire, err := json.Marshal(ready["configuration"])
	var ref configuration.Reference
	if err != nil || json.Unmarshal(refWire, &ref) != nil || ref.Version != 1 {
		fail("configuration reference absent", err)
	}
	accepted, err := configuration.Read(t.Context(), ref)
	if err != nil {
		fail("configuration unavailable while runtime active", err)
	}
	write("configuration-reference.json", ref)
	readCmd := exec.Command(binary, "read-configuration", "--reference", filepath.Join(root, "configuration-reference.json"))
	readBack, err := readCmd.Output()
	if err != nil || !json.Valid(readBack) || bytes.Contains(readBack, []byte("unit-secret-2468")) {
		fail("configuration CLI read failed or leaked a secret", err)
	}
	if jsonLaunch {
		parameters := accepted["parameters"].(map[string]any)
		if parameters["task"] != "configuration-parameter-fixture" || parameters["note"] != "[REDACTED]" || parameters["maxTokens"] != json.Number("2468") {
			fail("accepted parameters changed", nil)
		}
	}
	startupSeconds := time.Since(startTime).Seconds()
	readyWire, _ := json.Marshal(ready)
	for _, secret := range []string{"unit-secret-2468", "fixture-password-2468"} {
		if bytes.Contains(readyWire, []byte(secret)) {
			t.Fatal("readiness leaked credentials")
		}
	}
	// Wait for actual provider/tool completion, then exercise the direct shell API.
	deadline = time.Now().Add(30 * time.Second)
	for calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if calls.Load() < 2 {
		fail("provider/tool continuation missing", nil)
	}
	if jsonLaunch && !parameterSeen.Load() {
		fail("accepted parameters absent from model input", nil)
	}
	// Exercise the same auxiliary and permission-denial surfaces as Python.
	apiCtx, apiCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer apiCancel()
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:fixture-password-2468"))
	base := ready["url"].(string)
	model := strings.SplitN(ready["model"].(string), "/", 2)
	callAPI := func(path string, body any) any {
		t.Helper()
		value, err := api(apiCtx, base, path, auth, body)
		if err != nil {
			fail("auxiliary API "+path, err)
		}
		return value
	}
	denied := callAPI("/api/session", map[string]any{"title": "denial fixture", "agent": "assistant", "model": map[string]any{"providerID": model[0], "id": model[1]}, "location": map[string]any{"directory": root}, "permissions": []any{map[string]any{"action": "*", "resource": "*", "effect": "allow"}, map[string]any{"action": "shell", "resource": "*", "effect": "deny"}}}).(map[string]any)["data"].(map[string]any)["id"].(string)
	callAPI("/api/session/"+denied+"/prompt", map[string]any{"text": "Use the shell tool once."})
	sid := ready["sessionID"].(string)
	callAPI("/api/session/"+sid+"/generate", map[string]any{"prompt": "Return a short fixture note."})
	callAPI("/api/session/"+sid+"/compact", map[string]any{})
	statelessResult := callAPI("/api/experimental/generate/text", map[string]any{"prompt": "Stateless fixture note.", "model": map[string]any{"providerID": model[0], "id": model[1]}})
	if statelessResult.(map[string]any)["data"].(map[string]any)["text"] != "Stateless fixture response." {
		t.Fatal("stateless model response missing")
	}
	request, _ := http.NewRequest("POST", ready["url"].(string)+"/api/session/"+ready["sessionID"].(string)+"/shell", strings.NewReader(`{"command":"printf 'direct-shell-output\\n'"}`))
	request.SetBasicAuth("opencode", "fixture-password-2468")
	request.Header.Set("Content-Type", "application/json")
	response, e := (&http.Client{Timeout: 20 * time.Second}).Do(request)
	if e != nil {
		fail("direct shell", e)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		fail("direct shell status", fmt.Errorf("%d", response.StatusCode))
	}
	time.Sleep(2 * time.Second)
	stopTime := time.Now()
	_ = cmd.Process.Signal(syscall.SIGINT)
	select {
	case e = <-done:
		finished = true
		if e != nil {
			fail("runtime drain", e)
		}
	case <-time.After(90 * time.Second):
		fail("runtime failed to drain", nil)
	}
	shutdownSeconds := time.Since(stopTime).Seconds()
	t.Logf("performance startupToReadySeconds=%.6f sigintToExitSeconds=%.6f supervisorPeakRSSKiB=%d samplingMilliseconds=50", startupSeconds, shutdownSeconds, peakRSS.Load())
	run, e := runstore.OpenPath(ready["runDir"].(string), redact.NewRedactor(nil))
	if e != nil {
		t.Fatal(e)
	}
	defer run.Close()
	history, e := run.Store.History()
	if e != nil {
		t.Fatal(e)
	}
	kinds := map[string]bool{}
	for _, row := range history {
		kinds[row.Kind] = true
	}
	for _, kind := range []string{"tool.execute.before", "tool.execute.after", "model.http.response", "session.context", "shell.output", "run.completed", "attachment", "session.generate", "session.compaction", "blesbok.event"} {
		if !kinds[kind] {
			t.Errorf("missing %s; kinds=%v", kind, kinds)
		}
	}
	if storageV2 {
		layout, err := storageLayoutFor(cli.Args{"storage_root": storageRoot, "registry_leaf": leaf}, leaf)
		if err != nil {
			t.Fatal(err)
		}
		supervision, err := os.ReadFile(filepath.Join(layout.StateDir, "supervision.json"))
		if err != nil {
			t.Fatalf("storage v2 supervision snapshot missing: %v", err)
		}
		if !strings.Contains(string(supervision), `"step":"fixture-step-3"`) || !strings.Contains(string(supervision), `"instance"`) || !strings.Contains(string(supervision), `"alive":false`) {
			t.Fatalf("supervision snapshot lost the closing identity: %s", supervision)
		}
		telemetry, err := os.ReadFile(filepath.Join(layout.LogDirFor(run.ID), "tools.jsonl"))
		if err != nil {
			t.Fatalf("storage v2 tool telemetry missing: %v", err)
		}
		if !strings.Contains(string(telemetry), `"callId":"call_fixture"`) || !strings.Contains(string(telemetry), `"phase":"start"`) || !strings.Contains(string(telemetry), `"phase":"end"`) {
			t.Fatalf("tool telemetry lost the fixture call: %s", telemetry)
		}
	}
	if err := filepath.WalkDir(mount, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "registry-v2" {
			t.Errorf("registry-v2 written under the Sassaby mount: %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	denialObserved := false
	for _, row := range history {
		if row.Kind != "session.context" {
			continue
		}
		value, err := run.Store.Read(row.Sequence)
		if err != nil {
			t.Fatal(err)
		}
		context := value.(map[string]any)
		if context["sessionID"] != denied {
			continue
		}
		tools, ok := context["tools"].(map[string]any)
		if !ok {
			t.Fatal("denied session tools missing")
		}
		if _, found := tools["shell"]; found {
			t.Fatal("denied shell exposed in effective context")
		}
		denialObserved = true
	}
	if !denialObserved {
		t.Fatal("denied session context not captured")
	}
	// The issue leaf is the per-agent address: the run is only complete if the
	// session row exists and the failed end state of the supervised process was
	// recorded. Storage-v2 runs keep Klipspringer's own records local, so their
	// @tools/@supervision collections must not exist.
	expectations := map[string][]string{
		"@session": {"\"kind\":\"ready\"", "\"kind\":\"bound\"", "\"step\":\"fixture-step-3\"", "\"issue\":\"ayode-institute/fixture-project#2\"", "\"sessionId\":\"ses_", "\"provider\":\"fixture\"", "\"collections\":[\"provider\",\"liveness\",\"session\",\"summary\"]", "\"liveLink\":true", "\"readyFile\":\""},
	}
	if !storageV2 {
		expectations["@liveness"] = []string{"\"step\":\"fixture-step-3\"", "\"instance\"", "\"issue\":\"ayode-institute/fixture-project#2\"", "\"sessionId\":\"ses_", "\"message\":{", "\"partsByType\":", "\"provider\":\"fixture\""}
		expectations["@summary"] = []string{"\"turns\":", "\"modelCalls\":"}
		expectations["@provider"] = []string{"\"attempt\":", "\"provider\":\"fixture\""}
		expectations["@tools"] = []string{"\"callId\":\"call_fixture\"", "\"phase\":\"start\"", "\"phase\":\"end\"", "\"issue\":\"ayode-institute/fixture-project#2\""}
		expectations["@supervision"] = []string{"\"step\":\"fixture-step-3\"", "\"alive\":false", "\"issue\":\"ayode-institute/fixture-project#2\""}
	}
	for collection, markers := range expectations {
		body, e := os.ReadFile(filepath.Join(leaf, collection))
		if e != nil {
			t.Fatalf("%s was not published: %v", collection, e)
		}
		for _, marker := range markers {
			if !strings.Contains(string(body), marker) {
				t.Fatalf("%s is missing %s:\n%s", collection, marker, body)
			}
		}
	}
	if storageV2 {
		for _, collection := range []string{"@tools", "@supervision"} {
			if _, e := os.Stat(filepath.Join(leaf, collection)); !os.IsNotExist(e) {
				t.Fatalf("storage v2 wrote %s into the Sassaby leaf: %v", collection, e)
			}
		}
	}
	// liveLink belongs to the session row; the liveness schema does not carry it.
	if !storageV2 {
		livenessBody, e := os.ReadFile(filepath.Join(leaf, "@liveness"))
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(string(livenessBody), `"liveLink"`) {
			t.Fatal("@liveness still carries liveLink, which is a session fact")
		}
	}
	verifyStatelessGateway(t, ready["blesbokRunDir"].(string))
	if os.Getenv("KLIP_TEST_REVIEW_BINDING") == "1" {
		verifyNativeReviewCorrelation(t, run.Store, ready["blesbokRunDir"].(string))
	}
	if e = run.Store.Replay(); e != nil {
		t.Fatal(e)
	}
	if e = run.Store.Replay(); e != nil {
		t.Fatal(e)
	}
	e = filepath.WalkDir(filepath.Join(state, "raw"), func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if bytes.Contains(b, []byte("unit-secret-2468")) {
			return fmt.Errorf("secret in %s", path)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	matches, _ := filepath.Glob(filepath.Join(mount, "live", "*", "*-assistant"))
	if len(matches) != 0 {
		t.Fatal("live alias retained", matches)
	}
	localLive, _ := filepath.Glob(filepath.Join(state, "live", "*", "*-assistant"))
	if len(localLive) != 0 {
		t.Fatal("local live alias retained", localLive)
	}
	t.Logf("real OpenCode/Blesbok/Go capture passed: provider calls=%d, journal events=%d", calls.Load(), len(history))
}
