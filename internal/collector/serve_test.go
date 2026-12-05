// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package collector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A caller that must publish the collector's endpoint before the collector
// exists binds the socket first. The window between the two is real: the
// gateway starts before the run's capture engine is constructed, so its first
// postings arrive with nobody accepting yet. They must wait, not fail — a
// refused connection is a sink failure, and a sink failure is evidence that
// silently never arrives.
//
// The posting is a real gateway batch, so the route, the digest check and the
// delayed accept are exercised together.
func TestReservedEndpointQueuesPostingsUntilServed(t *testing.T) {
	sink := &fakeSink{}
	c, e := New(context.Background(), sink, "token", "run")
	if e != nil {
		t.Fatal(e)
	}
	listener, base, e := Reserve()
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c.Close(ctx)
	})
	if !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatalf("reserved endpoint is not loopback: %q", base)
	}
	type reply struct {
		status int
		body   string
		err    error
	}
	line := `{"collection":"gateway","data":{"listener":"127.0.0.1:1","pid":42}}` + "\n"
	sum := sha256.Sum256([]byte(line))
	batch, e := json.Marshal(map[string]any{
		"version": 1,
		"run":     "host/2026-12-04/12-00-00-42-assistant",
		"hostId":  "fixture-host",
		"events":  line,
		"bytes":   len(line),
		"sha256":  hex.EncodeToString(sum[:]),
	})
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan reply, 1)
	go func() {
		req, e := http.NewRequest("POST", base+"/blesbok-events", bytes.NewReader(batch))
		if e != nil {
			done <- reply{err: e}
			return
		}
		req.Header.Set("Authorization", "Bearer token")
		res, e := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if e != nil {
			done <- reply{err: e}
			return
		}
		b := make([]byte, 1<<12)
		n, _ := res.Body.Read(b)
		res.Body.Close()
		done <- reply{status: res.StatusCode, body: string(b[:n])}
	}()
	// Nothing is accepting yet. A closed port answers immediately with a
	// refusal; a bound one holds the connection in the accept queue.
	select {
	case r := <-done:
		t.Fatalf("posting did not queue before Serve: status=%d err=%v", r.status, r.err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, e := c.Serve(listener); e != nil {
		t.Fatal(e)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("queued posting failed: %v", r.err)
		}
		if r.status != http.StatusAccepted {
			t.Fatalf("queued posting status %d: %s", r.status, r.body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("queued posting never completed after Serve")
	}
	if sink.count() != 1 || sink.events[0] != blesbokEventKind {
		t.Fatalf("queued posting was not recorded as a gateway record: %v", sink.events)
	}
}

// The collector holds a run's evidence, so it refuses a listener that is not
// loopback rather than widening what can reach it.
func TestServeRefusesNonLoopbackListener(t *testing.T) {
	listener, e := net.Listen("tcp", ":0")
	if e != nil {
		t.Skipf("cannot bind a wildcard socket here: %v", e)
	}
	defer listener.Close()
	if address, ok := listener.Addr().(*net.TCPAddr); !ok || address.IP.IsLoopback() {
		t.Skipf("resolved to a loopback address: %v", listener.Addr())
	}
	c, e := New(context.Background(), &fakeSink{}, "token", "run")
	if e != nil {
		t.Fatal(e)
	}
	if _, e := c.Serve(listener); !errors.Is(e, ErrCollector) {
		t.Fatalf("Serve accepted a non-loopback listener: %v", e)
	}
	if c.server != nil {
		t.Fatal("Serve armed a server on a refused listener")
	}
}
