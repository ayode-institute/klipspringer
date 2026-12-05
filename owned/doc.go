// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package owned confines a run's files to directories this process opened itself.
//
// A Directory is an open handle that refuses symlinks and cannot be walked out of,
// so a path assembled from configuration cannot escape its root. An Identity is a
// Linux process identity — PID, start time since boot and boot ID — that survives
// PID reuse, so a lock left by an earlier process is never mistaken for the
// current one's. Neither carries client vocabulary: callers name their own files.
package owned
