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
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ayode-institute/klipspringer/internal/cli"
)

// Steer delivers one instruction into a running instance's session without
// starting a new one. OpenCode's inbox has two delivery modes: `steer` is
// delivered before the agent's next model call, even mid-work, and `queue`
// waits for the current work to finish. A steer is the only way to correct a
// step that is still running, which is precisely the case that has no other
// lever: stopping and retrying throws away whatever the step had produced.
func Steer(ctx context.Context, a cli.Args) error {
	text := a.String("text")
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%w: steer needs text", ErrOperation)
	}
	readyPath, e := filepath.Abs(a.String("ready_file"))
	if e != nil {
		return ErrOperation
	}
	info, e := os.Lstat(readyPath)
	if e != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: ready file %q is not a regular file", ErrOperation, readyPath)
	}
	var ready struct {
		URL          string `json:"url"`
		CollectorURL string `json:"collectorURL"`
		SessionID    string `json:"sessionID"`
		PID          int    `json:"pid"`
	}
	body, e := os.ReadFile(readyPath)
	if e != nil {
		return fmt.Errorf("%w: ready file unreadable", ErrOperation)
	}
	if e = json.Unmarshal(body, &ready); e != nil || ready.URL == "" || ready.SessionID == "" || ready.PID <= 0 {
		return fmt.Errorf("%w: ready file carries no url, sessionID and pid", ErrOperation)
	}
	password, e := instancePassword(ready.PID)
	if e != nil {
		return e
	}
	authorization := "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:"+password))
	item, e := api(ctx, ready.URL, "/api/session/"+url.PathEscape(ready.SessionID)+"/prompt", authorization,
		map[string]any{"text": text, "delivery": "steer"})
	if e != nil {
		refused := fmt.Errorf("%w: steer refused: %v", ErrOperation, e)
		emitIntervention(ctx, ready.PID, ready.CollectorURL, "steer.refused", map[string]any{
			"sessionID": ready.SessionID, "kind": "steer", "outcome": "refused", "reason": e.Error(),
		})
		return refused
	}
	// Every attempt is recorded, not only the successful ones: a steer that was
	// refused and one that was never issued are the same absence in the journal, and
	// the absence is what makes a delivery look ignored.
	emitIntervention(ctx, ready.PID, ready.CollectorURL, "steer.issued", map[string]any{
		"sessionID": ready.SessionID, "inboxID": inboxID(item),
		"textDigest": digest(text), "excerpt": excerpt(text),
	})
	result := map[string]any{"sessionID": ready.SessionID, "interrupted": false, "item": item}
	if a.Bool("interrupt") {
		// The item is posted first, so it is pending when the interrupt resumes;
		// interrupting before posting resumes with an empty queue and delivers
		// nothing, which looks identical to success from here.
		if _, e = api(ctx, ready.URL, "/api/session/"+url.PathEscape(ready.SessionID)+"/interrupt?resume=true", authorization,
			map[string]any{}); e != nil {
			return fmt.Errorf("%w: interrupt refused: %v", ErrOperation, e)
		}
		result["interrupted"] = true
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

// instancePassword reads the session password from the running instance's own
// environment. It is never written to the ready file: a steered session is the
// only caller that needs it, and it must come from the live process rather than
// from a copy on disk that outlives it.
func instancePassword(pid int) (string, error) {
	return instanceEnv(pid, "KLIP_OPENCODE_PASSWORD")
}

// instanceEnv reads one variable from a running instance's own environment.
func instanceEnv(pid int, name string) (string, error) {
	body, e := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if e != nil {
		return "", fmt.Errorf("%w: instance %d is gone or its environment is unreadable", ErrOperation, pid)
	}
	for _, field := range bytes.Split(body, []byte{0}) {
		if value, ok := strings.CutPrefix(string(field), name+"="); ok && value != "" {
			return value, nil
		}
	}
	return "", fmt.Errorf("%w: instance %d carries no session password", ErrOperation, pid)
}

// inboxIDs lists the pending inbox item ids from an inbox response. A response
// without a data array yields nothing rather than an error: recording what could
// be read is better than failing the stop over a diagnostic.
func inboxIDs(value any) []string {
	document, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	items, ok := document["data"].([]any)
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := row["id"].(string); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// collectorTokenName is the variable the collector's own receiver reads, and the
// one the running instance carries in its environment.
const collectorTokenName = "KLIP_COLLECTOR_TOKEN"

// interventionExcerptBytes caps what an intervention record carries of the text.
// The full instruction stays in the transcript; the record needs enough to
// recognise which one it was.
const interventionExcerptBytes = 4 << 10

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func excerpt(text string) string {
	if len(text) <= interventionExcerptBytes {
		return text
	}
	return text[:interventionExcerptBytes]
}

func inboxID(item any) any {
	m, ok := item.(map[string]any)
	if !ok {
		return nil
	}
	if data, ok := m["data"].(map[string]any); ok {
		return data["id"]
	}
	return m["id"]
}

// emitIntervention writes one steering attempt into the run's own capture, so an
// intervention made out of band leaves a durable referent. It never fails the steer:
// the instruction has already been delivered or refused. It reports the failure on
// stderr rather than swallowing it, because a silent loss is the condition this
// record exists to remove.
func emitIntervention(ctx context.Context, pid int, collectorURL, kind string, data map[string]any) {
	endpoint := strings.TrimRight(strings.TrimSpace(collectorURL), "/")
	if endpoint == "" {
		return
	}
	token, e := instanceEnv(pid, collectorTokenName)
	if e != nil {
		fmt.Fprintf(os.Stderr, "intervention not recorded: %v\n", e)
		return
	}
	payload, e := json.Marshal(data)
	if e != nil {
		fmt.Fprintf(os.Stderr, "intervention not recorded: %v\n", e)
		return
	}
	envelope := map[string]any{
		"version":  1,
		"event_id": kind + ":" + digest(string(payload))[:32],
		"kind":     kind,
		"data":     data,
	}
	encoded, e := json.Marshal(envelope)
	if e != nil {
		fmt.Fprintf(os.Stderr, "intervention not recorded: %v\n", e)
		return
	}
	request, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/events", bytes.NewReader(encoded))
	if e != nil {
		fmt.Fprintf(os.Stderr, "intervention not recorded: %v\n", e)
		return
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, e := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if e != nil {
		fmt.Fprintf(os.Stderr, "intervention not recorded: %v\n", e)
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		fmt.Fprintf(os.Stderr, "intervention not recorded: collector answered %d\n", response.StatusCode)
	}
}
