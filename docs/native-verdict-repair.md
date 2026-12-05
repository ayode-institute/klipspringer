<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# Same-session verdict formatting repair

After successful native termination and source-read validation, a verdict with
the exact native_verdict / format / native contract validation / json-syntax
fault may receive one formatting follow-up in the same session. The original
redacted answer and exact follow-up are persisted before admission. The previous
final is disqualified; it is never parsed permissively or promoted to approval.
The replacement must pass the unchanged strict parser, model/session/permission/
source checks and verdict-integrity gates. New tool use during the formatting
turn refuses. No second formatting follow-up is admitted.

`execution.repair` records the original, prompt, admission and final identifiers
and outcome. `execution.repaired` means formatting and integrity validation
succeeded; `verdictAccepted` and subsequent approval/posting gates remain
independent. Usage includes both turns while the invocation remains one review.
Schema-value faults, docs confirmations, invalid UTF-8, failed sessions and
source-read failures do not authorize this repair. Parent cancellation and the
existing progress watchdog continue to apply; no new session or retry is hidden.

The follow-up carries the exact workflow-specific schema from the original
trusted request, including its receipt and multi-issue requirements. Runs that
already superseded a provider-error emission are not eligible for formatting
repair; their original format failure is retained without another admission.

OpenCode 2.4.2's prompt request has no per-turn tools or permissions property
and rejects extra properties. The session's existing read-only grants remain
unchanged. The tool prohibition is enforced by refusing any formatting-turn
tool execution, even a valid read of an already granted file; it is not a claim
that the runtime prevents that read from occurring. Such an execution can never
earn a repaired verdict. Native API evidence and an isolating valid-read
negative control cover this limitation.

Artifact uniqueness comes from the exclusive per-request artifact directory;
fixed names identify its sole repair. O_EXCL, file fsync and directory fsync
prevent overwrite or uncertain admission. A failed JSON parse records its
one-based syntaxByteOffset in the original model text, including any surrounding
fence, alongside the bounded redacted excerpt. Redaction can change byte lengths;
the offset does not identify a byte in a transformed excerpt or redacted artifact.
No source text is added to public diagnostics.

The workflow vocabulary restriction applies to the formatting follow-up. The
existing first-pass normalization remains unchanged: cross-check `approve` and
`request_changes` map to `pass` and `fail`, while foreign PR verdict vocabulary
is retained and refused at posting. A repaired answer must use its request's
workflow vocabulary directly.
