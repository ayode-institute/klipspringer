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
adapters. Preserve OpenCode 2.7.0 admission and its runtime probes.

Run make check, make test and make test-integration with real local dependencies,
loopback sockets and disposable Sassaby mounts. Use no paid inference for tests.
Consumers of the public packages run their own module's checks; root tests do not
traverse another module. Preserve the existing 37 behavioral
obligations in docs/go-runtime-test-map.json, plus new-format failure controls.

Preserve checked writes, stable identifiers, redaction before persistence,
exact instruction inventory, process identities and ownership boundaries.
Never hide a capture gap or acknowledge an uncommitted journal write.
Old capture formats are outside this implementation: leave them untouched.

## Code retrieval

`.puku.json` selects the curated documentation and source paths for puku. When
puku is available, build or refresh the index (`puku index build` or
`puku index refresh`) and use its code-graph and search commands (`puku query
callers|affected|symbol|references|explain`, `lexical|exact|semantic|hybrid`)
to inspect callers and documentation. Verify cited files before relying on an
answer; puku is a static index, not proof of behaviour.

## Workflow

Every change travels the same five steps: plan, plan review, implement, review,
merge. The normative description is [.agents/workflow.md](.agents/workflow.md);
the state machine is [.agents/state-machines/repository-change.json](.agents/state-machines/repository-change.json); this
repository's layout, commands and prerequisites are
[.agents/repository.md](.agents/repository.md).

Optional board automation is project-owned under
[.agents/board/](.agents/board/); it is disabled unless `transition-map.json`
sets `enabled: true`.

- A plan names its files, its proof and its non-goals. A plan that cannot name
  its proof is refused.
- `make check` green is the floor, not the proof: a behaviour change needs a test
  that fails without it.
- A review verdict is `approve`, `request_changes` or `blocked`, bound to a
  commit. A green check proves no behaviour.
- Only a reviewed, approved commit is merged to `main`. Never force-push `main`.
- Identity is the operator's own: `git` and `gh` resolve it. Never commit a
  token, a username or a credential.
