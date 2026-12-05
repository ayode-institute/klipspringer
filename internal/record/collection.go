// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package record

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ReadCollection validates one complete bounded collection file and yields each
// row only after the whole file has been validated. It verifies the mount's
// metadata trailer — the only record of what the mount accepted — and re-checks the
// file's identity after reading, so a swap during the read cannot pass a row from
// another file as this one's.
func ReadCollection(ctx context.Context, path string, ordinal int64, add func(row []byte) error) (err error) {
	if add == nil || ordinal < 1 || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return invalid("collection reader")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	canonicalPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if canonicalPath != path {
		return invalid("collection path symlink")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return invalid("collection file")
	}
	b, err := io.ReadAll(io.LimitReader(f, CollectionBytes+1))
	if err != nil {
		return err
	}
	if len(b) == 0 || len(b) > CollectionBytes || b[len(b)-1] != '\n' {
		return ErrLimit
	}
	after, err := f.Stat()
	current, pathErr := os.Lstat(path)
	if err != nil || pathErr != nil || !os.SameFile(before, after) || !os.SameFile(after, current) ||
		!current.Mode().IsRegular() || before.Size() != after.Size() || before.ModTime() != after.ModTime() {
		return invalid("collection identity changed")
	}
	a, aok := before.Sys().(*syscall.Stat_t)
	z, zok := after.Sys().(*syscall.Stat_t)
	if !aok || !zok || a.Ctim != z.Ctim {
		return invalid("collection identity changed")
	}
	lines := bytes.Split(b[:len(b)-1], []byte{'\n'})
	if len(lines) > CollectionRecords+1 {
		return ErrLimit
	}
	metaLine := lines[len(lines)-1]
	if len(metaLine)+1 > collectionReserve {
		return ErrLimit
	}
	dataBytes := len(b) - len(metaLine) - 1
	sum := sha256.Sum256(b[:dataBytes])
	if !bytes.Equal(metaLine, []byte(`{"_metadata":{"fileVersion":"`+hex.EncodeToString(sum[:])+`"}}`)) {
		return invalid("collection metadata")
	}
	rows := lines[:len(lines)-1]
	size := 0
	for n, line := range rows {
		if err = ctx.Err(); err != nil {
			return err
		}
		if n >= CollectionRecords || size > CollectionBytes-collectionReserve-len(line)-1 {
			return ErrLimit
		}
		size += len(line) + 1
		if _, err = Decode(line); err != nil {
			return err
		}
	}
	for _, line := range rows {
		if err = ctx.Err(); err != nil {
			return err
		}
		row := make([]byte, len(line))
		copy(row, line)
		if err = add(row); err != nil {
			return err
		}
	}
	final, err := f.Stat()
	finalPath, pathErr := os.Lstat(path)
	if err != nil || pathErr != nil || !os.SameFile(before, finalPath) || !os.SameFile(before, final) || before.Size() != final.Size() || before.ModTime() != final.ModTime() {
		return invalid("collection identity changed")
	}
	end, ok := final.Sys().(*syscall.Stat_t)
	if !ok || a.Ctim != end.Ctim {
		return invalid("collection identity changed")
	}
	return nil
}

// VerifyExtent checks that a reference's named bytes are exactly the bytes it
// claims, reading only through an authorized root. It returns no content: the
// capability it establishes is "these bytes are these bytes", not "here they are".
//
// A reader that trusts a reference without this check is trusting the row it is
// reading to describe the evidence it points at, which is the whole question.
func VerifyExtent(ctx context.Context, root *os.Root, ref Reference) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	if ctx == nil || root == nil {
		return invalid("verifier")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	name := root.Name()
	if !filepath.IsAbs(name) || filepath.Clean(name) != name {
		return invalid("verifier root")
	}
	rel, err := filepath.Rel(name, ref.Path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
		return invalid("reference outside the authorized root")
	}
	if canonical, e := filepath.EvalSymlinks(name); e != nil || canonical != name {
		return invalid("noncanonical root")
	}
	// Refuse aliases as well as escapes. The root stays pinned during traversal.
	parts := strings.Split(rel, string(filepath.Separator))
	for i := range parts {
		info, e := root.Lstat(filepath.Join(parts[:i+1]...))
		if e != nil {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return invalid("reference symlink")
		}
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return invalid("reference file")
	}
	// procfs exposes the actually-opened path, which catches an in-root parent
	// alias swapped between Lstat and Open.
	opened, err := os.Readlink("/proc/self/fd/" + strconv.FormatInt(int64(f.Fd()), 10))
	if err != nil {
		return err
	}
	if opened != ref.Path {
		return invalid("noncanonical descriptor")
	}
	if before.Size() < ref.Offset+ref.Length {
		return invalid("reference truncated")
	}
	h := sha256.New()
	reader := io.NewSectionReader(f, ref.Offset, ref.Length)
	buffer := make([]byte, 32768)
	var total int64
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		n, readErr := reader.Read(buffer)
		if n > 0 {
			_, _ = h.Write(buffer[:n])
			total += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if total != ref.Length || hex.EncodeToString(h.Sum(nil)) != ref.SHA256 {
		return invalid("reference range hash")
	}
	return nil
}
