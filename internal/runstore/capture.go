// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package runstore

import (
	"context"
	"encoding/json"

	"github.com/ayode-institute/klipspringer/internal/record"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/publication"
)

// captureCodec is Klipspringer's own record format for a run's raw journal: one
// capture-event row per retained event, in the run's stream and event order.
type captureCodec struct{}

func (captureCodec) Identify(row []byte) (string, int64, error) {
	decoded, err := record.Decode(row)
	if err != nil || decoded.Owner != record.Owner || decoded.Kind != record.KindCaptureEvent || decoded.Sequence < 1 {
		return "", 0, publication.ErrMount
	}
	return decoded.StreamID, decoded.Sequence, nil
}

func (captureCodec) Read(path string, ordinal int64) ([][]byte, error) {
	var rows [][]byte
	err := record.ReadCollection(context.Background(), path, ordinal, func(row []byte) error {
		rows = append(rows, row)
		return nil
	})
	return rows, err
}

// capturePublisher maps one journal projection into this run's capture-event
// record. The mapping is Klipspringer's own vocabulary; the mount carries it as
// opaque bytes.
type capturePublisher struct{ mount *publication.Mount }

func (p capturePublisher) Publish(item journal.Projection) error {
	wire, err := captureRow(item)
	if err != nil {
		return err
	}
	return p.mount.Publish(wire)
}

func (p capturePublisher) Replay(items []journal.Projection) error {
	rows := make([][]byte, len(items))
	for i, item := range items {
		wire, err := captureRow(item)
		if err != nil {
			return err
		}
		rows[i] = wire
	}
	return p.mount.Replay(rows)
}

func captureRow(item journal.Projection) ([]byte, error) {
	id := "capture-" + hash([]byte(item.Event.RunID+"\x00"+item.Event.EventID))
	correlation, err := eventCorrelation(item.Event.Kind, item.Body)
	if err != nil {
		return nil, err
	}
	row := record.Record{
		SchemaVersion: record.SchemaVersion,
		Owner:         record.Owner,
		Kind:          record.KindCaptureEvent,
		RecordID:      id,
		EventID:       id,
		StreamID:      item.Event.RunID,
		Sequence:      item.Event.Sequence,
		Timestamp:     item.Event.Timestamp,
		CaptureEvent: &record.CaptureEvent{
			EventType:   item.Event.Kind,
			Artifact:    record.Reference{Version: item.Reference.Version, Owner: item.Reference.Owner, Host: item.Reference.Host, Path: item.Reference.Path, Offset: item.Reference.Offset, Length: item.Reference.Length, SHA256: item.Reference.SHA256, MediaType: item.Reference.MediaType, ArtifactVersion: item.Reference.ArtifactVersion},
			Correlation: correlation,
		},
	}
	wire, err := record.Encode(row)
	if err != nil {
		return nil, err
	}
	if _, err = record.Decode(wire); err != nil {
		return nil, err
	}
	return wire, nil
}

// eventCorrelation reads the optional correlation a model event carries. An event
// that names none is explicitly unattributed, never implicitly scoped.
func eventCorrelation(kind string, body []byte) (record.Correlation, error) {
	fallback := record.Correlation{Version: 1, Mode: "unattributed", Reason: "capture has no supplied review correlation"}
	switch kind {
	case "model.http.request", "model.http.response", "model.gateway.request", "model.gateway.response", "model.gateway.error":
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil {
			return record.Correlation{}, journal.ErrRaw
		}
		raw, ok := fields["correlation"]
		if !ok {
			return fallback, nil
		}
		value, err := record.DecodeCorrelation(raw)
		if err != nil {
			return record.Correlation{}, journal.ErrRaw
		}
		return value, nil
	default:
		return fallback, nil
	}
}
