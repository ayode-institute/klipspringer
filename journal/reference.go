// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package journal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/ayode-institute/klipspringer/owned"
)

// CommittedReference returns the retained raw artifact of one event that this
// journal has already committed. It never requires a publisher: the raw append,
// fsync and decode are the commitment, and the reference is the exact extent of
// those retained bytes.
func (s *Store) CommittedReference(sequence int64) (Reference, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.failed != nil || sequence < 1 || sequence > int64(len(s.events)) {
		return Reference{}, ErrRaw
	}
	return s.events[sequence-1].reference, nil
}

// ReadEvent resolves one immutable event by its sequence without acquiring the
// producer's writer lock. It validates the journal it walks: every segment must
// be complete and contiguous, every preceding event must decode, and the target
// must be the event at that sequence. It never treats a caller-supplied row as
// new writes.
func ReadEvent(ctx context.Context, directory string, sequence int64) (Event, error) {
	if sequence < 1 {
		return Event{}, ErrRaw
	}
	d, err := owned.OpenDirectory(directory)
	if err != nil {
		return Event{}, ErrRaw
	}
	defer d.Close()
	meta, _, err := readManifest(d)
	if err != nil {
		return Event{}, ErrRaw
	}
	journal, err := d.Child("journal")
	if err != nil {
		return Event{}, ErrRaw
	}
	defer journal.Close()
	names, err := journal.Names()
	if err != nil {
		return Event{}, ErrRaw
	}
	sort.Strings(names)
	if len(names) == 0 {
		return Event{}, ErrRaw
	}
	var seen int64
	for i, name := range names {
		if ctx.Err() != nil {
			return Event{}, ctx.Err()
		}
		if name != fmt.Sprintf("s%012d.jsonl", i) {
			return Event{}, ErrRaw
		}
		f, err := journal.OpenFile(name, os.O_RDONLY)
		if err != nil {
			return Event{}, ErrRaw
		}
		body, e := io.ReadAll(io.LimitReader(f, SegmentBytes+1))
		e = errors.Join(e, f.Close())
		if e != nil || len(body) == 0 || len(body) > SegmentBytes || body[len(body)-1] != '\n' {
			return Event{}, ErrRaw
		}
		lines := bytes.Split(body[:len(body)-1], []byte{'\n'})
		if len(lines) > SegmentRecords || (i < len(names)-1 && len(lines) != SegmentRecords) {
			return Event{}, ErrRaw
		}
		for _, line := range lines {
			event, err := decodeEvent(line)
			if err != nil || event.RunID != meta.RunID || event.Role != meta.Role || event.Sequence != seen+1 {
				return Event{}, ErrRaw
			}
			seen++
			if event.Sequence != sequence {
				continue
			}
			if event.Payload != nil || sum(append([]byte(event.Kind+"\x00"), event.Data...)) != event.Fingerprint {
				return Event{}, ErrRaw
			}
			if d.Verify() != nil {
				return Event{}, ErrRaw
			}
			return event, nil
		}
	}
	return Event{}, ErrRaw
}

// ReferenceOf validates one artifact descriptor against the retained event it
// names. It is the check a reader performs before trusting stored coordinates.
func ReferenceOf(ctx context.Context, directory string, ref Reference) (Event, error) {
	if ref.Version != 1 || ref.Owner != "klipspringer" || ref.MediaType != "application/json" || ref.ArtifactVersion != "klipspringer-raw-v3" || ref.Length < 1 || ref.Length > SegmentBytes || ref.Offset < 0 || ref.Offset > SegmentBytes-ref.Length {
		return Event{}, ErrRaw
	}
	d, err := owned.OpenDirectory(directory)
	if err != nil {
		return Event{}, ErrRaw
	}
	defer d.Close()
	meta, _, err := readManifest(d)
	if err != nil {
		return Event{}, ErrRaw
	}
	if ref.Host != meta.Host || filepath.Dir(ref.Path) != filepath.Join(directory, "journal") || filepath.Clean(ref.Path) != ref.Path {
		return Event{}, ErrRaw
	}
	if ctx.Err() != nil {
		return Event{}, ctx.Err()
	}
	parent, err := owned.OpenDirectory(filepath.Dir(ref.Path))
	if err != nil {
		return Event{}, ErrRaw
	}
	defer parent.Close()
	file, err := parent.OpenFile(filepath.Base(ref.Path), os.O_RDONLY)
	if err != nil {
		return Event{}, ErrRaw
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || before.Size() < ref.Offset+ref.Length {
		return Event{}, ErrRaw
	}
	raw := make([]byte, ref.Length)
	n, err := file.ReadAt(raw, ref.Offset)
	if err != nil || int64(n) != ref.Length {
		return Event{}, ErrRaw
	}
	named, err := os.Lstat(ref.Path)
	actual, linkErr := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(file.Fd()), 10))
	if err != nil || linkErr != nil || actual != ref.Path || !os.SameFile(before, named) || parent.Verify() != nil || ctx.Err() != nil {
		return Event{}, ErrRaw
	}
	if sum(raw) != ref.SHA256 {
		return Event{}, ErrRaw
	}
	event, err := decodeEvent(raw)
	if err != nil || event.RunID != meta.RunID || event.Role != meta.Role {
		return Event{}, ErrRaw
	}
	if event.Payload != nil || sum(append([]byte(event.Kind+"\x00"), event.Data...)) != event.Fingerprint {
		return Event{}, ErrRaw
	}
	if d.Verify() != nil {
		return Event{}, ErrRaw
	}
	return event, nil
}
