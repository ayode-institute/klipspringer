// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Draft acceptance tests: API not implemented, not compiled, not passing evidence.
package redact

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/rawjson"
)

func TestStructuredSecretsPreserveUsageAndExactNumbers(t *testing.T) {
	input := map[string]any{
		"authorization": "Bearer fixture-token", "password": "fixture-password",
		"api_key": "fixture-key", "input_tokens": json.Number("9007199254740993"),
		"outputTokens": json.Number("17"), "ordinary": "雪 <>& \u2028",
		"nested": []any{map[string]any{"credential": "fixture-credential"}},
	}
	clean, err := NewRedactor(nil).Clean(input)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(clean)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"fixture-token", "fixture-password", "fixture-key", "fixture-credential"} {
		if bytes.Contains(body, []byte(secret)) {
			t.Fatalf("secret retained: %s", secret)
		}
	}
	if !bytes.Contains(body, []byte(`"input_tokens":9007199254740993`)) || !bytes.Contains(body, []byte(`"outputTokens":17`)) {
		t.Fatalf("usage changed: %s", body)
	}
	if input["password"] != "fixture-password" {
		t.Fatal("redaction mutated caller-owned input")
	}
}

func TestKnownSecretEncodingVariants(t *testing.T) {
	secret := "fixture-quote\"/雪%token"
	encoded, _ := json.Marshal(secret)
	variants := []string{secret, string(encoded[1 : len(encoded)-1]), url.QueryEscape(secret), url.PathEscape(secret), base64.StdEncoding.EncodeToString([]byte(secret))}
	for _, value := range variants {
		t.Run(value, func(t *testing.T) {
			out := NewRedactor([]string{secret}).Bytes([]byte("prefix " + value + " suffix"))
			if bytes.Contains(out, []byte(value)) {
				t.Fatalf("encoded secret retained: %q", out)
			}
			if !bytes.Contains(out, []byte("prefix ")) || !bytes.Contains(out, []byte(" suffix")) {
				t.Fatalf("unrelated text lost: %q", out)
			}
		})
	}
}

func TestNestedJSONRedactionKeepsValidJSON(t *testing.T) {
	nested := `{"source":"func close() { c.password = \"\" }","password":"fixture-password","count":9007199254740993}`
	clean, err := NewRedactor(nil).Clean(map[string]any{"body": nested})
	if err != nil {
		t.Fatal(err)
	}
	text, ok := clean.(map[string]any)["body"].(string)
	if !ok {
		t.Fatal("nested JSON string changed wire type")
	}
	var result map[string]any
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		t.Fatalf("nested JSON corrupted: %v", err)
	}
	if result["count"] != json.Number("9007199254740993") {
		t.Fatal("exact number changed")
	}
	if strings.Contains(text, "fixture-password") {
		t.Fatal("nested secret retained")
	}
}

func TestSSERedactionPreservesQuotedSource(t *testing.T) {
	for _, source := range []string{`func close() { c.password = "" }`, `env := "OPENCODE_PASSWORD=" + password`, `secret = "quoted\\value"; // 雪`} {
		t.Run(source, func(t *testing.T) {
			payload, _ := json.Marshal(map[string]any{"type": "session.tool.success", "data": map[string]any{"output": source, "password": "fixture-secret"}})
			original := "id: fixture-event\nevent: message\ndata: " + string(payload) + "\n\n"
			clean, err := NewRedactor(nil).Clean(map[string]any{"sse": original})
			if err != nil {
				t.Fatal(err)
			}
			text := clean.(map[string]any)["sse"].(string)
			if !strings.Contains(text, "id: fixture-event\n") || !strings.Contains(text, "event: message\n") {
				t.Fatal("SSE control fields lost")
			}
			var data []string
			for _, line := range strings.Split(text, "\n") {
				if strings.HasPrefix(line, "data: ") {
					data = append(data, strings.TrimPrefix(line, "data: "))
				}
			}
			var event map[string]any
			if err := json.Unmarshal([]byte(strings.Join(data, "\n")), &event); err != nil {
				t.Fatalf("SSE JSON corrupted: %v", err)
			}
			if event["type"] != "session.tool.success" || strings.Contains(text, "fixture-secret") {
				t.Fatal("event identity changed or secret retained")
			}
		})
	}
}

func TestSSEMultilineAndDone(t *testing.T) {
	for _, frame := range []string{
		": keepalive\r\nid: fixture\r\ndata: {\"type\":\"fixture\",\r\ndata: \"password\":\"fixture-secret\"}\r\n\r\n",
		"data: [DONE]\n\n",
	} {
		out, err := NewRedactor(nil).Clean(frame)
		if err != nil {
			t.Fatal(err)
		}
		text := out.(string)
		if strings.Contains(text, "fixture-secret") {
			t.Fatal("multiline secret retained")
		}
		if strings.Contains(frame, "[DONE]") && !strings.Contains(text, "[DONE]") {
			t.Fatal("terminal sentinel changed")
		}
	}
}

