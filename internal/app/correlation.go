// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/record"
)

// reviewBinding validates the fixed launch selection using the shared contract.
// The caller request value is used only for validation and is never persisted.
func reviewBinding(a cli.Args) (string, string, error) {
	review, segment := a.String("review_id"), a.String("review_segment_id")
	if review == "" && segment == "" {
		return "", "", nil
	}
	c := record.Correlation{Version: 1, Mode: "review", ReviewID: review, SegmentID: segment, CallerRequestID: "validation-only"}
	if c.Validate() != nil {
		return "", "", ErrOperation
	}
	return review, segment, nil
}
func bindReviewEnvironment(env map[string]string, review, segment string) {
	delete(env, "KLIP_REVIEW_ID")
	delete(env, "KLIP_REVIEW_SEGMENT_ID")
	if review != "" {
		env["KLIP_REVIEW_ID"] = review
		env["KLIP_REVIEW_SEGMENT_ID"] = segment
	}
}
