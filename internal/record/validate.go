// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package record

import (
	"math"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	idPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	shaPattern   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	mediaPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,126}/[a-z0-9][a-z0-9!#$&^_.+-]{0,126}$`)
	timePattern  = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,9})?Z$`)
	// eventPattern is the mount's own event-type rule: a type names a file, a
	// selector and a path segment, so it may not carry any of those characters.
	eventPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func isID(s string) bool { return idPattern.MatchString(s) }

func reason(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxReasonBytes
}

func utc(s string) (time.Time, error) {
	if !timePattern.MatchString(s) {
		return time.Time{}, invalid("timestamp")
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, invalid("timestamp")
	}
	return t, nil
}

func oneOf(s string, options ...string) bool {
	for _, x := range options {
		if s == x {
			return true
		}
	}
	return false
}

// Validate checks a Correlation: exactly one of the two modes, and the identifiers
// the attributed mode requires.
func (c Correlation) Validate() error {
	if c.Version < 1 {
		return invalid("correlation.version")
	}
	if c.Version != 1 {
		return ErrUnsupported
	}
	if c.Mode == "review" {
		if !isID(c.ReviewID) || !isID(c.SegmentID) || !isID(c.CallerRequestID) || c.Reason != "" {
			return invalid("correlation")
		}
		return nil
	}
	if c.Mode != "unattributed" || c.ReviewID != "" || c.SegmentID != "" || c.CallerRequestID != "" || !reason(c.Reason) {
		return invalid("correlation")
	}
	return nil
}

// Validate checks a Reference: an absolute, clean path with a bounded extent and a
// digest of exactly those bytes.
func (r Reference) Validate() error {
	if r.Version < 1 {
		return invalid("reference.version")
	}
	if r.Owner != Owner || !isID(r.Host) || !isID(r.ArtifactVersion) || !mediaPattern.MatchString(r.MediaType) || !shaPattern.MatchString(r.SHA256) {
		return invalid("reference.identity")
	}
	if len(r.Path) > maxStringBytes || strings.ContainsRune(r.Path, 0) || !filepath.IsAbs(r.Path) || filepath.Clean(r.Path) != r.Path {
		return invalid("reference.path")
	}
	if r.Offset < 0 || r.Length < 0 || r.Length > MaxReferenceBytes || r.Offset > math.MaxInt64-r.Length {
		return invalid("reference.range")
	}
	if r.Length == 0 && r.SHA256 != emptySHA256 {
		return invalid("reference.emptyRangeHash")
	}
	if r.Version != 1 {
		return ErrUnsupported
	}
	return nil
}

// validateContent checks everything except the envelope digest.
func (r Record) validateContent() error {
	if r.SchemaVersion < 1 {
		return invalid("schemaVersion")
	}
	if r.SchemaVersion != SchemaVersion {
		return ErrUnsupported
	}
	if r.Owner != Owner {
		return invalid("owner")
	}
	if !isID(r.RecordID) || !isID(r.EventID) || !isID(r.StreamID) || r.Sequence < 1 {
		return invalid("identity")
	}
	if _, err := utc(r.Timestamp); err != nil {
		return err
	}
	if r.CaptureEvent == nil || r.Kind != KindCaptureEvent {
		return invalid("payload")
	}
	if err := r.validateCaptureEvent(); err != nil {
		return err
	}
	return r.walkLinks()
}

// walkLinks validates every embedded value type and every identity-shaped field,
// so a link is checked wherever it appears rather than only where a rule remembered
// to look for it.
func (r Record) walkLinks() error {
	references, links := 0, 0
	var walk func(reflect.Value) error
	walk = func(v reflect.Value) error {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return nil
			}
			v = v.Elem()
		}
		if v.CanInterface() {
			switch x := v.Interface().(type) {
			case Reference:
				references++
				return x.Validate()
			case Correlation:
				links += 3
				return x.Validate()
			}
		}
		switch v.Kind() {
		case reflect.Struct:
			t := v.Type()
			for i := 0; i < v.NumField(); i++ {
				f := v.Field(i)
				if strings.HasSuffix(t.Field(i).Name, "ID") && f.Kind() == reflect.String && (f.String() != "" || !strings.Contains(t.Field(i).Tag.Get("json"), ",omitempty")) {
					links++
					if !isID(f.String()) {
						return invalid(t.Field(i).Name)
					}
				}
				if err := walk(f); err != nil {
					return err
				}
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				if err := walk(v.Index(i)); err != nil {
					return err
				}
			}
		case reflect.String:
			if !utf8.ValidString(v.String()) || len(v.String()) > maxStringBytes {
				return invalid("string")
			}
		}
		return nil
	}
	if err := walk(reflect.ValueOf(r.CaptureEvent)); err != nil {
		return err
	}
	if references > 1 || links > 4 {
		return ErrLimit
	}
	return nil
}

func (r Record) validateCaptureEvent() error {
	p := r.CaptureEvent
	if !eventPattern.MatchString(p.EventType) {
		return invalid("captureEvent.eventType")
	}
	return nil
}
