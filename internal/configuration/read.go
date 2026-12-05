// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package configuration

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strconv"

	"github.com/ayode-institute/klipspringer/internal/artifact"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/rawjson"
)

func Read(ctx context.Context, ref Reference) (map[string]any, error) {
	if ref.Version != 1 {
		return nil, ErrConfiguration
	}
	event, err := journal.ReadEvent(ctx, ref.RunDirectory, ref.Sequence)
	if err != nil || event.Kind != "configuration.accepted" || event.EventID != "configuration" || event.Payload != nil {
		return nil, ErrConfiguration
	}
	v, err := rawjson.Decode(event.Data)
	if err != nil {
		return nil, ErrConfiguration
	}
	record, ok := v.(map[string]any)
	if !ok || len(record) != 4 || record["version"] != json.Number("1") || record["path"] != "configuration.json" {
		return nil, ErrConfiguration
	}
	count, ok := record["bytes"].(json.Number)
	if !ok {
		return nil, ErrConfiguration
	}
	length, err := strconv.ParseInt(string(count), 10, 64)
	if err != nil || length < 1 || length > cli.ConfigurationBytes {
		return nil, ErrConfiguration
	}
	path := filepath.Join(ref.RunDirectory, "configuration.json")
	g, err := artifact.Open(nil, []string{path})
	if err != nil {
		return nil, ErrConfiguration
	}
	defer g.Close()
	b, err := g.Read(ctx, path, length)
	if err != nil || int64(len(b)) != length || digest(b) != record["sha256"] {
		return nil, ErrConfiguration
	}
	v, err = rawjson.Decode(b)
	if err != nil {
		return nil, ErrConfiguration
	}
	doc, ok := v.(map[string]any)
	if !ok || len(doc) != 4 || doc["version"] != json.Number("1") {
		return nil, ErrConfiguration
	}
	for _, key := range []string{"options", "parameters", "inputs"} {
		if _, ok := doc[key].(map[string]any); !ok {
			return nil, ErrConfiguration
		}
	}
	inputs := doc["inputs"].(map[string]any)
	if inputs["config"] == nil || inputs["instructions"] == nil {
		return nil, ErrConfiguration
	}
	for name, v := range inputs {
		known := false
		for _, candidate := range inputNames {
			known = known || candidate == name
		}
		item, ok := v.(map[string]any)
		if !known || !ok || len(item) != 5 {
			return nil, ErrConfiguration
		}
		path, pathOK := item["path"].(string)
		original, hashOK := item["sha256"].(string)
		hash, hashErr := hex.DecodeString(original)
		_, redactionOK := item["redacted"].(bool)
		text, ok := item["text"].(string)
		if !ok || !pathOK || !filepath.IsAbs(path) || !hashOK || hashErr != nil || len(hash) != 32 || !redactionOK || digest([]byte(text)) != item["storedSHA256"] {
			return nil, ErrConfiguration
		}
	}
	return doc, nil
}

func ReadReferenceFile(ctx context.Context, path string) (map[string]any, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, ErrConfiguration
	}
	g, err := artifact.Open(nil, []string{path})
	if err != nil {
		return nil, ErrConfiguration
	}
	defer g.Close()
	b, err := g.Read(ctx, path, cli.ConfigurationBytes)
	if err != nil {
		return nil, ErrConfiguration
	}
	v, err := rawjson.Decode(b)
	if err != nil {
		return nil, ErrConfiguration
	}
	m, ok := v.(map[string]any)
	if !ok || len(m) != 3 || m["version"] != json.Number("1") {
		return nil, ErrConfiguration
	}
	directory, ok := m["runDirectory"].(string)
	if !ok || !filepath.IsAbs(directory) || filepath.Clean(directory) != directory {
		return nil, ErrConfiguration
	}
	number, ok := m["sequence"].(json.Number)
	if !ok {
		return nil, ErrConfiguration
	}
	sequence, err := strconv.ParseInt(string(number), 10, 64)
	if err != nil || sequence < 1 {
		return nil, ErrConfiguration
	}
	return Read(ctx, Reference{1, directory, sequence})
}
