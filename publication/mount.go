// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package publication commits compact references through Sassaby's checked append selector.
package publication

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/ayode-institute/klipspringer/owned"
)

// ErrMount reports a refused mount or a refused checked publication.
var ErrMount = errors.New("Sassaby mount or checked publication refused")

const collectionRecords = 64
const collectionBytes = 4 << 20
const maxRowBytes = 65536

// Row is one caller-encoded record. The mount never interprets it: the
// caller's Codec names its stream and sequence and supplies the collection reader.
type Row struct {
	Bytes    []byte
	Stream   string
	Sequence int64
}

// Codec is the caller's record format. Identify validates one encoded row and
// reports the stream and sequence it names; Read returns every encoded row of
// one collection file in order. The mount supplies only the storage discipline.
type Codec interface {
	Identify(row []byte) (stream string, sequence int64, err error)
	Read(path string, ordinal int64) ([][]byte, error)
}

// collectionFits is the bounded-collection rule Sassaby's append selector
// enforces: one hundredth of a collection is reserved for its metadata line.
func collectionFits(records, bytesSoFar, next int) bool {
	return records >= 0 && bytesSoFar >= 0 && records < collectionRecords && next >= 0 && next <= maxRowBytes && bytesSoFar <= collectionBytes-256-next-1
}

// collectionDirectory names the collection whose first row is `first`.
func collectionDirectory(first int64) string { return fmt.Sprintf("registry-v2/s%020d", first) }

// Mount is a checked publication target: an open structured-store directory that publishes one run's
// events.
type Mount struct {
	mu                  sync.Mutex
	root                *os.Root
	dir                 *os.File
	path, identity, run string
	stream              string
	lifecycle           bool
	closed              bool
	lastSequence        int64
	firstSequence       int64
	prefixRows          int
	prefixBytes         int
	streamSeen          string
	codec               Codec
}

func unescape(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}
func mountIdentity(path string) (string, error) {
	b, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil {
		return "", e
	}
	for _, line := range strings.Split(string(b), "\n") {
		sides := strings.SplitN(line, " - ", 2)
		if len(sides) != 2 {
			continue
		}
		a, z := strings.Fields(sides[0]), strings.Fields(sides[1])
		if len(a) < 6 || len(z) < 2 {
			continue
		}
		if unescape(a[4]) == path && z[0] == "fuse.sassaby" && z[1] == "sassaby" {
			return a[0] + "/" + a[2], nil
		}
	}
	return "", ErrMount
}

// Open binds a publication mount under path to a run identity and codec.
func Open(path, run string, codec Codec) (*Mount, error) {
	if codec == nil || !filepath.IsAbs(path) || filepath.Clean(path) != path || !fs.ValidPath(run) || run == "." {
		return nil, ErrMount
	}
	actual, e := filepath.EvalSymlinks(path)
	if e != nil || actual != path {
		return nil, owned.SanitizedCause(ErrMount, e)
	}
	identity, e := mountIdentity(path)
	if e != nil {
		return nil, e
	}
	root, e := os.OpenRoot(path)
	if e != nil {
		return nil, e
	}
	dir, e := root.Open(".")
	if e != nil {
		root.Close()
		return nil, e
	}
	m := &Mount{root: root, dir: dir, path: path, identity: identity, run: run, codec: codec}
	if e = m.verify(); e != nil {
		m.Close()
		return nil, e
	}
	return m, nil
}

// OpenLifecycle uses a separate namespace and stream from capture events.
func OpenLifecycle(path, run, stream string, codec Codec) (*Mount, error) {
	if stream == "" || strings.ContainsAny(stream, "/\\") || stream == "." || stream == ".." {
		return nil, ErrMount
	}
	m, e := Open(path, run, codec)
	if e != nil {
		return nil, e
	}
	m.run = filepath.Join(run, "lifecycle", stream)
	m.stream = stream
	m.lifecycle = true
	return m, nil
}

// identify applies the caller's codec and this mount's own namespace rule.
func (m *Mount) identify(row []byte) (Row, error) {
	if m.codec == nil {
		return Row{}, ErrMount
	}
	stream, sequence, err := m.codec.Identify(row)
	if err != nil || sequence < 1 {
		return Row{}, ErrMount
	}
	if m.lifecycle && stream != m.stream {
		return Row{}, ErrMount
	}
	return Row{Bytes: row, Stream: stream, Sequence: sequence}, nil
}

