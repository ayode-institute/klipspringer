// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeGateway struct{ stderr string }

func (f fakeGateway) Prefix(channel string) []byte {
	if channel != "stderr" {
		return nil
	}
	return []byte(f.stderr)
}

// A refused live claim is retried: the previous step's gateway is draining and
// releases the claim as it exits. Anything else is returned at once, and so is a
// claim that stays refused.
func TestStartGatewayRetriesARefusedClaim(t *testing.T) {
	claim := fakeGateway{stderr: "blesbok: agent-log: live claim refused: /registry/_locks/leaf is held by a live instance\n"}
	other := fakeGateway{stderr: "blesbok: validation report is missing\n"}

	attempts := 0
	start := func() (gatewayAttempt, error) { return claim, nil }
	ready := func(gatewayAttempt) (any, error) {
		attempts++
		if attempts < 3 {
			return nil, errors.New("the gateway exited before it was ready")
		}
		return "ready", nil
	}
	attempt, value, err := startGateway(context.Background(), 500*time.Millisecond, 10*time.Millisecond, start, ready)
	if err != nil || value != "ready" || attempt != claim || attempts != 3 {
		t.Fatalf("startGateway = %v %v %v after %d attempts", attempt, value, err, attempts)
	}

	// A failure that is not a claim refusal is not retried.
	attempts = 0
	start = func() (gatewayAttempt, error) { return other, nil }
	if _, _, err := startGateway(context.Background(), 500*time.Millisecond, 10*time.Millisecond, start, ready); err == nil || attempts != 1 {
		t.Fatalf("a different failure was retried: %v after %d attempts", err, attempts)
	}

	// A claim refused for longer than the wait is reported, not waited out.
	attempts = 0
	start = func() (gatewayAttempt, error) { return claim, nil }
	_, _, err = startGateway(context.Background(), 100*time.Millisecond, 10*time.Millisecond, start, func(gatewayAttempt) (any, error) {
		attempts++
		return nil, errors.New("still refused")
	})
	if err == nil || !strings.Contains(err.Error(), "still refused") {
		t.Fatalf("a claim that stayed refused = %v", err)
	}
	if attempts < 2 {
		t.Fatalf("the claim was not retried: %d attempts", attempts)
	}
}

// The predicate is the gateway's own words, so it must match them and little
// else.
type stopRecordingGateway struct {
	fakeGateway
	stops int
}

func (g *stopRecordingGateway) Stop(context.Context) error {
	g.stops++
	return nil
}

// A refused attempt is stopped (identity-checked) before the retry starts a
// replacement process, so a failed attempt cannot linger beside it.
func TestStartGatewayStopsARefusedAttemptBeforeRetrying(t *testing.T) {
	attempt := &stopRecordingGateway{fakeGateway: fakeGateway{stderr: "blesbok: agent-log: live claim refused: held\n"}}
	attempts := 0
	_, _, err := startGateway(context.Background(), 500*time.Millisecond, time.Millisecond,
		func() (gatewayAttempt, error) { return attempt, nil },
		func(gatewayAttempt) (any, error) {
			attempts++
			if attempts < 2 {
				return nil, errors.New("the gateway exited before it was ready")
			}
			return "ready", nil
		})
	if err != nil || attempts != 2 {
		t.Fatalf("startGateway = %v after %d attempts", err, attempts)
	}
	if attempt.stops != 1 {
		t.Fatalf("refused attempt stops = %d, want 1", attempt.stops)
	}
}

func TestClaimRefused(t *testing.T) {
	if !claimRefused([]byte("blesbok: agent-log: live claim refused: /x is held by a live instance\n")) {
		t.Fatal("a refused claim was not recognized")
	}
	if claimRefused([]byte("blesbok: validation report is missing\n")) {
		t.Fatal("an unrelated failure was read as a refused claim")
	}
}
