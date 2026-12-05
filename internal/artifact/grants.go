// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package artifact reads only explicit canonical file or directory grants.
package artifact

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

var ErrGrant = errors.New("artifact path is unavailable under the capture grants")

type grant struct {
	root     *os.Root
	dir      *os.File
	path     string
	exact    string
	identity os.FileInfo
}
type Grants struct {
	entries   []grant
	afterOpen func(*os.File)
}

func canonical(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	actual, e := filepath.EvalSymlinks(path)
	return e == nil && actual == path
}
func Open(roots, files []string) (*Grants, error) {
	return openObserved(roots, files, nil)
}

// openObserved exposes the parent-pinned boundary to deterministic race tests.
// Production callers never run an observer.
func openObserved(roots, files []string, afterParentPin func()) (*Grants, error) {
	g := &Grants{}
	fail := func() (*Grants, error) { g.Close(); return nil, ErrGrant }
	add := func(path, exact string) error {
		if !canonical(path) {
			return ErrGrant
		}
		root, e := os.OpenRoot(path)
		if e != nil {
			return e
		}
		dir, e := root.Open(".")
		if e != nil {
			root.Close()
			return e
		}
		info, e := dir.Stat()
		if e != nil {
			dir.Close()
			root.Close()
			return e
		}
		entry := grant{root, dir, path, exact, info}
		g.entries = append(g.entries, entry)
		return entry.verify()
	}
	for _, root := range roots {
		if e := add(root, ""); e != nil {
			return fail()
		}
	}
	for _, file := range files {
		if !canonical(file) {
			return fail()
		}
		info, e := os.Lstat(file)
		if e != nil || !info.Mode().IsRegular() {
			return fail()
		}
		if e = add(filepath.Dir(file), file); e != nil {
			return fail()
		}
		if afterParentPin != nil {
			afterParentPin()
		}
		last := g.entries[len(g.entries)-1]
		f, e := last.root.OpenFile(filepath.Base(file), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if e != nil {
			return fail()
		}
		opened, e := f.Stat()
		actual, linkErr := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
		f.Close()
		if e != nil || linkErr != nil || !opened.Mode().IsRegular() || actual != file || !os.SameFile(info, opened) {
			return fail()
		}
	}
	return g, nil
}
func (g *Grants) Close() error {
	var e error
	for _, r := range g.entries {
		e = errors.Join(e, r.dir.Close(), r.root.Close())
	}
	g.entries = nil
	return e
}
func (r grant) verify() error {
	if !canonical(r.path) {
		return ErrGrant
	}
	info, e := os.Lstat(r.path)
	if e != nil || !os.SameFile(r.identity, info) {
		return ErrGrant
	}
	actual, e := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(r.dir.Fd())))
	if e != nil || actual != r.path {
		return ErrGrant
	}
	return nil
}
func (g *Grants) Read(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	if ctx == nil || !filepath.IsAbs(path) || filepath.Clean(path) != path || maxBytes < 0 || maxBytes >= 1<<62 {
		return nil, ErrGrant
	}
	for _, r := range g.entries {
		if r.exact != "" && path != r.exact {
			continue
		}
		relative, e := filepath.Rel(r.path, path)
		if e != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, "../") {
			continue
		}
		if e = r.verify(); e != nil {
			return nil, e
		}
		prefix := ""
		for _, part := range strings.Split(relative, "/") {
			prefix = filepath.Join(prefix, part)
			info, e := r.root.Lstat(prefix)
			if e != nil || info.Mode()&os.ModeSymlink != 0 {
				return nil, ErrGrant
			}
		}
		f, e := r.root.OpenFile(relative, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if e != nil {
			return nil, ErrGrant
		}
		before, e := f.Stat()
		actual, linkErr := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
		if e != nil || linkErr != nil || !before.Mode().IsRegular() || actual != path || before.Size() > maxBytes {
			f.Close()
			return nil, ErrGrant
		}
		if g.afterOpen != nil {
			g.afterOpen(f)
		}
		var out []byte
		buffer := make([]byte, 64<<10)
		for {
			if e = ctx.Err(); e != nil {
				f.Close()
				return nil, e
			}
			n, readErr := f.Read(buffer)
			if n > 0 {
				if int64(len(out))+int64(n) > maxBytes {
					f.Close()
					return nil, ErrGrant
				}
				out = append(out, buffer[:n]...)
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				f.Close()
				return nil, ErrGrant
			}
		}
		after, e := f.Stat()
		actual, linkErr = os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
		closeErr := f.Close()
		if e != nil || linkErr != nil || closeErr != nil || actual != path || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || int64(len(out)) != after.Size() {
			return nil, ErrGrant
		}
		current, e := r.root.Lstat(relative)
		if e != nil || !os.SameFile(after, current) || !current.Mode().IsRegular() {
			return nil, ErrGrant
		}
		if e = r.verify(); e != nil {
			return nil, e
		}
		return out, nil
	}
	return nil, ErrGrant
}
