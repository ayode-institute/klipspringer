// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package record is Klipspringer's legacy on-disk record format: the envelope and
// the one payload older builds published, its canonical encoding, and the rules
// that make a published row verifiable. The current build reads these rows but no
// longer publishes a capture projection; `Correlation` remains the request wire
// contract shared with the review proxy.
//
// Klipspringer used to take these types from a module shared with another
// consumer. The types were never shared in a useful sense: this repository wrote
// exactly one kind, and imported a union of kinds and a producer list that only
// the other consumer gave meaning to. A consumer that must import a producer list
// to say "this row is mine" does not own its rows.
//
// The wire form is deliberately unchanged. These rows are already on disk in every
// run directory this build can reopen, and the journal that derives them is not
// versioned, so there is no marker by which a reader could tell an old row from a
// new one. Changing the encoding would make an existing run unreadable with no
// way to refuse it honestly; owning the code that produces those same bytes costs
// nothing and keeps every existing run readable.
package record

// SchemaVersion is the only envelope version this build writes or reads.
const SchemaVersion = 1

// Owner is the producer name this repository's rows carry. It is retained because
// it is part of the bytes already published: a row without it would not decode
// under a build that can still read yesterday's run.
const Owner = "klipspringer"

// KindCaptureEvent is the only kind this repository reads.
const KindCaptureEvent = "capture-event"

const (
	// MaxRecordBytes bounds one canonical row, matching the per-row bound the mount
	// enforces.
	MaxRecordBytes = 65536
	// maxDepth bounds a decoded JSON tree so a hostile row cannot exhaust the
	// decoder.
	maxDepth = 32
	// CollectionRecords and CollectionBytes are the mount's collection limits; a
	// reader re-checks them so a tampered file cannot pass as a collection.
	CollectionRecords = 64
	CollectionBytes   = 4 << 20
	// collectionReserve is the space a collection must leave for the mount's
	// metadata trailer.
	collectionReserve = 256
	// MaxReferenceBytes bounds one artifact extent a row may name.
	MaxReferenceBytes int64 = 64 << 20
	maxReasonBytes          = 512
	maxStringBytes          = 4096
)

// Record is the envelope every published row shares. Exactly one payload is set,
// and its kind must match Kind.
type Record struct {
	SchemaVersion int    `json:"schemaVersion"`
	Owner         string `json:"owner"`
	Kind          string `json:"kind"`
	RecordID      string `json:"recordId"`
	EventID       string `json:"eventId"`
	StreamID      string `json:"streamId"`
	Sequence      int64  `json:"sequence"`
	Timestamp     string `json:"timestamp"`
	Digest        string `json:"digest,omitempty"`

	CaptureEvent *CaptureEvent `json:"captureEvent,omitempty"`
}

// CaptureEvent is the index row for one retained journal event: it names the event
// by type and by the exact bytes of its raw record, instead of copying it.
type CaptureEvent struct {
	EventType   string      `json:"eventType"`
	Artifact    Reference   `json:"artifact"`
	Correlation Correlation `json:"correlation"`
}

// Reference names the exact bytes of a raw artifact: path, extent and digest.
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

// Correlation is the wire value a caller attaches to a request. The field names are
// the contract between a caller and this layer; the identifiers are carried, never
// interpreted, and a correlation grants no authority.
type Correlation struct {
	Version         int    `json:"version"`
	Mode            string `json:"mode"`
	ReviewID        string `json:"reviewId,omitempty"`
	SegmentID       string `json:"segmentId,omitempty"`
	CallerRequestID string `json:"callerRequestId,omitempty"`
	Reason          string `json:"reason,omitempty"`
}