// Close releases the mount.
func (m *Mount) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	return errors.Join(m.dir.Close(), m.root.Close())
}
func (m *Mount) verify() error {
	if m.closed {
		return ErrMount
	}
	id, e := mountIdentity(m.path)
	if e != nil || id != m.identity {
		return owned.SanitizedCause(ErrMount, e)
	}
	var info syscall.Statfs_t
	if e := syscall.Fstatfs(int(m.dir.Fd()), &info); e != nil || info.Type != 0x65735546 {
		return owned.SanitizedCause(ErrMount, e)
	}
	pinned, e := m.dir.Stat()
	if e != nil {
		return e
	}
	current, e := os.Stat(m.path)
	if e != nil || !os.SameFile(pinned, current) {
		return owned.SanitizedCause(ErrMount, e)
	}
	actual, e := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(m.dir.Fd())))
	if e != nil || actual != m.path {
		return owned.SanitizedCause(ErrMount, e)
	}
	return nil
}
func (m *Mount) directory(relative string) (*os.Root, *os.File, error) {
	root, e := m.root.OpenRoot(".")
	if e != nil {
		return nil, nil, e
	}
	parts := strings.Split(relative, "/")
	current := ""
	for _, part := range parts {
		if e = root.Mkdir(part, 0700); e != nil && !os.IsExist(e) {
			return nil, nil, errors.Join(e, root.Close())
		}
		info, e := root.Lstat(part)
		if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, nil, owned.SanitizedCause(ErrMount, errors.Join(e, root.Close()))
		}
		next, e := root.OpenRoot(part)
		closeErr := root.Close()
		if e != nil || closeErr != nil {
			if next != nil {
				closeErr = errors.Join(closeErr, next.Close())
			}
			return nil, nil, errors.Join(e, closeErr)
		}
		root = next
		current = filepath.Join(current, part)
		f, e := root.Open(".")
		if e != nil {
			return nil, nil, errors.Join(e, root.Close())
		}
		actual, e := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
		e = errors.Join(e, f.Close())
		if e != nil || actual != filepath.Join(m.path, current) {
			return nil, nil, owned.SanitizedCause(ErrMount, errors.Join(e, root.Close()))
		}
	}
	f, e := root.Open(".")
	if e != nil {
		return nil, nil, errors.Join(e, root.Close())
	}
	return root, f, nil
}
func (m *Mount) readRows(root *os.Root) ([][]byte, error) {
	if _, e := root.Lstat("@events"); os.IsNotExist(e) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	return m.codec.Read(filepath.Join(root.Name(), "@events"), 1)
}

// Publish appends one encoded row, or verifies that the identical row is
// already retained. The caller owns the row's meaning; the mount owns the bytes.
func (m *Mount) Publish(row []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.publish(row)
}
func (m *Mount) publish(wire []byte) (err error) {
	if e := m.verify(); e != nil {
		return e
	}
	record, e := m.identify(wire)
	if e != nil {
		return e
	}
	if m.streamSeen != "" && m.streamSeen != record.Stream {
		return ErrMount
	}
	first := m.firstSequence
	if first == 0 || record.Sequence != m.lastSequence+1 || m.lastSequence == math.MaxInt64 {
		first, e = m.locate(record.Sequence)
		if e != nil {
			return e
		}
	} else if !collectionFits(m.prefixRows, m.prefixBytes, len(wire)) {
		first = record.Sequence
	}
	relative := filepath.Join(m.run, collectionDirectory(first))
	root, dir, e := m.directory(relative)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, dir.Close(), root.Close()) }()
	verify := func() error {
		if e := m.verify(); e != nil {
			return e
		}
		actual, e := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(dir.Fd())))
		if e != nil || actual != filepath.Join(m.path, relative) {
			return owned.SanitizedCause(ErrMount, e)
		}
		return nil
	}
	if e = verify(); e != nil {
		return e
	}
	rows, e := m.readRows(root)
	if e != nil {
		return e
	}
	index := record.Sequence - first
	if index < 0 || index > int64(len(rows)) {
		return ErrMount
	}
	total, allBytes := 0, 0
	for n, row := range rows {
		stored, err := m.identify(row)
		if err != nil || stored.Stream != record.Stream || stored.Sequence != first+int64(n) || !collectionFits(n, allBytes, len(row)) {
			return owned.SanitizedCause(ErrMount, err)
		}
		allBytes += len(row) + 1
		if int64(n) < index {
			total += len(row) + 1
		}
	}
	// A full existing predecessor can roll only at its next global sequence.
	if index == int64(len(rows)) && len(rows) > 0 && !collectionFits(len(rows), allBytes, len(wire)) {
		m.firstSequence = first
		m.lastSequence = record.Sequence - 1
		m.prefixRows = len(rows)
		m.prefixBytes = allBytes
		return m.publish(wire)
	}
	if !collectionFits(int(index), total, len(wire)) {
		return ErrMount
	}
	if index < int64(len(rows)) {
		if !bytes.Equal(rows[index], wire) {
			return ErrMount
		}
	} else {
		f, err := root.OpenFile("@events[_count]", os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0600)
		if err != nil {
			return err
		}
		n, err := f.Write(wire)
		if err == nil && n != len(wire) {
			err = io.ErrShortWrite
		}
		if err == nil {
			err = f.Sync()
		}
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		if e = verify(); e != nil {
			return e
		}
		after, err := m.readRows(root)
		if err != nil || len(after) != int(index)+1 || !bytes.Equal(after[index], wire) {
			return owned.SanitizedCause(ErrMount, err)
		}
	}
	if e = verify(); e != nil {
		return e
	}
	m.firstSequence = first
	m.lastSequence = record.Sequence
	m.prefixRows = int(index) + 1
	m.prefixBytes = total + len(wire) + 1
	m.streamSeen = record.Stream
	return nil
}

