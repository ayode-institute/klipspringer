// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/rawjson"
)

func TestNumericNativeSettingIsNotAGlobalSecret(t *testing.T) {
	t.Setenv("QWEN_CODE_MAX_OUTPUT_TOKENS", "246819")
	r := Redactor("")
	clean, err := r.Clean(map[string]any{"inputTokens": json.Number("246819"), "cacheReadInputTokens": json.Number("17"), "max_output_tokens": json.Number("246819"), "text": "ordinary identifier 246819", "sessionTokens": "synthetic-secret"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := rawjson.Encode(clean)
	if err != nil || !strings.Contains(string(b), `"cacheReadInputTokens":17`) || !strings.Contains(string(b), "ordinary identifier 246819") || strings.Contains(string(b), "synthetic-secret") {
		t.Fatalf("count/credential classification: %s %v", b, err)
	}
	if text := string(Redactor("QWEN_CODE_MAX_OUTPUT_TOKENS").Bytes([]byte("credential 246819"))); strings.Contains(text, "246819") {
		t.Fatal("explicit secret declaration did not override count exception")
	}
	t.Setenv("QWEN_CODE_MAX_OUTPUT_TOKENS", "synthetic-not-a-count")
	if text := string(Redactor("").Bytes([]byte("synthetic-not-a-count"))); strings.Contains(text, "synthetic-not-a-count") {
		t.Fatal("nonnumeric setting escaped redaction")
	}
}
