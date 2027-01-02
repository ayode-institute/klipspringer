// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"time"

	"github.com/ayode-institute/klipspringer/owned"
)

// watchLaunchParent cancels a run when the parent process it was launched by
// disappears or the PID is reused by another process. The identity is compared
// by boot id and start ticks, never by PID existence alone.
func watchLaunchParent(ctx context.Context, cancel context.CancelFunc, parent owned.Identity, interval time.Duration) {
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !parent.Alive() {
				cancel()
				return
			}
		}
	}
}
