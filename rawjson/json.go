// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package rawjson validates retained provider data without applying registry key restrictions.
package rawjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"unicode/utf8"
)

// ErrInvalid reports raw JSON this package refuses.
var ErrInvalid = errors.New("invalid raw JSON")

// MaxBytes bounds the raw JSON this package will decode.
const MaxBytes = 64 << 20

// Decode parses one raw JSON value, refusing duplicate keys, invalid UTF-8 and input over MaxBytes.
func Decode(data []byte) (any, error) {
	if len(data) > MaxBytes || !utf8.Valid(data) || !unicodeValid(data) {
		return nil, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value func(int) (any, error)
	value = func(depth int) (any, error) {
		if depth > 128 {
			return nil, ErrInvalid
		}
		token, err := d.Token()
		if err != nil {
			return nil, ErrInvalid
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return token, nil
		}
		switch delim {
		case '{':
			out := map[string]any{}
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return nil, ErrInvalid
				}
				s, ok := key.(string)
				if !ok {
					return nil, ErrInvalid
				}
				if _, exists := out[s]; exists {
					return nil, ErrInvalid
				}
				v, err := value(depth + 1)
				if err != nil {
					return nil, err
				}
				out[s] = v
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return nil, ErrInvalid
			}
			return out, nil
		case '[':
			out := []any{}
			for d.More() {
				v, err := value(depth + 1)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return nil, ErrInvalid
			}
			return out, nil
		}
		return nil, ErrInvalid
	}
	v, err := value(0)
	if err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, ErrInvalid
	}
	return v, nil
}
func unicodeValid(b []byte) bool {
	in := false
	for i := 0; i < len(b); i++ {
		if b[i] == '"' {
			in = !in
			continue
		}
		if !in || b[i] != '\\' {
			continue
		}
		i++
		if i >= len(b) {
			return false
		}
		if b[i] != 'u' {
			continue
		}
		if i+4 >= len(b) {
			return false
		}
		n, e := strconv.ParseUint(string(b[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if n >= 0xdc00 && n <= 0xdfff {
			return false
		}
		if n >= 0xd800 && n <= 0xdbff {
			if i+6 >= len(b) || b[i+1] != '\\' || b[i+2] != 'u' {
				return false
			}
			low, e := strconv.ParseUint(string(b[i+3:i+7]), 16, 16)
			if e != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return !in
}
func validValue(value any, depth int) bool {
	if depth > 128 {
		return false
	}
	switch v := value.(type) {
	case nil, bool, json.Number:
		return true
	case string:
		return utf8.ValidString(v)
	case []any:
		for _, item := range v {
			if !validValue(item, depth+1) {
				return false
			}
		}
		return true
	case map[string]any:
		for k, item := range v {
			if !utf8.ValidString(k) || !validValue(item, depth+1) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// Encode accepts the JSON value model returned by Decode, retaining numbers
// without a float round-trip. It rejects invalid strings before Go can repair them.
func Encode(value any) ([]byte, error) {
	if !validValue(value, 0) {
		return nil, ErrInvalid
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, ErrInvalid
	}
	b := bytes.TrimSuffix(out.Bytes(), []byte{'\n'})
	if _, err := Decode(b); err != nil {
		return nil, err
	}
	return append([]byte(nil), b...), nil
}
