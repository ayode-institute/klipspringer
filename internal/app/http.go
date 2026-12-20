// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ayode-institute/klipspringer/internal/collector"
	"github.com/ayode-institute/klipspringer/internal/process"
	"github.com/ayode-institute/klipspringer/rawjson"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

func api(ctx context.Context, base, path, authorization string, body any) (any, error) {
	if e := collector.ValidateEndpoint(base); e != nil {
		return nil, e
	}
	u, e := url.Parse(base)
	if e != nil {
		return nil, e
	}
	relative, e := url.Parse(path)
	if e != nil || !strings.HasPrefix(path, "/") || relative.IsAbs() || relative.Host != "" || relative.Fragment != "" {
		return nil, ErrOperation
	}
	u.Path = relative.Path
	u.RawPath = relative.RawPath
	u.RawQuery = relative.RawQuery
	var data []byte
	method := "GET"
	if body != nil {
		data, e = json.Marshal(body)
		if e != nil {
			return nil, e
		}
		method = "POST"
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", authorization)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, &collector.HTTPStatusError{Status: response.StatusCode}
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, rawjson.MaxBytes+1))
	if e != nil || len(raw) > rawjson.MaxBytes {
		return nil, ErrOperation
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	if strings.Contains(response.Header.Get("Content-Type"), "json") {
		return rawjson.Decode(raw)
	}
	return string(raw), nil
}
func mapping(v any) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, ErrOperation
	}
	return m, nil
}
func stringField(m map[string]any, key string) (string, error) {
	s, ok := m[key].(string)
	if !ok || s == "" {
		return "", ErrOperation
	}
	return s, nil
}
func nested(m map[string]any, key string) (map[string]any, error) { return mapping(m[key]) }
func envMap() map[string]string {
	m := map[string]string{}
	for _, x := range os.Environ() {
		k, v, _ := strings.Cut(x, "=")
		m[k] = v
	}
	return m
}
func envList(m map[string]string) []string {
	result := make([]string, 0, len(m))
	for k, v := range m {
		result = append(result, k+"="+v)
	}
	return result
}
func cleanEnv() map[string]string {
	m := map[string]string{}
	for _, k := range []string{"PATH", "HOME", "LANG", "TERM", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if v, ok := os.LookupEnv(k); ok {
			m[k] = v
		}
	}
	return m
}
func command(ctx context.Context, env map[string]string, argv ...string) ([]byte, error) {
	if len(argv) == 0 {
		return nil, ErrOperation
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = envList(env)
	stdout := boundedOutput{remaining: 4 << 20}
	stderr := boundedOutput{remaining: 64 << 10}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	if e := cmd.Run(); e != nil {
		return nil, fmt.Errorf("required runtime command failed: %w%s", e, stderrDetail(stderr))
	}
	if stdout.exceeded || stderr.exceeded {
		return nil, fmt.Errorf("required runtime command output exceeds bounded limit")
	}
	return stdout.Bytes(), nil
}

// stderrTail bounds and flattens the captured stderr for an error. The child's
// last words are the reason a required command failed — a refused live claim is
// one line on stderr — so they travel with the error instead of being discarded
// with the exit status.
func stderrTail(raw []byte) string {
	const limit = 2000
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return ""
	}
	if len(text) > limit {
		text = "…" + text[len(text)-limit:]
	}
	text = strings.ReplaceAll(text, "\r", "")
	return strings.ReplaceAll(text, "\n", " | ")
}

func stderrDetail(stderr boundedOutput) string {
	if text := stderrTail(stderr.Bytes()); text != "" {
		return ": stderr: " + text
	}
	return " (no stderr captured)"
}

// commandRetryingClaim runs a required command and retries while the gateway's
// leaf claim is refused. Consecutive steps run back to back: the previous
// gateway may still be draining when the next step's bootstrap command runs,
// and a claim refusal there is a race with a process that is already exiting,
// not a conflict with a live one. Any other failure, and a claim still refused
// when the wait is spent, is returned unchanged.
func commandRetryingClaim(ctx context.Context, env map[string]string, argv ...string) ([]byte, error) {
	deadline := time.Now().Add(gatewayClaimWait)
	for {
		out, err := command(ctx, env, argv...)
		if err == nil {
			return out, nil
		}
		if ctx.Err() != nil || !claimRefused([]byte(err.Error())) || time.Now().After(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(100 * time.Millisecond):
		}
	}
}
func waitFor(ctx context.Context, processes []*process.Process, fn func(context.Context) (any, bool, error)) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		for _, p := range processes {
			if e := p.Health(); e != nil {
				return nil, e
			}
		}
		v, ok, e := fn(ctx)
		if e != nil {
			return nil, e
		}
		if ok {
			return v, nil
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ErrOperation, ctx.Err())
		case <-tick.C:
		}
	}
}

// Bootstrap commands have finite protocol replies. Drain excess bytes without
// retaining them, then refuse the command instead of parsing a partial response.
type boundedOutput struct {
	buffer    bytes.Buffer
	remaining int
	exceeded  bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	keep := min(n, b.remaining)
	if keep > 0 {
		_, _ = b.buffer.Write(p[:keep])
		b.remaining -= keep
	}
	if keep != n {
		b.exceeded = true
	}
	return n, nil
}

func (b *boundedOutput) Bytes() []byte { return b.buffer.Bytes() }
