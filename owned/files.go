// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package owned

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ErrOwnership reports a refused runtime identity or a refused filesystem boundary.
var ErrOwnership = errors.New("owned runtime identity or filesystem boundary refused")

// SanitizedCause retains machine-readable causes while keeping raw underlying
// error text out of public messages and persisted diagnostics.
func SanitizedCause(category, cause error) error {
	if cause == nil {
		return category
	}
	return &sanitizedCause{category: category, cause: cause}
}

type sanitizedCause struct {
	category error
	cause    error
}

func (e *sanitizedCause) Error() string   { return e.category.Error() }
func (e *sanitizedCause) Unwrap() []error { return []error{e.category, e.cause} }

// Identity is a process's Linux identity: PID, start time in clock ticks since boot, and boot ID, which
// together survive PID reuse.
type Identity struct {
	PID            int    `json:"pid"`
	TicksSinceBoot string `json:"ticksSinceBoot"`
	BootID         string `json:"bootId"`
}

// Current returns the calling process's identity.
func Current() (Identity, error) { return ReadIdentity(os.Getpid()) }

// ReadIdentity returns another process's identity from /proc.
func ReadIdentity(pid int) (Identity, error) {
	if pid <= 0 {
		return Identity{}, ErrOwnership
	}
	data, e := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if e != nil {
		return Identity{}, ErrOwnership
	}
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return Identity{}, ErrOwnership
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return Identity{}, ErrOwnership
	}
	if _, e = strconv.ParseUint(fields[19], 10, 64); e != nil {
		return Identity{}, ErrOwnership
	}
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil || strings.TrimSpace(string(boot)) == "" {
		return Identity{}, ErrOwnership
	}
	return Identity{pid, fields[19], strings.TrimSpace(string(boot))}, nil
}

// Matches reports whether the process still matches this identity: same boot, same start ticks.
func (i Identity) Matches() bool { current, e := ReadIdentity(i.PID); return e == nil && i == current }

// SyncDir flushes a directory's entries to stable storage.
func SyncDir(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	err := f.Sync()
	closeErr := f.Close()
	return errors.Join(err, closeErr)
}

// PrivateDir creates a directory only its owner may read, and refuses one that exists with wider access.
func PrivateDir(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrOwnership
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return ErrOwnership
	}
	info, e := os.Lstat(path)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return ErrOwnership
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Getuid() {
		return ErrOwnership
	}
	return nil
}

// Directory pins the private parent inode. Every operation stays relative to
// that descriptor; a renamed or replaced pathname refuses acknowledgement.
type Directory struct {
	root    *os.Root
	dir     *os.File
	path    string
	initial os.FileInfo
}

// OpenDirectory opens an existing directory for bounded, symlink-refusing operations.
func OpenDirectory(path string) (*Directory, error) {
	if err := PrivateDir(path); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	dir, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	info, err := dir.Stat()
	if err != nil {
		dir.Close()
		root.Close()
		return nil, err
	}
	d := &Directory{root, dir, path, info}
	if err := d.Verify(); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// Close releases the directory handle.
func (d *Directory) Close() error { return errors.Join(d.dir.Close(), d.root.Close()) }

// Verify checks the directory is still the one that was opened, not a replacement at the same path.
func (d *Directory) Verify() error {
	if err := PrivateDir(d.path); err != nil {
		return err
	}
	current, err := os.Lstat(d.path)
	if err != nil || !os.SameFile(d.initial, current) {
		return ErrOwnership
	}
	resolved, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(d.dir.Fd())))
	if err != nil || resolved != d.path {
		return ErrOwnership
	}
	return nil
}
func leaf(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name
}

// OpenAppend opens name for appending and reports whether this call created it.
// A caller that appends to an existing file does not need to sync the directory:
// the entry is already durable, and syncing it on every append turns a journal
// write into a metadata write.
func (d *Directory) OpenAppend(name string) (*os.File, bool, error) {
	f, e := d.OpenFile(name, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_EXCL)
	if e == nil {
		return f, true, nil
	}
	if !errors.Is(e, os.ErrExist) {
		return nil, false, e
	}
	f, e = d.OpenFile(name, os.O_WRONLY|os.O_APPEND)
	if e != nil {
		return nil, false, e
	}
	return f, false, nil
}

