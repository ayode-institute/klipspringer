// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package collector acknowledges hooks only after their evidence is durable.
package collector

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ayode-institute/klipspringer/internal/eventkind"
	"github.com/ayode-institute/klipspringer/internal/readtool"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/rawjson"
)

const MaxEventBytes = 16 << 20

var ErrCollector = errors.New("collector evidence operation failed")

type Sink interface {
	Emit(string, any, string) (int64, error)
}
type Collector struct {
	background        context.Context
	cancelBackground  context.CancelFunc
	backgroundThreads sync.WaitGroup
	backgroundStopped bool
	reader            *readtool.Reader
	sink              Sink
	token, run        string
	ctx               context.Context
	cancel            context.CancelFunc
	mu                sync.Mutex
	server            *http.Server
	threads           sync.WaitGroup
	ready             chan struct{}
	readyOnce         sync.Once
	locations         map[string]bool
	failure           error
	closed            bool
	// responder answers a route question. It is installed by the app once the
	// model gateway is up; nil means the endpoint refuses (503) rather than
	// pretending an answer exists.
	responder func(context.Context, []byte) (any, error)
}

func New(parent context.Context, sink Sink, token, run string) (*Collector, error) {
	if parent == nil || sink == nil || token == "" || run == "" {
		return nil, ErrCollector
	}
	ctx, cancel := context.WithCancel(parent)
	background, cancelBackground := context.WithCancel(ctx)
	return &Collector{background: background, cancelBackground: cancelBackground, sink: sink, token: token, run: run, ctx: ctx, cancel: cancel, ready: make(chan struct{}), locations: map[string]bool{}}, nil
}
func (c *Collector) Ready() <-chan struct{} { return c.ready }

// SetResponder installs the route-query responder. It is safe to call after
// Serve: the handler reads the field under the collector mutex.
func (c *Collector) SetResponder(responder func(context.Context, []byte) (any, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.responder = responder
}
func (c *Collector) Failure() error { c.mu.Lock(); defer c.mu.Unlock(); return c.failure }
func (c *Collector) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failure = errors.Join(c.failure, err)
}
func (c *Collector) Emit(kind string, data any, id string) (int64, error) {
	if id == "" {
		var e error
		id, e = owned.RandomID()
		if e != nil {
			return 0, e
		}
	}
	seq, e := c.sink.Emit(kind, data, id)
	if e != nil {
		return seq, e
	}
	if kind == "plugin.ready" {
		c.mu.Lock()
		if m, ok := data.(map[string]any); ok {
			if l, ok := m["location"].(map[string]any); ok {
				if d, ok := l["directory"].(string); ok {
					c.locations[d] = true
				}
			}
		}
		c.mu.Unlock()
		c.readyOnce.Do(func() { close(c.ready) })
	}
	return seq, nil
}
func (c *Collector) PluginAt(path string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.locations[path]
}

// maxEventIDBytes mirrors the store's own bound, checked before the first emit so a
// malformed id is a 400 rather than a fatal emit error.
const maxEventIDBytes = 512

// redactionGapID names the gap that stands in for a refused payload. The original id
// can be up to maxEventIDBytes long, so appending a suffix to it produced an id the
// store then refused — failing the capture through the very path this gap exists to
// prevent. A fixed-width hash is always within the bound, is stable across a plugin
// retry so the gap cannot multiply, and sits in its own namespace so it cannot collide
// with a real plugin id.
const redactionGapPrefix = "redaction-refused:"

func redactionGapID(id string) string {
	sum := sha256.Sum256([]byte(id))
	return redactionGapPrefix + hex.EncodeToString(sum[:])
}

