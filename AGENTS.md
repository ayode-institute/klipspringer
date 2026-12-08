<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# Klipspringer contributor instructions

Read README.md. This is an independent public MIT project. Keep private
configuration, credentials, instruction snapshots and execution records outside
Git; examples and tests use generic names and synthetic credentials.

The root Go module owns the supervisor, collector and durable raw journal. Keep
only the in-process OpenCode plugin in JavaScript. Its canonical assets live in
plugin/ and are embedded into the Go executable. The reusable review engine is
not part of this module: it lives with the client that owns review policy. This
module supplies the runtime and the generic
mechanisms that engine consumes (`journal`, `rawjson`, local state/telemetry,
`owned`, `envpolicy`). Repository-specific policy and posting stay in consuming
adapters. Preserve OpenCode 2.4.2 admission and its runtime probes.

Run make check, make test and make test-integration with real local dependencies,
loopback sockets and disposable Sassaby mounts. Use no paid inference for tests.
Consumers of the public packages run their own module's checks; root tests do not
traverse another module. Preserve the existing 37 behavioral
obligations in docs/go-runtime-test-map.json, plus new-format failure controls.

Preserve checked writes, stable identifiers, redaction before persistence,
exact instruction inventory, process identities and ownership boundaries.
Never hide a capture gap or acknowledge an uncommitted journal write.
Old capture formats are outside this implementation: leave them untouched.
