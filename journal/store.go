// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package journal persists redacted raw events. The raw journal is authoritative;
// a caller may configure an optional publisher for its own projection, but
// Klipspringer no longer publishes a capture projection into Sassaby.
package journal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ayode-institute/klipspringer/internal/eventkind"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/rawjson"
)

// SegmentBytes bounds the bytes of one journal segment before it is sealed.
const SegmentBytes = 4 << 20

// SegmentRecords bounds the events in one journal segment.
const SegmentRecords = 64

// ErrRaw reports that the raw journal could not be written or verified; raw remains the authority.
var ErrRaw = errors.New("raw journal integrity or persistence failure")

// ErrProjection reports that publication failed while the raw event was retained.
var ErrProjection = errors.New("registry publication failed; raw retained")

// ErrConflict reports that an event identifier was reused with different content.
var ErrConflict = errors.New("event identifier reused with different content")
var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// Extent names one byte range of one payload file, with the digest that verifies exactly those bytes.
type Extent struct {
	File   string `json:"file"`
	Offset int64  `json:"offset"`
	Length int64  `json:"length"`
	SHA256 string `json:"sha256"`
}

// Payload is the ordered extents that make up one captured payload, with the aggregate length and digest
// that a reader verifies before using it.
type Payload struct {
	Length int64    `json:"length"`
	SHA256 string   `json:"sha256"`
	Ranges []Extent `json:"ranges"`
}

// Event is one journal row: run identity, stream position, kind, timestamp, and either inline data or a
// payload reference.
type Event struct {
	Version     int             `json:"version"`
	RunID       string          `json:"runId"`
	Role        string          `json:"role"`
	Sequence    int64           `json:"sequence"`
	EventID     string          `json:"eventId"`
	Kind        string          `json:"kind"`
	Timestamp   string          `json:"timestamp"`
	Fingerprint string          `json:"fingerprint"`
	Payload     *Payload        `json:"payload,omitempty"`
	Data        json.RawMessage `json:"data,omitempty"`
	Digest      string          `json:"digest,omitempty"`
}

// Manifest declares a run's format versions and identity when it is created, and is what Open verifies.
type Manifest struct {
	RawFormatVersion      int `json:"rawFormatVersion"`
	RegistrySchemaVersion int `json:"registrySchemaVersion"`
	// RegistryProjectionVersion is retained only so a run captured before the
	// storage reset can still be reopened. New runs omit it: the raw journal is
	// authoritative and there is no registry projection to version.
	RegistryProjectionVersion int    `json:"registryProjectionVersion,omitempty"`
	Version                   int    `json:"version"`
	RunID                     string `json:"runId"`
	Role                      string `json:"role"`
	Host                      string `json:"host"`
}

// Reference identifies one immutable journal artifact: the retained bytes of
// exactly one event, inside this run's own directory.
type Reference struct {
	Version         int    `json:"version"`
	Owner           string `json:"owner"`
	Host            string `json:"host"`
	Path            string `json:"path"`
	Offset          int64  `json:"offset"`
	Length          int64  `json:"length"`
	SHA256          string `json:"sha256"`
	MediaType       string `json:"mediaType"`
	ArtifactVersion string `json:"artifactVersion"`
}

// Projection is one retained event together with the artifact that carries it.
// It is the only publication input the journal supplies: mapping a projection
// into a caller's own record format belongs to that caller.
type Projection struct {
	Event     Event
	Reference Reference
	// Body is the event's canonical decoded data, resolved from the event's
	// inline bytes or its retained payload segment.
	Body []byte
}

// Redactor is the caller's redaction mechanism. The journal refuses a nil one.
type Redactor interface {
	Bytes([]byte) []byte
	Clean(any) (any, error)
}

// Publisher must verify a duplicate publication or repair its absence before returning nil.
// It must never overwrite a conflicting row. The implementation owns its pinned mount.
type Publisher interface{ Publish(Projection) error }

// BatchPublisher may publish retained history in one checked pass. A publisher
// that does not implement it is replayed projection by projection.
type BatchPublisher interface{ Replay([]Projection) error }

type retained struct {
	event     Event
	reference Reference
}

