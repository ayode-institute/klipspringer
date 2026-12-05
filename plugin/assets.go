// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package plugin embeds the canonical in-process OpenCode plugin.
package plugin

import "embed"

//go:embed server.mjs package.json
var Files embed.FS
