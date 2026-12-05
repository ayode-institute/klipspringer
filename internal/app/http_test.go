// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"context"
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
