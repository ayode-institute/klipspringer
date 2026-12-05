// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package configuration

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/internal/runstore"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/owned"
)

type publisher struct {
	rows []journal.Projection
	fail bool
}

func (p *publisher) Publish(row journal.Projection) error {
	if p.fail {
		return errors.New("synthetic publication failure")
	}
	p.rows = append(p.rows, row)
	return nil
}
func fixture(t *testing.T) (*runstore.Run, cli.Args, map[string]Input, *redact.Redactor, *publisher) {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	p := &publisher{}
	sanitizer := redact.NewRedactor([]string{"synthetic-secret-8153"})
	s, err := journal.Create(root, "configuration-run", "fixture", "fixture-host", sanitizer, p)
	if err != nil {
		t.Fatal(err)
	}
	d, err := owned.OpenDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); d.Close() })
	input := t.TempDir()
	for name, text := range map[string]string{"config.json": "{  \"providers\": {}, \"agents\": {} }\n", "manifest.json": `{"version":1,"role":"fixture","sources":[{"id":"local","root":"."}]}`} {
		if err := os.WriteFile(filepath.Join(input, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := cli.Args{"command": "run", "config": filepath.Join(input, "config.json"), "instructions": filepath.Join(input, "manifest.json"), "parameters": map[string]any{"task": "synthetic", "note": "synthetic-secret-8153", "maxTokens": json.Number("17"), "credentialTokens": "other-synthetic-secret"}}
	inputs, err := SnapshotInputs(t.Context(), args)
	if err != nil {
		t.Fatal(err)
	}
	return &runstore.Run{Store: s, Directory: d, Path: root}, args, inputs, sanitizer, p
}

func TestPublishedConfigurationLiveReadAndFrozenInputs(t *testing.T) {
	run, args, inputs, sanitizer, p := fixture(t)
	ref, stored, err := Accept(t.Context(), run, args, inputs, sanitizer)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.rows) == 0 || p.rows[len(p.rows)-1].Event.Sequence != ref.Sequence || p.rows[len(p.rows)-1].Event.EventID != "configuration" {
		t.Fatal("reference was not published")
	}
	read, err := Read(t.Context(), ref)
	if err != nil || !reflect.DeepEqual(read, stored) {
		t.Fatal("live read while writer lock held", err)
	}
	params := read["parameters"].(map[string]any)
	if params["note"] != "[REDACTED]" || params["credentialTokens"] != "[REDACTED]" || params["maxTokens"] != json.Number("17") {
		t.Fatal("sanitized parameters changed", params)
	}
	if err := os.WriteFile(args.String("config"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	paths, err := Materialize(inputs, filepath.Join(t.TempDir(), "operational"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(paths["config"])
	if err != nil || string(b) != inputs["config"].Text {
		t.Fatal("operational bytes were reread from the authoring file")
	}
	b, err = os.ReadFile(paths["instructions"])
	if err != nil || !strings.Contains(string(b), filepath.Dir(args.String("instructions"))) {
		t.Fatal("relative instruction source was not rebased")
	}
	if _, _, err = Accept(t.Context(), run, args, inputs, sanitizer); err == nil {
		t.Fatal("configuration overwritten")
	}
	if err = run.Store.Replay(); err != nil {
		t.Fatal(err)
	}
	if _, err = Read(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
}

func TestConfigurationPublicationFailureWithholdsReference(t *testing.T) {
	run, args, inputs, sanitizer, p := fixture(t)
	p.fail = true
	ref, _, err := Accept(t.Context(), run, args, inputs, sanitizer)
	if err == nil || ref.Version != 0 {
		t.Fatal("unpublished configuration was acknowledged")
	}
	if _, err = os.Stat(filepath.Join(run.Path, "configuration.json")); err != nil {
		t.Fatal("failed publication lost raw configuration")
	}
}

func TestConfigurationReferenceFileIsClosedAndLive(t *testing.T) {
	run, args, inputs, sanitizer, _ := fixture(t)
	ref, _, err := Accept(t.Context(), run, args, inputs, sanitizer)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "reference.json")
	for _, body := range []string{string(b), strings.Replace(string(b), `"sequence":`, `"unexpected":true,"sequence":`, 1)} {
		if err = os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		_, err = ReadReferenceFile(t.Context(), path)
		if (body == string(b)) != (err == nil) {
			t.Fatal("reference shape validation", err)
		}
	}
}

func TestConfigurationCorruptionAndEscapingReferencesRefuse(t *testing.T) {
	run, args, inputs, sanitizer, _ := fixture(t)
	ref, _, err := Accept(t.Context(), run, args, inputs, sanitizer)
	if err != nil {
		t.Fatal(err)
	}
	bad := ref
	bad.Sequence = 99
	if _, err = Read(t.Context(), bad); err == nil {
		t.Fatal("absent sequence accepted")
	}
	bad = ref
	bad.Version = 2
	if _, err = Read(t.Context(), bad); err == nil {
		t.Fatal("unsupported reference version accepted")
	}
	path := filepath.Join(run.Path, "configuration.json")
	if err = os.Truncate(path, cli.ConfigurationBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err = Read(t.Context(), ref); err == nil {
		t.Fatal("grown configuration read")
	}
	if err = run.Store.Replay(); err == nil {
		t.Fatal("replay accepted changed configuration")
	}
}

func TestEveryConfigurationInputHasABoundedRead(t *testing.T) {
	_, args, _, _, _ := fixture(t)
	path := filepath.Join(t.TempDir(), "bounded.json")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, name := range inputNames {
		t.Run(name, func(t *testing.T) {
			if err := f.Truncate(cli.ConfigurationBytes + 1); err != nil {
				t.Fatal(err)
			}
			changed := cli.Args{}
			for key, value := range args {
				changed[key] = value
			}
			changed[name] = path
			if _, err := SnapshotInputs(t.Context(), changed); err == nil {
				t.Fatal("oversized input accepted")
			}
		})
	}
}

func TestConfigurationCredentialKeysAndNumericMetadata(t *testing.T) {
	run, args, inputs, _, _ := fixture(t)
	secret := "undeclared-synthetic-credential"
	args["parameters"] = map[string]any{
		"authToken": secret, "nested": []any{map[string]any{"accessToken": secret, "refreshToken": secret}},
		"credentialTokens": []any{secret}, "refreshTokens": map[string]any{"primary": secret},
		"secret_tokens": secret, "max_tokens": secret, "accessTokens": 123456,
		"maxTokens": 123, "max_output_tokens": 456, "context_window_tokens": 789, "tokenizer": "fixture",
	}
	ref, stored, err := Accept(t.Context(), run, args, inputs, redact.NewRedactor(nil))
	if err != nil {
		t.Fatal(err)
	}
	parameters := stored["parameters"].(map[string]any)
	for _, key := range []string{"authToken", "credentialTokens", "refreshTokens", "secret_tokens", "max_tokens", "accessTokens"} {
		if parameters[key] != "[REDACTED]" {
			t.Fatalf("credential field %s retained", key)
		}
	}
	if parameters["maxTokens"] != json.Number("123") || parameters["max_output_tokens"] != json.Number("456") || parameters["context_window_tokens"] != json.Number("789") || parameters["tokenizer"] != "fixture" {
		t.Fatal("ordinary configuration metadata changed")
	}
	if _, err = Read(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	if err = filepath.WalkDir(run.Path, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), secret) {
				t.Fatal("credential persisted", path)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
