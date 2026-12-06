// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"os"
	"strings"
	"testing"
)

// The collector must be serving before the gateway is launched. When it was not,
// the gateway's first sink post waited for a reply nobody could send, the ready
// file was never written, and the run hung instead of failing: a bound socket
// with no acceptor queues the connection and then waits. A comment cannot hold
// that ordering, so this reads the source and refuses a reversal.
func TestTheCollectorServesBeforeTheGatewayLaunches(t *testing.T) {
	source, err := os.ReadFile("run.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	serve := strings.Index(text, "c.Serve(sinkListener)")
	launch := strings.Index(text, `process.Start(self, "blesbok"`)
	if serve < 0 {
		t.Fatal("run.go no longer starts the collector with c.Serve(sinkListener); this guard must be updated with the code it guards")
	}
	if launch < 0 {
		t.Fatal(`run.go no longer launches the gateway with process.Start(self, "blesbok"` + `); this guard must be updated with the code it guards`)
	}
	if serve > launch {
		t.Fatal("the collector is started after the gateway is launched: the gateway's first sink post cannot be answered, and the run hangs instead of failing")
	}
}
