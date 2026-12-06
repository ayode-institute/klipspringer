// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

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
		URL       string `json:"url"`
		SessionID string `json:"sessionID"`
		PID       int    `json:"pid"`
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
		return fmt.Errorf("%w: steer refused: %v", ErrOperation, e)
	}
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
	body, e := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if e != nil {
		return "", fmt.Errorf("%w: instance %d is gone or its environment is unreadable", ErrOperation, pid)
	}
	for _, field := range bytes.Split(body, []byte{0}) {
		if value, ok := strings.CutPrefix(string(field), "KLIP_OPENCODE_PASSWORD="); ok && value != "" {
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
