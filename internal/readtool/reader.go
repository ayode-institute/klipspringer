// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package readtool

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"
)

const MaxPageBytes = 48 << 10
const MaxPageLines = 2000
const segmentUnits = 1000

type Source struct {
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
	Lines  int    `json:"lines"`
}
type Cursor struct {
	Line int `json:"line"`
	Part int `json:"part"`
}
type Part struct {
	Line  int `json:"line"`
	Part  int `json:"part"`
	Parts int `json:"parts"`
}
type Page struct {
	StartLine int `json:"startLine"`
	EndLine   int `json:"endLine"`
}
type Metadata struct {
	Version    int     `json:"version"`
	Operation  string  `json:"operation"`
	Path       string  `json:"path"`
	Source     Source  `json:"source"`
	Page       Page    `json:"page"`
	Next       *Cursor `json:"next"`
	Parts      []Part  `json:"parts"`
	TextSHA256 string  `json:"textSHA256"`
}
type Response struct {
	Text     string   `json:"text"`
	Metadata Metadata `json:"metadata"`
}
type Request struct {
	Path   string `json:"path"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Part   int    `json:"part,omitempty"`
}

type boundary struct {
	path string
	root *os.Root
	dir  *os.File
	info os.FileInfo
}
type exact struct {
	boundary *boundary
	grant    Grant
	info     os.FileInfo
}
type generation struct {
	source Source
	info   os.FileInfo
}
type Reader struct {
	mu           sync.RWMutex
	policy       Policy
	root         *boundary
	exact        map[string]exact
	generationMu sync.Mutex
	generations  map[string]generation
	directories  map[string]os.FileInfo
	closed       bool
	// Tests inject replacement after a descriptor is pinned. Production is nil.
	afterOpen func(*os.File)
}

func newBoundary(path string) (*boundary, error) {
	if !canonical(path) {
		return nil, ErrRead
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, ErrRead
	}
	dir, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, ErrRead
	}
	info, err := dir.Stat()
	if err != nil {
		dir.Close()
		root.Close()
		return nil, ErrRead
	}
	b := &boundary{path, root, dir, info}
	if b.verify() != nil {
		b.close()
		return nil, ErrRead
	}
	return b, nil
}
func (b *boundary) close() { b.dir.Close(); b.root.Close() }
func descriptorPath(f *os.File) string {
	s, _ := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(f.Fd()), 10))
	return s
}
func (b *boundary) verify() error {
	info, err := os.Lstat(b.path)
	if err != nil || !info.IsDir() || !os.SameFile(b.info, info) || descriptorPath(b.dir) != b.path || !canonical(b.path) {
		return ErrRead
	}
	return nil
}
func sameGeneration(a, b os.FileInfo) bool {
	x, xok := a.Sys().(*syscall.Stat_t)
	y, yok := b.Sys().(*syscall.Stat_t)
	return xok && yok && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && x.Ctim == y.Ctim
}
func (b *boundary) open(path string) (*os.File, os.FileInfo, error) {
	if b.verify() != nil || !canonical(path) || !inside(b.path, path) {
		return nil, nil, ErrRead
	}
	rel, err := filepath.Rel(b.path, path)
	if err != nil || rel == "." {
		return nil, nil, ErrRead
	}
	f, err := b.root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, ErrRead
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || descriptorPath(f) != path || b.verify() != nil {
		f.Close()
		return nil, nil, ErrRead
	}
	return f, info, nil
}
func verifyFile(b *boundary, f *os.File, path string, before os.FileInfo) error {
	after, err := f.Stat()
	if err != nil {
		return ErrRead
	}
	named, err := os.Lstat(path)
	if err != nil || !sameGeneration(before, after) || !sameGeneration(before, named) || descriptorPath(f) != path || !canonical(path) || b.verify() != nil {
		return ErrRead
	}
	return nil
}

func New(policy Policy, grants []Grant) (*Reader, error) {
	if policy.validate() != nil || len(grants) > 16384 {
		return nil, ErrRead
	}
	root, err := newBoundary(policy.Root)
	if err != nil {
		return nil, err
	}
	r := &Reader{policy: policy, root: root, exact: map[string]exact{}, generations: map[string]generation{}, directories: map[string]os.FileInfo{}}
	r.policy.ProtectedRoots = append([]string{}, policy.ProtectedRoots...)
	r.policy.Rules = append([]Rule{}, policy.Rules...)
	fail := func() (*Reader, error) { r.Close(); return nil, ErrRead }
	for _, g := range grants {
		h, err := hex.DecodeString(g.SHA256)
		if err != nil || len(h) != sha256.Size || g.SHA256 != strings.ToLower(g.SHA256) || g.Bytes < 0 || !canonical(g.Path) || r.policy.protected(g.Path) || r.policy.denied(g.Path, "read") {
			return fail()
		}
		if _, ok := r.exact[g.Path]; ok {
			return fail()
		}
		b := root
		if !inside(root.path, g.Path) {
			b, err = newBoundary(filepath.Dir(g.Path))
			if err != nil {
				return fail()
			}
		}
		f, info, err := b.open(g.Path)
		if err != nil {
			if b != root {
				b.close()
			}
			return fail()
		}
		f.Close()
		r.exact[g.Path] = exact{b, g, info}
		if info.Size() != g.Bytes {
			return fail()
		}
	}
	return r, nil
}
func (r *Reader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	for _, e := range r.exact {
		if e.boundary != r.root {
			e.boundary.close()
		}
	}
	r.root.close()
	return nil
}

func (r *Reader) resolve(path string) (string, *boundary, error) {
	if !validText(path) {
		return "", nil, ErrRead
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.policy.Root, path)
	}
	path = filepath.Clean(path)
	if r.policy.protected(path) || r.policy.denied(path, "read") || !canonical(path) {
		return "", nil, ErrRead
	}
	if g, ok := r.exact[path]; ok {
		return path, g.boundary, nil
	}
	if !inside(r.policy.Root, path) {
		return "", nil, ErrRead
	}
	return path, r.root, nil
}

type lineSpan struct {
	start, end   int64
	units, parts int
}
type scanResult struct {
	source   Source
	selected []lineSpan
}

// scan retains only metadata for the requested line range. Even a single
// multi-megabyte line consumes a fixed scan buffer, never a whole-line buffer.
func scan(ctx context.Context, f *os.File, offset, limit int) (scanResult, error) {
	var out scanResult
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return out, ErrRead
	}
	h := sha256.New()
	br := bufio.NewReaderSize(io.TeeReader(f, h), 64<<10)
	line, units, parts, partUnits := 1, 0, 1, 0
	var pos, start int64
	saw, lastNL := false, false
	finish := func() {
		if line >= offset && line-offset < limit {
			out.selected = append(out.selected, lineSpan{start, pos, units, parts})
		}
	}
	for {
		if pos%(64<<10) < 4 {
			if err := ctx.Err(); err != nil {
				return out, err
			}
		}
		ch, size, err := br.ReadRune()
		if err == io.EOF {
			break
		}
		if err != nil || (ch == utf8.RuneError && size == 1) || ch == 0 {
			return out, ErrRead
		}
		saw = true
		if ch == '\n' {
			finish()
			pos++
			start = pos
			line++
			units = 0
			parts = 1
			partUnits = 0
			lastNL = true
			continue
		}
		lastNL = false
		if pos == 0 && ch == '\ufeff' {
			pos += int64(size)
			continue
		}
		width := 1
		if ch > 0xffff {
			width = 2
		}
		units += width
		if partUnits+width > segmentUnits {
			parts++
			partUnits = 0
		}
		partUnits += width
		pos += int64(size)
	}
	if saw && !lastNL {
		finish()
		out.source.Lines = line
	} else {
		out.source.Lines = line - 1
	}
	out.source.Bytes = pos
	out.source.SHA256 = hex.EncodeToString(h.Sum(nil))
	return out, nil
}

func readPieces(ctx context.Context, f *os.File, span lineSpan, number int, emit func(int, string) bool) error {
	br := bufio.NewReaderSize(io.NewSectionReader(f, span.start, span.end-span.start), 64<<10)
	var text strings.Builder
	units, ordinal := 0, 1
	first := true
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ch, size, err := br.ReadRune()
		if err == io.EOF {
			break
		}
		if err != nil || (ch == utf8.RuneError && size == 1) || ch == 0 || ch == '\n' {
			return ErrRead
		}
		if first {
			first = false
			if number == 1 && ch == '\ufeff' {
				continue
			}
		}
		width := 1
		if ch > 0xffff {
			width = 2
		}
		if span.units > 2000 && units+width > segmentUnits {
			if !emit(ordinal, text.String()) {
				return nil
			}
			ordinal++
			text.Reset()
			units = 0
		}
		text.WriteRune(ch)
		units += width
		if span.units <= 2000 && units > 2000 {
			return ErrRead
		}
	}
	if text.Len() > 0 || span.units <= 2000 {
		emit(ordinal, text.String())
	}
	return nil
}

func header(path string, s Source, page Page, next *Cursor) string {
	h := fmt.Sprintf("klipspringer-repository-read v1\npath %s\nsource sha256 %s bytes %d lines %d\npage lines %d-%d\n", path, s.SHA256, s.Bytes, s.Lines, page.StartLine, page.EndLine)
	if next != nil {
		h += fmt.Sprintf("next line %d part %d\n", next.Line, next.Part)
	}
	return h + "--\n"
}

func (r *Reader) Read(ctx context.Context, q Request) (Response, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out Response
	if ctx == nil || r.closed || q.Offset < 0 || q.Limit < 0 || q.Part < 0 || q.Limit > MaxPageLines {
		return out, ErrRead
	}
	if q.Offset == 0 {
		q.Offset = 1
	}
	if q.Limit == 0 {
		q.Limit = 200
	}
	if q.Part == 0 {
		q.Part = 1
	}
	path, b, err := r.resolve(q.Path)
	if err != nil {
		return out, err
	}
	f, before, err := b.open(path)
	if err != nil {
		return out, err
	}
	defer f.Close()
	if bound, ok := r.exact[path]; ok && !sameGeneration(bound.info, before) {
		return out, ErrRead
	}
	if r.afterOpen != nil {
		r.afterOpen(f)
	}
	scan, err := scan(ctx, f, q.Offset, q.Limit)
	if err != nil {
		return out, err
	}
	if bound, ok := r.exact[path]; ok && (bound.grant.SHA256 != scan.source.SHA256 || bound.grant.Bytes != scan.source.Bytes) {
		return out, ErrRead
	}
	if scan.source.Lines == 0 && (q.Offset != 1 || q.Part != 1) {
		return out, ErrRange
	}
	if scan.source.Lines > 0 && q.Offset > scan.source.Lines {
		return out, ErrRange
	}
	maxParts := 1
	for _, s := range scan.selected {
		if s.parts > maxParts {
			maxParts = s.parts
		}
	}
	reserve := header(path, scan.source, Page{q.Offset, scan.source.Lines}, &Cursor{scan.source.Lines + 1, maxParts + 1})
	budget := len(reserve)
	maxRecords := MaxPageLines - strings.Count(reserve, "\n")
	var records []string
	meta := Metadata{Version: 1, Operation: "read", Path: path, Source: scan.source, Page: Page{q.Offset, q.Offset - 1}, Parts: []Part{}}
	for i, span := range scan.selected {
		number, first := q.Offset+i, 1
		if i == 0 {
			first = q.Part
		}
		count := 1
		if span.units > 2000 {
			count = span.parts
		}
		if first > count {
			return out, ErrRange
		}
		err = readPieces(ctx, f, span, number, func(ordinal int, piece string) bool {
			if ordinal < first {
				return true
			}
			label := fmt.Sprintf("%d: ", number)
			if span.units > 2000 {
				label = fmt.Sprintf("%d.%d/%d: ", number, ordinal, count)
			}
			record := label + piece
			if budget+len(record)+1 > MaxPageBytes || len(records) >= maxRecords {
				meta.Next = &Cursor{number, ordinal}
				return false
			}
			records = append(records, record)
			budget += len(record) + 1
			meta.Page.EndLine = number
			if span.units > 2000 {
				meta.Parts = append(meta.Parts, Part{number, ordinal, count})
			}
			return true
		})
		if err != nil {
			return out, err
		}
		if meta.Next != nil {
			break
		}
	}
	if meta.Next == nil && meta.Page.EndLine < scan.source.Lines {
		meta.Next = &Cursor{meta.Page.EndLine + 1, 1}
	}
	if scan.source.Lines > 0 && len(records) == 0 {
		return out, ErrRead
	}
	if verifyFile(b, f, path, before) != nil {
		return out, ErrRead
	}
	r.generationMu.Lock()
	prior, seen := r.generations[path]
	if !seen {
		if len(r.generations) >= 16384 {
			r.generationMu.Unlock()
			return out, ErrRead
		}
		r.generations[path] = generation{scan.source, before}
	}
	r.generationMu.Unlock()
	if seen && (prior.source != scan.source || !sameGeneration(prior.info, before)) {
		return out, ErrRead
	}
	text := header(path, scan.source, meta.Page, meta.Next) + strings.Join(records, "\n")
	if len(records) > 0 {
		text += "\n"
	}
	if len(text) > MaxPageBytes {
		return out, ErrRead
	}
	digest := sha256.Sum256([]byte(text))
	meta.TextSHA256 = hex.EncodeToString(digest[:])
	return Response{text, meta}, nil
}