// Atomic writes data to name by replacement, syncing the file and its directory before reporting success.
func (d *Directory) Atomic(name string, data []byte) error {
	if !leaf(name) {
		return ErrOwnership
	}
	if err := d.Verify(); err != nil {
		return err
	}
	if info, err := d.root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return ErrOwnership
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	id, err := RandomID()
	if err != nil {
		return err
	}
	temporary := ".pending-" + id
	f, err := d.root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer d.root.Remove(temporary)
	n, err := f.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = d.Verify(); err != nil {
		return err
	}
	if err = d.root.Rename(temporary, name); err != nil {
		return err
	}
	if err = d.dir.Sync(); err != nil {
		return err
	}
	return d.Verify()
}

// Atomic replaces one regular file in a pinned private directory and syncs it.
func Atomic(path string, data []byte) error {
	d, err := OpenDirectory(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Atomic(filepath.Base(path), data)
}

// RandomID returns a random identifier for a new run or file.
func RandomID() (string, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}

// Lock takes an exclusive advisory lock on path and returns the held file.
func Lock(path string) (*os.File, error) {
	d, err := OpenDirectory(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.Lock(filepath.Base(path))
}

// privateRegular refuses aliases and files whose contents are shared outside
// the current owner's private runtime state. Check the opened inode, not a
// pathname that could be replaced before use.
func privateRegular(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid() && stat.Nlink == 1
}

// Lock takes an exclusive advisory lock on a name inside the directory.
func (d *Directory) Lock(name string) (*os.File, error) {
	if !leaf(name) {
		return nil, ErrOwnership
	}
	if err := d.Verify(); err != nil {
		return nil, err
	}
	f, err := d.root.OpenFile(name, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !privateRegular(info) {
		f.Close()
		return nil, ErrOwnership
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	if err = d.Verify(); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// OpenFile grants a single leaf beneath the pinned parent and refuses aliases.
func (d *Directory) OpenFile(name string, flags int) (*os.File, error) {
	// Truncation acts during open, before inode ownership can be checked.
	// Replacement writes must use Atomic; append/read are the journal API.
	if !leaf(name) || flags&os.O_TRUNC != 0 {
		return nil, ErrOwnership
	}
	if e := d.Verify(); e != nil {
		return nil, e
	}
	f, e := d.root.OpenFile(name, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if e != nil {
		return nil, e
	}
	info, e := f.Stat()
	if e != nil || !privateRegular(info) {
		f.Close()
		return nil, ErrOwnership
	}
	resolved, e := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
	if e != nil || resolved != filepath.Join(d.path, name) {
		f.Close()
		return nil, ErrOwnership
	}
	if e = d.Verify(); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}

// Child opens a subdirectory, confined to the parent's root.
func (d *Directory) Child(name string) (*Directory, error) {
	if !leaf(name) {
		return nil, ErrOwnership
	}
	if e := d.Verify(); e != nil {
		return nil, e
	}
	if e := d.root.Mkdir(name, 0700); e != nil && !os.IsExist(e) {
		return nil, e
	}
	child, e := OpenDirectory(filepath.Join(d.path, name))
	if e != nil {
		return nil, e
	}
	if e = d.dir.Sync(); e != nil {
		child.Close()
		return nil, e
	}
	if e = d.Verify(); e != nil {
		child.Close()
		return nil, e
	}
	return child, nil
}

// Names lists the directory's entries.
func (d *Directory) Names() ([]string, error) {
	if e := d.Verify(); e != nil {
		return nil, e
	}
	f, e := d.root.Open(".")
	if e != nil {
		return nil, e
	}
	defer f.Close()
	names, e := f.Readdirnames(-1)
	if e != nil {
		return nil, e
	}
	if e = d.Verify(); e != nil {
		return nil, e
	}
	return names, nil
}

// Remove deletes one entry from the directory.
func (d *Directory) Remove(name string) error {
	if !leaf(name) {
		return ErrOwnership
	}
	if e := d.Verify(); e != nil {
		return e
	}
	if e := d.root.Remove(name); e != nil && !os.IsNotExist(e) {
		return e
	}
	if e := d.dir.Sync(); e != nil {
		return e
	}
	return d.Verify()
}

// Sync flushes the directory's entries.
func (d *Directory) Sync() error {
	if e := d.dir.Sync(); e != nil {
		return e
	}
	return d.Verify()
}

// CreateChild allocates a new child and refuses adoption of an existing node.
func (d *Directory) CreateChild(name string) (*Directory, error) {
	if !leaf(name) {
		return nil, ErrOwnership
	}
	if e := d.Verify(); e != nil {
		return nil, e
	}
	if e := d.root.Mkdir(name, 0700); e != nil {
		return nil, e
	}
	child, e := OpenDirectory(filepath.Join(d.path, name))
	if e != nil {
		return nil, e
	}
	if e = errors.Join(d.dir.Sync(), d.Verify()); e != nil {
		child.Close()
		return nil, e
	}
	return child, nil
}

// EnsurePrivate creates absent path components through canonical opened parents.
// Existing directories are never chmodded or adopted if the final root is public.
func EnsurePrivate(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrOwnership
	}
	if _, e := os.Lstat(path); e == nil {
		return PrivateDir(path)
	} else if !os.IsNotExist(e) {
		return e
	}
	parent := filepath.Dir(path)
	if _, e := os.Lstat(parent); os.IsNotExist(e) {
		if e = EnsurePrivate(parent); e != nil {
			return e
		}
	} else if e != nil {
		return e
	}
	real, e := filepath.EvalSymlinks(parent)
	if e != nil || real != parent {
		return ErrOwnership
	}
	root, e := os.OpenRoot(parent)
	if e != nil {
		return e
	}
	defer root.Close()
	if e = root.Mkdir(filepath.Base(path), 0700); e != nil {
		return e
	}
	if e = SyncDir(parent); e != nil {
		return e
	}
	return PrivateDir(path)
}

// Alive distinguishes retained process identity from an unreaped exited parent.
func (i Identity) Alive() bool {
	if !i.Matches() {
		return false
	}
	data, e := os.ReadFile("/proc/" + strconv.Itoa(i.PID) + "/stat")
	if e != nil {
		return false
	}
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return false
	}
	fields := strings.Fields(string(data[end+1:]))
	return len(fields) > 0 && fields[0] != "Z" && fields[0] != "X" && i.Matches()
}

// RemoveTree empties the pinned directory without following replaced pathnames
// or symlinks, then removes only its still-owned empty directory entry.
func (d *Directory) RemoveTree() error {
	if e := d.Verify(); e != nil {
		return e
	}
	names, e := d.Names()
	if e != nil {
		return e
	}
	for _, name := range names {
		if e = d.root.RemoveAll(name); e != nil {
			return e
		}
	}
	if e = d.Verify(); e != nil {
		return e
	}
	parent, e := os.OpenRoot(filepath.Dir(d.path))
	if e != nil {
		return e
	}
	defer parent.Close()
	leaf := filepath.Base(d.path)
	info, e := parent.Lstat(leaf)
	if e != nil || !os.SameFile(info, d.initial) {
		return ErrOwnership
	}
	return parent.Remove(leaf)
}

// EachName scans a pinned directory with bounded memory. The callback must not
// interpret a missing entry as valid history; callers validate exact inventories.
func (d *Directory) EachName(visit func(string) error) (err error) {
	if err = d.Verify(); err != nil {
		return err
	}
	file, err := d.root.Open(".")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	for {
		names, readErr := file.Readdirnames(64)
		for _, name := range names {
			if err = visit(name); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	return d.Verify()
}
