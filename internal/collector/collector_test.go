// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ayode-institute/klipspringer/internal/redact"
)

type fakeSink struct {
	mu     sync.Mutex
	fail   bool
	events []string
	data   []any
	seen   map[string]int64
}

func (s *fakeSink) Emit(kind string, data any, id string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return 0, errors.New("synthetic private error should not be echoed")
	}
	if s.seen == nil {
		s.seen = map[string]int64{}
	}
	if n, ok := s.seen[id]; ok {
		return n, nil
	}
	n := int64(len(s.events) + 1)
	s.seen[id] = n
	s.events = append(s.events, kind)
	s.data = append(s.data, data)
	return n, nil
}
func (s *fakeSink) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.events) }
func setup(t *testing.T) (*Collector, *fakeSink, string) {
	t.Helper()
	sink := &fakeSink{}
	c, e := New(context.Background(), sink, "token", "run")
	if e != nil {
		t.Fatal(e)
	}
	base, e := c.Start(0)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c.Close(ctx)
	})
	return c, sink, base
}
func post(t *testing.T, base, body, token string) (int, string) {
	t.Helper()
	req, e := http.NewRequest("POST", base+"/events", strings.NewReader(body))
	if e != nil {
		t.Fatal(e)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	b, e := io.ReadAll(res.Body)
	if e != nil {
		t.Fatal(e)
	}
	return res.StatusCode, string(b)
}
func TestAcknowledgementRequiresPersistenceAndExactEnvelope(t *testing.T) {
	c, sink, base := setup(t)
	body := `{"version":1,"event_id":"id","kind":"plugin.ready","data":{"location":{"directory":"/workspace"}}}`
	sink.mu.Lock()
	sink.fail = true
	sink.mu.Unlock()
	status, b := post(t, base, body, "token")
	if status != 503 || strings.Contains(b, "private") {
		t.Fatal("failed persistence acknowledged or leaked", status, b)
	}
	select {
	case <-c.Ready():
		t.Fatal("failed plugin ready accepted")
	default:
	}
	sink.mu.Lock()
	sink.fail = false
	sink.mu.Unlock()
	for i := 0; i < 2; i++ {
		status, b = post(t, base, body, "token")
		if status != 202 || !strings.Contains(b, `"sequence":1`) {
			t.Fatal("retry failed", status, b)
		}
	}
	if sink.count() != 1 || !c.PluginAt("/workspace") {
		t.Fatal("duplicate history or missing ready")
	}
	select {
	case <-c.Ready():
	default:
		t.Fatal("ready not signalled")
	}
	if status, _ = post(t, base, body, "wrong"); status != 403 {
		t.Fatal("unauthorized accepted")
	}
	for _, bad := range []string{`{"version":1,"version":1,"event_id":"b","kind":"event","data":{}}`, `{"version":1.0,"event_id":"b","kind":"event","data":{}}`, `{"version":1,"event_id":"b","kind":"event"}`, `{"version":1,"event_id":"b","kind":"event","data":{},"extra":true}`} {
		if status, _ = post(t, base, bad, "token"); status != 400 {
			t.Fatal("invalid envelope accepted", status)
		}
	}
	if sink.count() != 1 {
		t.Fatal("invalid envelope reached sink")
	}
}
func TestIdleSSEContinuesAndShutdownCancelsStream(t *testing.T) {
	c, sink, _ := setup(t)
	connected := make(chan struct{})
	send := make(chan struct{})
	released := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/event" {
			t.Error("wrong path")
		}
		u, p, ok := r.BasicAuth()
		if !ok || u != "opencode" || p != "password" {
			t.Error("missing auth")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		close(connected)
		select {
		case <-send:
			fmt.Fprint(w, "data: {\"type\":\"test\"}\n\n")
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
		}
		<-r.Context().Done()
		close(released)
	}))
	defer server.Close()
	if e := c.Stream(server.URL, "password"); e != nil {
		t.Fatal(e)
	}
	select {
	case <-connected:
	case <-time.After(time.Second):
		t.Fatal("stream did not connect")
	}
	time.Sleep(3200 * time.Millisecond)
	if sink.count() != 0 {
		t.Fatal("healthy idle stream generated gap")
	}
	close(send)
	deadline := time.Now().Add(time.Second)
	for sink.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if sink.count() != 1 {
		t.Fatal("event missing")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if e := c.Close(ctx); e != nil {
		t.Fatal("stream cancellation", e)
	}
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("stream body remained open")
	}
}
func TestPrematureSSEEndRecordsExplicitGap(t *testing.T) {
	c, sink, _ := setup(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"event\"}\n\n")
	}))
	defer server.Close()
	if e := c.Stream(server.URL, "password"); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(time.Second)
	for sink.count() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.events) < 2 || sink.events[0] != "live.event" || sink.events[1] != "collector.gap" {
		t.Fatal("gap not recorded", sink.events)
	}
}
func TestPartialHTTPBodyIsBoundedAndNoEventAcknowledged(t *testing.T) {
	_, sink, base := setup(t)
	conn, e := net.Dial("tcp", strings.TrimPrefix(base, "http://"))
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(4 * time.Second))
	fmt.Fprint(conn, "POST /events HTTP/1.1\r\nHost: localhost\r\nAuthorization: Bearer token\r\nContent-Length: 100\r\n\r\n{")
	started := time.Now()
	b, e := io.ReadAll(conn)
	if e != nil {
		if ne, ok := e.(net.Error); ok && ne.Timeout() {
			t.Fatal("partial body not bounded")
		}
	}
	if time.Since(started) > 3*time.Second || bytes.Contains(b, []byte("202 Accepted")) || sink.count() != 0 {
		t.Fatal("partial body accepted or unbounded")
	}
}
func TestLocalJSONRequestExactNumbersAndRedirectRefusal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/redirect" {
			http.Redirect(w, r, "http://example.invalid/secret", 302)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"count":9007199254740993}`)
	}))
	defer server.Close()
	v, e := JSONRequest(context.Background(), server.URL, "/api/session", "password")
	if e != nil || v.(map[string]any)["count"] != json.Number("9007199254740993") {
		t.Fatal("JSON precision", v, e)
	}
	if _, e = JSONRequest(context.Background(), server.URL, "/api/redirect", "password"); e == nil {
		t.Fatal("redirect followed")
	}
	for _, u := range []string{"https://127.0.0.1", "http://example.invalid", "http://user@localhost", "http://localhost/path"} {
		if e := func() error { _, e := endpoint(u); return e }(); e == nil {
			t.Fatal("nonlocal endpoint accepted", u)
		}
	}
}

func TestStopBackgroundStillAcknowledgesFinalHooks(t *testing.T) {
	c, sink, base := setup(t)
	entered := make(chan struct{})
	if e := c.Poll(func(ctx context.Context) error { close(entered); <-ctx.Done(); return ctx.Err() }); e != nil {
		t.Fatal(e)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("poll did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if e := c.StopBackground(ctx); e != nil {
		t.Fatal(e)
	}
	before := sink.count()
	status, _ := post(t, base, `{"version":1,"event_id":"final-hook","kind":"plugin.shutdown","data":{"final":true}}`, "token")
	if status != 202 || sink.count() != before+1 {
		t.Fatal("final hook lost after poll stopped", status)
	}
	if e := c.Close(ctx); e != nil {
		t.Fatal(e)
	}
	request, _ := http.NewRequest("POST", base+"/events", strings.NewReader("{}"))
	if response, e := (&http.Client{Timeout: time.Second}).Do(request); e == nil {
		response.Body.Close()
		t.Fatal("collector still served after final close")
	}
}

func TestMalformedKindRefusesBeforeSinkAndDoesNotPoisonCapture(t *testing.T) {
	c, sink, base := setup(t)
	for _, kind := range []string{"bad/kind", "bad:kind", "bad kind", ".bad", strings.Repeat("a", 129)} {
		body, _ := json.Marshal(map[string]any{"version": 1, "event_id": "bad-id", "kind": kind, "data": map[string]any{}})
		if status, _ := post(t, base, string(body), "token"); status != 400 {
			t.Fatal(kind, status)
		}
	}
	if sink.count() != 0 || c.Failure() != nil {
		t.Fatal("rejected envelope reached durable sink or poisoned collector")
	}
	if status, _ := post(t, base, `{"version":1,"event_id":"good-id","kind":"valid.kind","data":{}}`, "token"); status != 202 || sink.count() != 1 {
		t.Fatal(status, sink.count())
	}
}

// redactionRefusingSink refuses one kind the way the journal store does when the
// redactor cannot parse a payload.
type redactionRefusingSink struct {
	fakeSink
	refuse string
}

// Emit mirrors the journal store's own bound. Without it a test of the length case
// passes against a double that accepts any id, which is precisely how the gap id could
// regress unnoticed.
func (s *redactionRefusingSink) Emit(kind string, data any, id string) (int64, error) {
	if len(id) > 512 {
		return 0, errors.New("event id exceeds the store bound")
	}
	if kind == s.refuse {
		return 0, fmt.Errorf("emit %s: %w", kind, redact.ErrInvalid)
	}
	return s.fakeSink.Emit(kind, data, id)
}

// One unredactable payload used to end the whole capture, which surfaced as a
// teardown error naming nothing. It must be refused as evidence and recorded as a
// gap instead, leaving the capture able to accept later events.
func TestRedactionRefusalRecordsGapAndDoesNotPoisonCapture(t *testing.T) {
	sink := &redactionRefusingSink{refuse: "tool.raw.result"}
	c, e := New(context.Background(), sink, "token", "run")
	if e != nil {
		t.Fatal(e)
	}
	base, e := c.Start(0)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c.Close(ctx)
	})

	body := `{"version":1,"event_id":"e1","kind":"tool.raw.result","data":{"text":"data: {truncated"}}`
	status, first := post(t, base, body, "token")
	if status != 202 {
		t.Fatalf("refused payload status = %d; want 202", status)
	}
	if c.Failure() != nil {
		t.Fatalf("capture was poisoned by a refused payload: %v", c.Failure())
	}
	sink.mu.Lock()
	kinds := append([]string(nil), sink.events...)
	sink.mu.Unlock()
	if len(kinds) != 1 || kinds[0] != "collector.gap" {
		t.Fatalf("sink recorded %v; want a single collector.gap", kinds)
	}
	if !strings.Contains(first, `"sequence":1`) {
		t.Fatalf("refusal acknowledged with %s; want the gap's sequence", first)
	}

	// A plugin retry of the same event must not multiply the gap.
	if status, second := post(t, base, body, "token"); status != 202 || second != first {
		t.Fatalf("retry = %d %s; want %d %s", status, second, 202, first)
	}
	if sink.count() != 1 {
		t.Fatalf("retry recorded %d events; want 1", sink.count())
	}

	// And the capture still accepts an ordinary event afterwards.
	if status, _ := post(t, base, `{"version":1,"event_id":"e2","kind":"plugin.ready","data":{}}`, "token"); status != 202 || sink.count() != 2 {
		t.Fatalf("later event = %d with %d recorded; want 202 and 2", status, sink.count())
	}
}

// A refused payload whose id is long enough that "<id>.redaction-refused" would exceed
// the store's 512-byte bound must still leave the capture alive. Before the gap id was
// hashed, this exact input failed the capture through the gap emit itself — the
// containment failed for the case it was written for.
func TestRedactionRefusalSurvivesALongEventID(t *testing.T) {
	sink := &redactionRefusingSink{refuse: "tool.raw.result"}
	c, e := New(context.Background(), sink, "token", "run")
	if e != nil {
		t.Fatal(e)
	}
	base, e := c.Start(0)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c.Close(ctx)
	})

	longID := strings.Repeat("a", 500)
	body := fmt.Sprintf(`{"version":1,"event_id":%q,"kind":"tool.raw.result","data":{"text":"data: {truncated"}}`, longID)
	if status, _ := post(t, base, body, "token"); status != 202 {
		t.Fatalf("a refused payload with a 500-byte id returned %d; want 202", status)
	}
	if c.Failure() != nil {
		t.Fatalf("a 500-byte id killed the capture: %v", c.Failure())
	}
	sink.mu.Lock()
	kinds := append([]string(nil), sink.events...)
	ids := len(sink.seen)
	sink.mu.Unlock()
	if len(kinds) != 1 || kinds[0] != "collector.gap" {
		t.Fatalf("recorded %v; want exactly one collector.gap", kinds)
	}
	if ids != 1 {
		t.Fatalf("recorded %d ids; want 1", ids)
	}
	// The gap id must be bounded by construction, not by luck.
	if gap := redactionGapID(longID); len(gap) > 512 || !strings.HasPrefix(gap, "redaction-refused:") {
		t.Fatalf("gap id %q is not bounded or is outside its namespace", gap)
	}
}

// An id past the store's bound is a malformed envelope. It used to reach the emit and
// fail the capture, which turned one bad request into a dead run.
func TestOverLongEventIDIsMalformedNotFatal(t *testing.T) {
	c, sink, base := setup(t)
	body := fmt.Sprintf(`{"version":1,"event_id":%q,"kind":"plugin.ready","data":{}}`, strings.Repeat("b", 513))
	if status, _ := post(t, base, body, "token"); status != 400 {
		t.Fatalf("a 513-byte event id returned %d; want 400", status)
	}
	if sink.count() != 0 || c.Failure() != nil {
		t.Fatal("an over-long id reached the sink or failed the capture")
	}
}

// The gap namespace is reserved, not merely conventional. A plugin id that began with
// the gap prefix could occupy the exact id a later gap needs, and the gap emit would
// then conflict (fatal) or dedupe into silence (dropping the record) — the same failure
// class the gap exists to prevent.
func TestReservedGapIDPrefixIsRefused(t *testing.T) {
	c, sink, base := setup(t)

	reserved := redactionGapPrefix + "0123456789abcdef"
	body := fmt.Sprintf(`{"version":1,"event_id":%q,"kind":"plugin.ready","data":{}}`, reserved)
	if status, _ := post(t, base, body, "token"); status != 400 {
		t.Fatalf("a reserved-prefix event id returned %d; want 400", status)
	}
	if sink.count() != 0 || c.Failure() != nil {
		t.Fatal("a reserved-prefix id reached the sink or failed the capture")
	}
	// An ordinary id is still accepted, so the reservation is narrow.
	if status, _ := post(t, base, `{"version":1,"event_id":"ordinary-id","kind":"plugin.ready","data":{}}`, "token"); status != 202 {
		t.Fatalf("an ordinary id returned %d; want 202", status)
	}
}
