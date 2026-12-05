// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package instructions validates an already frozen, exact instruction inventory.
package instructions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ayode-institute/klipspringer/owned"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/ayode-institute/klipspringer/rawjson"
)

var ErrSnapshot = errors.New("invalid immutable instruction snapshot")

const MaxFileBytes = 8 << 20
const MaxSnapshotBytes = 16 << 20
const MaxFiles = 4096

var sourceID = regexp.MustCompile(`^[a-z]+$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Manifest struct {
	Version int    `json:"version"`
	Role    string `json:"role"`
	Sources []struct {
		ID string `json:"id"`
	} `json:"sources"`
	Files       []Entry  `json:"files"`
	Entrypoints []string `json:"entrypoints"`
	Order       []string `json:"order"`
	References  []struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"references"`
}
type Entry struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Path   string `json:"path"`
	SHA256 string `json:"stored_sha256"`
}
type Snapshot struct {
	Manifest Manifest
	Raw      []byte
	Files    map[string][]byte
	Relative map[string]string
}

func canonicalAbsolute(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsRune(path, 0)
}
func Read(manifestPath, role string) (Snapshot, error) {
	bad := Snapshot{}
	if !canonicalAbsolute(manifestPath) || filepath.Base(manifestPath) != "manifest.json" || role == "" {
		return bad, ErrSnapshot
	}
	rootPath := filepath.Dir(manifestPath)
	real, err := filepath.EvalSymlinks(rootPath)
	if err != nil || real != rootPath {
		return bad, ErrSnapshot
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return bad, ErrSnapshot
	}
	defer root.Close()
	raw, err := readFile(root, "manifest.json", MaxFileBytes)
	if err != nil {
		return bad, err
	}
	if _, err = rawjson.Decode(raw); err != nil {
		return bad, ErrSnapshot
	}
	var m Manifest
	if json.Unmarshal(raw, &m) != nil || m.Version != 1 || m.Role != role || len(m.Files) == 0 || len(m.Files) > MaxFiles || len(m.Entrypoints) == 0 {
		return bad, ErrSnapshot
	}
	sources := map[string]bool{}
	for _, s := range m.Sources {
		if !sourceID.MatchString(s.ID) || sources[s.ID] {
			return bad, ErrSnapshot
		}
		sources[s.ID] = true
	}
	result := Snapshot{Manifest: m, Raw: append([]byte(nil), raw...), Files: map[string][]byte{}, Relative: map[string]string{}}
	paths := map[string]bool{}
	total := 0
	for _, entry := range m.Files {
		_, duplicate := result.Files[entry.ID]
		if entry.ID == "" || duplicate || !sources[entry.Source] || entry.Path == "." || !fs.ValidPath(entry.Path) || filepath.Clean(entry.Path) != entry.Path || strings.ContainsRune(entry.Path, 0) || !digestPattern.MatchString(entry.SHA256) {
			return bad, ErrSnapshot
		}
		rel := filepath.Join(entry.Source, entry.Path)
		if paths[rel] {
			return bad, ErrSnapshot
		}
		paths[rel] = true
		data, err := readFile(root, filepath.Join("files", rel), MaxFileBytes)
		if err != nil {
			return bad, err
		}
		total += len(data)
		if total > MaxSnapshotBytes {
			return bad, ErrSnapshot
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != entry.SHA256 || !validText(data) {
			return bad, ErrSnapshot
		}
		result.Files[entry.ID] = data
		result.Relative[entry.ID] = rel
	}
	actual := map[string]bool{}
	err = fs.WalkDir(root.FS(), "files", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return ErrSnapshot
		}
		if d.Type()&os.ModeSymlink != 0 {
			return ErrSnapshot
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return ErrSnapshot
		}
		actual[strings.TrimPrefix(path, "files/")] = true
		return nil
	})
	if err != nil || len(actual) != len(paths) {
		return bad, ErrSnapshot
	}
	for path := range actual {
		if !paths[path] {
			return bad, ErrSnapshot
		}
	}
	edges := map[string][]string{}
	for _, edge := range m.References {
		if _, ok := result.Files[edge.From]; !ok {
			return bad, ErrSnapshot
		}
		if _, ok := result.Files[edge.To]; !ok {
			return bad, ErrSnapshot
		}
		edges[edge.From] = append(edges[edge.From], edge.To)
	}
	reached := map[string]bool{}
	pending := append([]string(nil), m.Entrypoints...)
	for len(pending) > 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if _, ok := result.Files[name]; !ok {
			return bad, ErrSnapshot
		}
		if !reached[name] {
			reached[name] = true
			pending = append(pending, edges[name]...)
		}
	}
	if len(reached) != len(result.Files) || len(m.Order) != len(result.Files) {
		return bad, ErrSnapshot
	}
	seen := map[string]bool{}
	for _, id := range m.Order {
		if !reached[id] || seen[id] {
			return bad, ErrSnapshot
		}
		seen[id] = true
	}
	// The original manifest bytes, not a remarshal, bind the active instance.
	again, err := readFile(root, "manifest.json", MaxFileBytes)
	if err != nil || !bytes.Equal(again, raw) {
		return bad, ErrSnapshot
	}
	return result, nil
}
func validText(b []byte) bool {
	return bytes.Equal([]byte(strings.ToValidUTF8(string(b), "\ufffd")), b)
}
func readFile(root *os.Root, name string, limit int) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, ErrSnapshot
	}
	parts := strings.Split(name, "/")
	for n := range parts {
		info, e := root.Lstat(strings.Join(parts[:n+1], "/"))
		if e != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, ErrSnapshot
		}
	}
	f, e := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return nil, ErrSnapshot
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Size() > int64(limit) {
		return nil, ErrSnapshot
	}
	actual, e := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	if e != nil || actual != filepath.Join(root.Name(), name) {
		return nil, ErrSnapshot
	}
	b, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if e != nil || len(b) > limit {
		return nil, ErrSnapshot
	}
	after, e := f.Stat()
	if e != nil {
		return nil, ErrSnapshot
	}
	current, e := root.Lstat(name)
	if e != nil || !os.SameFile(before, after) || !os.SameFile(after, current) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || current.Mode()&os.ModeSymlink != 0 {
		return nil, ErrSnapshot
	}
	return b, nil
}

// Write preserves the exact already-validated active snapshot bytes.
func (s Snapshot) Write(directory *owned.Directory) error {
	files, e := directory.CreateChild("files")
	if e != nil {
		return e
	}
	defer files.Close()
	for _, id := range s.Manifest.Order {
		components := strings.Split(s.Relative[id], "/")
		parent := files
		opened := []*owned.Directory{}
		for _, name := range components[:len(components)-1] {
			next, err := parent.Child(name)
			if err != nil {
				for _, d := range opened {
					d.Close()
				}
				return err
			}
			opened = append(opened, next)
			parent = next
		}
		e = parent.Atomic(components[len(components)-1], s.Files[id])
		for _, d := range opened {
			d.Close()
		}
		if e != nil {
			return e
		}
	}
	return directory.Atomic("manifest.json", s.Raw)
}
