<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# This repository

Klipspringer is the execution runtime: a supervisor, a collector, and a durable
raw journal for agent sessions. It carries the in-process OpenCode plugin in
JavaScript, and it supplies generic mechanisms (`journal`, `rawjson`, local
state and telemetry, `owned`, `envpolicy`) to the client that owns review policy.

## Layout

| Path | What lives there |
|---|---|
| `cmd/klipspringer` | the runtime binary and CLI |
| `internal/app` | orchestration, runs, worktrees, tool surface |
| `internal/collector` | session collection and the native verdict |
| `internal/readtool` | bounded reads and cursors |
| `internal/{capture,snapshot,runstore,record}` | capture, snapshots, durable records |
| `internal/{process,redact,reviewproxy,guardian,sourcecheck}` | process, redaction, review proxy, guards |
| `journal/`, `rawjson/`, `owned/`, `envpolicy/` | the public mechanisms |
| `plugin/` | the in-process OpenCode plugin, embedded into the binary |
| `docs/` | the runtime test map and design notes |

## Commands

| Command | What it proves |
|---|---|
| `make check` | `gofmt` on the owned trees, `go vet`, source checks, plugin syntax and tests, installer syntax |
| `make test` | the Go suite |
| `make test-integration` | execution against real local Sassaby, Blesbok and OpenCode |
| `make test-install` | the installer contract |
| `make build` | the binary builds |

## Environment

Go 1.26.3 and Node for the plugin. Integration tests take `SASSABY`, `BLESBOK`
and `OPENCODE` paths and use loopback sockets and disposable Sassaby mounts.
Use no paid inference for tests.

## Invariants that must hold

- Preserve checked writes, stable identifiers, redaction before persistence,
  the exact instruction inventory, process identities, and ownership
  boundaries.
- Never hide a capture gap and never acknowledge an uncommitted journal write.
- Preserve the existing behavioural obligations in `docs/go-runtime-test-map.json`,
  plus the new-format failure controls.
- Preserve OpenCode 2.4.2 admission and its runtime probes.
- Keep only the in-process plugin in JavaScript; the reusable review engine is
  not part of this module.
- Old capture formats are outside this implementation: leave them untouched.

## Code search

`.puku.json` configures the curated documentation and source paths used by
puku's semantic and hybrid search. When puku is available, use
`puku query callers|affected|symbol|references|explain` for code-graph
questions and `puku query lexical|exact|semantic|hybrid` for text evidence; the
index must exist (`puku index build` or `puku index refresh`). Puku is a static
index: verify cited files and never treat an unavailable or stale index as
coverage.

## Out of scope

Review policy and posting (they stay with the client that owns them), and any
capture format that predates the current one.
