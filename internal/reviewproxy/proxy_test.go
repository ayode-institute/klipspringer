// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package reviewproxy

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/ayode-institute/klipspringer/internal/record"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/journal"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type captured struct {
	kind, id string
	data     map[string]any
}
type fixtureSink struct {
	mu       sync.Mutex
	rows     []captured
	failKind string
}

func (s *fixtureSink) Emit(kind string, data any, id string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kind == s.failKind {
		return 0, errors.New("fixture capture failure")
	}
	s.rows = append(s.rows, captured{kind, id, data.(map[string]any)})
	return int64(len(s.rows)), nil
}
func (tgt *fixtureSink) snapshot() []captured {
	tgt.mu.Lock()
	defer tgt.mu.Unlock()
	return append([]captured(nil), tgt.rows...)
}
func startFixture(t *testing.T, upstream http.Handler, sink *fixtureSink) (string, *Server) {
	t.Helper()
	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	proxy, address, err := Start(up.URL, "synthetic-token", "review-a", "segment-a", sink)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = proxy.Close(ctx)
	})
	return address, proxy
}
func send(t *testing.T, address, path, token string, correlation []string) *http.Response {
	t.Helper()
	r, err := http.NewRequest("POST", address+path, strings.NewReader("body"))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for _, value := range correlation {
		r.Header.Add(CorrelationHeader, value)
	}
	res, err := (&http.Client{Timeout: 3 * time.Second}).Do(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}
func TestForwarderRejectsBeforeUpstreamAndCapturesEveryNativeCall(t *testing.T) {
	var count atomic.Int64
	sink := &fixtureSink{}
	address, _ := startFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		c, err := record.DecodeCorrelation([]byte(r.Header.Get(CorrelationHeader)))
		if err != nil || c.ReviewID != "review-a" || c.SegmentID != "segment-a" || c.CallerRequestID != r.Header.Get(CallerHeader) {
			t.Error("bad forwarded binding", c, err)
		}
		w.Header().Set("X-Modelrouter-Request-Id", "gateway-fixture")
		w.Write([]byte("ok"))
	}), sink)
	for _, tc := range []struct {
		path, token string
		header      []string
		want        int
	}{
		{"/v1/chat/completions", "", nil, 401},
		{"/outside", "synthetic-token", nil, 404},
		{"/v1/chat/completions", "synthetic-token", []string{"invalid"}, 400},
		{"/v1/chat/completions", "synthetic-token", []string{`{"version":1,"mode":"review","reviewId":"other","segmentId":"segment-a","callerRequestId":"call"}`}, 400},
		{"/v1/chat/completions", "synthetic-token", []string{"{}", "{}"}, 400},
	} {
		res := send(t, address, tc.path, tc.token, tc.header)
		if res.StatusCode != tc.want {
			t.Fatal(res.StatusCode, tc.want)
		}
	}
	if count.Load() != 0 || len(sink.snapshot()) != 0 {
		t.Fatal("rejection invoked provider or fabricated call")
	}
	for range 2 {
		if res := send(t, address, "/v1/chat/completions", "synthetic-token", nil); res.StatusCode != 200 {
			t.Fatal(res.StatusCode)
		}
	}
	rows := sink.snapshot()
	if len(rows) != 4 || rows[0].data["callID"] == rows[2].data["callID"] {
		t.Fatal("missing or repeated identities", rows)
	}
	for n := 0; n < 4; n += 2 {
		if rows[n].kind != "model.gateway.request" || rows[n+1].kind != "model.gateway.response" || !sameCorrelation(rows[n].data["correlation"], rows[n+1].data["correlation"]) || rows[n+1].data["blesbokRequestID"] != "gateway-fixture" {
			t.Fatal("incomplete join", rows)
		}
	}
}
func TestForwarderCaptureFailureRefusesBeforeModel(t *testing.T) {
	var count atomic.Int64
	sink := &fixtureSink{failKind: "model.gateway.request"}
	address, proxy := startFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count.Add(1) }), sink)
	if res := send(t, address, "/v1/chat/completions", "synthetic-token", nil); res.StatusCode != 503 || count.Load() != 0 {
		t.Fatal("capture failure dispatched model", res.StatusCode, count.Load())
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if proxy.Close(ctx) == nil {
		t.Fatal("capture failure lost at shutdown")
	}
}
func TestForwarderStreamsAndPropagatesCancellation(t *testing.T) {
	cancelled := make(chan struct{})
	address, _ := startFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Modelrouter-Request-Id", "stream-fixture")
		w.Write([]byte("data: first\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(cancelled)
	}), &fixtureSink{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", address+"/v1/chat/completions", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer synthetic-token")
	response, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	line, err := bufio.NewReader(response.Body).ReadString('\n')
	if err != nil || line != "data: first\n" {
		t.Fatal("stream buffered", line, err)
	}
	cancel()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("upstream cancellation lost")
	}
}
func TestForwarderPreservesValidCallerAndRefusesBindingAliases(t *testing.T) {
	valid := record.Correlation{Version: 1, Mode: "review", ReviewID: "review-a", SegmentID: "segment-a", CallerRequestID: "call-a"}
	wire, _ := json.Marshal(valid)
	h := http.Header{CorrelationHeader: {string(wire)}, CallerHeader: {"call-a"}}
	got, err := bind(h, "review-a", "segment-a")
	if err != nil || got.id != "call-a" || got.correlation != valid {
		t.Fatal(got, err)
	}
	h[CallerHeader] = []string{"wrong"}
	if _, err = bind(h, "review-a", "segment-a"); err == nil {
		t.Fatal("caller mismatch")
	}
	h[CallerHeader] = []string{"call-a"}
	h[strings.ToLower(CorrelationHeader)] = []string{string(wire)}
	if _, err = bind(h, "review-a", "segment-a"); err == nil {
		t.Fatal("case alias accepted")
	}
	if _, err = bind(http.Header{CallerHeader: {"../invalid"}}, "review-a", "segment-a"); err == nil {
		t.Fatal("invalid caller ID")
	}
	got, err = bind(nil, "", "")
	if err != nil || got.correlation.Mode != "unattributed" || got.correlation.ReviewID != "" {
		t.Fatal("unbound call fabricated", got, err)
	}
}

