// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package collector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ayode-institute/klipspringer/internal/readtool"
	"github.com/ayode-institute/klipspringer/internal/redact"
)

type checkedReaderSink struct{ fakeSink }

func (s *checkedReaderSink) Emit(kind string, data any, id string) (int64, error) {
	clean, err := redact.NewRedactor(nil).Clean(data)
	if err != nil {
		return 0, err
	}
	return s.fakeSink.Emit(kind, clean, id)
}

func TestOriginalReadPublicationBeforeContent(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "input.txt")
	const original = "original file content"
	if err := os.WriteFile(source, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	reader, err := readtool.New(readtool.Policy{Version: 1, Root: root, OriginalHome: t.TempDir(), ProtectedRoots: []string{}, Rules: []readtool.Rule{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	sink := &checkedReaderSink{}
	c, err := New(context.Background(), sink, "synthetic-token", "synthetic-run")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.SetReader(reader); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		c.Close(ctx)
	}()
	request := func(body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/repository", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		c.serve(w, r)
		return w
	}
	bodyBytes, _ := json.Marshal(map[string]any{"version": 1, "operation": "read", "path": source})
	body := string(bodyBytes)
	for _, bad := range []string{`{"version":1,"operation":"view","path":"input.txt"}`, `{"version":1,"operation":"read","path":"input.txt","offset":0}`, `{"version":1,"operation":"read","path":"input.txt","path":"other"}`, `{"version":1,"operation":"read","path":"input.txt","grants":[]}`} {
		if w := request(bad, "synthetic-token"); w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), original) {
			t.Fatal("malformed or authority-changing request accepted")
		}
	}
	if w := request(body, "wrong-token"); w.Code != http.StatusForbidden || sink.count() != 0 {
		t.Fatal("authentication bypass")
	}
	w := request(body, "synthetic-token")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), original) || sink.count() != 1 {
		t.Fatalf("read before checked persistence or invalid JSON publication: %d %s", w.Code, w.Body.String())
	}
	metadata, ok := sink.data[0].(map[string]any)
	if !ok || metadata["path"] != source || metadata["operation"] != "read" {
		t.Fatal("original identity not published")
	}
	if data, _ := json.Marshal(metadata); strings.Contains(string(data), original) {
		t.Fatal("compact metadata became a file store")
	}
	listBody := `{"version":1,"operation":"list","path":".","limit":1}`
	if w := request(listBody, "synthetic-token"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "input.txt") || sink.count() != 2 {
		t.Fatal("discovery not captured before release")
	}
	if metadata, ok := sink.data[1].(map[string]any); !ok || metadata["operation"] != "list" {
		t.Fatal("discovery publication identity")
	}
	sink.fail = true
	w = request(body, "synthetic-token")
	if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), original) || c.Failure() == nil {
		t.Fatal("publication failure exposed content")
	}
	sink.fail = false
	w = request(body, "synthetic-token")
	if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), original) {
		t.Fatal("sticky publication failure forgotten")
	}
}

// TestReadPastTheEndIsNotReportedAsAForbiddenRefusal pins the rule that an offset
// beyond the file used to return 403 "original repository access refused", which
// presented an arithmetic slip as a permission decision. It hid the real cause
// behind a misleading message and the caller had no way to correct itself.
func TestReadPastTheEndIsNotReportedAsAForbiddenRefusal(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "input.txt")
	if err := os.WriteFile(source, []byte("one\ntwo\nthree\n"), 0600); err != nil {
		t.Fatal(err)
	}
	reader, err := readtool.New(readtool.Policy{Version: 1, Root: root, OriginalHome: t.TempDir(), ProtectedRoots: []string{}, Rules: []readtool.Rule{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	sink := &checkedReaderSink{}
	c, err := New(context.Background(), sink, "synthetic-token", "synthetic-run")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.SetReader(reader); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		c.Close(ctx)
	}()
	request := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/repository", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer synthetic-token")
		w := httptest.NewRecorder()
		c.serve(w, r)
		return w
	}
	beyond, _ := json.Marshal(map[string]any{"version": 1, "operation": "read", "path": source, "offset": 99, "limit": 2})
	w := request(string(beyond))
	if w.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("offset past the end = %d %q; want 416", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "beyond the end") {
		t.Fatalf("the refusal does not name the real cause: %q", w.Body.String())
	}
	// A valid read on the same file still succeeds: the range refusal is scoped.
	inside, _ := json.Marshal(map[string]any{"version": 1, "operation": "read", "path": source, "offset": 1, "limit": 2})
	if w := request(string(inside)); w.Code != http.StatusOK {
		t.Fatalf("valid read after a range refusal = %d %q", w.Code, w.Body.String())
	}
}
