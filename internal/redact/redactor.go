// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package redact

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ayode-institute/klipspringer/rawjson"
)

var ErrInvalid = errors.New("capture redaction refused malformed input")
var sensitive = regexp.MustCompile(`(?i)(authorization|cookie|password|passwd|secret|token|api[-_]?key|credential)`)
var bearer = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9+/_=.-]+`)
var privateKey = regexp.MustCompile(`(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?-----END [^-]*PRIVATE KEY-----`)
var assignment = regexp.MustCompile(`(?i)((?:password|passwd|api[_-]?key|secret|access_token)\s*[=:]\s*)[^\s,;"']+`)
var usageKeys = map[string]bool{"input_tokens": true, "output_tokens": true, "reasoning_tokens": true, "cached_tokens": true, "total_tokens": true, "inputtokens": true, "outputtokens": true, "reasoningtokens": true, "cachedtokens": true, "totaltokens": true}
var tokenCount = regexp.MustCompile(`(?i)^(?:(?:max|min|input|output|prompt|completion|total|cached|cache|read|write|creation|reasoning|context|window)[_-]?)*tokens$`)
var digits = regexp.MustCompile(`^[0-9]+$`)

type Redactor struct{ values [][]byte }

func SensitiveKey(key string) bool { return sensitive.MatchString(key) }

// EnvironmentSecret distinguishes a known numeric native setting from secrets.
// Callers add explicitly declared credential names separately, overriding this
// exception. Never register ordinary count digits as global secret substrings.
func EnvironmentSecret(key, value string) bool {
	return !(key == "QWEN_CODE_MAX_OUTPUT_TOKENS" && digits.MatchString(value)) && SensitiveKey(key)
}
func NewRedactor(secrets []string) *Redactor {
	variants := map[string]bool{}
	for _, s := range secrets {
		if s == "" {
			continue
		}
		variants[s] = true
		b, _ := json.Marshal(s)
		variants[string(b[1:len(b)-1])] = true
		var ascii strings.Builder
		for _, c := range s {
			if c > 127 {
				if c > 0xffff {
					a, b := utf16.EncodeRune(c)
					fmt.Fprintf(&ascii, `\u%04x\u%04x`, a, b)
				} else {
					fmt.Fprintf(&ascii, `\u%04x`, c)
				}
			} else {
				b, _ := json.Marshal(string(c))
				ascii.Write(b[1 : len(b)-1])
			}
		}
		variants[ascii.String()] = true
		variants[url.QueryEscape(s)] = true
		variants[url.PathEscape(s)] = true
		var percent strings.Builder
		for _, c := range []byte(s) {
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", rune(c)) {
				percent.WriteByte(c)
			} else {
				fmt.Fprintf(&percent, "%%%02X", c)
			}
		}
		variants[percent.String()] = true
		for _, e := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			variants[e.EncodeToString([]byte(s))] = true
		}
	}
	r := &Redactor{}
	for v := range variants {
		r.values = append(r.values, []byte(v))
	}
	sort.Slice(r.values, func(i, j int) bool {
		if len(r.values[i]) != len(r.values[j]) {
			return len(r.values[i]) > len(r.values[j])
		}
		return bytes.Compare(r.values[i], r.values[j]) < 0
	})
	return r
}