// Store is an open run's journal: its owned directories, the run lock, the retained segment's events and
// the publication they feed.
type Store struct {
	mu                    sync.Mutex
	dir, journal, payload *owned.Directory
	lock                  *os.File
	path                  string
	meta                  Manifest
	redactor              Redactor
	publisher             Publisher
	events                []retained
	ids                   map[string]int
	snapshotHeads         map[string]string
	payloadIndex          int
	payloadBytes          int64
	failed                error
	closed                bool
	pending               bool
}

func sum(b []byte) string { x := sha256.Sum256(b); return hex.EncodeToString(x[:]) }
func canonical(v any) ([]byte, error) {
	b, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	value, e := rawjson.Decode(b)
	if e != nil {
		return nil, e
	}
	return rawjson.Encode(value)
}
func encodeEvent(e Event) ([]byte, error) {
	e.Digest = ""
	b, err := canonical(e)
	if err != nil {
		return nil, err
	}
	e.Digest = sum(append([]byte("klipspringer-raw/v3\n"), b...))
	return canonical(e)
}
func decodeEvent(b []byte) (Event, error) {
	var e Event
	value, err := rawjson.Decode(b)
	if err != nil {
		return e, ErrRaw
	}
	normal, err := rawjson.Encode(value)
	if err != nil {
		return e, ErrRaw
	}
	if json.Unmarshal(b, &e) != nil {
		return e, ErrRaw
	}
	want, err := encodeEvent(e)
	if err != nil || !bytes.Equal(normal, want) {
		return Event{}, ErrRaw
	}
	if (e.Payload == nil) == (len(e.Data) == 0) {
		return Event{}, ErrRaw
	}
	if e.Version != 3 || !identifier.MatchString(e.RunID) || !identifier.MatchString(e.Role) || e.Sequence < 1 || e.EventID == "" || len(e.EventID) > 512 || !eventkind.Valid(e.Kind) {
		return Event{}, ErrRaw
	}
	stamp, err := time.Parse(time.RFC3339Nano, e.Timestamp)
	if err != nil || stamp.Location() != time.UTC {
		return Event{}, ErrRaw
	}
	return e, nil
}

// Create starts a new run's journal under directory, taking the run lock and writing the manifest before
// any event is accepted.
func Create(directory, runID, role, host string, r Redactor, p Publisher) (*Store, error) {
	if !identifier.MatchString(runID) || !identifier.MatchString(role) || !identifier.MatchString(host) || r == nil {
		return nil, ErrRaw
	}
	d, e := owned.OpenDirectory(directory)
	if e != nil {
		return nil, e
	}
	lock, e := d.Lock(".lock")
	if e != nil {
		d.Close()
		return nil, e
	}
	names, e := d.Names()
	if e != nil {
		lock.Close()
		d.Close()
		return nil, e
	}
	for _, name := range names {
		if name != ".lock" {
			lock.Close()
			d.Close()
			return nil, ErrRaw
		}
	}
	meta := Manifest{Version: 3, RawFormatVersion: 3, RegistrySchemaVersion: 1, RunID: runID, Role: role, Host: host}
	b, e := canonical(meta)
	if e == nil {
		e = d.Atomic("manifest.json", b)
	}
	if e != nil {
		lock.Close()
		d.Close()
		return nil, e
	}
	return openLocked(directory, d, lock, meta, r, p)
}
func readManifest(d *owned.Directory) (Manifest, []byte, error) {
	var meta Manifest
	f, e := d.OpenFile("manifest.json", os.O_RDONLY)
	if e != nil {
		return meta, nil, e
	}
	b, e := io.ReadAll(io.LimitReader(f, 4097))
	e = errors.Join(e, f.Close())
	if e != nil || len(b) > 4096 {
		return meta, nil, ErrRaw
	}
	if _, e = rawjson.Decode(b); e != nil {
		return meta, nil, ErrRaw
	}
	if json.Unmarshal(b, &meta) != nil || meta.Version != 3 || meta.RawFormatVersion != 3 || meta.RegistrySchemaVersion != 1 || (meta.RegistryProjectionVersion != 0 && meta.RegistryProjectionVersion != 2) || !identifier.MatchString(meta.RunID) || !identifier.MatchString(meta.Role) || !identifier.MatchString(meta.Host) {
		return meta, nil, ErrRaw
	}
	normal, _ := canonical(meta)
	if !bytes.Equal(normal, b) {
		return meta, nil, ErrRaw
	}
	return meta, b, nil
}

