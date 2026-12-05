// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package eventkind checks the shared capture-event vocabulary before raw writes.
package eventkind

import "regexp"

var pattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// Valid matches registry schema 1 capture-event eventType.
func Valid(kind string) bool { return pattern.MatchString(kind) }