func TestDataURIIsNotMisclassifiedAsSSE(t *testing.T) {
	secret := "fixture-inline-secret"
	input := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString([]byte("before "+secret+" after"))
	out, err := NewRedactor([]string{secret}).Clean(input)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(out.(string), ",", 2)
	if len(parts) != 2 || parts[0] != "data:application/octet-stream;base64" {
		t.Fatal("data URI changed type")
	}
	decoded, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(decoded, []byte(secret)) || !bytes.Contains(decoded, []byte("before ")) || !bytes.Contains(decoded, []byte(" after")) {
		t.Fatalf("bad attachment redaction: %q", decoded)
	}
}

func TestSensitiveHeaderFormsAndNonNumericUsageAreRedacted(t *testing.T) {
	input := map[string]any{
		"headers": map[string]any{
			"Authorization": "fixture-auth", "Proxy-Authorization": "fixture-proxy",
			"Cookie": "fixture-cookie", "Set-Cookie": []any{"fixture-session", "fixture-csrf"},
			"X-API-Key": "fixture-api", "x-control-token": "fixture-control",
		},
		"input_tokens": "fixture-not-numeric", "output_tokens": json.Number("0"),
		"reasoning_tokens": json.Number("7"), "cached_tokens": json.Number("3"),
		"arbitrary_token": "fixture-arbitrary", "credential": "fixture-credential",
	}
	out, err := NewRedactor(nil).Clean(input)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("fixture-")) {
		t.Fatalf("secret remains: %s", encoded)
	}
	for _, expected := range []string{`"output_tokens":0`, `"reasoning_tokens":7`, `"cached_tokens":3`} {
		if !bytes.Contains(encoded, []byte(expected)) {
			t.Fatalf("usage missing: %s", expected)
		}
	}
}

func TestMalformedSSEWithholdsContent(t *testing.T) {
	frames := []string{
		"data: {\"password\":\"fixture-secret\"\n\n",
		"data: {\"password\":\"fixture-secret\",\"bad\":\"\\ud800\"}\n\n",
		"data: {\"password\":\"fixture-secret\",\"bad\":\"\xff\"}\n\n",
	}
	for _, frame := range frames {
		out, err := NewRedactor([]string{"fixture-secret"}).Clean(map[string]any{"sse": frame})
		if err == nil || out != nil {
			t.Fatal("malformed frame produced persistable content")
		}
		if strings.Contains(err.Error(), "fixture-secret") {
			t.Fatal("error leaks rejected content")
		}
	}
}

// A typed Go slice or map is valid JSON even though it is not the decoded model
// the journal stores. The redactor normalizes it instead of refusing the event:
// a []string on session.interrupted once ended a real run during its drain.
func TestTypedSlicesAndMapsAreNormalizedNotRefused(t *testing.T) {
	clean, err := NewRedactor([]string{"fixture-secret"}).Clean(map[string]any{
		"discarded": []string{"msg_1", "fixture-secret"},
		"plain":     map[string]string{"token": "fixture-secret", "ordinary": "kept"},
		"count":     3,
	})
	if err != nil {
		t.Fatalf("a typed value was refused: %v", err)
	}
	body, err := rawjson.Encode(clean)
	if err != nil {
		t.Fatalf("the cleaned value is not the journal's model: %v", err)
	}
	if bytes.Contains(body, []byte("fixture-secret")) {
		t.Fatalf("a nested secret survived: %s", body)
	}
	for _, want := range []string{`"ordinary":"kept"`, `"msg_1"`, `"count":3`} {
		if !bytes.Contains(body, []byte(want)) {
			t.Fatalf("normalization lost %s: %s", want, body)
		}
	}
	// A value that is not JSON at all is still refused rather than guessed at.
	if _, err := NewRedactor(nil).Clean(map[string]any{"channel": make(chan int)}); err == nil {
		t.Fatal("a value that is not JSON was accepted")
	}
}

func TestConfiguredSecretsIncludeBase64URLVariants(t *testing.T) {
	secret := "fixture/+secret?雪ÿþ"
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		value := encoding.EncodeToString([]byte(secret))
		out := NewRedactor([]string{secret}).Bytes([]byte("before " + value + " after"))
		if bytes.Contains(out, []byte(value)) {
			t.Fatal("encoded credential retained")
		}
		if !bytes.HasPrefix(out, []byte("before ")) || !bytes.HasSuffix(out, []byte(" after")) {
			t.Fatal("unrelated text lost")
		}
	}
}
