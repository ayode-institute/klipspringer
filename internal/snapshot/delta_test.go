// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package snapshot

import (
	"bytes"
	"encoding/json"
	"github.com/ayode-institute/klipspringer/rawjson"
	"strings"
	"testing"
)

func TestFullAndIncrementalExactJSON(t *testing.T) {
	values := []string{`null`, `{"messages":[],"count":9007199254740993}`, `{"messages":[{"text":"hello"}],"count":9007199254740993}`, `{"messages":[{"text":"changed"},{"text":"new"}],"count":9007199254740994}`, `{"messages":[],"decimal":1.2300e+42}`, `{"messages":[true,false,null],"key":"<>&\u2028"}`}
	var previous []byte
	for _, text := range values {
		current := []byte(text)
		wire, e := Build("/session", previous, current)
		if e != nil {
			t.Fatal(e)
		}
		restored, e := Restore("/session", previous, wire)
		if e != nil {
			t.Fatal(e)
		}
		v, _ := rawjson.Decode(current)
		want, _ := rawjson.Encode(v)
		if !bytes.Equal(restored, want) {
			t.Fatal("snapshot changed bytes", string(restored), string(want))
		}
		previous = restored
	}
}
func TestLargeHistoryAppendProducesSmallDeltaAndRefusesWrongBase(t *testing.T) {
	before := map[string]any{"messages": []any{strings.Repeat("x", 10000)}, "count": json.Number("9007199254740993")}
	previous, _ := rawjson.Encode(before)
	after := map[string]any{"messages": []any{strings.Repeat("x", 10000), "appended"}, "count": json.Number("9007199254740994")}
	current, _ := rawjson.Encode(after)
	wire, e := Build("/session", previous, current)
	if e != nil {
		t.Fatal(e)
	}
	if len(wire) > 1024 || !bytes.Contains(wire, []byte(`"operations"`)) {
		t.Fatal("full history recopied")
	}
	restored, e := Restore("/session", previous, wire)
	if e != nil || !bytes.Equal(restored, current) {
		t.Fatal("exact delta restore", e)
	}
	for _, base := range [][]byte{nil, []byte(`null`), bytes.Replace(previous, []byte("9007199254740993"), []byte("9007199254740992"), 1)} {
		if _, e = Restore("/session", base, wire); e == nil {
			t.Fatal("wrong base accepted")
		}
	}
	if _, e = Restore("/other", previous, wire); e == nil {
		t.Fatal("wrong endpoint accepted")
	}
	corrupt := bytes.Replace(wire, []byte("appended"), []byte("modified"), 1)
	if _, e = Restore("/session", previous, corrupt); e == nil {
		t.Fatal("delta corruption accepted")
	}
	if !bytes.Equal(previous, mustEncode(t, before)) {
		t.Fatal("previous bytes mutated")
	}
}
func mustEncode(t *testing.T, v any) []byte {
	t.Helper()
	b, e := rawjson.Encode(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestOperationsRefuseMalformedPathsAndActions(t *testing.T) {
	for _, op := range []map[string]any{
		{"path": []any{}, "remove": true}, {"path": []any{"absent", "child"}, "set": "x"},
		{"path": []any{"items", json.Number("-1")}, "set": "x"}, {"path": []any{"items", "0"}, "set": "x"},
		{"path": []any{"items"}, "length": json.Number("5")}, {"path": []any{"items"}, "append": "x"},
		{"path": []any{"key"}, "remove": false}, {"path": []any{}, "bogus": true},
	} {
		previous := []byte(`{"items":[1],"key":"value"}`)
		v, _ := rawjson.Decode(previous)
		canonical, _ := rawjson.Encode(v)
		record := map[string]any{"version": json.Number("3"), "path": "/session", "sha256": hash(canonical), "baseSHA256": hash(canonical), "operations": []any{op}}
		if _, e := Restore("/session", previous, mustEncode(t, record)); e == nil {
			t.Fatal("invalid operation accepted", op)
		}
	}
}
func TestLargeChangeFallsBackToFullCheckpoint(t *testing.T) {
	old, next := map[string]any{}, map[string]any{}
	for i := 0; i < 2000; i++ {
		key := strings.Repeat("x", i+1)
		old[key] = "old"
		next[key] = "new"
	}
	previous, current := mustEncode(t, old), mustEncode(t, next)
	wire, e := Build("/session", previous, current)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(wire, []byte(`"body"`)) {
		t.Fatal("unbounded operation set")
	}
	got, e := Restore("/session", previous, wire)
	if e != nil || !bytes.Equal(got, current) {
		t.Fatal(e)
	}
}