// locate uses bounded directory batches only when opening or revisiting history.
// Sequential publication keeps one collection cursor and never scans raw history.
func (m *Mount) locate(sequence int64) (first int64, err error) {
	legacy, e := m.root.Lstat(filepath.Join(m.run, "registry"))
	if e == nil && legacy != nil {
		return 0, ErrMount
	}
	if e != nil && !os.IsNotExist(e) {
		return 0, e
	}
	root, e := m.root.OpenRoot(filepath.Join(m.run, "registry-v2"))
	if os.IsNotExist(e) {
		if sequence == 1 {
			return 1, nil
		}
		return 0, ErrMount
	}
	if e != nil {
		return 0, e
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	f, e := root.Open(".")
	if e != nil {
		return 0, e
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	first = int64(0)
	for {
		names, err := f.Readdirnames(64)
		for _, name := range names {
			if len(name) != 21 || name[0] != 's' {
				return 0, ErrMount
			}
			n, parseErr := strconv.ParseInt(name[1:], 10, 64)
			if parseErr != nil || n < 1 || fmt.Sprintf("s%020d", n) != name {
				return 0, owned.SanitizedCause(ErrMount, parseErr)
			}
			info, statErr := root.Lstat(name)
			if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return 0, owned.SanitizedCause(ErrMount, statErr)
			}
			if n <= sequence && n > first {
				first = n
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if first == 0 {
		if sequence == 1 {
			return 1, nil
		}
		return 0, ErrMount
	}
	return first, nil
}

// Replay verifies complete retained collections once. Missing suffixes use checked
// append; existing rows are never rewritten. Success covers every supplied row.
func (m *Mount) Replay(rows [][]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.verify(); e != nil {
		return e
	}
	stream := ""
	identified := make([]Row, len(rows))
	for n, raw := range rows {
		row, e := m.identify(raw)
		if e != nil || row.Sequence != int64(n)+1 || n > 0 && row.Stream != stream {
			return ErrMount
		}
		stream = row.Stream
		identified[n] = row
	}
	if err := m.checkReplayInventory(identified); err != nil {
		return err
	}
	// Bound the prepared projection batch, including metadata headroom.
	for start := 0; start < len(rows); {
		batch := make([][]byte, 0, collectionRecords)
		total := 0
		for n := start; n < len(rows); n++ {
			if !collectionFits(len(batch), total, len(rows[n])) {
				break
			}
			batch = append(batch, rows[n])
			total += len(rows[n]) + 1
		}
		if len(batch) == 0 {
			return ErrMount
		}
		if e := m.replayCollection(identified[start].Sequence, batch); e != nil {
			return e
		}
		start += len(batch)
	}
	m.lastSequence = 0
	m.firstSequence = 0
	m.prefixRows = 0
	m.prefixBytes = 0
	m.streamSeen = ""
	return m.verify()
}

// Check expected collection names before repairing any projection. Count only
// individually verified expected paths, then scan the actual namespace in fixed
// batches; an extra or misplaced collection cannot hide behind a missing suffix.
func (m *Mount) checkReplayInventory(records []Row) (err error) {
	if _, e := m.root.Lstat(filepath.Join(m.run, "registry")); e == nil {
		return ErrMount
	} else if !os.IsNotExist(e) {
		return e
	}
	root, e := m.root.OpenRoot(filepath.Join(m.run, "registry-v2"))
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	expected := 0
	rows, total := 0, 0
	for _, record := range records {
		wire := record.Bytes
		if !collectionFits(rows, total, len(wire)) {
			rows = 0
			total = 0
		}
		if rows == 0 {
			name := fmt.Sprintf("s%020d", record.Sequence)
			info, e := root.Lstat(name)
			if e == nil {
				if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
					return ErrMount
				}
				expected++
			} else if !os.IsNotExist(e) {
				return e
			}
		}
		rows++
		total += len(wire) + 1
	}
	file, e := root.Open(".")
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	actual := 0
	for {
		names, e := file.Readdirnames(64)
		actual += len(names)
		if actual > expected {
			return ErrMount
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	if actual != expected {
		return ErrMount
	}
	return m.verify()
}

func (m *Mount) replayCollection(first int64, expected [][]byte) (err error) {
	relative := filepath.Join(m.run, collectionDirectory(first))
	root, dir, e := m.directory(relative)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, dir.Close(), root.Close()) }()
	verify := func() error {
		if e := m.verify(); e != nil {
			return e
		}
		actual, e := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(dir.Fd())))
		if e != nil || actual != filepath.Join(m.path, relative) {
			return owned.SanitizedCause(ErrMount, e)
		}
		return nil
	}
	if e = verify(); e != nil {
		return e
	}
	rows, e := m.readRows(root)
	if e != nil || len(rows) > len(expected) {
		return owned.SanitizedCause(ErrMount, e)
	}
	total := 0
	for i, row := range rows {
		if !bytes.Equal(row, expected[i]) {
			return ErrMount
		}
		total += len(row) + 1
	}
	changed := len(rows) < len(expected)
	for i := len(rows); i < len(expected); i++ {
		wire := expected[i]
		if !collectionFits(i, total, len(wire)) {
			return ErrMount
		}
		if e = verify(); e != nil {
			return e
		}
		f, e := root.OpenFile("@events[_count]", os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0600)
		if e != nil {
			return e
		}
		n, e := f.Write(wire)
		if e == nil && n != len(wire) {
			e = io.ErrShortWrite
		}
		if e == nil {
			e = f.Sync()
		}
		e = errors.Join(e, f.Close())
		if e != nil {
			return e
		}
		total += len(wire) + 1
	}
	if changed {
		after, e := m.readRows(root)
		if e != nil || len(after) != len(expected) {
			return owned.SanitizedCause(ErrMount, e)
		}
		for i, row := range after {
			if !bytes.Equal(row, expected[i]) {
				return ErrMount
			}
		}
	}
	return verify()
}

// LiveAlias advertises this run only through the pinned mount and retains the
// exact symlink target for ownership-checked removal.
func (m *Mount) LiveAlias(name string) (func() error, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !fs.ValidPath(name) || name == "." {
		return nil, ErrMount
	}
	if e := m.verify(); e != nil {
		return nil, e
	}
	parent := filepath.Dir(name)
	root, fd, e := m.directory(parent)
	if e != nil {
		return nil, e
	}
	keep := false
	defer func() {
		if !keep {
			fd.Close()
			root.Close()
		}
	}()
	verifyParent := func() error {
		if e := m.verify(); e != nil {
			return e
		}
		actual, e := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(fd.Fd())))
		if e != nil || actual != filepath.Join(m.path, parent) {
			return ErrMount
		}
		info, e := m.root.Lstat(parent)
		pinned, pe := fd.Stat()
		if e != nil || pe != nil || !os.SameFile(info, pinned) || !info.IsDir() {
			return ErrMount
		}
		return nil
	}
	target, e := filepath.Rel(parent, m.run)
	if e != nil {
		return nil, e
	}
	leaf := filepath.Base(name)
	if e = verifyParent(); e != nil {
		return nil, e
	}
	if e = root.Symlink(target, leaf); e != nil {
		return nil, e
	}
	link, e := root.Readlink(leaf)
	if e != nil || link != target {
		return nil, ErrMount
	}
	info, e := m.root.Stat(name)
	if e != nil || !info.IsDir() {
		return nil, ErrMount
	}
	if e = verifyParent(); e != nil {
		return nil, e
	}
	keep = true
	return func() error {
		m.mu.Lock()
		defer m.mu.Unlock()
		defer fd.Close()
		defer root.Close()
		if e := verifyParent(); e != nil {
			return e
		}
		actual, e := root.Readlink(leaf)
		if e != nil || actual != target {
			return ErrMount
		}
		if e = root.Remove(leaf); e != nil {
			return e
		}
		return verifyParent()
	}, nil
}