func sameCorrelation(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
func TestForwarderPersistsIntoStrictRawJournal(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := journal.Create(root, "proxy-test", "reviewer", "fixture-host", redact.NewRedactor(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Modelrouter-Request-Id", "gateway-id")
		w.Write([]byte("ok"))
	}))
	defer up.Close()
	proxy, address, err := Start(up.URL, "synthetic-token", "review-a", "segment-a", store)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	defer proxy.Close(ctx)
	if res := send(t, address, "/v1/chat/completions", "synthetic-token", nil); res.StatusCode != 200 {
		t.Fatal("strict journal rejected projection", res.StatusCode)
	}
	history, err := store.History()
	if err != nil || len(history) != 2 {
		t.Fatal("missing durable join", len(history), err)
	}
	value, err := store.Read(2)
	if err != nil {
		t.Fatal(err)
	}
	row := value.(map[string]any)
	wire, _ := json.Marshal(row["correlation"])
	c, err := record.DecodeCorrelation(wire)
	if err != nil || c.ReviewID != "review-a" || row["blesbokRequestID"] != "gateway-id" {
		t.Fatal("durable join changed", c, err)
	}
}

func TestForwarderRebuildsBindingAfterHopHeaderRemoval(t *testing.T) {
	sink := &fixtureSink{}
	address, _ := startFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		correlation, err := record.DecodeCorrelation([]byte(r.Header.Get(CorrelationHeader)))
		if err != nil || correlation.ReviewID != "review-a" || correlation.SegmentID != "segment-a" || correlation.CallerRequestID != r.Header.Get(CallerHeader) {
			t.Error("hop-header removal stripped immutable correlation", correlation, err)
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Error("gateway authentication was stripped")
		}
		w.Header().Set("X-Modelrouter-Request-Id", "hop-fixture")
		w.Write([]byte("ok"))
	}), sink)
	req, _ := http.NewRequest("POST", address+"/v1/chat/completions", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer synthetic-token")
	req.Header.Set("Connection", CorrelationHeader+", "+CallerHeader+", Authorization")
	res, err := (&http.Client{Timeout: time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
}

// pinnedCorrelationCorpusSHA256 pins the correlation corpus this build is checked
// against. The corpus travels as data rather than as a Go import: the wire value
// is a contract between a caller and this layer, and a contract that only holds
// when two codebases are compiled together is not a contract. Changing the corpus
// is a deliberate act that shows up as a new digest in a review.
const pinnedCorrelationCorpusSHA256 = "7c2a21d2c792be66caa0c0a5c1d975a6071c8bc7e49408d7b493f4dd80befe83"

// TestCorrelationCorpusIsHonouredAtTheBinding covers the corpus as data: every
// case a caller may send is classified exactly as the corpus says, and the corpus
// itself is checked against its pinned digest so it cannot drift unnoticed.
func TestCorrelationCorpusIsHonouredAtTheBinding(t *testing.T) {
	wire, err := os.ReadFile(filepath.Join("testdata", "correlation-corpus-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(wire)
	if got := hex.EncodeToString(sum[:]); got != pinnedCorrelationCorpusSHA256 {
		t.Fatalf("correlation corpus digest changed: %s", got)
	}
	var cases []struct{ Name, Input, Expected string }
	if err = json.Unmarshal(wire, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("correlation corpus is empty")
	}
	for _, test := range cases {
		t.Run(test.Name, func(t *testing.T) {
			// The binding inputs are derived from the same value, so this test
			// classifies the WIRE VALUE and not an unrelated mismatch.
			review, segment, caller := "", "", ""
			if c, decodeErr := record.DecodeCorrelation([]byte(test.Input)); decodeErr == nil && c.Mode == "review" {
				review, segment, caller = c.ReviewID, c.SegmentID, c.CallerRequestID
			}
			header := http.Header{}
			header.Set(CorrelationHeader, test.Input)
			if caller != "" {
				header.Set(CallerHeader, caller)
			}
			bound, bindErr := bind(header, review, segment)
			if test.Expected == "valid" {
				if bindErr != nil {
					t.Fatalf("valid corpus case refused: %v", bindErr)
				}
				if bound.correlation.Mode == "" {
					t.Fatal("valid corpus case produced no correlation")
				}
				return
			}
			if bindErr == nil {
				t.Fatalf("refused corpus case accepted: %+v", bound.correlation)
			}
			if !errors.Is(bindErr, ErrBinding) {
				t.Fatalf("refusal is not a binding refusal: %v", bindErr)
			}
		})
	}
}