func (c *Collector) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || (r.URL.Path != "/events" && r.URL.Path != "/repository" && r.URL.Path != "/blesbok-events" && r.URL.Path != "/respond") || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+c.token)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/respond" {
		c.serveRespond(w, r)
		return
	}
	if r.URL.Path == "/repository" {
		c.serveRead(w, r)
		return
	}
	if r.URL.Path == "/blesbok-events" {
		c.serveBlesbokEvents(w, r)
		return
	}
	if r.ContentLength < 0 || r.ContentLength > MaxEventBytes {
		http.Error(w, "invalid envelope", http.StatusBadRequest)
		return
	}
	body, e := io.ReadAll(io.LimitReader(r.Body, MaxEventBytes+1))
	if e != nil || len(body) > MaxEventBytes || int64(len(body)) != r.ContentLength {
		http.Error(w, "invalid envelope", http.StatusBadRequest)
		return
	}
	value, e := rawjson.Decode(body)
	if e != nil {
		http.Error(w, "invalid envelope", http.StatusBadRequest)
		return
	}
	m, ok := value.(map[string]any)
	if !ok || len(m) != 4 || m["version"] != json.Number("1") {
		http.Error(w, "invalid envelope", http.StatusBadRequest)
		return
	}
	id, ok1 := m["event_id"].(string)
	kind, ok2 := m["kind"].(string)
	data, present := m["data"]
	// The store refuses an event id longer than 512 bytes, and it does so inside the
	// emit — which is fatal. An over-long id is a malformed envelope, so refuse it here
	// instead of turning a bad request into a dead capture.
	//
	// The gap namespace is RESERVED, not merely conventional: a plugin that chose an id
	// beginning with it could occupy the exact id a later gap needs, and the gap emit
	// would then conflict (fatal) or dedupe into silence (dropping the record). A
	// reserved prefix that is not enforced is a comment, not a guarantee.
	if !ok1 || !ok2 || id == "" || len(id) > maxEventIDBytes || strings.HasPrefix(id, redactionGapPrefix) || !eventkind.Valid(kind) || !present {
		http.Error(w, "invalid envelope", http.StatusBadRequest)
		return
	}
	seq, e := c.Emit(kind, data, id)
	if errors.Is(e, redact.ErrInvalid) {
		// The payload could not be redacted, so it must not be written — every other
		// path here does exactly that. It must not take the capture down either: one
		// unredactable tool result would end the whole run with a teardown error that
		// names nothing. Record the refusal as a gap, under a deterministic id so a
		// plugin retry of the same event does not multiply it, and acknowledge.
		seq, e = c.Emit("collector.gap", map[string]any{
			"source":      "event-redaction",
			"reason":      "redaction-refused",
			"recoverable": false,
			"eventKind":   kind,
		}, redactionGapID(id))
	}
	if e != nil {
		c.fail(fmt.Errorf("%w: emit %s (%s): %v", ErrCollector, kind, id, e))
		http.Error(w, "capture failed", http.StatusServiceUnavailable)
		return
	}
	result, e := json.Marshal(map[string]any{"run": c.run, "sequence": seq})
	if e != nil {
		http.Error(w, "capture failed", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", fmt.Sprint(len(result)))
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write(result)
}

// maxBlesbokBatchBytes bounds one blesbok event batch: one journal line and its
// envelope, well inside the capture bound.
const maxBlesbokBatchBytes = 1 << 20

// blesbokEventKind is how a gateway's journal line is recorded in this run.
const blesbokEventKind = "blesbok.event"

// serveBlesbokEvents accepts blesbok's own record stream: the journal lines that
// gateway committed, one per posting. The digest is re-verified here, so this
// receiver never stores a line it cannot prove matches what was sent, and the
// event id is derived from that digest, so a retry is idempotent rather than a
// duplicate. Nothing about the line is interpreted: it is stored as the sender
// wrote it.
// serveRespond hands one question to the installed responder and returns its
// decision. The request and the response are validated by the responder; this
// handler bounds the body and never invents an answer.
func (c *Collector) serveRespond(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength < 0 || r.ContentLength > MaxEventBytes {
		http.Error(w, "invalid question", http.StatusBadRequest)
		return
	}
	body, e := io.ReadAll(io.LimitReader(r.Body, MaxEventBytes+1))
	if e != nil || len(body) > MaxEventBytes || int64(len(body)) != r.ContentLength {
		http.Error(w, "invalid question", http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	responder := c.responder
	c.mu.Unlock()
	if responder == nil {
		http.Error(w, "responder unavailable", http.StatusServiceUnavailable)
		return
	}
	response, e := responder(r.Context(), body)
	if e != nil {
		http.Error(w, e.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

func (c *Collector) serveBlesbokEvents(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength < 0 || r.ContentLength > maxBlesbokBatchBytes {
		http.Error(w, "invalid batch", http.StatusBadRequest)
		return
	}
	body, e := io.ReadAll(io.LimitReader(r.Body, maxBlesbokBatchBytes+1))
	if e != nil || int64(len(body)) != r.ContentLength || len(body) > maxBlesbokBatchBytes {
		http.Error(w, "invalid batch", http.StatusBadRequest)
		return
	}
	var batch struct {
		Version int    `json:"version"`
		Run     string `json:"run"`
		HostID  string `json:"hostId"`
		Events  string `json:"events"`
		Bytes   int    `json:"bytes"`
		SHA256  string `json:"sha256"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if e := decoder.Decode(&batch); e != nil || decoder.More() {
		http.Error(w, "invalid batch", http.StatusBadRequest)
		return
	}
	sum := sha256.Sum256([]byte(batch.Events))
	if batch.Version != 1 || batch.Run == "" || batch.HostID == "" || batch.Events == "" ||
		batch.Bytes != len(batch.Events) || !strings.EqualFold(batch.SHA256, hex.EncodeToString(sum[:])) {
		http.Error(w, "invalid batch", http.StatusBadRequest)
		return
	}
	// The line is decoded with the raw-JSON value model, not encoding/json's:
	// encoding/json yields float64 numbers, and the redactor refuses anything that
	// is not nil, bool, string, json.Number, map or slice. Decoding with
	// json.Unmarshal here made every record fail redaction — 10,814 of 10,814 lines
	// of a measured run — because the first number in the line was a float64.
	line, e := rawjson.Decode([]byte(strings.TrimSpace(batch.Events)))
	if e != nil {
		http.Error(w, "invalid batch", http.StatusBadRequest)
		return
	}
	seq, e := c.Emit(blesbokEventKind, map[string]any{
		"run":    batch.Run,
		"hostId": batch.HostID,
		"line":   line,
		"sha256": strings.ToLower(batch.SHA256),
	}, "blesbok:"+strings.ToLower(batch.SHA256))
	if e != nil {
		c.fail(fmt.Errorf("%w: emit blesbok event: %v", ErrCollector, e))
		http.Error(w, "capture failed", http.StatusServiceUnavailable)
		return
	}
	result, e := json.Marshal(map[string]any{"run": c.run, "sequence": seq})
	if e != nil {
		http.Error(w, "capture failed", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", fmt.Sprint(len(result)))
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write(result)
}

func (c *Collector) Start(port int) (string, error) {
	if port < 0 || port > 65535 {
		return "", ErrCollector
	}
	listener, e := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if e != nil {
		return "", e
	}
	base, e := c.Serve(listener)
	if e != nil {
		_ = listener.Close()
		return "", e
	}
	return base, e
}

// Reserve binds a loopback socket without serving on it and reports the base
// URL it will answer on. A bound socket still completes handshakes, so a
// process that is handed this URL early waits in the accept queue instead of
// being refused: the caller can publish the endpoint before the collector
// exists and pass the listener to Serve once it does.
func Reserve() (net.Listener, string, error) {
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return nil, "", e
	}
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok || !address.IP.IsLoopback() {
		_ = listener.Close()
		return nil, "", ErrCollector
	}
	return listener, "http://" + address.String(), nil
}

// Serve starts the collector on an already-bound loopback listener and returns
// its base URL. It refuses a listener that is not loopback: this receiver holds
// a run's evidence, and only this host may post to it.
func (c *Collector) Serve(listener net.Listener) (string, error) {
	if listener == nil {
		return "", ErrCollector
	}
	if address, ok := listener.Addr().(*net.TCPAddr); !ok || !address.IP.IsLoopback() {
		return "", ErrCollector
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.server != nil {
		return "", ErrCollector
	}
	c.server = &http.Server{Handler: http.HandlerFunc(c.serve), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 2 * time.Second, MaxHeaderBytes: 64 << 10, BaseContext: func(net.Listener) context.Context { return c.ctx }}
	c.threads.Add(1)
	go func() {
		defer c.threads.Done()
		e := c.server.Serve(listener)
		if e != nil && !errors.Is(e, http.ErrServerClosed) {
			c.fail(ErrCollector)
		}
	}()
	return "http://" + listener.Addr().String(), nil
}
func endpoint(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return nil, ErrCollector
	}
	if u.Hostname() != "127.0.0.1" && u.Hostname() != "::1" && u.Hostname() != "localhost" {
		return nil, ErrCollector
	}
	return u, nil
}
func (c *Collector) Stream(base, password string) error {
	u, e := endpoint(base)
	if e != nil {
		return e
	}
	u.Path = "/api/event"
	c.mu.Lock()
	if c.closed || c.backgroundStopped {
		c.mu.Unlock()
		return ErrCollector
	}
	c.backgroundThreads.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.backgroundThreads.Done()
		transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, ResponseHeaderTimeout: 3 * time.Second, DisableKeepAlives: true}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		for c.background.Err() == nil {
			e := c.streamOnce(client, u.String(), password)
			if c.background.Err() != nil {
				return
			}
			if e != nil {
				if _, emitErr := c.Emit("collector.gap", map[string]any{"source": "volatile-event-stream", "reason": "stream-ended-or-refused", "recoverable": false}, ""); emitErr != nil {
					c.fail(ErrCollector)
					return
				}
			}
			timer := time.NewTimer(time.Second)
			select {
			case <-c.background.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
	return nil
}
func (c *Collector) streamOnce(client *http.Client, endpoint, password string) error {
	request, e := http.NewRequestWithContext(c.background, "GET", endpoint, nil)
	if e != nil {
		return e
	}
	request.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("opencode:"+password)))
	response, e := client.Do(request)
	if e != nil {
		return e
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return ErrCollector
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4096), MaxEventBytes)
	var event bytes.Buffer
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			if event.Len() > 0 {
				if _, e = c.Emit("live.event", map[string]any{"sse": event.String()}, ""); e != nil {
					return e
				}
				event.Reset()
			}
			continue
		}
		if event.Len()+len(line)+1 > MaxEventBytes {
			return ErrCollector
		}
		event.Write(line)
		event.WriteByte('\n')
	}
	if scanner.Err() != nil {
		return scanner.Err()
	}
	if event.Len() > 0 {
		return ErrCollector
	}
	return io.EOF
}
func (c *Collector) Close(ctx context.Context) error {
	if ctx == nil {
		return ErrCollector
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	server := c.server
	c.mu.Unlock()
	c.cancel()
	var e error
	if server != nil {
		e = server.Shutdown(ctx)
		if e != nil {
			e = errors.Join(e, server.Close())
		}
	}
	done := make(chan struct{})
	go func() { c.threads.Wait(); c.backgroundThreads.Wait(); close(done) }()
	select {
	case <-done:
		return errors.Join(e, c.Failure())
	case <-ctx.Done():
		return errors.Join(e, ctx.Err())
	}
}

// JSONRequest bounds a complete API exchange and refuses redirects to another endpoint.
type HTTPStatusError struct{ Status int }

func (e *HTTPStatusError) Error() string { return fmt.Sprintf("native API status %d", e.Status) }
func JSONRequest(ctx context.Context, base, path, password string) (any, error) {
	u, e := endpoint(base)
	if e != nil || !strings.HasPrefix(path, "/api/") {
		return nil, ErrCollector
	}
	relative, e := url.Parse(path)
	if e != nil || relative.IsAbs() || relative.Host != "" || relative.Fragment != "" {
		return nil, ErrCollector
	}
	u.Path = relative.Path
	u.RawPath = relative.RawPath
	u.RawQuery = relative.RawQuery
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return nil, e
	}
	req.SetBasicAuth("opencode", password)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, &HTTPStatusError{Status: response.StatusCode}
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, rawjson.MaxBytes+1))
	if e != nil || len(raw) > rawjson.MaxBytes {
		return nil, ErrCollector
	}
	return rawjson.Decode(raw)
}

// Poll records recoverable API gaps while keeping volatile-stream gaps separate.
func (c *Collector) Poll(reconcile func(context.Context) error) error {
	if reconcile == nil {
		return ErrCollector
	}
	c.mu.Lock()
	if c.closed || c.backgroundStopped {
		c.mu.Unlock()
		return ErrCollector
	}
	c.backgroundThreads.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.backgroundThreads.Done()
		failed := false
		for c.background.Err() == nil {
			err := reconcile(c.background)
			if c.background.Err() != nil {
				return
			}
			if err != nil {
				failed = true
				_, err = c.Emit("collector.gap", map[string]any{"source": "api", "reason": "reconciliation-failed", "recoverable": true}, "")
			} else if failed {
				failed = false
				_, err = c.Emit("collector.recovered", map[string]any{"source": "api"}, "")
			}
			if err != nil {
				c.fail(ErrCollector)
				return
			}
			timer := time.NewTimer(time.Second)
			select {
			case <-c.background.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
	return nil
}

// StopBackground joins polling/SSE while leaving HTTP available for final hooks.
func (c *Collector) StopBackground(ctx context.Context) error {
	c.mu.Lock()
	c.backgroundStopped = true
	c.mu.Unlock()
	c.cancelBackground()
	done := make(chan struct{})
	go func() { c.backgroundThreads.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func ValidateEndpoint(raw string) error { _, e := endpoint(raw); return e }
