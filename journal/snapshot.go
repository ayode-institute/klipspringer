// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package journal

import (
	"bytes"
	"errors"
	"github.com/ayode-institute/klipspringer/internal/snapshot"
	"github.com/ayode-institute/klipspringer/rawjson"
)

// Snapshot redacts the full API body exactly once, then builds and commits the
// checksum-bound representation without redacting its serialized operations.
// The caller advances its previous value only after successful publication.
func (s *Store) Snapshot(path string, previous []byte, deltaBytes int, current any, eventID string) ([]byte, int, error) {
	if deltaBytes < 0 {
		return nil, 0, ErrRaw
	}
	clean, e := s.redactor.Clean(current)
	if e != nil {
		return nil, 0, e
	}
	next, e := rawjson.Encode(clean)
	if e != nil {
		return nil, 0, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.failed != nil {
		return nil, 0, ErrRaw
	}
	if _, retry := s.ids[eventID]; !retry {
		expected := s.snapshotHeads[path]
		if expected != "" && (previous == nil || sum(previous) != expected) || expected == "" && previous != nil {
			return nil, 0, ErrRaw
		}
	}
	if bytes.Equal(previous, next) {
		return append([]byte(nil), next...), deltaBytes, nil
	}
	wire, e := snapshot.Build(path, previous, next)
	if e != nil {
		return nil, 0, e
	}
	value, e := rawjson.Decode(wire)
	if e != nil {
		return nil, 0, e
	}
	m, ok := value.(map[string]any)
	if !ok {
		return nil, 0, ErrRaw
	}
	count := 0
	if _, delta := m["operations"]; delta {
		full, e := snapshot.Build(path, nil, next)
		if e != nil {
			return nil, 0, e
		}
		if deltaBytes+len(wire) >= len(full) {
			wire = full
			value, e = rawjson.Decode(wire)
			if e != nil {
				return nil, 0, e
			}
		} else {
			count = deltaBytes + len(wire)
		}
	}
	// Validate round trip before recording a new checkpoint or delta.
	restored, e := snapshot.Restore(path, previous, wire)
	if e != nil || !bytes.Equal(restored, next) {
		return nil, 0, errors.Join(ErrRaw, e)
	}
	if _, e = s.emitLocked("api.snapshot", value, eventID, true); e != nil {
		return nil, 0, e
	}
	return next, count, nil
}

// EventInfo is one event's position and kind, without its payload.
type EventInfo struct {
	Sequence int64
	Kind     string
}

// History lists the events this journal retains, in sequence order.
func (s *Store) History() ([]EventInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.failed != nil {
		return nil, ErrRaw
	}
	result := make([]EventInfo, len(s.events))
	for n, item := range s.events {
		result[n] = EventInfo{item.event.Sequence, item.event.Kind}
	}
	return result, nil
}

// checkSnapshot validates semantic predecessor integrity in addition to raw hashes.
// A re-signed record cannot make an absent snapshot predecessor recoverable.
func checkSnapshot(previous map[string][]byte, kind string, body []byte) error {
	if kind != "api.snapshot" {
		return nil
	}
	value, e := rawjson.Decode(body)
	if e != nil {
		return ErrRaw
	}
	m, ok := value.(map[string]any)
	if !ok {
		return ErrRaw
	}
	path, ok := m["path"].(string)
	if !ok || path == "" {
		return ErrRaw
	}
	next, e := snapshot.Restore(path, previous[path], body)
	if e != nil {
		return errors.Join(ErrRaw, e)
	}
	previous[path] = next
	return nil
}