// Open opens an existing run's journal and verifies its manifest and segments.
func Open(directory string, r Redactor, p Publisher) (*Store, error) {
	if r == nil {
		return nil, ErrRaw
	}
	d, e := owned.OpenDirectory(directory)
	if e != nil {
		return nil, e
	}
	// Format refusal is read-only: even a lock file would mutate an old run.
	meta, before, e := readManifest(d)
	if e != nil {
		d.Close()
		return nil, e
	}
	lock, e := d.Lock(".lock")
	if e != nil {
		d.Close()
		return nil, e
	}
	_, after, e := readManifest(d)
	if e != nil || !bytes.Equal(before, after) {
		lock.Close()
		d.Close()
		return nil, ErrRaw
	}
	return openLocked(directory, d, lock, meta, r, p)
}
func openLocked(path string, d *owned.Directory, lock *os.File, meta Manifest, r Redactor, p Publisher) (*Store, error) {
	j, e := d.Child("journal")
	if e != nil {
		lock.Close()
		d.Close()
		return nil, e
	}
	payload, e := d.Child("payload")
	if e != nil {
		j.Close()
		lock.Close()
		d.Close()
		return nil, e
	}
	s := &Store{dir: d, journal: j, payload: payload, lock: lock, path: path, meta: meta, redactor: r, publisher: p, ids: map[string]int{}}
	if e = s.load(); e != nil {
		s.Close()
		return nil, e
	}
	if s.publisher != nil {
		if marker, err := s.dir.OpenFile("projection-failed.json", os.O_RDONLY); err == nil {
			marker.Close()
			s.pending = true
		} else if !os.IsNotExist(err) {
			s.Close()
			return nil, err
		}
	}
	return s, nil
}

// Close releases the run lock and the journal's directories.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return errors.Join(s.payload.Close(), s.journal.Close(), s.lock.Close(), s.dir.Close())
}

// streamKinds are the rows a running stream produces: one row per frame, written
// once and read back as the raw record. There are tens of them a second and each
// is a few hundred bytes, so syncing each one turns every frame into a journal
// transaction — the disk writes many times the bytes the record holds. They are
// written through the page cache instead: a reader sees them at once, and a
// machine that loses power loses at most the frames of the last instant of a
// capture that has no decision in it. Every other kind — turns, lifecycle,
// tools, prompts, failures — keeps the synced append.
func streamKind(kind string) bool {
	switch kind {
	case "blesbok.event", "live.event", "process.output", "api.snapshot":
		return true
	}
	return false
}

// appendRow writes one row, syncing it unless it is a stream row.
func (s *Store) appendRow(d *owned.Directory, name string, b []byte, kind string) (int64, error) {
	if !streamKind(kind) {
		return s.append(d, name, b)
	}
	f, created, e := d.OpenAppend(name)
	if e != nil {
		return 0, e
	}
	info, e := f.Stat()
	if e != nil {
		f.Close()
		return 0, e
	}
	offset := info.Size()
	n, e := f.Write(b)
	if e == nil && n != len(b) {
		e = io.ErrShortWrite
	}
	e = errors.Join(e, f.Close())
	// A file created here still needs its directory entry: that is the one
	// metadata write a stream row keeps.
	if e == nil && created {
		e = d.Sync()
	}
	return offset, e
}