// Bytes is only for opaque text/binary data. Structured JSON/SSE uses Clean once.
func (r *Redactor) Bytes(data []byte) []byte {
	out := append([]byte(nil), data...)
	for _, v := range r.values {
		out = bytes.ReplaceAll(out, v, []byte("[REDACTED]"))
	}
	out = bearer.ReplaceAll(out, []byte("${1} [REDACTED]"))
	out = privateKey.ReplaceAll(out, []byte("[REDACTED PRIVATE KEY]"))
	return assignment.ReplaceAll(out, []byte("${1}[REDACTED]"))
}
func (r *Redactor) Clean(value any) (any, error) {
	out, err := r.clean(value, 0)
	if err != nil {
		return nil, err
	}
	return out, nil
}
func usage(key string, value any) bool {
	if !usageKeys[strings.ToLower(key)] && !tokenCount.MatchString(key) {
		return false
	}
	switch n := value.(type) {
	case json.Number:
		v, e := strconv.ParseInt(string(n), 10, 64)
		return e == nil && v >= 0
	case int:
		return n >= 0
	case int64:
		return n >= 0
	case uint64:
		return n <= uint64(^uint64(0)>>1)
	}
	return false
}
func (r *Redactor) clean(value any, depth int) (any, error) {
	if depth > 64 {
		return nil, ErrInvalid
	}
	switch v := value.(type) {
	case nil, bool, json.Number:
		return v, nil
	case map[string]any:
		out := map[string]any{}
		for k, x := range v {
			if !utf8.ValidString(k) {
				return nil, ErrInvalid
			}
			// A tokenizer names a text encoder, not a credential. Its value
			// still passes through known-secret and opaque-text redaction.
			if sensitive.MatchString(k) && !strings.EqualFold(k, "tokenizer") && !usage(k, x) {
				out[k] = "[REDACTED]"
				continue
			}
			y, e := r.clean(x, depth+1)
			if e != nil {
				return nil, e
			}
			out[k] = y
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for n, x := range v {
			y, e := r.clean(x, depth+1)
			if e != nil {
				return nil, e
			}
			out[n] = y
		}
		return out, nil
	case string:
		if !utf8.ValidString(v) {
			return nil, ErrInvalid
		}
		if strings.HasPrefix(v, "data:") && strings.Contains(v, ";base64,") {
			parts := strings.SplitN(v, ",", 2)
			raw, e := base64.StdEncoding.Strict().DecodeString(parts[1])
			if e != nil {
				return nil, ErrInvalid
			}
			if parsed, e := rawjson.Decode(raw); e == nil {
				clean, e := r.clean(parsed, depth+1)
				if e != nil {
					return nil, e
				}
				raw, e = rawjson.Encode(clean)
				if e != nil {
					return nil, ErrInvalid
				}
			} else {
				raw = r.Bytes(raw)
			}
			return parts[0] + "," + base64.StdEncoding.EncodeToString(raw), nil
		}
		if isSSE(v) {
			return r.sse(v, depth+1)
		}
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			if parsed, e := rawjson.Decode([]byte(v)); e == nil {
				clean, e := r.clean(parsed, depth+1)
				if e != nil {
					return nil, e
				}
				b, e := rawjson.Encode(clean)
				if e != nil {
					return nil, ErrInvalid
				}
				return string(b), nil
			}
		}
		return string(r.Bytes([]byte(v))), nil
	default:
		// A caller may hand the redactor a Go value that is valid JSON but not the
		// decoded model: []string from an API listing, a typed map, an integer.
		// Refusing it would end the capture for a value that is safe to write, so
		// normalize it through JSON and clean the model that results. Values that
		// cannot be JSON at all are still refused.
		encoded, e := json.Marshal(v)
		if e != nil {
			return nil, ErrInvalid
		}
		parsed, e := rawjson.Decode(encoded)
		if e != nil {
			return nil, ErrInvalid
		}
		return r.clean(parsed, depth+1)
	}
}
func isSSE(s string) bool {
	if !strings.ContainsAny(s, "\r\n") {
		return false
	}
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "data:") || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "id:") {
			return true
		}
	}
	return false
}
func (r *Redactor) sse(s string, depth int) (string, error) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	frames := strings.Split(s, "\n\n")
	out := make([]string, 0, len(frames))
	for _, frame := range frames {
		if frame == "" {
			out = append(out, "")
			continue
		}
		var controls, data []string
		hasData := false
		for _, line := range strings.Split(frame, "\n") {
			if strings.HasPrefix(line, "data:") {
				hasData = true
				data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			} else {
				controls = append(controls, string(r.Bytes([]byte(line))))
			}
		}
		if hasData {
			joined := strings.Join(data, "\n")
			if joined != "[DONE]" {
				v, e := rawjson.Decode([]byte(joined))
				if e != nil {
					return "", ErrInvalid
				}
				clean, e := r.clean(v, depth+1)
				if e != nil {
					return "", e
				}
				b, e := rawjson.Encode(clean)
				if e != nil {
					return "", ErrInvalid
				}
				joined = string(b)
			}
			controls = append(controls, "data: "+joined)
		}
		out = append(out, strings.Join(controls, "\n"))
	}
	return strings.Join(out, "\n\n"), nil
}
