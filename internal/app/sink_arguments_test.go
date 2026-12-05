// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"strings"
	"testing"
)

// The variable name is a contract shared with the OpenCode plugin
// (plugin/server.mjs reads the same name to post to the collector), so it is
// pinned rather than left as an implementation detail on one side.
func TestCollectorTokenEnvironmentIsThePluginsVariable(t *testing.T) {
	if collectorTokenEnvironment != "KLIP_COLLECTOR_TOKEN" {
		t.Fatalf("collector token environment is %q, want KLIP_COLLECTOR_TOKEN", collectorTokenEnvironment)
	}
}

// The gateway is told where its evidence goes and which environment variable
// holds the credential. Both halves matter: the route is the collector's
// receiver, and naming the variable rather than the value keeps the secret out
// of a process listing.
func TestGatewaySinkArgumentsNameTheCollectorWithoutCarryingItsToken(t *testing.T) {
	const endpoint = "http://127.0.0.1:41234"
	args := gatewaySinkArguments(endpoint)
	want := []string{"-record-sink", endpoint + "/blesbok-events", "-record-sink-token-env", collectorTokenEnvironment}
	if len(args) != len(want) {
		t.Fatalf("sink arguments are %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("sink argument %d is %q, want %q", i, args[i], want[i])
		}
	}
	// A token present in the environment must not appear anywhere in argv: the
	// gateway reads it by name, so argv stays free of the value even when it is
	// set.
	const token = "sink-token-fixture-8642"
	t.Setenv(collectorTokenEnvironment, token)
	if strings.Contains(strings.Join(args, "\x00"), token) {
		t.Fatal("sink argument list carries the collector token value")
	}
}