func (s *Store) append(d *owned.Directory, name string, b []byte) (int64, error) {
	f, created, e := d.OpenAppend(name)
	if e != nil {
		return 0, e
	}
	info, e := f.Stat()
	if e != nil {
		f.Close()
		return 0, e
	}
	offset := info.Size()
	n, e := f.Write(b)
	if e == nil && n != len(b) {
		e = io.ErrShortWrite
	}
	if e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	// The directory entry needs syncing only when this append created the file.
	// Syncing it on every append makes each frame a metadata write as well as a
	// data write, which is what saturates the disk during a long generation.
	if e == nil && created {
		e = d.Sync()
	}
	return offset, e
}
func (s *Store) pack(b []byte) (Payload, error) {
	out := Payload{int64(len(b)), sum(b), []Extent{}}
	for len(b) > 0 {
		if s.payloadBytes >= SegmentBytes {
			s.payloadIndex++
			s.payloadBytes = 0
		}
		n := int64(len(b))
		if n > SegmentBytes-s.payloadBytes {
			n = SegmentBytes - s.payloadBytes
		}
		name := fmt.Sprintf("s%012d.bin", s.payloadIndex)
		part := b[:n]
		offset, e := s.append(s.payload, name, part)
		if e != nil {
			return Payload{}, e
		}
		if offset != s.payloadBytes {
			return Payload{}, ErrRaw
		}
		out.Ranges = append(out.Ranges, Extent{name, offset, n, sum(part)})
		s.payloadBytes += n
		b = b[n:]
	}
	return out, nil
}
func (s *Store) readPayload(p Payload) ([]byte, error) {
	if p.Length < 0 || p.Length > rawjson.MaxBytes || len(p.Ranges) > 17 {
		return nil, ErrRaw
	}
	var out bytes.Buffer
	for _, r := range p.Ranges {
		if !regexp.MustCompile(`^s[0-9]{12}\.bin$`).MatchString(r.File) || r.Offset < 0 || r.Length <= 0 || r.Length > SegmentBytes || r.Offset > SegmentBytes-r.Length || int64(out.Len()) > p.Length-r.Length {
			return nil, ErrRaw
		}
		f, e := s.payload.OpenFile(r.File, os.O_RDONLY)
		if e != nil {
			return nil, e
		}
		b := make([]byte, r.Length)
		n, e := f.ReadAt(b, r.Offset)
		e = errors.Join(e, f.Close())
		if e != nil || n != len(b) || sum(b) != r.SHA256 {
			return nil, ErrRaw
		}
		out.Write(b)
	}
	if int64(out.Len()) != p.Length || sum(out.Bytes()) != p.SHA256 {
		return nil, ErrRaw
	}
	return out.Bytes(), nil
}
func (s *Store) load() error {
	snapshots := map[string][]byte{}
	names, e := s.journal.Names()
	if e != nil {
		return e
	}
	sort.Strings(names)
	for i, name := range names {
		if name != fmt.Sprintf("s%012d.jsonl", i) {
			return ErrRaw
		}
		f, e := s.journal.OpenFile(name, os.O_RDONLY)
		if e != nil {
			return e
		}
		b, e := io.ReadAll(io.LimitReader(f, SegmentBytes+1))
		e = errors.Join(e, f.Close())
		if e != nil || len(b) == 0 || len(b) > SegmentBytes || b[len(b)-1] != '\n' {
			return ErrRaw
		}
		lines := bytes.Split(b[:len(b)-1], []byte{'\n'})
		if len(lines) > SegmentRecords || (i < len(names)-1 && len(lines) != SegmentRecords) {
			return ErrRaw
		}
		offset := int64(0)
		for _, line := range lines {
			event, e := decodeEvent(line)
			if e != nil || event.Sequence != int64(len(s.events)+1) || event.RunID != s.meta.RunID || event.Role != s.meta.Role {
				return ErrRaw
			}
			body, e := s.eventData(event)
			if e != nil {
				return e
			}
			if _, e = rawjson.Decode(body); e != nil {
				return ErrRaw
			}
			if e = s.checkAttachment(event.Kind, body); e != nil {
				return e
			}
			if e = checkSnapshot(snapshots, event.Kind, body); e != nil {
				return e
			}
			if sum(append([]byte(event.Kind+"\x00"), body...)) != event.Fingerprint {
				return ErrRaw
			}
			if _, ok := s.ids[event.EventID]; ok {
				return ErrRaw
			}
			raw := append(append([]byte(nil), line...), '\n')
			ref := s.rawReference(name, offset, raw)
			s.ids[event.EventID] = len(s.events)
			s.events = append(s.events, retained{event, ref})
			offset += int64(len(raw))
		}
	}
	payloads, e := s.payload.Names()
	if e != nil {
		return e
	}
	sort.Strings(payloads)
	for i, name := range payloads {
		if name != fmt.Sprintf("s%012d.bin", i) {
			return ErrRaw
		}
		f, e := s.payload.OpenFile(name, os.O_RDONLY)
		if e != nil {
			return e
		}
		info, e := f.Stat()
		f.Close()
		if e != nil || info.Size() < 0 || info.Size() > SegmentBytes || (i < len(payloads)-1 && info.Size() != SegmentBytes) {
			return ErrRaw
		}
		s.payloadIndex = i
		s.payloadBytes = info.Size()
	}
	s.snapshotHeads = map[string]string{}
	for path, body := range snapshots {
		s.snapshotHeads[path] = sum(body)
	}
	return s.dir.Verify()
}
func (s *Store) rawReference(name string, offset int64, b []byte) Reference {
	return Reference{Version: 1, Owner: "klipspringer", Host: s.meta.Host, Path: filepath.Join(s.path, "journal", name), Offset: offset, Length: int64(len(b)), SHA256: sum(b), MediaType: "application/json", ArtifactVersion: "klipspringer-raw-v3"}
}
func (s *Store) publish(item retained, body []byte) error {
	if s.publisher == nil {
		return nil
	} // Explicit offline caller; never a registry acknowledgement.
	e := s.publisher.Publish(Projection{Event: item.event, Reference: item.reference, Body: body})
	if e != nil {
		s.pending = true
		marker, _ := canonical(map[string]any{"sequence": item.event.Sequence, "reason": "checked-registry-publication-failed"})
		if markErr := s.dir.Atomic("projection-failed.json", marker); markErr != nil {
			s.failed = markErr
			return errors.Join(ErrRaw, ErrProjection)
		}
		return ErrProjection
	}
	return nil
}

