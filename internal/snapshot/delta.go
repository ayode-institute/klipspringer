// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package snapshot stores canonical full checkpoints or verified structural deltas.
package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strconv"

	"github.com/ayode-institute/klipspringer/rawjson"
)

var ErrDelta = errors.New("invalid snapshot checkpoint or delta")

func hash(b []byte) string                { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func encode(v any) ([]byte, error)        { return rawjson.Encode(v) }
func pathChild(path []any, key any) []any { return append(append([]any{}, path...), key) }
func changes(before, after any, path []any, ops *[]any) {
	if len(*ops) > 1024 {
		return
	}
	if a, ok := after.(map[string]any); ok {
		if b, ok := before.(map[string]any); ok {
			keys := make([]string, 0, len(b))
			for k := range b {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if _, ok := a[k]; !ok {
					*ops = append(*ops, map[string]any{"path": pathChild(path, k), "remove": true})
				}
			}
			keys = keys[:0]
			for k := range a {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if old, ok := b[k]; ok {
					changes(old, a[k], pathChild(path, k), ops)
				} else {
					*ops = append(*ops, map[string]any{"path": pathChild(path, k), "set": a[k]})
				}
			}
			return
		}
	}
	if a, ok := after.([]any); ok {
		if b, ok := before.([]any); ok {
			n := len(a)
			if len(b) < n {
				n = len(b)
			}
			for i := 0; i < n; i++ {
				changes(b[i], a[i], pathChild(path, json.Number(strconv.Itoa(i))), ops)
			}
			if len(a) > len(b) {
				*ops = append(*ops, map[string]any{"path": path, "append": a[len(b):]})
			} else if len(a) < len(b) {
				*ops = append(*ops, map[string]any{"path": path, "length": json.Number(strconv.Itoa(len(a)))})
			}
			return
		}
	}
	if !reflect.DeepEqual(before, after) {
		*ops = append(*ops, map[string]any{"path": path, "set": after})
	}
}

// Build requires already-redacted JSON values. No second opaque redaction pass
// may run after this function constructs JSON or a checksum-bound delta.
func Build(path string, previous, current []byte) ([]byte, error) {
	if path == "" {
		return nil, ErrDelta
	}
	next, e := rawjson.Decode(current)
	if e != nil {
		return nil, e
	}
	current, e = encode(next)
	if e != nil {
		return nil, e
	}
	full := map[string]any{"version": json.Number("3"), "path": path, "sha256": hash(current), "body": next}
	wire, e := encode(full)
	if e != nil {
		return nil, e
	}
	if previous == nil {
		return wire, nil
	}
	old, e := rawjson.Decode(previous)
	if e != nil {
		return nil, e
	}
	previous, e = encode(old)
	if e != nil {
		return nil, e
	}
	ops := []any{}
	changes(old, next, []any{}, &ops)
	if len(ops) > 1024 {
		return wire, nil
	}
	delta := map[string]any{"version": json.Number("3"), "path": path, "sha256": hash(current), "baseSHA256": hash(previous), "operations": ops}
	small, e := encode(delta)
	if e != nil {
		return nil, e
	}
	if len(small) >= len(wire) {
		return wire, nil
	}
	return small, nil
}
func index(value any, size int) (int, error) {
	n, ok := value.(json.Number)
	if !ok {
		return 0, ErrDelta
	}
	s := string(n)
	i, e := strconv.Atoi(s)
	if e != nil || i < 0 || i >= size || strconv.Itoa(i) != s {
		return 0, ErrDelta
	}
	return i, nil
}
func change(target any, path []any, action string, value any) (any, error) {
	if len(path) == 0 {
		switch action {
		case "set":
			return value, nil
		case "append":
			a, ok := target.([]any)
			b, ok2 := value.([]any)
			if !ok || !ok2 {
				return nil, ErrDelta
			}
			return append(a, b...), nil
		case "length":
			a, ok := target.([]any)
			if !ok {
				return nil, ErrDelta
			}
			n, e := index(value, len(a)+1)
			if e != nil {
				return nil, e
			}
			return a[:n], nil
		default:
			return nil, ErrDelta
		}
	}
	switch node := target.(type) {
	case map[string]any:
		k, ok := path[0].(string)
		if !ok {
			return nil, ErrDelta
		}
		old, exists := node[k]
		if len(path) == 1 {
			if action == "set" {
				node[k] = value
				return node, nil
			}
			if action == "remove" {
				if !exists || value != true {
					return nil, ErrDelta
				}
				delete(node, k)
				return node, nil
			}
		}
		if !exists {
			return nil, ErrDelta
		}
		next, e := change(old, path[1:], action, value)
		if e != nil {
			return nil, e
		}
		node[k] = next
		return node, nil
	case []any:
		i, e := index(path[0], len(node))
		if e != nil {
			return nil, e
		}
		next, e := change(node[i], path[1:], action, value)
		if e != nil {
			return nil, e
		}
		node[i] = next
		return node, nil
	default:
		return nil, ErrDelta
	}
}
func Restore(expectedPath string, previous, wire []byte) ([]byte, error) {
	value, e := rawjson.Decode(wire)
	if e != nil {
		return nil, e
	}
	record, ok := value.(map[string]any)
	if !ok || record["version"] != json.Number("3") || record["path"] != expectedPath || expectedPath == "" {
		return nil, ErrDelta
	}
	digest, ok := record["sha256"].(string)
	if !ok {
		return nil, ErrDelta
	}
	var result any
	if body, ok := record["body"]; ok {
		if len(record) != 4 {
			return nil, ErrDelta
		}
		result = body
	} else {
		if len(record) != 5 || previous == nil {
			return nil, ErrDelta
		}
		base, ok := record["baseSHA256"].(string)
		if !ok {
			return nil, ErrDelta
		}
		result, e = rawjson.Decode(previous)
		if e != nil {
			return nil, e
		}
		canonical, e := encode(result)
		if e != nil || hash(canonical) != base {
			return nil, ErrDelta
		}
		ops, ok := record["operations"].([]any)
		if !ok || len(ops) > 1024 {
			return nil, ErrDelta
		}
		for _, item := range ops {
			op, ok := item.(map[string]any)
			if !ok || len(op) != 2 {
				return nil, ErrDelta
			}
			path, ok := op["path"].([]any)
			if !ok || len(path) > 128 {
				return nil, ErrDelta
			}
			action := ""
			var arg any
			for k, v := range op {
				if k != "path" {
					action = k
					arg = v
				}
			}
			if action != "set" && action != "remove" && action != "append" && action != "length" {
				return nil, ErrDelta
			}
			result, e = change(result, path, action, arg)
			if e != nil {
				return nil, e
			}
		}
	}
	b, e := encode(result)
	if e != nil || hash(b) != digest {
		return nil, ErrDelta
	}
	return b, nil
}
