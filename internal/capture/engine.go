// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package capture serializes API reconciliation and durable hook enrichment.
package capture

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ayode-institute/klipspringer/internal/artifact"
	"github.com/ayode-institute/klipspringer/internal/collector"
	"github.com/ayode-institute/klipspringer/internal/snapshot"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/rawjson"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var ErrHistory = errors.New("capture history or pagination is incomplete")
var savedOutput = regexp.MustCompile(`full output saved to (/[^\]\n]+)\]`)

const MaxAttachmentBytes = 64 << 20

type Engine struct {
	reconcileMu sync.Mutex
	mu          sync.Mutex
	store       *journal.Store
	grants      interface {
		Read(context.Context, string, int64) ([]byte, error)
	}
	ctx        context.Context
	get        func(context.Context, string) (any, error)
	snapshots  map[string][]byte
	deltaBytes map[string]int
	shells     map[string]bool
	cursors    map[string]int64
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func New(ctx context.Context, s *journal.Store, g *artifact.Grants, base, password string) (*Engine, error) {
	if ctx == nil || s == nil || g == nil {
		return nil, ErrHistory
	}
	e := &Engine{store: s, grants: g, ctx: ctx, snapshots: map[string][]byte{}, deltaBytes: map[string]int{}, shells: map[string]bool{}, cursors: map[string]int64{}}
	e.get = func(ctx context.Context, path string) (any, error) {
		return collector.JSONRequest(ctx, base, path, password)
	}
	rows, err := s.History()
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		value, err := s.Read(row.Sequence)
		if err != nil {
			return nil, err
		}
		e.discover(value)
		switch row.Kind {
		case "api.snapshot":
			m, ok := value.(map[string]any)
			if !ok {
				return nil, ErrHistory
			}
			path, ok := m["path"].(string)
			if !ok {
				return nil, ErrHistory
			}
			wire, err := rawjson.Encode(value)
			if err != nil {
				return nil, err
			}
			body, err := snapshot.Restore(path, e.snapshots[path], wire)
			if err != nil {
				return nil, err
			}
			e.snapshots[path] = body
			if _, ok = m["operations"]; ok {
				e.deltaBytes[path] += len(wire)
			} else {
				e.deltaBytes[path] = 0
			}
			decoded, err := rawjson.Decode(body)
			if err != nil {
				return nil, err
			}
			e.discover(decoded)
		case "shell.output":
			m, ok := value.(map[string]any)
			if !ok {
				return nil, ErrHistory
			}
			id, ok := m["shellID"].(string)
			if !ok {
				return nil, ErrHistory
			}
			start, a := integer(m["cursor"])
			end, b := integer(m["nextCursor"])
			size, c := integer(m["size"])
			if !a || !b || !c || start != e.cursors[id] || end <= start || end > size {
				return nil, ErrHistory
			}
			e.cursors[id] = end
		}
	}
	return e, nil
}
func integer(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseInt(string(n), 10, 64)
	return i, err == nil && i >= 0
}
func (e *Engine) discover(v any) {
	switch x := v.(type) {
	case map[string]any:
		if id, ok := x["shellID"].(string); ok && id != "" {
			e.shells[id] = true
		}
		for _, item := range x {
			e.discover(item)
		}
	case []any:
		for _, item := range x {
			e.discover(item)
		}
	}
}
func (e *Engine) Emit(kind string, data any, id string) (int64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	seq, err := e.store.Emit(kind, data, id)
	if err != nil {
		return seq, err
	}
	e.discover(data)
	return seq, e.attachments(data, map[string]bool{})
}
func (e *Engine) unavailable(path, reason string) error {
	_, err := e.store.Emit("attachment.unavailable", map[string]any{"path": path, "reason": reason}, "unavailable:"+digest([]byte(path+"\x00"+reason)))
	return err
}
func (e *Engine) attachment(source string, seen map[string]bool) error {
	if seen[source] {
		return nil
	}
	seen[source] = true
	if strings.HasPrefix(source, "data:") && strings.Contains(source, ";base64,") {
		raw, err := base64.StdEncoding.Strict().DecodeString(strings.SplitN(source, ",", 2)[1])
		if err != nil {
			return e.unavailable("data URI", "invalid-base64")
		}
		if len(raw) > MaxAttachmentBytes {
			return e.unavailable("data URI", "capture-size-limit")
		}
		_, err = e.store.Attachment("inline:"+digest(raw), raw)
		return err
	}
	if strings.HasPrefix(source, "/api/") {
		return nil
	}
	path := source
	if strings.HasPrefix(source, "file://") {
		u, err := url.Parse(source)
		if err != nil || u.Host != "" || u.RawQuery != "" || u.Fragment != "" {
			return e.unavailable(source, "invalid-file-reference")
		}
		path = u.Path
	} else if !strings.HasPrefix(source, "/") {
		return nil
	}
	raw, err := e.grants.Read(e.ctx, path, MaxAttachmentBytes)
	if err != nil {
		return e.unavailable(path, "unavailable-or-outside-grant")
	}
	_, err = e.store.Attachment(path, raw)
	return err
}
func (e *Engine) attachments(v any, seen map[string]bool) error {
	switch x := v.(type) {
	case string:
		for _, match := range savedOutput.FindAllStringSubmatch(x, -1) {
			if err := e.attachment(match[1], seen); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range x {
			if err := e.attachments(item, seen); err != nil {
				return err
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			item := x[key]
			source, isString := item.(string)
			captureKey := key == "outputPath" || key == "outputFile" || key == "filePath" || key == "path" || key == "uri" || key == "url"
			if captureKey && isString {
				if err := e.attachment(source, seen); err != nil {
					return err
				}
			} else {
				if err := e.attachments(item, seen); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
func (e *Engine) takeSnapshot(ctx context.Context, path string) (any, error) {
	body, err := e.get(ctx, path)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.discover(body)
	if err = e.attachments(body, map[string]bool{}); err != nil {
		return nil, err
	}
	raw, err := rawjson.Encode(body)
	if err != nil {
		return nil, err
	}
	// Identity is deterministic for a failed-publication retry of the same input.
	id := "snapshot:" + digest(append(append([]byte(path+"\x00"), e.snapshots[path]...), raw...))
	next, count, err := e.store.Snapshot(path, e.snapshots[path], e.deltaBytes[path], body, id)
	if err != nil {
		return nil, err
	}
	e.snapshots[path] = next
	e.deltaBytes[path] = count
	return body, nil
}
func object(v any) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, ErrHistory
	}
	return m, nil
}
func listing(v any) ([]any, error) {
	m, e := object(v)
	if e != nil {
		return nil, e
	}
	rows, ok := m["data"].([]any)
	if !ok {
		return nil, ErrHistory
	}
	return rows, nil
}
func identifier(v any) (string, error) {
	m, e := object(v)
	if e != nil {
		return "", e
	}
	id, ok := m["id"].(string)
	if !ok || id == "" {
		return "", ErrHistory
	}
	return id, nil
}
func (e *Engine) Reconcile(ctx context.Context) error {
	e.reconcileMu.Lock()
	defer e.reconcileMu.Unlock()
	cursor := ""
	seen := map[string]bool{}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := "/api/session?limit=100"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		value, err := e.takeSnapshot(ctx, path)
		if err != nil {
			return err
		}
		rows, err := listing(value)
		if err != nil {
			return err
		}
		for _, row := range rows {
			id, err := identifier(row)
			if err != nil {
				return err
			}
			id = url.PathEscape(id)
			for _, path := range []string{"/api/experimental/session/" + id + "/export", "/api/session/" + id + "/context", "/api/experimental/session/" + id + "/instructions/entries", "/api/session/" + id + "/permission"} {
				if _, err = e.takeSnapshot(ctx, path); err != nil {
					return err
				}
			}
		}
		m, _ := object(value)
		next := ""
		if c, present := m["cursor"]; present && c != nil {
			cm, err := object(c)
			if err != nil {
				return err
			}
			if v, ok := cm["next"]; ok && v != nil {
				var valid bool
				next, valid = v.(string)
				if !valid {
					return ErrHistory
				}
			}
		}
		if next == "" {
			break
		}
		if seen[next] || next == cursor {
			return ErrHistory
		}
		seen[next] = true
		cursor = next
	}
	value, err := e.takeSnapshot(ctx, "/api/shell")
	if err != nil {
		return err
	}
	rows, err := listing(value)
	if err != nil {
		return err
	}
	for _, row := range rows {
		id, err := identifier(row)
		if err != nil {
			return err
		}
		e.mu.Lock()
		e.shells[id] = true
		e.mu.Unlock()
	}
	e.mu.Lock()
	shells := make([]string, 0, len(e.shells))
	for id := range e.shells {
		shells = append(shells, id)
	}
	e.mu.Unlock()
	sort.Strings(shells)
	for _, id := range shells {
		path := "/api/shell/" + url.PathEscape(id)
		if _, err = e.takeSnapshot(ctx, path); err != nil {
			var status *collector.HTTPStatusError
			if errors.As(err, &status) && status.Status == 404 {
				if _, err = e.store.Emit("shell.api.unavailable", map[string]any{"shellID": id, "status": json.Number("404")}, "shell-missing:"+id); err != nil {
					return err
				}
				continue
			}
			return err
		}
		e.mu.Lock()
		cursor := e.cursors[id]
		e.mu.Unlock()
		for {
			v, err := e.get(ctx, fmt.Sprintf("%s/output?cursor=%d&limit=1048576", path, cursor))
			if err != nil {
				return err
			}
			m, err := object(v)
			if err != nil {
				return err
			}
			page, err := object(m["data"])
			if err != nil {
				return err
			}
			end, a := integer(page["cursor"])
			size, b := integer(page["size"])
			output, c := page["output"].(string)
			if !a || !b || !c || end < cursor || end > size {
				return ErrHistory
			}
			if end == cursor {
				if size > cursor || output != "" {
					return ErrHistory
				}
				break
			}
			body := map[string]any{"shellID": id, "cursor": json.Number(strconv.FormatInt(cursor, 10)), "nextCursor": json.Number(strconv.FormatInt(end, 10)), "size": json.Number(strconv.FormatInt(size, 10)), "output": output, "combinedStdoutStderr": true}
			if _, err = e.store.Emit("shell.output", body, fmt.Sprintf("shell:%s:%d:%d", id, cursor, end)); err != nil {
				return err
			}
			cursor = end
			e.mu.Lock()
			e.cursors[id] = cursor
			e.mu.Unlock()
			if cursor >= size {
				break
			}
		}
	}
	return nil
}

// SnapshotBytes is only an observation helper; callers receive an owned copy.
func (e *Engine) SnapshotBytes(path string) []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	return bytes.Clone(e.snapshots[path])
}

func (e *Engine) SetEndpoint(base, password string) error {
	e.reconcileMu.Lock()
	defer e.reconcileMu.Unlock()
	// Validate loopback authority before any caller can poll.
	if err := collector.ValidateEndpoint(base); err != nil {
		return err
	}
	e.get = func(ctx context.Context, path string) (any, error) {
		return collector.JSONRequest(ctx, base, path, password)
	}
	return nil
}