// Emit appends an event to the raw journal before it is published, and returns its sequence. A repeated
// event identifier is accepted only with identical content.
func (s *Store) Emit(kind string, data any, eventID string) (int64, error) {
	return s.emit(kind, data, eventID, false)
}
func (s *Store) emit(kind string, data any, eventID string, prepared bool) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.emitLocked(kind, data, eventID, prepared)
}
func (s *Store) emitLocked(kind string, data any, eventID string, prepared bool) (int64, error) {
	if s.closed || s.failed != nil {
		return 0, ErrRaw
	}
	if !eventkind.Valid(kind) || eventID == "" || len(eventID) > 512 || !utf8.ValidString(eventID) {
		return 0, ErrRaw
	}
	if kind == "api.snapshot" && !prepared {
		return 0, ErrRaw
	}
	clean := data
	var e error
	if !prepared {
		clean, e = s.redactor.Clean(data)
		if e != nil {
			return 0, e
		}
	}
	b, e := rawjson.Encode(clean)
	if e != nil {
		return 0, e
	}
	if e = s.checkAttachment(kind, b); e != nil {
		return 0, e
	}
	fingerprint := sum(append([]byte(kind+"\x00"), b...))
	if index, exists := s.ids[eventID]; exists {
		item := s.events[index]
		if item.event.Fingerprint != fingerprint {
			return 0, ErrConflict
		}
		if s.pending {
			if e = s.replayLocked(); e != nil {
				return item.event.Sequence, e
			}
		} else if e = s.publish(item, b); e != nil {
			return item.event.Sequence, e
		}
		return item.event.Sequence, nil
	}
	if s.pending {
		if e = s.replayLocked(); e != nil {
			return 0, e
		}
	}
	event := Event{Version: 3, RunID: s.meta.RunID, Role: s.meta.Role, Sequence: int64(len(s.events) + 1), EventID: eventID, Kind: kind, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Fingerprint: fingerprint}
	if len(b) <= 8192 {
		event.Data = append([]byte(nil), b...)
	} else {
		payload, err := s.pack(b)
		if err != nil {
			s.failed = err
			return 0, errors.Join(ErrRaw, err)
		}
		event.Payload = &payload
	}
	raw, e := encodeEvent(event)
	if e != nil {
		s.failed = e
		return 0, errors.Join(ErrRaw, e)
	}
	raw = append(raw, '\n')
	event, e = decodeEvent(raw)
	if e != nil {
		s.failed = e
		return 0, errors.Join(ErrRaw, e)
	}
	name := fmt.Sprintf("s%012d.jsonl", len(s.events)/SegmentRecords)
	offset, e := s.appendRow(s.journal, name, raw, kind)
	if e != nil {
		s.failed = e
		return 0, errors.Join(ErrRaw, e)
	}
	item := retained{event: event, reference: s.rawReference(name, offset, raw)}
	s.ids[eventID] = len(s.events)
	s.events = append(s.events, item)
	if kind == "api.snapshot" {
		m := clean.(map[string]any)
		s.snapshotHeads[m["path"].(string)] = m["sha256"].(string)
	}
	if e = s.publish(item, b); e != nil {
		return event.Sequence, e
	}
	return event.Sequence, nil
}

