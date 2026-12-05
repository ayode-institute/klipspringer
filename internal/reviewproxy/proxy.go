// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package reviewproxy binds native HTTP calls to one immutable review segment.
package reviewproxy

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"github.com/ayode-institute/klipspringer/internal/collector"
	"github.com/ayode-institute/klipspringer/internal/record"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/rawjson"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

const CorrelationHeader = "X-Klipspringer-Correlation"
const CallerHeader = "X-Klipspringer-Call-Id"

var ErrBinding = errors.New("native gateway correlation binding refused")

type Sink interface {
	Emit(string, any, string) (int64, error)
}
type Server struct {
	http      *http.Server
	transport *http.Transport
	done      chan struct{}
	mu        sync.Mutex
	failure   error
}
type call struct {
	id          string
	correlation record.Correlation
}
type callKey struct{}

func Start(target, token, review, segment string, sink Sink) (*Server, string, error) {
	if token == "" || sink == nil || collector.ValidateEndpoint(target) != nil {
		return nil, "", ErrBinding
	}
	base, _ := url.Parse(target)
	if base.Path != "" && base.Path != "/" {
		return nil, "", ErrBinding
	}
	if review != "" || segment != "" {
		if (record.Correlation{Version: 1, Mode: "review", ReviewID: review, SegmentID: segment, CallerRequestID: "validation-only"}).Validate() != nil {
			return nil, "", ErrBinding
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	server := &Server{transport: transport, done: make(chan struct{})}
	persist := func(kind string, c call, extra map[string]any) error {
		if extra == nil {
			extra = map[string]any{}
		}
		extra["callID"] = c.id
		extra["correlation"] = c.correlation
		wire, err := json.Marshal(extra)
		var data any
		if err == nil {
			data, err = rawjson.Decode(wire)
		}
		if err == nil {
			_, err = sink.Emit(kind, data, "gateway:"+c.id+":"+kind)
		}
		if err != nil {
			server.mu.Lock()
			server.failure = errors.Join(server.failure, err)
			server.mu.Unlock()
		}
		return err
	}
	proxy := &httputil.ReverseProxy{Transport: transport, FlushInterval: -1,
		Rewrite: func(req *httputil.ProxyRequest) {
			req.SetURL(base)
			// ReverseProxy removes fields named by Connection before Rewrite.
			// Rebuild trusted authentication and binding from owned state here.
			req.Out.Header.Set("Authorization", "Bearer "+token)
			if c, ok := req.In.Context().Value(callKey{}).(call); ok {
				wire, _ := json.Marshal(c.correlation)
				req.Out.Header.Set(CorrelationHeader, string(wire))
				req.Out.Header.Set(CallerHeader, c.id)
			}
		},
		ModifyResponse: func(response *http.Response) error {
			c, ok := response.Request.Context().Value(callKey{}).(call)
			if !ok {
				return nil
			}
			return persist("model.gateway.response", c, map[string]any{"blesbokRequestID": response.Header.Get("X-Modelrouter-Request-Id"), "status": response.StatusCode})
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if c, ok := r.Context().Value(callKey{}).(call); ok {
				_ = persist("model.gateway.error", c, map[string]any{"reason": "upstream-or-capture-failure"})
			}
			http.Error(w, "native gateway request failed", http.StatusBadGateway)
		},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "unauthorized", 401)
			return
		}
		if r.URL.RawQuery != "" || !((r.Method == "GET" && r.URL.Path == "/v1/models") || (r.Method == "POST" && r.URL.Path == "/v1/chat/completions")) {
			http.Error(w, "unsupported native gateway route", 404)
			return
		}
		if r.URL.Path == "/v1/models" {
			proxy.ServeHTTP(w, r)
			return
		}
		c, err := bind(r.Header, review, segment)
		if err != nil {
			http.Error(w, "invalid native correlation", 400)
			return
		}
		if err = persist("model.gateway.request", c, nil); err != nil {
			http.Error(w, "capture unavailable", 503)
			return
		}
		r = r.Clone(context.WithValue(r.Context(), callKey{}, c))
		proxy.ServeHTTP(w, r)
	})
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, "", err
	}
	server.http = &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		defer close(server.done)
		if err := server.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			server.mu.Lock()
			server.failure = errors.Join(server.failure, err)
			server.mu.Unlock()
		}
	}()
	return server, "http://" + listener.Addr().String(), nil
}
func bind(h http.Header, review, segment string) (call, error) {
	var values, ids []string
	for key, rows := range h {
		if strings.EqualFold(key, CorrelationHeader) {
			values = append(values, rows...)
		}
		if strings.EqualFold(key, CallerHeader) {
			ids = append(ids, rows...)
		}
	}
	if len(values) > 1 || len(ids) > 1 {
		return call{}, ErrBinding
	}
	id := ""
	if len(ids) == 1 {
		id = ids[0]
	}
	if len(values) == 1 {
		c, err := record.DecodeCorrelation([]byte(values[0]))
		if err != nil {
			return call{}, ErrBinding
		}
		if c.Mode == "review" {
			if c.ReviewID != review || c.SegmentID != segment || id != c.CallerRequestID {
				return call{}, ErrBinding
			}
			return call{id, c}, nil
		}
		if review != "" {
			return call{}, ErrBinding
		}
	}
	if id == "" {
		var err error
		id, err = owned.RandomID()
		if err != nil {
			return call{}, err
		}
	}
	// Validate the caller identifier without inventing an attributed registry row.
	if (record.Correlation{Version: 1, Mode: "review", ReviewID: "validation", SegmentID: "validation", CallerRequestID: id}).Validate() != nil {
		return call{}, ErrBinding
	}
	c := record.Correlation{Version: 1, Mode: "unattributed", Reason: "not-supplied"}
	if review != "" {
		c = record.Correlation{Version: 1, Mode: "review", ReviewID: review, SegmentID: segment, CallerRequestID: id}
	}
	return call{id, c}, nil
}
func (s *Server) Close(ctx context.Context) error {
	err := s.http.Shutdown(ctx)
	if err != nil {
		err = errors.Join(err, s.http.Close())
	}
	<-s.done
	s.transport.CloseIdleConnections()
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.Join(err, s.failure)
}
