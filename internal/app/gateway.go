// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"context"
	"time"
)

// gatewayClaimWait bounds the wait for a draining instance to release the
// leaf's live claim. The previous step's gateway holds it until it exits; a
// graceful Klipspringer teardown can spend up to 25 seconds draining its own
// tree, and a dead holder's claim is reclaimed with process identity proof. A
// claim still refused after this bounded wait belongs to a live instance, and
// the step must not start over it.
const gatewayClaimWait = 60 * time.Second

// gatewayAttempt is one start of the gateway: enough of the process to ask what
// it wrote to stderr, which is how a refused claim is recognized.
type gatewayAttempt interface {
	Prefix(channel string) []byte
}

// startGateway starts the gateway, retrying while the leaf's live claim is
// refused. Consecutive steps run back to back — the previous gateway is still
// draining when the next step starts — and a claim refusal at that moment is a
// race with a process that is already exiting, not a conflict with a live one.
// Any other failure, and a claim still refused when the wait is spent, is
// returned unchanged.
func startGateway(ctx context.Context, wait, pause time.Duration, start func() (gatewayAttempt, error), ready func(gatewayAttempt) (any, error)) (gatewayAttempt, any, error) {
	deadline := time.Now().Add(wait)
	for {
		attempt, err := start()
		if err != nil {
			return nil, nil, err
		}
		value, readyErr := ready(attempt)
		if readyErr == nil {
			return attempt, value, nil
		}
		if ctx.Err() != nil || !claimRefused(attempt.Prefix("stderr")) || time.Now().After(deadline) {
			return nil, nil, readyErr
		}
		// The attempt that refused the claim must not linger beside its
		// replacement. Stop it (identity-checked) before starting the next one.
		if stopper, ok := attempt.(interface{ Stop(context.Context) error }); ok {
			stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = stopper.Stop(stopCtx)
			cancel()
		}
		select {
		case <-ctx.Done():
			return nil, nil, readyErr
		case <-time.After(pause):
		}
	}
}

// claimRefused reports the gateway refusing the leaf's live claim. The message
// is the gateway's own, and it names the instance that holds the claim.
func claimRefused(stderr []byte) bool {
	return bytes.Contains(stderr, []byte("live claim refused"))
}
