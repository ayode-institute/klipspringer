// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package readtool

import (
	"container/heap"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const MaxListEntries = 200

type ListRequest struct {
	Path  string `json:"path"`
	After string `json:"after,omitempty"`
	Limit int    `json:"limit,omitempty"`
}
type Entry struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}
type ListMetadata struct {
	Version    int    `json:"version"`
	Operation  string `json:"operation"`
	Path       string `json:"path"`
	Entries    int    `json:"entries"`
	Next       string `json:"next"`
	TextSHA256 string `json:"textSHA256"`
}
type ListResponse struct {
	Text     string       `json:"text"`
	Metadata ListMetadata `json:"metadata"`
}

// Retain only the next page plus one lookahead entry. Memory does not grow
// with directory size or cursor position; scans never write an index file.
type entryHeap []Entry

func (h entryHeap) Len() int           { return len(h) }
func (h entryHeap) Less(i, j int) bool { return h[i].Name > h[j].Name }
func (h entryHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *entryHeap) Push(v any)        { *h = append(*h, v.(Entry)) }
func (h *entryHeap) Pop() any          { a := *h; v := a[len(a)-1]; *h = a[:len(a)-1]; return v }

func (r *Reader) List(ctx context.Context, q ListRequest) (ListResponse, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out ListResponse
	if r.closed || !validText(q.Path) || q.Limit < 0 || q.Limit > MaxListEntries ||
		(q.After != "" && (!validText(q.After) || filepath.Base(q.After) != q.After || q.After == "." || q.After == "..")) {
		return out, ErrRead
	}
	if q.Limit == 0 {
		q.Limit = 100
	}
	path := q.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.policy.Root, path)
	}
	path = filepath.Clean(path)
	// Exact external file grants never authorize directory discovery.
	if !inside(r.policy.Root, path) || !canonical(path) || r.policy.protected(path) || r.policy.denied(path, "list") || r.root.verify() != nil {
		return out, ErrRead
	}
	rel, err := filepath.Rel(r.policy.Root, path)
	if err != nil {
		return out, ErrRead
	}
	f, err := r.root.root.OpenFile(rel, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return out, ErrRead
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.IsDir() || descriptorPath(f) != path || r.root.verify() != nil {
		return out, ErrRead
	}
	selected := &entryHeap{}
	for {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		entries, readErr := f.ReadDir(128)
		if readErr != nil && readErr != io.EOF {
			return out, ErrRead
		}
		for _, entry := range entries {
			name := entry.Name()
			if name <= q.After || !validText(name) || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			child := filepath.Join(path, name)
			if r.policy.protected(child) || r.policy.denied(child, "list") || !canonical(child) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return out, ErrRead
			}
			kind := "file"
			if info.IsDir() {
				kind = "directory"
			} else if !info.Mode().IsRegular() {
				continue
			}
			candidate := Entry{name, kind}
			if selected.Len() < q.Limit+1 {
				heap.Push(selected, candidate)
			} else if name < (*selected)[0].Name {
				(*selected)[0] = candidate
				heap.Fix(selected, 0)
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	if verifyFile(r.root, f, path, before) != nil {
		return out, ErrRead
	}
	r.generationMu.Lock()
	prior, seen := r.directories[path]
	if !seen && len(r.directories) < 1024 {
		r.directories[path] = before
	} else if !seen {
		r.generationMu.Unlock()
		return out, ErrRead
	}
	r.generationMu.Unlock()
	if seen && !sameGeneration(prior, before) {
		return out, ErrRead
	}
	entries := []Entry(*selected)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	next := ""
	if len(entries) > q.Limit {
		entries = entries[:q.Limit]
		next = entries[len(entries)-1].Name
	}
	if entries == nil {
		entries = []Entry{}
	}
	for {
		encoded, err := json.Marshal(entries)
		if err != nil {
			return out, ErrRead
		}
		cursor := "none"
		if next != "" {
			value, _ := json.Marshal(next)
			cursor = string(value)
		}
		out.Text = fmt.Sprintf("klipspringer-repository-list v1\npath %s\nentries %d\nnext %s\n--\n%s\n", path, len(entries), cursor, encoded)
		if len(out.Text) <= MaxPageBytes {
			break
		}
		if len(entries) <= 1 {
			return ListResponse{}, ErrRead
		}
		entries = entries[:len(entries)-1]
		next = entries[len(entries)-1].Name
	}
	// Directory names are discovery only; no source hash or content receipt.
	digest := sha256.Sum256([]byte(out.Text))
	out.Metadata = ListMetadata{1, "list", path, len(entries), next, hex.EncodeToString(digest[:])}
	if strings.ContainsRune(out.Text, '\x00') {
		return ListResponse{}, ErrRead
	}
	return out, nil
}