// Replay re-reads the raw journal and validates it. When a publisher is
// configured, it also republishes retained history in one checked pass.
func (s *Store) Replay() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replayLocked()
}
func (s *Store) replayLocked() error {
	if s.closed || s.failed != nil {
		return ErrRaw
	}
	// Validate all raw extents and snapshot lineage before any publication.
	snapshots := map[string][]byte{}
	bodies := make([][]byte, len(s.events))
	for i, item := range s.events {
		body, e := s.eventData(item.event)
		if e != nil {
			return e
		}
		bodies[i] = body
		if e = s.checkAttachment(item.event.Kind, body); e != nil {
			return e
		}
		if e = checkSnapshot(snapshots, item.event.Kind, body); e != nil {
			return e
		}
		f, e := s.journal.OpenFile(filepath.Base(item.reference.Path), os.O_RDONLY)
		if e != nil {
			return e
		}
		b := make([]byte, item.reference.Length)
		n, e := f.ReadAt(b, item.reference.Offset)
		f.Close()
		if e != nil || n != len(b) || sum(b) != item.reference.SHA256 {
			return ErrRaw
		}
	}
	if batch, ok := s.publisher.(BatchPublisher); ok {
		rows := make([]Projection, len(s.events))
		for i, item := range s.events {
			rows[i] = Projection{Event: item.event, Reference: item.reference, Body: bodies[i]}
		}
		if e := batch.Replay(rows); e != nil {
			s.pending = true
			marker, _ := canonical(map[string]any{"reason": "checked-registry-replay-failed"})
			if markErr := s.dir.Atomic("projection-failed.json", marker); markErr != nil {
				s.failed = markErr
				return errors.Join(ErrRaw, ErrProjection)
			}
			return ErrProjection
		}
	} else {
		for i, item := range s.events {
			if e := s.publish(item, bodies[i]); e != nil {
				return e
			}
		}
	}
	if s.publisher != nil {
		if err := s.dir.Remove("projection-failed.json"); err != nil {
			return err
		}
	}
	s.pending = false
	return nil
}

// Read returns one event's data by sequence.
func (s *Store) Read(sequence int64) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || sequence < 1 || sequence > int64(len(s.events)) {
		return nil, ErrRaw
	}
	b, e := s.eventData(s.events[sequence-1].event)
	if e != nil {
		return nil, e
	}
	return rawjson.Decode(b)
}

// PayloadDigest names the bytes the journal retained for one sequence: the
// redacted, canonical payload exactly as it was written. A projecting row cites
// this digest beside the sequence, so a reader can prove the leaf row and the
// journal row describe the same payload without copying either body into the
// leaf. It is not the event fingerprint: that one also covers the kind.
func (s *Store) PayloadDigest(sequence int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || sequence < 1 || sequence > int64(len(s.events)) {
		return "", ErrRaw
	}
	b, e := s.eventData(s.events[sequence-1].event)
	if e != nil {
		return "", e
	}
	return sum(b), nil
}

// PayloadBytes writes an opaque attachment once, after byte-level redaction.
func (s *Store) PayloadBytes(data []byte) (Payload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.failed != nil || len(data) > rawjson.MaxBytes {
		return Payload{}, ErrRaw
	}
	clean := s.redactor.Bytes(data)
	p, e := s.pack(clean)
	if e != nil {
		s.failed = e
		return Payload{}, ErrRaw
	}
	return p, nil
}

