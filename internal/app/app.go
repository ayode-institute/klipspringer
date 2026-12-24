// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package app binds public CLI operations to owned runtime resources.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/instructions"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/internal/runstore"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/rawjson"
	"os"
	"path/filepath"
	"strings"
)

var ErrOperation = errors.New("runtime operation refused or incomplete")

func Redactor(extra string) *redact.Redactor {
	names := map[string]bool{}
	for _, s := range os.Environ() {
		k, value, _ := strings.Cut(s, "=")
		if redact.EnvironmentSecret(k, value) {
			names[k] = true
		}
	}
	for _, k := range strings.Split(extra, ",") {
		if k != "" {
			names[k] = true
		}
	}
	values := []string{}
	for k := range names {
		if v := os.Getenv(k); v != "" {
			values = append(values, v)
		}
	}
	if p := os.Getenv("KLIP_OPENCODE_PASSWORD"); p != "" {
		values = append(values, "opencode:"+p)
	}
	return redact.NewRedactor(values)
}
func absolute(path string) (string, error) {
	if path == "" {
		return "", ErrOperation
	}
	p, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	return filepath.Clean(p), nil
}
func Ready(path string, value any) error {
	p, e := absolute(path)
	if e != nil {
		return e
	}
	b, e := json.Marshal(value)
	if e != nil {
		return e
	}
	v, e := rawjson.Decode(b)
	if e != nil {
		return e
	}
	b, e = rawjson.Encode(v)
	if e != nil {
		return e
	}
	return owned.Atomic(p, append(b, '\n'))
}

// Remove stale readiness only through its exact private parent.
func clearReady(path string) error {
	p, e := absolute(path)
	if e != nil {
		return e
	}
	d, e := owned.OpenDirectory(filepath.Dir(p))
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Remove(filepath.Base(p))
}
func Prepare(ctx context.Context, a cli.Args) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := clearReady(a.String("ready_file")); e != nil {
		return e
	}
	target, e := absolute(a.String("target_directory"))
	if e != nil {
		return e
	}
	if _, e = runstore.CanonicalDirectory(target); e != nil {
		return e
	}
	state, e := absolute(a.String("state_root"))
	if e != nil {
		return e
	}
	if !runstore.Outside(state, target) {
		return ErrOperation
	}
	input, e := absolute(a.String("instruction_snapshot"))
	if e != nil {
		return e
	}
	snapshot, e := instructions.Read(input, a.String("role"))
	if e != nil {
		return e
	}
	mount, e := absolute(a.String("sassaby_root"))
	if e != nil {
		return e
	}
	if _, e = runstore.CanonicalDirectory(mount); e != nil {
		return e
	}
	run, e := runstore.Create(state, a.String("role"), Redactor(""))
	if e != nil {
		return e
	}
	defer run.Close()
	manifest, e := run.CopyInstructions(snapshot)
	if e != nil {
		return e
	}
	binding, e := run.Bind(target, manifest, snapshot.Raw)
	if e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if e = run.Store.Health(); e != nil {
		return e
	}
	if e = run.Close(); e != nil {
		return e
	}
	return Ready(a.String("ready_file"), binding)
}

// Verify validates a stopped run's raw journal and retained payloads without
// writing anything. It is the read-only form of the former replay command.
func Verify(ctx context.Context, a cli.Args) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	path, e := absolute(a.String("run_dir"))
	if e != nil {
		return e
	}
	run, e := runstore.OpenPath(path, Redactor(a.String("redact_env")))
	if e != nil {
		return e
	}
	defer run.Close()
	return errors.Join(run.Store.Replay(), run.Close())
}
