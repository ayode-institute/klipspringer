<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# Go runtime validation

Admission note (2026-12-30): the current supported OpenCode version is 2.7.0. The measurements below were recorded on 2026-11-29 against OpenCode 2.4.2 and remain historical.

These are isolated prototype measurements from 2026-11-29. They do not constitute
an accepted implementation review, production adoption, or merge approval.

Storage-v2 note (2026-12-08): Klipspringer no longer writes `registry-v2/` or a
capture projection. The 37 baseline obligations remain mapped to the raw journal
and local state/log writers; the registry storage measurement below is historical
and is not produced by this build.

- Complete current-source Go race suite: 144 tests passed. All 37 baseline
  obligations map to 44 distinct passing Go tests; the storage measurement
  runs separately because it is explicitly opt-in.
- Real OpenCode 2.4.2 / pinned Blesbok integration: seven mock-provider requests;
  auxiliary calls, permission denial and stateless request/response correlation pass.
- Startup to readiness: 2.214 seconds; SIGINT to exit: 1.278 seconds; supervisor
  peak sampled RSS: 32,132 KiB (50 ms samples). Python baseline: 2.304 seconds,
  4.021 seconds and 33,572 KiB at the same boundaries. These are individual
  observations, not a latency guarantee.
- 10,002-event storage run: 157 registry collections, 157 raw journals and two
  payload files; 6,202,895 payload bytes. Every reference verified; repeat replay
  was exact. The final run took 306.181 seconds with fixture peak RSS 98,052 KiB
  versus the Python baseline's 306.221 seconds and 85,556 KiB. An earlier run
  under concurrent load took 349.824 seconds. These observations do not establish
  a persistent latency regression; fixture peak memory remains higher. The Go
  registry additionally carries the new shared contract fields.
- Coordinator capture prototype: native policy remained enforced; all 525 probes
  for 256 files passed. One concurrent run took 39.032 seconds; a profiled rerun
  took 18.454 seconds, within recent Python measurements of 13–22 seconds.
  These observations do not establish a persistent capture slowdown.
- Native installer: executable installed and --help ran without Python on PATH.
  Companion installers were synthetic fixtures in that test; no global install
  or dependency network fetch was exercised.

Additional controls cover corrupted/missing/symlinked attachment payloads,
unchanged payload identity, malformed UTF-8, exact input parent replacement,
read-once-per-event historical attachments, event-kind conflicts after restart,
unsupported historical formats left untouched, pinned cleanup and zombie parent
containment. Retain exact-source logs and source manifests with delivery evidence.

The assembled integration candidate uses immutable Sassaby and Blesbok module
pins with no local replacements. The Sassaby candidate is still under review.
Remaining adoption checks: complete consumer supported builds, obtain accepted
plan and implementation reviews, then complete independent PR and merge gates.