// ReadPayload concatenates a payload's extents and verifies the aggregate length and digest before
// returning any bytes.
func (s *Store) ReadPayload(p Payload) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrRaw
	}
	return s.readPayload(p)
}
func (s *Store) checkAttachment(kind string, body []byte) error {
	if kind == "configuration.accepted" {
		return s.checkConfiguration(body)
	}
	if kind != "attachment" && kind != "process.output" {
		return nil
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(body, &data) != nil {
		return ErrRaw
	}
	wire, ok := data["payload"]
	if !ok {
		return nil
	}
	value, e := rawjson.Decode(wire)
	if e != nil {
		return ErrRaw
	}
	normalized, e := rawjson.Encode(value)
	if e != nil {
		return ErrRaw
	}
	var ref Payload
	if json.Unmarshal(wire, &ref) != nil {
		return ErrRaw
	}
	expected, e := canonical(ref)
	if e != nil || !bytes.Equal(expected, normalized) {
		return ErrRaw
	}
	_, e = s.readPayload(ref)
	return e
}

func (s *Store) eventData(event Event) ([]byte, error) {
	if event.Payload != nil {
		if len(event.Data) != 0 {
			return nil, ErrRaw
		}
		return s.readPayload(*event.Payload)
	}
	if len(event.Data) == 0 || len(event.Data) > 8192 {
		return nil, ErrRaw
	}
	return append([]byte(nil), event.Data...), nil
}

// Attachment deduplicates the redacted version before allocating payload ranges.
func (s *Store) Attachment(source string, raw []byte) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.failed != nil || len(raw) > rawjson.MaxBytes {
		return 0, ErrRaw
	}
	cleaned, e := s.redactor.Clean(source)
	if e != nil {
		return 0, e
	}
	name, ok := cleaned.(string)
	if !ok {
		return 0, ErrRaw
	}
	clean := s.redactor.Bytes(raw)
	id := "attachment:" + sum(append([]byte(name+"\x00"), clean...))
	if index, exists := s.ids[id]; exists {
		b, e := s.eventData(s.events[index].event)
		if e != nil {
			return 0, e
		}
		value, e := rawjson.Decode(b)
		if e != nil {
			return 0, e
		}
		return s.emitLocked("attachment", value, id, true)
	}
	p, e := s.pack(clean)
	if e != nil {
		s.failed = e
		return 0, e
	}
	wire, e := canonical(p)
	if e != nil {
		return 0, e
	}
	value, e := rawjson.Decode(wire)
	if e != nil {
		return 0, e
	}
	return s.emitLocked("attachment", map[string]any{"source": name, "payload": value}, id, true)
}

// Metadata returns the manifest this journal was opened with.
func (s *Store) Metadata() Manifest { return s.meta }

// Health reports the first failure that stopped further writes, if any.
func (s *Store) Health() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.failed != nil {
		return ErrRaw
	}
	if s.pending {
		return ErrProjection
	}
	return nil
}

// ProcessOutput records one stream of a child process's output as a journal event.
func (s *Store) ProcessOutput(name, channel string, raw []byte, eventID string) (int64, error) {
	if len(raw) > rawjson.MaxBytes {
		return 0, ErrRaw
	}
	if utf8.Valid(raw) {
		return s.Emit("process.output", map[string]any{"name": name, "channel": channel, "text": string(raw)}, eventID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.failed != nil {
		return 0, ErrRaw
	}
	clean := s.redactor.Bytes(raw)
	p, e := s.pack(clean)
	if e != nil {
		s.failed = e
		return 0, e
	}
	wire, e := canonical(p)
	if e != nil {
		return 0, e
	}
	value, e := rawjson.Decode(wire)
	if e != nil {
		return 0, e
	}
	text := strings.ToValidUTF8(string(clean), "�")
	return s.emitLocked("process.output", map[string]any{"name": name, "channel": channel, "text": text, "payload": value}, eventID, true)
}

// Correlation is projected only from trusted model-boundary event types. Other
// arbitrary captured bodies cannot introduce review relationships by naming a
// similarly spelled key. The value is reconstructed from verified raw bytes on
// restart, so no second mutable attribution database is required.
