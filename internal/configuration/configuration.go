// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package configuration freezes launch inputs and publishes one sanitized,
// immutable document through the current Sassaby registry contract.
package configuration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ayode-institute/klipspringer/internal/artifact"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/internal/runstore"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/rawjson"
)

var ErrConfiguration = errors.New("run configuration refused")
var inputNames = []string{"config", "instructions", "report", "mcp_config", "permissions", "prompt_file"}

type Input struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Text   string `json:"text"`
}
type Reference struct {
	Version      int    `json:"version"`
	RunDirectory string `json:"runDirectory"`
	Sequence     int64  `json:"sequence"`
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func SnapshotInputs(ctx context.Context, args cli.Args) (map[string]Input, error) {
	inputs := map[string]Input{}
	for _, name := range inputNames {
		if args.String(name) == "" {
			continue
		}
		path, err := filepath.Abs(args.String(name))
		if err != nil {
			return nil, ErrConfiguration
		}
		g, err := artifact.Open(nil, []string{path})
		if err != nil {
			return nil, ErrConfiguration
		}
		b, err := g.Read(ctx, path, cli.ConfigurationBytes)
		g.Close()
		if err != nil || !utf8.Valid(b) {
			return nil, ErrConfiguration
		}
		if name != "prompt_file" {
			if _, err = rawjson.Decode(b); err != nil {
				return nil, ErrConfiguration
			}
		}
		inputs[name] = Input{path, digest(b), string(b)}
	}
	if _, ok := inputs["config"]; !ok {
		return nil, ErrConfiguration
	}
	if _, ok := inputs["instructions"]; !ok {
		return nil, ErrConfiguration
	}
	return inputs, nil
}

func Accept(ctx context.Context, run *runstore.Run, args cli.Args, inputs map[string]Input, sanitizer *redact.Redactor) (Reference, map[string]any, error) {
	var zero Reference
	lock, err := run.Directory.Lock(".configuration.lock")
	if err != nil {
		return zero, nil, ErrConfiguration
	}
	defer lock.Close()
	options := map[string]any{}
	for key, value := range args {
		if key != "command" && key != "parameters" {
			options[strings.ReplaceAll(key, "_", "-")] = value
		}
	}
	parameters := args["parameters"]
	if parameters == nil {
		parameters = map[string]any{}
	}
	b, err := json.Marshal(map[string]any{"version": 1, "options": options, "parameters": parameters, "inputs": inputs})
	if err != nil || len(b) > cli.ConfigurationBytes {
		return zero, nil, ErrConfiguration
	}
	value, err := rawjson.Decode(b)
	if err != nil {
		return zero, nil, ErrConfiguration
	}
	value, err = sanitizer.Clean(value)
	if err != nil {
		return zero, nil, ErrConfiguration
	}
	doc := value.(map[string]any)
	for name, value := range doc["inputs"].(map[string]any) {
		item := value.(map[string]any)
		text, ok := item["text"].(string)
		if !ok {
			return zero, nil, ErrConfiguration
		}
		item["storedSHA256"] = digest([]byte(text))
		item["redacted"] = text != inputs[name].Text
	}
	b, err = rawjson.Encode(doc)
	if err != nil || len(b) > cli.ConfigurationBytes {
		return zero, nil, ErrConfiguration
	}
	if _, err = os.Lstat(filepath.Join(run.Path, "configuration.json")); !os.IsNotExist(err) {
		return zero, nil, ErrConfiguration
	}
	if err = run.Directory.Atomic("configuration.json", b); err != nil {
		return zero, nil, err
	}
	sequence, err := run.Store.Emit("configuration.accepted", map[string]any{"version": json.Number("1"), "path": "configuration.json", "bytes": json.Number(strconv.Itoa(len(b))), "sha256": digest(b)}, "configuration")
	if err != nil {
		return zero, nil, err
	}
	if _, err = run.Store.PublishedReference(sequence); err != nil {
		return zero, nil, err
	}
	ref := Reference{1, run.Path, sequence}
	checked, err := Read(ctx, ref)
	return ref, checked, err
}

func Materialize(inputs map[string]Input, directory string) (map[string]string, error) {
	if err := owned.EnsurePrivate(directory); err != nil {
		return nil, err
	}
	paths := map[string]string{}
	for name, item := range inputs {
		known := false
		for _, candidate := range inputNames {
			if candidate == name {
				known = true
			}
		}
		if !known || digest([]byte(item.Text)) != item.SHA256 {
			return nil, ErrConfiguration
		}
		b := []byte(item.Text)
		if name == "instructions" {
			v, err := rawjson.Decode(b)
			if err != nil {
				return nil, ErrConfiguration
			}
			m, ok := v.(map[string]any)
			if !ok {
				return nil, ErrConfiguration
			}
			sources, ok := m["sources"].([]any)
			if !ok {
				return nil, ErrConfiguration
			}
			for _, value := range sources {
				source, ok := value.(map[string]any)
				if !ok {
					return nil, ErrConfiguration
				}
				root, ok := source["root"].(string)
				if !ok || root == "" {
					return nil, ErrConfiguration
				}
				if !filepath.IsAbs(root) {
					root = filepath.Join(filepath.Dir(item.Path), root)
				}
				root, err = filepath.EvalSymlinks(root)
				if err != nil {
					return nil, ErrConfiguration
				}
				source["root"] = root
			}
			b, err = rawjson.Encode(m)
			if err != nil {
				return nil, ErrConfiguration
			}
		}
		path := filepath.Join(directory, name+".json")
		if err := owned.Atomic(path, b); err != nil {
			return nil, err
		}
		paths[name] = path
	}
	return paths, nil
}
