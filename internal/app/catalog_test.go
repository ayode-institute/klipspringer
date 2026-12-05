// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/ayode-institute/klipspringer/internal/collector"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type catalogSink struct{}

func (catalogSink) Emit(string, any, string) (int64, error) { return 1, nil }
func TestBaseCatalogReadinessRefusesMismatch(t *testing.T) {
	for _, tt := range []struct {
		name, body    string
		ready, accept bool
	}{
		{"valid", `{"data":[{"providerID":"blesbok","id":"reviewer/model"}]}`, true, true},
		{"missing-base-ack", `{"data":[{"providerID":"blesbok","id":"reviewer/model"}]}`, false, false},
		{"foreign-provider", `{"data":[{"providerID":"blesbok","id":"reviewer/model"},{"providerID":"outside","id":"model"}]}`, true, false},
		{"missing-model", `{"data":[{"providerID":"blesbok","id":"wrong"}]}`, true, false},
		{"malformed", `{"data":{}}`, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, err := collector.New(context.Background(), catalogSink{}, "synthetic-token", "synthetic-run")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close(context.Background())
			if tt.ready {
				if _, err = c.Emit("plugin.ready", map[string]any{"location": map[string]any{"directory": "/synthetic/base"}}, "ready"); err != nil {
					t.Fatal(err)
				}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/model" || r.URL.Query().Get("location[directory]") != "/synthetic/base" || r.Header.Get("Authorization") != "synthetic-auth" {
					t.Error("wrong base catalog request")
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
			_, err = waitBaseCatalog(ctx, nil, c, server.URL, "synthetic-auth", "/synthetic/base", "blesbok", "reviewer/model")
			if (err == nil) != tt.accept {
				t.Fatal("readiness mismatch", err)
			}
			if !tt.accept && tt.name != "malformed" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("parent initialization budget not retained", err)
			}
		})
	}
}
func TestInitializationWaitHasThirtySecondChildBudget(t *testing.T) {
	_, err := waitFor(context.Background(), nil, func(ctx context.Context) (any, bool, error) {
		deadline, ok := ctx.Deadline()
		remaining := time.Until(deadline)
		if !ok || remaining <= 29*time.Second || remaining > 30*time.Second {
			t.Fatal("wrong initialization budget", remaining)
		}
		return true, true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
