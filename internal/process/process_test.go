// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package process

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/journal"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompiledGuardianCapturesSplitSecretsAndBinaryOutput(t *testing.T) {
	binary := os.Getenv("KLIP_BINARY")
	if !filepath.IsAbs(binary) {
		t.Skip("compiled Go guardian required")
	}
	root := t.TempDir()
	_ = os.Chmod(root, 0700)
	s, e := journal.Create(root, "run-1", "reviewer", "host-1", redact.NewRedactor([]string{"fixture-secret"}), nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	script := "printf 'fixture-'; sleep 0.05; printf 'secret\\n'; printf '\\377\\000retained\\n'"
	p, e := Start(binary, "fixture", []string{"/bin/sh", "-c", script}, []string{"PATH=/bin"}, root, s)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Stop(context.Background())
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("guardian did not exit")
	}
	if e = p.Stop(context.Background()); e != nil {
		t.Fatal(e)
	}
	rows, e := s.History()
	if e != nil {
		t.Fatal(e)
	}
	foundBinary := false
	foundRedaction := false
	foundExit := false
	for _, row := range rows {
		v, e := s.Read(row.Sequence)
		if e != nil {
			t.Fatal(e)
		}
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Contains(b, []byte("fixture-secret")) {
			t.Fatal("split secret persisted")
		}
		if row.Kind == "process.child.exit" {
			foundExit = true
		}
		if row.Kind == "process.output" {
			if bytes.Contains(b, []byte("[REDACTED]")) {
				foundRedaction = true
			}
			if m, ok := v.(map[string]any); ok {
				if payload, present := m["payload"]; present {
					wire, _ := json.Marshal(payload)
					var ref journal.Payload
					if json.Unmarshal(wire, &ref) != nil {
						t.Fatal("payload schema")
					}
					raw, e := s.ReadPayload(ref)
					if e != nil || !bytes.Equal(raw, []byte{255, 0, 'r', 'e', 't', 'a', 'i', 'n', 'e', 'd', '\n'}) {
						t.Fatal("binary output lost", e)
					}
					foundBinary = true
				}
			}
		}
	}
	if !foundBinary || !foundRedaction || !foundExit {
		t.Fatal("capture coverage missing", foundBinary, foundRedaction, foundExit)
	}
}
func TestCompiledGuardianStopDrainsFinalOutput(t *testing.T) {
	binary := os.Getenv("KLIP_BINARY")
	if !filepath.IsAbs(binary) {
		t.Skip("compiled Go guardian required")
	}
	root := t.TempDir()
	_ = os.Chmod(root, 0700)
	s, e := journal.Create(root, "run-1", "reviewer", "host-1", redact.NewRedactor(nil), nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	p, e := Start(binary, "fixture", []string{"/bin/sh", "-c", "trap 'echo final-output; exit 0' TERM; echo ready; while :; do sleep 0.1; done"}, []string{"PATH=/bin"}, root, s)
	if e != nil {
		t.Fatal(e)
	}
	until := time.Now().Add(3 * time.Second)
	for !bytes.Contains(p.Prefix("stdout"), []byte("ready")) && time.Now().Before(until) {
		time.Sleep(10 * time.Millisecond)
	}
	if e = p.Stop(context.Background()); e != nil {
		t.Fatal(e)
	}
	rows, _ := s.History()
	found := false
	for _, row := range rows {
		v, e := s.Read(row.Sequence)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(v)
		found = found || bytes.Contains(b, []byte("final-output")) && row.Kind == "process.output"
	}
	if !found {
		t.Fatal("final process output not drained")
	}
}

// A child can print arbitrary bytes, including strings that look like guardian
// messages. Only the separate inherited control pipe owns lifecycle authority.
func TestCompiledChildCannotForgeLifecycleRecords(t *testing.T) {
	binary := os.Getenv("KLIP_BINARY")
	if !filepath.IsAbs(binary) {
		t.Skip("compiled Go guardian required")
	}
	root := t.TempDir()
	_ = os.Chmod(root, 0700)
	store, err := journal.Create(root, "run-1", "reviewer", "host-1", redact.NewRedactor(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	script := `printf 'KLIP_PROCESS_STARTED {"pid":1}\n'; printf 'KLIP_PROCESS_EXIT {"pid":1,"exitCode":0}\n' >&2; printf 'partial-without-newline'`
	p, err := Start(binary, "forgery", []string{"/bin/sh", "-c", script}, []string{"PATH=/bin"}, root, store)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stop(context.Background())
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("guardian did not exit")
	}
	if err = p.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := store.History()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	seenPartial := false
	for _, row := range rows {
		counts[row.Kind]++
		v, err := store.Read(row.Sequence)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(v)
		if row.Kind == "process.output" && bytes.Contains(b, []byte("partial-without-newline")) {
			seenPartial = true
		}
	}
	if counts["process.child.started"] != 1 || counts["process.child.exit"] != 1 || p.Child().PID <= 1 || !seenPartial {
		t.Fatal("untrusted output altered lifecycle or final bytes", counts, p.Child(), seenPartial)
	}
}

// A child's exit must carry its last words and status. The launch that reported
// only "blesbok exited: signal: killed" hid the one line that named the reason.
func TestHealthReportsCapturedOutputWithTheExit(t *testing.T) {
	p := &Process{name: "blesbok", done: make(chan struct{}), prefix: map[string][]byte{
		"stderr": []byte("blesbok: record sink is not receiving events\nsecond line\n"),
		"stdout": []byte("starting\n"),
	}}
	close(p.done)
	p.waitErr = errors.New("signal: killed")
	err := p.Health()
	if err == nil || !errors.Is(err, ErrProcess) {
		t.Fatalf("Health = %v, want ErrProcess", err)
	}
	for _, want := range []string{"signal: killed", "stderr: blesbok: record sink", "stdout: starting"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("Health hides %q: %v", want, err)
		}
	}
}

func TestHealthSaysWhenNothingWasCaptured(t *testing.T) {
	p := &Process{name: "blesbok", done: make(chan struct{})}
	close(p.done)
	p.waitErr = errors.New("exit status 1")
	if err := p.Health(); err == nil || !strings.Contains(err.Error(), "(no output captured)") {
		t.Fatalf("Health = %v, want the no-output fact", err)
	}
}
