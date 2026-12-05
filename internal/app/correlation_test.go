// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"testing"
)

func TestReviewBindingValidationAndAmbientIsolation(t *testing.T) {
	for _, pair := range [][2]string{{"review", ""}, {"", "segment"}, {"../review", "segment"}} {
		args := cli.Args{"review_id": pair[0], "review_segment_id": pair[1]}
		if _, _, err := reviewBinding(args); err == nil {
			t.Fatal("invalid pair accepted", pair)
		}
		if err := Run(context.Background(), args); err != ErrOperation {
			t.Fatal("invalid binding reached runtime side effects", err)
		}
	}
	review, segment, err := reviewBinding(cli.Args{"review_id": "review", "review_segment_id": "segment"})
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"KLIP_REVIEW_ID": "ambient", "KLIP_REVIEW_SEGMENT_ID": "ambient", "LANG": "C"}
	bindReviewEnvironment(env, review, segment)
	if env["KLIP_REVIEW_ID"] != "review" || env["KLIP_REVIEW_SEGMENT_ID"] != "segment" {
		t.Fatal(env)
	}
	bindReviewEnvironment(env, "", "")
	if env["KLIP_REVIEW_ID"] != "" || env["KLIP_REVIEW_SEGMENT_ID"] != "" || env["LANG"] != "C" {
		t.Fatal(env)
	}
}
