// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package rawjson

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExactNumbersUnicodeAndArbitraryKeys(t *testing.T) {
	input := []byte(`{"_provider/private":9007199254740993,"decimal":1.2300e+42,"unicode":"\ud83d\ude00","escaped":"\\ud800","slash":"\/"}`)
	v, e := Decode(input)
	if e != nil {
		t.Fatal(e)
	}
	m := v.(map[string]any)
	if m["_provider/private"] != json.Number("9007199254740993") || m["decimal"] != json.Number("1.2300e+42") || m["unicode"] != "😀" {
		t.Fatal("raw value changed")
	}
	b, e := Encode(v)
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(b), "9007199254740993") {
		t.Fatal("rounded number")
	}
}
func TestMalformedRawJSONRefuses(t *testing.T) {
	for _, s := range []string{`{"x":1,"x":2}`, `"\ud800"`, `"\udc00"`, `"\ud800\u1234"`, `[] []`, `[NaN]`, `{"x":01}`, "\"\xff\"", strings.Repeat("[", 130) + strings.Repeat("]", 130)} {
		if v, e := Decode([]byte(s)); e == nil || v != nil {
			t.Fatalf("invalid input accepted: %q", s)
		}
	}
}

func TestEncodeRefusesInvalidUTF8BeforeReplacement(t *testing.T) {
	for _, v := range []any{string([]byte{0xff}), map[string]any{string([]byte{0xff}): "value"}, map[string]any{"key": string([]byte{0xff})}} {
		if _, e := Encode(v); e == nil {
			t.Fatal("invalid UTF-8 silently repaired")
		}
	}
	if _, e := Encode(map[string]any{"key": "valid \uFFFD"}); e != nil {
		t.Fatal("valid replacement character refused", e)
	}
}
