// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package runstore preserves the raw/<host>/<date>/<run> evidence hierarchy.
package runstore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ayode-institute/klipspringer/internal/instructions"
	"github.com/ayode-institute/klipspringer/internal/record"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/publication"
	"github.com/ayode-institute/klipspringer/rawjson"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ErrRun = errors.New("invalid owned run layout or binding")
var component = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

type Run struct {
	closeOnce                      sync.Once
	closeErr                       error
	Store                          *journal.Store
	Mount                          *publication.Mount
	Directory                      *owned.Directory
	Path, Relative, ID, Role, Host string
	HostID                         string
}

func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// Create requires a private state root. No target checkout is a state root.
func Create(state, mount, role string, r *redact.Redactor) (*Run, error) {
	host, e := os.Hostname()
	if e != nil || !component.MatchString(host) || !component.MatchString(role) {
		return nil, ErrRun
	}
	// Keep the existing hostname directory layout, but use the contract's opaque
	// machine identity in references. Never persist the machine-id source value.
	machineID, e := os.ReadFile("/etc/machine-id")
	if e != nil {
		return nil, ErrRun
	}
	hostID, e := record.HostID(string(machineID))
	if e != nil {
		return nil, ErrRun
	}
	if e = owned.EnsurePrivate(state); e != nil {
		return nil, e
	}
	root, e := owned.OpenDirectory(state)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	now := time.Now().UTC()
	name := now.Format("150405") + fmt.Sprintf("s%06dZ-%d-", now.Nanosecond()/1000, os.Getpid()) + role
	relative := filepath.Join(host, now.Format("20060102"), name)
	id := "klip-" + hash([]byte(relative))
	// Verify the mount before allocating retained raw state.
	projection, e := publication.Open(mount, relative, captureCodec{})
	if e != nil {
		return nil, e
	}
	dirs := []*owned.Directory{}
	parent := root
	for _, name := range []string{"raw", host, now.Format("20060102")} {
		child, err := parent.Child(name)
		if err != nil {
			projection.Close()
			for _, d := range dirs {
				d.Close()
			}
			return nil, err
		}
		dirs = append(dirs, child)
		parent = child
	}
	d, e := parent.CreateChild(name)
	for _, x := range dirs {
		x.Close()
	}
	if e != nil {
		projection.Close()
		return nil, e
	}
	path := filepath.Join(state, "raw", relative)
	store, e := journal.Create(path, id, role, hostID, r, capturePublisher{projection})
	if e != nil {
		d.Close()
		projection.Close()
		return nil, e
	}
	run := &Run{Store: store, Mount: projection, Directory: d, Path: path, Relative: relative, ID: id, Role: role, Host: host, HostID: hostID}
	identity, e := owned.Current()
	if e != nil {
		run.Close()
		return nil, e
	}
	meta := map[string]any{"application": "klipspringer", "rawFormatVersion": json.Number("3"), "registrySchemaVersion": json.Number("1"), "registryProjectionVersion": json.Number("2"), "run": relative, "runId": id, "role": role, "host": host, "hostId": hostID, "pid": json.Number(strconv.Itoa(identity.PID)), "ticksSinceBoot": identity.TicksSinceBoot, "bootId": identity.BootID}
	if _, e = store.Emit("manifest", meta, "manifest"); e != nil {
		run.Close()
		return nil, e
	}
	return run, nil
}
func (r *Run) Close() error {
	r.closeOnce.Do(func() { r.closeErr = errors.Join(r.Store.Close(), r.Directory.Close(), r.Mount.Close()) })
	return r.closeErr
}

func (r *Run) CopyInstructions(s instructions.Snapshot) (string, error) {
	if s.Manifest.Role != r.Role {
		return "", ErrRun
	}
	d, e := r.Directory.CreateChild("instructions")
	if e != nil {
		return "", e
	}
	defer d.Close()
	if e = s.Write(d); e != nil {
		return "", e
	}
	value, e := rawjson.Decode(s.Raw)
	if e != nil {
		return "", e
	}
	if _, e = r.Store.Emit("instructions.snapshot", value, "instructions.snapshot"); e != nil {
		return "", e
	}
	return filepath.Join(r.Path, "instructions", "manifest.json"), nil
}
func CanonicalDirectory(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", ErrRun
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || resolved != path {
		return "", ErrRun
	}
	info, e := os.Stat(path)
	if e != nil || !info.IsDir() {
		return "", ErrRun
	}
	return path, nil
}
func Outside(state, target string) bool {
	rel, e := filepath.Rel(target, state)
	return e == nil && (rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}
func (r *Run) Bind(target, manifest string, raw []byte) (map[string]any, error) {
	if _, e := CanonicalDirectory(target); e != nil {
		return nil, e
	}
	binding := map[string]any{"version": json.Number("1"), "role": r.Role, "targetDirectory": target, "instructionManifest": manifest, "instructionManifestSHA256": hash(raw)}
	b, e := rawjson.Encode(binding)
	if e != nil {
		return nil, e
	}
	if e = r.Directory.Atomic("coordinator.json", b); e != nil {
		return nil, e
	}
	if _, e = r.Store.Emit("coordinator.binding", binding, "coordinator.binding"); e != nil {
		return nil, e
	}
	binding["runDir"] = r.Path
	return binding, nil
}

func OpenPath(path, mount string, r *redact.Redactor) (*Run, error) {
	if _, e := CanonicalDirectory(path); e != nil {
		return nil, e
	}
	state := path
	for n := 0; n < 4; n++ {
		state = filepath.Dir(state)
	}
	rel, e := filepath.Rel(filepath.Join(state, "raw"), path)
	if e != nil {
		return nil, ErrRun
	}
	parts := strings.Split(rel, string(os.PathSeparator))
	if len(parts) != 3 || !component.MatchString(parts[0]) || len(parts[1]) != 8 || strings.Contains(parts[2], "..") {
		return nil, ErrRun
	}
	if _, e = time.Parse("20060102", parts[1]); e != nil {
		return nil, ErrRun
	}
	id := "klip-" + hash([]byte(rel))
	projection, e := publication.Open(mount, rel, captureCodec{})
	if e != nil {
		return nil, e
	}
	store, e := journal.Open(path, r, capturePublisher{projection})
	if e != nil {
		projection.Close()
		return nil, e
	}
	meta := store.Metadata()
	machineID, hostErr := os.ReadFile("/etc/machine-id")
	hostID, identityErr := record.HostID(string(machineID))
	if meta.RunID != id || hostErr != nil || identityErr != nil || meta.Host != hostID {
		store.Close()
		projection.Close()
		return nil, ErrRun
	}
	d, e := owned.OpenDirectory(path)
	if e != nil {
		store.Close()
		projection.Close()
		return nil, e
	}
	return &Run{Store: store, Mount: projection, Directory: d, Path: path, Relative: rel, ID: id, Role: meta.Role, Host: parts[0], HostID: meta.Host}, nil
}
