// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/record"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/internal/runstore"
	"github.com/ayode-institute/klipspringer/internal/testutil"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func waitReady(t *testing.T, path string) map[string]any {
	t.Helper()
	until := time.Now().Add(10 * time.Second)
	for time.Now().Before(until) {
		b, e := os.ReadFile(path)
		if e == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				return m
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("readiness missing", path)
	return nil
}
func stopChild(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	_ = cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal("child failed", e)
		}
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("child did not drain")
	}
}
func hook(base, id, path string) (int, error) {
	b, _ := json.Marshal(map[string]any{"version": 1, "event_id": id, "kind": "tool.result", "data": map[string]any{"outputPath": path, "text": "fixture-secret"}})
	req, _ := http.NewRequest("POST", base+"/events", strings.NewReader(string(b)))
	req.Header.Set("Authorization", "Bearer fixture-collector")
	c := &http.Client{Timeout: 2 * time.Second}
	r, e := c.Do(req)
	if e != nil {
		return 0, e
	}
	defer r.Body.Close()
	_, _ = io.Copy(io.Discard, r.Body)
	return r.StatusCode, nil
}
func rejectMalformedHooks(t *testing.T, endpoint string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	body := `{"version":99,"event_id":"rejected-fixture","kind":"rejected.fixture","data":{}}`
	for i := 0; i < 6; i++ {
		request, err := http.NewRequest("POST", endpoint+"/events", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer fixture-collector")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_, readErr := io.Copy(io.Discard, response.Body)
		closeErr := response.Body.Close()
		if readErr != nil || closeErr != nil || response.StatusCode != http.StatusBadRequest {
			t.Fatalf("malformed hook: status=%d read=%v close=%v", response.StatusCode, readErr, closeErr)
		}
	}
}
func TestCompiledCaptureAndCollectPreserveExternalRuntime(t *testing.T) {
	captureExternalRuntimeFixture(t, false)
}
func TestCompiledCaptureBindsNativeRequests(t *testing.T) {
	captureExternalRuntimeFixture(t, true)
}
func captureExternalRuntimeFixture(t *testing.T, bound bool) {
	binary := os.Getenv("KLIP_BINARY")
	if !filepath.IsAbs(binary) {
		t.Skip("requires compiled Go CLI")
	}
	mount, _ := testutil.Mount(t)
	root := t.TempDir()
	_ = os.Chmod(root, 0700)
	state := filepath.Join(root, "state")
	target := t.TempDir()
	input, _ := instructionFixture(t)
	prepared := filepath.Join(root, "prepared.json")
	a := cli.Args{"instruction_snapshot": input, "target_directory": target, "role": "reviewer", "state_root": state, "sassaby_root": mount, "ready_file": prepared}
	if e := Prepare(context.Background(), a); e != nil {
		t.Fatal(e)
	}
	instance := waitReady(t, prepared)
	gatewayDir := filepath.Join(state, "raw", "gateway-fixture")
	_ = os.Mkdir(gatewayDir, 0700)
	gateway := filepath.Join(root, "gateway.json")
	observed := make(chan record.Correlation, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-gateway" {
			http.Error(w, "denied", 401)
			return
		}
		c, err := record.DecodeCorrelation([]byte(r.Header.Get("X-Klipspringer-Correlation")))
		if err != nil {
			http.Error(w, "correlation", 400)
			return
		}
		observed <- c
		w.Header().Set("X-Modelrouter-Request-Id", "gateway-call")
		fmt.Fprint(w, `{"choices":[]}`)
	}))
	defer upstream.Close()
	b, _ := json.Marshal(map[string]any{"trace_dir": gatewayDir, "url": upstream.URL})
	_ = os.WriteFile(gateway, b, 0600)
	var calls atomic.Int64
	native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "opencode" || password != "fixture-native" {
			http.Error(w, "denied", 403)
			return
		}
		calls.Add(1)
		if r.URL.Path == "/api/event" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"fixture\"}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		v := map[string]any{"data": []any{}}
		if r.URL.Path == "/api/info" {
			v = map[string]any{"version": "2.4.2", "pid": os.Getpid()}
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	defer native.Close()
	nativeReady := filepath.Join(root, "native-ready.json")
	b, _ = json.Marshal(map[string]any{"url": native.URL, "pid": os.Getpid()})
	_ = os.WriteFile(nativeReady, b, 0600)
	leaf := filepath.Join(mount, "reviewer", "00", "00", "00", "01", "reviewer-00000001")
	if e := os.MkdirAll(leaf, 0700); e != nil {
		t.Fatal(e)
	}
	sessionRow, _ := json.Marshal(map[string]any{"v": 1, "ts": time.Now().UTC().Format(time.RFC3339Nano), "kind": "ready", "agent": "reviewer", "step": "fixture-step", "instance": "capture-instance", "issue": "ayode-institute/klipspringer#2"})
	if e := os.WriteFile(filepath.Join(leaf, "@session"), append(sessionRow, '\n'), 0600); e != nil {
		t.Fatal(e)
	}
	captureReady := filepath.Join(root, "capture-ready.json")
	runtimeRoot := filepath.Join(root, "runtime")
	_ = os.Mkdir(runtimeRoot, 0700)
	attachment := filepath.Join(target, "output.log")
	_ = os.WriteFile(attachment, []byte(strings.Repeat("retained line\n", 5000)+"fixture-secret"), 0600)
	env := []string{"PATH=/no-interpreters", "HOME=" + root, "KLIP_COLLECTOR_TOKEN=fixture-collector", "KLIP_OPENCODE_PASSWORD=fixture-native", "TEST_API_KEY=fixture-secret"}
	log, e := os.Create(filepath.Join(root, "capture.log"))
	if e != nil {
		t.Fatal(e)
	}
	defer log.Close()
	cmd := exec.Command(binary, "capture", "--state-root", state, "--sassaby-root", mount, "--role", "reviewer", "--gateway-ready-file", gateway, "--ready-file", captureReady, "--opencode-ready-file", nativeReady, "--parent-pid", strconv.Itoa(os.Getpid()), "--instruction-snapshot", instance["instructionManifest"].(string), "--capture-root", target, "--runtime-directory", runtimeRoot, "--registry-leaf", leaf, "--step", "fixture-step")
	if bound {
		cmd.Args = append(cmd.Args, "--review-id", "review-fixture", "--review-segment-id", "segment-fixture")
		env = append(env, "MODELROUTER_AUTH_TOKEN=fixture-gateway")
	}
	cmd.Env = env
	cmd.Stdout = log
	cmd.Stderr = log
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	ready := waitReady(t, captureReady)
	endpoint := ready["collectorURL"].(string)
	if bound {
		if ready["reviewID"] != "review-fixture" || ready["reviewSegmentID"] != "segment-fixture" {
			t.Fatal("bound readiness missing", ready)
		}
		proxy, ok := ready["gatewayURL"].(string)
		if !ok || proxy == upstream.URL {
			t.Fatal("owned forwarding endpoint absent")
		}
		req, _ := http.NewRequest("POST", proxy+"/v1/chat/completions", strings.NewReader(`{"model":"fixture"}`))
		req.Header.Set("Authorization", "Bearer fixture-gateway")
		client := &http.Client{Timeout: 3 * time.Second}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatal("forwarding status", response.StatusCode)
		}
		select {
		case c := <-observed:
			if c.ReviewID != "review-fixture" || c.SegmentID != "segment-fixture" || c.CallerRequestID == "" {
				t.Fatal("incorrect forwarding binding", c)
			}
		case <-time.After(time.Second):
			t.Fatal("no upstream observation")
		}
	}
	rejectMalformedHooks(t, endpoint)
	if status, e := hook(endpoint, "tool-1", attachment); e != nil || status != 202 {
		t.Fatal("durable hook", status, e)
	}
	until := time.Now().Add(5 * time.Second)
	for calls.Load() < 4 && time.Now().Before(until) {
		time.Sleep(20 * time.Millisecond)
	}
	if calls.Load() < 4 {
		t.Fatal("native capture did not attach")
	}
	stopChild(t, cmd)
	supervision, e := os.ReadFile(filepath.Join(leaf, "@supervision"))
	if e != nil || !strings.Contains(string(supervision), `"instance":"capture-instance"`) || !strings.Contains(string(supervision), `"step":"fixture-step"`) || !strings.Contains(string(supervision), `"issue":"ayode-institute/klipspringer#2"`) {
		t.Fatalf("the capture did not publish @supervision: %v %s", e, supervision)
	}
	// The HTTP runtime belongs to this test, not the capture child; it remains alive.
	if _, e := url.Parse(native.URL); e != nil {
		t.Fatal(e)
	}
	plugin, _ := url.Parse(ready["pluginURL"].(string))
	if _, e = os.Stat(plugin.Path); e != nil {
		t.Fatal("surviving native runtime lost embedded asset", e)
	}
	runDir := ready["runDir"].(string)
	run, e := runstore.OpenPath(runDir, mount, redact.NewRedactor(nil))
	if e != nil {
		t.Fatal(e)
	}
	rows, e := run.Store.History()
	if e != nil {
		t.Fatal(e)
	}
	kinds := map[string]bool{}
	for _, row := range rows {
		if row.Kind == "rejected.fixture" {
			t.Fatal("capture persisted a rejected envelope")
		}
		kinds[row.Kind] = true
	}
	for _, kind := range []string{"attachment", "runtime.attached", "capture.stopped", "capture.resources.retained"} {
		if !kinds[kind] {
			t.Fatal("missing capture event", kind)
		}
	}
	_ = run.Close()
	parsed, _ := url.Parse(endpoint)
	port := parsed.Port()
	log2, e := os.Create(filepath.Join(root, "collect.log"))
	if e != nil {
		t.Fatal(e)
	}
	defer log2.Close()
	restart := exec.Command(binary, "collect", "--run-dir", runDir, "--sassaby-root", mount, "--opencode-url", native.URL, "--port", port, "--capture-root", target, "--registry-leaf", leaf, "--step", "fixture-step")
	restart.Env = env
	restart.Stdout = log2
	restart.Stderr = log2
	if e = restart.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = restart.Process.Kill() })
	accepted := false
	until = time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		status, e := hook(endpoint, "tool-1", attachment)
		if e == nil && status == 202 {
			accepted = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !accepted {
		t.Fatal("retained hook not accepted after collect restart")
	}
	rejectMalformedHooks(t, endpoint)
	if status, err := hook(endpoint, "valid-after-refusal", attachment); err != nil || status != 202 {
		t.Fatalf("collect poisoned after malformed hook: status=%d error=%v", status, err)
	}
	stopChild(t, restart)
	run, e = runstore.OpenPath(runDir, mount, redact.NewRedactor(nil))
	if e != nil {
		t.Fatal(e)
	}
	rows, e = run.Store.History()
	closeErr := run.Close()
	if e != nil || closeErr != nil {
		t.Fatalf("collect history: read=%v close=%v", e, closeErr)
	}
	for _, row := range rows {
		if row.Kind == "rejected.fixture" {
			t.Fatal("collect persisted a rejected envelope")
		}
	}
	req, _ := http.NewRequest("GET", native.URL+"/api/info", nil)
	req.SetBasicAuth("opencode", "fixture-native")
	response, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal("capture terminated external server", e)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal("external server changed")
	}
}

func TestCaptureRefusesIncompleteReviewBindingAndClearsReady(t *testing.T) {
	for _, pair := range [][2]string{{"review", ""}, {"", "segment"}, {"bad/id", "segment"}} {
		t.Run(pair[0]+":"+pair[1], func(t *testing.T) {
			root := t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			ready := filepath.Join(root, "ready.json")
			if err := os.WriteFile(ready, []byte(`{"old":true}`), 0600); err != nil {
				t.Fatal(err)
			}
			err := Capture(context.Background(), cli.Args{"ready_file": ready, "review_id": pair[0], "review_segment_id": pair[1]})
			if err != ErrOperation {
				t.Fatalf("binding error: %v", err)
			}
			if _, err := os.Lstat(ready); !os.IsNotExist(err) {
				t.Fatal("stale readiness survived rejection", err)
			}
		})
	}
}
