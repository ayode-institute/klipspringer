// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapOutputLimitsRefuseTruncation(t *testing.T) {
	for _, script := range []string{"head -c 4194305 /dev/zero", "head -c 65537 /dev/zero >&2"} {
		if _, err := command(context.Background(), map[string]string{"PATH": "/usr/bin:/bin"}, "/bin/sh", "-c", script); err == nil || !strings.Contains(err.Error(), "bounded limit") {
			t.Fatalf("oversized output accepted: %v", err)
		}
	}
	b, err := command(context.Background(), map[string]string{}, "/bin/sh", "-c", "printf '{\"ok\":true}'")
	if err != nil || string(b) != `{"ok":true}` {
		t.Fatalf("valid reply rejected: %q %v", b, err)
	}
	var output = boundedOutput{remaining: 3}
	if n, err := output.Write([]byte("abcdef")); n != 6 || err != nil || !output.exceeded || !bytes.Equal(output.Bytes(), []byte("abc")) {
		t.Fatal("bounded output retention")
	}
}

// A required command's stderr is the reason it failed. A refused live claim is
// one line on stderr; an error that reports only the exit status discards the
// only fact the operator needs.
func TestCommandReportsStderr(t *testing.T) {
	_, err := command(context.Background(), map[string]string{"PATH": "/usr/bin:/bin"},
		"/bin/sh", "-c", "echo 'blesbok: agent-log: live claim refused: leaf is held by a live instance' >&2; exit 1")
	if err == nil || !strings.Contains(err.Error(), "live claim refused") {
		t.Fatalf("the command error discarded stderr: %v", err)
	}
}

// Consecutive steps run back to back. A claim refused while the previous
// gateway drains is a race, not a conflict with a live instance, so the
// bootstrap command waits for the claim instead of failing the step.
func TestCommandRetryingClaimWaitsForTheDrainingInstance(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "attempt")
	script := fmt.Sprintf(
		"if [ ! -e %q ]; then echo 'blesbok: agent-log: live claim refused: leaf is held by a live instance' >&2; : > %q; exit 1; fi; printf ok",
		counter, counter)
	out, err := commandRetryingClaim(context.Background(), map[string]string{"PATH": "/usr/bin:/bin"}, "/bin/sh", "-c", script)
	if err != nil || string(out) != "ok" {
		t.Fatalf("the claim retry did not proceed after the drain: %q %v", out, err)
	}
}
