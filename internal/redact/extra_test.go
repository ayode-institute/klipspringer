// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package redact

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestTextSensitiveValuesAndNumericWhitelist(t *testing.T) {
	r := NewRedactor(nil)
	input := map[string]any{"ordinary": "Authorization: Bearer fixture-auth password=fixture-password", "arbitrary_tokens": json.Number("123456789"), "input_tokens": json.Number("3"), "inputTokens": "fixture-secret"}
	v, e := r.Clean(input)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(v)
	if bytes.Contains(b, []byte("fixture-")) || bytes.Contains(b, []byte("123456789")) || !bytes.Contains(b, []byte(`"input_tokens":3`)) {
		t.Fatalf("incorrect redaction: %s", b)
	}
}
func TestDirectMalformedFrameHasNoPersistableValue(t *testing.T) {
	v, e := NewRedactor(nil).Clean("data: {\"password\":\"fixture\"\n\n")
	if e == nil || v != nil {
		t.Fatal("malformed frame retained")
	}
}
func TestJSONEscapedUnicodeAndURLSecretVariants(t *testing.T) {
	s := "fixture/雪 value"
	r := NewRedactor([]string{s})
	for _, v := range []string{`fixture/\u96ea value`, "fixture%2F%E9%9B%AA%20value", "fixture%2F%E9%9B%AA+value"} {
		if strings.Contains(string(r.Bytes([]byte(v))), v) {
			t.Fatal("encoded secret retained")
		}
	}
}
