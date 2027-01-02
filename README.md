<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# Klipspringer

Klipspringer is a Linux execution layer above [Blesbok](https://github.com/ayode-institute/blesbok).
It launches an owned OpenCode server and Blesbok gateway, supplies a verified
instruction snapshot, and collects execution evidence into an ordinary raw tree.
Blesbok remains independent: Klipspringer uses its CLI, HTTP and storage contracts
without changing it. The issue leaf is used for `@session` identity through
Blesbok's agent log; Klipspringer no longer publishes a capture projection into
Sassaby. This project is public MIT software; private agents.json, provider
credentials and instruction repositories belong outside this project.

![A klipspringer standing on a rock outcrop in Serengeti National Park](https://upload.wikimedia.org/wikipedia/commons/thumb/9/9a/Maasai_klipspringer_%28Oreotragus_oreotragus_schillingsi%29_male_Serengeti.jpg/960px-Maasai_klipspringer_%28Oreotragus_oreotragus_schillingsi%29_male_Serengeti.jpg)

*A klipspringer (Oreotragus oreotragus) on a rock outcrop in Serengeti National Park, Tanzania; the species lives on rocky kopjes and cliffs across eastern and southern Africa. Photograph: Charles J. Sharp, CC BY-SA 4.0, via [Wikimedia Commons](https://commons.wikimedia.org/wiki/File:Maasai_klipspringer_%28Oreotragus_oreotragus_schillingsi%29_male_Serengeti.jpg).*

The adapter targets **OpenCode 2.7.0**. Other versions fail initialization in
`run`, `capture` and the installed plugin rather than silently using an
incompatible plugin/API; `collect` currently checks only `/api/info.pid` and does
not enforce the version. The supervisor and collector are
subcommands of the one Go executable. Only the in-process OpenCode
plugin is JavaScript; both plugin assets are embedded in the selected Go binary.
The structured review engine is not part of this module: a repository adapter
supplies its own. This module supplies the runtime and the generic mechanisms
that engine consumes — the raw journal, its redaction, local supervision and
telemetry, and the `@session` identity written through Blesbok.

## Contents

- [Installation](#installation)
- [Configure and run](#configure-and-run)
- [Configuration files](#configuration-files)
- [The question tool](#the-question-tool)
- [Permission asks](#permission-asks)
- [Architecture and process ownership](#architecture-and-process-ownership)
- [Instructions and effective model inputs](#instructions-and-effective-model-inputs)
- [Capture surfaces](#capture-surfaces)
- [Storage layout](#storage-layout)
- [Correlation and reconstruction](#correlation-and-reconstruction)
- [Recovery and visible failures](#recovery-and-visible-failures)
- [Secret policy and reconstruction limits](#secret-policy-and-reconstruction-limits)
- [Validation and development](#validation-and-development)
- [Capture for an externally owned runtime](#capture-for-an-externally-owned-runtime)
- [Status and versioning](#status-and-versioning)
- [License](#license)
- [About ĀYŌDÈ](#about-āyōdè)

## Installation

Requirements: Linux, Go 1.26.3 or newer, Git, and the Go toolchain on `PATH`. The
supervisor and collector are subcommands of one Linux executable. The adapter
targets OpenCode 2.7.0 specifically; any other version fails initialization rather
than running against an interface it was not tested on.

The repositories are hosted under `ayode-institute`; authenticate with GitHub
when cloning a repository whose visibility is private:

```sh
git clone https://github.com/ayode-institute/klipspringer.git
cd klipspringer
./install.sh --dry-run
./install.sh
export PATH="$HOME/.local/bin:$PATH"
```

Install OpenCode 2.7.0 separately using its official distribution. `install.sh`
clones the public Sassaby and Blesbok repositories and invokes their installers,
then runs Klipspringer's Go tests and installs a native executable, the canonical
plugin sources and LICENSE under `~/.local`. Sassaby installation may need sudo for
FUSE packages. Installation does not mount a filesystem, start a server or make
model requests. `./install.sh --check` checks `go`, `blesbok`, `sassaby`, exact
OpenCode 2.7.0 and `/dev/fuse` access (it does not check `git`/Linux itself); the
exact OpenCode version is also checked with isolated state at each launch.

`KLIP_INSTALL_ROOT` changes the Klipspringer prefix. Set `KLIP_SASSABY_SOURCE` and
`KLIP_BLESBOK_SOURCE` to reviewed local dependency checkouts to avoid cloning.
Otherwise `KLIP_SASSABY_REF` and `KLIP_BLESBOK_REF` select revisions (default `main`;
use reviewed commit IDs for repeatable installations). Dependency installers keep
their own documented prefix controls. Repository visibility is managed separately
from the MIT source license.

From a source checkout use `make build` and `bin/klipspringer`. The Go module
needs no dependency outside this repository: its own journal and
record/correlation encodings live in `journal` and `internal/record`. The
executable needs no Python
interpreter or adjacent source checkout. It materializes its embedded plugin into
an exclusively created private runtime directory; neighboring plugin files cannot
replace the selected assets. `install.sh` is the supported installer.

## Configure and run

1. Prepare an external `agents.json` using Blesbok's provider/agents schema.
   `examples/agents.json` is illustrative. Provider names, models and credentials
   are deployment choices; do not commit production values here.
2. Prepare a complete Blesbok version-1 instruction manifest. The example is
   `examples/instructions/manifest.json`. Its `role` must exist in agents.json.
3. Generate Blesbok's configuration-bound validation report with `validate-models`.
4. Mount Sassaby in a separate terminal, then launch Klipspringer.

```sh
root="$HOME/.local/state/klipspringer"
mkdir -p "$root/sassaby" "$root/sassabystore"
sassaby mount "$root/sassaby" --source "$root/sassabystore"
```

```sh
export EXAMPLE_PROVIDER_API_KEY='supply-your-key-through-your-secret-manager'
export KLIP_OPENCODE_PASSWORD='choose-a-long-local-server-password'
validate-models -config /path/to/private/agents.json -report /path/to/private/report.json
klipspringer run \
  --config /path/to/private/agents.json \
  --instructions /path/to/private/instructions/manifest.json \
  --report /path/to/private/report.json \
  --state-root "$HOME/.local/state/klipspringer" \
  --storage-root "$HOME/eland" \
  --sassaby-root "$HOME/.local/state/klipspringer/sassaby" \
  --cwd /path/to/workspace \
  --registry-leaf "$HOME/.local/state/klipspringer/sassaby/project/00/00/00/42/project-00000042" \
  --issue-ref ayode-institute/project#42 \
  --step planned-1 \
  --prompt-file /path/to/prompt.txt \
  --ready-file /path/to/private/ready.json
```

The ready JSON reports the authenticated OpenCode URL, session ID, both run
locations and supervisor PID. The server uses Basic authentication with username
`opencode` and `KLIP_OPENCODE_PASSWORD`. If omitted, a random password is generated
in memory for internal use. `steer` and `pause`/`resume` intervention records
read credentials from the supervisor's own environment, so launch with
`KLIP_OPENCODE_PASSWORD` (required for `steer` authentication) and
`KLIP_COLLECTOR_TOKEN` (for steering and pause/resume records) exported; generated
secrets are not present in the supervisor's own `/proc/<pid>/environ`. Without
`--prompt-file`, the session starts idle. The foreground supervisor runs until
SIGINT/SIGTERM; `--duration N` stops after N seconds of active time beginning
after readiness and prompt submission, excluding paused wall time; `0` disables
the duration limit. A duration is a time limit, not proof that an agent completed
its task; inspect session records for that outcome.

`klipspringer steer --ready-file PATH --text TEXT [--interrupt]` delivers one
instruction into a running session (OpenCode `steer` delivery) and prints a JSON
result; every attempt is recorded as `steer.issued` or `steer.refused` in the
run's collector (it returns before emitting for empty text, missing/unreadable
ready file, dead instance or missing password; a failed `--interrupt` after a
successful prompt leaves `steer.issued` without `steer.refused`).

`klipspringer pause --ready-file PATH` and `klipspringer resume --ready-file PATH`
pause and resume a running step at its next response/tool boundary without
freezing any process. The ready document carries the private `pauseFile` gate
path and the Blesbok gateway control endpoint. Pause posts `/v1/agent/pause` to
the agent-log gateway using the launcher control token, then publishes the gate;
the plugin holds the next model request, tool execution and shell creation while
the gate exists. Resume posts `/v1/agent/resume` and removes the gate. Both
commands print JSON `{"paused":true}` / `{"paused":false}` and record
`pause.issued`/`resume.issued` (or the matching `.refused` kind) in the run's
collector. The supervisor excludes paused wall time from `--duration` and does
not judge a pause as a stalled tool call; shutdown clears the gate before its
ordered interrupt so cleanup cannot hang behind a pause.

Pause and resume transitions are recorded in the leaf's append-only Sassaby
`@control` collection, and mirrored to the flat audit file published as
`control.auditPath` in the ready document (storage v2:
`<issue>/logs/<run-id>/telemetry/control-events.jsonl`). The supervisor
observer tracks the control state sequence `running` -> `pause-requested` ->
`pause-effective` -> `resume-requested` -> `running`: `pause-effective` is
written only when Blesbok reports no active model request and Klipspringer has
no open tool call; failed actions write `pause-failed` or `resume-failed`
without changing the current state. The newest `@control` row is the
authoritative current state. If Sassaby is unavailable the control action or
observer halts and reports failure; there is no local fallback registry or
alternate status path.

`klipspringer status --ready-file PATH` prints the current JSON status of the
instance the ready document names without starting, stopping or writing to it.
The report carries the instance identity, each recorded process
(`klipspringer`, `gateway`, `opencode`) with its alive state, the paused gate
state, the Sassaby current control state (`controlState`, `controlPendingOn`,
`controlAuditPath`), the append-only tool lifecycle feed (`toolsPath`,
`activeToolCalls` from unclosed `start`/`input` calls, or `toolsError`), and the
Blesbok gateway's live liveness snapshot when reachable (`agent`), or an
`agentError` naming why the query failed. `alive` is true only when the recorded processes are alive; a dead
process is reported as `alive:false`, not a command failure.

`pauseState` classifies the pause request: `none` when not paused, `effective`
when paused with no active model request (`agent.activeRequests == 0`) and no
active tool call, `pending` when either is still active, and `unknown` when a
component observation needed for the judgement is unavailable. `pausePendingOn`
names the blocking components (`modelRequest` and/or `tool`). The ready document
records the `toolsPath` the status reader observes; old ready documents without
it cannot claim an effective pause unless the tool side is known.

`klipspringer env --run-config /absolute/launch.json [--json]`
prints the host-inherited, computed OpenCode/XDG/TMPDIR and `child-environment`
portion of the child environment (name, source, value) a launch produces, without
launching. It does not include runtime-owned launch variables (identity
`IDENTITY_*`, lease/shell policy, collector/gateway/plugin tokens or URLs,
attribution, pause gate) and does not evaluate the identity or server-limits
files; `Explain` also labels inherited `SSL_CERT_FILE`/`SSL_CERT_DIR` as computed.

Applications can use `klipspringer run --run-config /absolute/path/launch.json`
instead of individual launch flags. The closed version-1 envelope has exactly
`version`, `options` and `parameters`; `options` uses the documented long option
names with typed values, and `parameters` is an application-defined JSON object.
For example:

```json
{
  "version": 1,
  "options": {
    "config": "/private/agents.json",
    "instructions": "/private/instructions/manifest.json",
    "report": "/private/report.json",
    "state-root": "/private/runtime",
    "storage-root": "/home/user/eland",
    "sassaby-root": "/private/sassaby",
    "projectDirectory": "/workspace/project",
    "registry-leaf": "/private/sassaby/project/00/00/00/42/project-00000042",
    "issue-ref": "ayode-institute/project#42",
    "step": "planned-1",
    "ready-file": "/private/ready.json"
  },
  "parameters": {"task": "Review the selected change"}
}
```

JSON launch options cannot be mixed with command-line overrides. Unknown options,
duplicates, invalid types, unsupported versions and relative input/state paths
refuse before child startup. The launch document, each input and the combined
accepted document are each bounded to 8 MiB. Routing configuration, instruction
manifest, validation report, MCP configuration (`--mcp-config`), permissions and
prompt are read once before startup; operational copies use those frozen bytes.
Relative source roots in the manifest are resolved against its original location.
`--mcp-worktree` is the exception: the envelope parser does not require it to be
absolute and it is not part of the frozen `configuration.json`; its declaration
file is read directly when the step starts (a relative path resolves against the
supervisor process cwd).

The accepted document is published as JSON Schema in
`internal/cli/runconfig.schema.json`. It is generated from the flag table,
declares a `default` for every option that has one (`provider-id: "blesbok"`,
`duration: 0`, `cwd: "$CWD"`, …), and uses `projectDirectory` as the one
camelCase `options` key (a raw `project-directory` key is also accepted by the
binary). Its `options.required` list is `config`, `instructions`, `sassaby-root`
and `state-root`; the runtime additionally requires `registry-leaf`, `issue-ref`
and `step`.

The run stores one sanitized `configuration.json` alongside its raw journal.
The accepted reference names the raw journal event, never the document body.
Journal commitment and reference verification must succeed before readiness.
The readiness field `configuration` contains the immutable reference; save that
field as a JSON file and use `klipspringer read-configuration --reference FILE`
to read it while the producer is active or after it stops. The reader checks run
identity, journal extent, file length and hashes. Replay refuses missing, changed
or oversized configuration documents. Parameters delivered to the agent are the
same sanitized values in that accepted document; put credentials in the supported
environment variables instead of application parameters.

Numeric token-count fields remain numeric. A numeric
`QWEN_CODE_MAX_OUTPUT_TOKENS` is treated as a runtime setting; explicit
`--redact-env` or provider credential declarations still take precedence when
selecting secret values. Credential fields, including camelCase and plural token
keys, remain redacted.

There is **no `--router-id`**. The manifest selects the role, Blesbok validates it
against agents.json, and the launcher invokes Blesbok's no-inference role resolver.
The resolver's chosen profile supplies OpenCode's generic
`<provider-id>/<role>/<profile>` model selector; `--provider-id` selects the
provider id (`blesbok` by default, or `modelrouter`), and Blesbok owns actual
provider selection, ordered/random choice, fallback and cooldowns. Other provider
definitions are removed from the isolated OpenCode runtime, configured agents are
routed to this model, and session model HTTP hooks reject gateway bypasses. This is
routing configuration, not a network sandbox against arbitrary executable tools.

Additional options:

| Option | Behavior |
| --- | --- |
| `--blesbok`, `--opencode` | Explicit executable paths |
| `--provider-id NAME` | Model selector provider id: `blesbok` (default) or `modelrouter` |
| `--permissions PATH` | External JSON array of base OpenCode permission rules for the selected agent; role MCP, subagent and MCP-resource restrictions are merged after it |
| `--redact-env NAME,OTHER` | Additional known secret values to remove, including from instruction sources |
| `--capture-root PATH` | Additional allowed local attachment roots; repeatable |
| `--mcp-worktree PATH` | JSON MCP declaration (`{"servers":[{"name","path","build","args","ready"}]}`) whose servers are built from the worktree HEAD, started on loopback and stopped with the step |
| `--mcp-allowlist PATH` | Per-step role MCP allowlist document (`{"version":1,"role":"<role>","allow":[{"server","allowedTools"}]}`) derived from the frozen authored configuration; authoritative over the configuration allowlist, intersected with the started servers |
| `--mcp-config PATH` | External MCP configuration document (frozen input); replaces the declared `mcp` object for OpenCode |
| `--prompt-file PATH` | Prompt submitted at startup after readiness |
| `--duration SECONDS` | Active time limit after readiness/prompt submission (0 disables; paused time excluded) |
| `--tmpdir PATH` | Existing private directory used as `TMPDIR`/`{{scratchDirectory}}` (does not change `tmpdir-root`) |
| `--tmpdir-root PATH` | Root for the per-run operational directory (default `/dev/shm`) |
| `--child-environment NAME=mode:value` | Repeated child-environment entry (`replace`, `prepend`, `append`, `unset`, `pass`) |
| `--run-config PATH` | Read the closed version-1 launch envelope instead of flags |
| `--review-id ID`, `--review-segment-id ID`, `--attribution-*` | Review-correlation and run attribution inputs |
| `--registry-leaf PATH` | Absolute issue leaf carrying the `@session` identity; required for every run |
| `--issue-ref OWNER/REPO#N` | Canonical issue every row names; required for every run and validated as `owner/repository#number` |
| `--step NAME` | Route step recorded on those rows; required for every run |
| `--project-directory PATH` | The project directory (`projectDirectory` in the envelope); `--cwd` is the deprecated fallback |
| `--parent-pid N` | Stop the run when that process exits |
| `--report PATH` | Blesbok's validation report, passed through as `-report` |
| `--storage-root PATH` | Storage-v2 root (the fleet uses `~/eland`); enabling it moves supervision and tool telemetry out of Sassaby |
| `--state-dir PATH` | Explicit supervision directory; requires `--storage-root`; defaults to `<storage-root>/<project>/<issue>/state` |
| `--log-dir PATH` | Explicit tool telemetry directory; requires `--storage-root`; defaults to `<storage-root>/<project>/<issue>/logs/<run-id>/telemetry` |
| `--ready-file PATH` | The readiness document this run publishes; when set, its absolute path is recorded as `readyFile` on the `@session` ready row so an external supervisor can steer the instance |
| `--agent-observer` | Claim an observer slot scoped to this instance, for a supervisor publishing beside a live worker |
| `--live-links` | Create an owned local live symlink under `<state-root>/live/`; disabled by default |
| `--offline-test` | Blesbok's offline override, accepted only when every provider URL is loopback |

Klipspringer does not expose an MCP server or MCP tools. It only configures
OpenCode to call external MCP servers declared by `--mcp-worktree` or
`--mcp-config`, builds/launches those declared servers, and generates
OpenCode's MCP permission rules.

A step that needs MCP tools names them in a declaration passed with
`--mcp-worktree`. Each server is built from the worktree's committed HEAD (a tool
path carrying uncommitted changes is refused), started on a loopback port,
health-checked, recorded as `mcp.json` beside its declaration, and stopped with
the step. The launcher appends `--listen 127.0.0.1:<free-port>` to declared
`args`, uses default ready path `/`, and enforces a 5-minute build timeout and
30-second startup readiness timeout. Builds land under
`<declaration-dir>/mcp-build/<name>/<name>` with a `.stamp` file (or
`<server-path>/.build/<name>` when there is no declaration directory); only a
literal `-o` argument is rewritten. Server processes receive a restricted
environment: `cleanEnv()` plus declared `child-environment` entries, `SASSABY_ROOT`
and `KUDU_LEASE_GATE`; they do not receive OpenCode/gateway/agent secrets.
`mcpServerConfig` attaches `X-Kudu-Lease-Id` when a lease is present and the
attribution headers (`X-Modelrouter-Issue`, `-Entry-Point`, `-Work-Path`, `-Run`).
A step that declares none gets none. If both `--mcp-worktree` and `--mcp-config`
are given, the worktree servers are still built, started and owned, and then
`--mcp-config` replaces OpenCode's `mcp` object.

The selected role's effective configuration supplies its MCP allowlist under
`agents.<role>.mcp`, as an array of `{"server": "...", "allowedTools": [...]}`
entries. `allowedTools` is either `["*"]` or a non-empty list of exact tool
names; legacy string entries, duplicate servers or tools, empty lists, mixed
wildcards and exact names, and unknown fields are refused before OpenCode
starts. An absent role allowlist grants no MCP tool.

`--mcp-allowlist PATH` supplies the per-step document Hartebeest derives from
its frozen authored configuration. Its exact shape is
`{"version":1,"role":"<role>","allow":[{"server":"<name>","allowedTools":[...]}]}`;
the role must match the selected agent, and malformed documents, wrong
versions or role mismatches are refused before OpenCode starts. When the flag is
supplied it is authoritative over any allowlist in the effective configuration;
an entry whose server is not declared and started for the step grants nothing.
If a step declares a server that has no usable entry in the allowlist it is
refused before OpenCode starts, even if the server was started; an unusable MCP
declaration cannot silently degrade into an all-denied tool set. The resolved
per-step inventory is also emitted as the `mcp.tools` journal event carrying the
role, allowlist source and only the servers/tools actually supplied.
After resolving the allowlist and started servers, Klipspringer injects a
generated **Supplied MCP tools** section into the agent system context listing
the available tools and requiring them to be called through the runtime tool
interface; if a required tool is not listed, the agent records the blocker
rather than curling the MCP endpoint or reading server source to reproduce its
protocol.

Klipspringer owns the private OpenCode configuration and writes the selected
role's ordered `agents.<role>.permissions`. Base rules come first: the explicit
`--permissions` array when supplied, otherwise OpenCode's default ruleset. Role
rules follow last-match-wins: a broad deny per listed server
(`mcp__<server>__*`), explicit allow per listed tool
(`mcp__<server>__<tool>`), server-wide allow for `["*"]`
(`mcp__<server>__*`), deny for the native `subagent` action, deny for
`opencode_list_mcp_resources` and `opencode_read_mcp_resource`, and deny for any
declared server the role did not list. Servers are not renamed: hyphens remain
literal. The rules are emitted in the OpenCode V2 `mcp__<server>__<tool>` form
and also in the installed OpenCode 2.7.0 core action form
(`<server>_<tool>`), so the restrictions are enforced by the runtime as well as
described by the documented parser.

This is OpenCode permission enforcement, not a network boundary: a process that
can reach a loopback MCP server URL directly over local HTTP (for example with
`curl` from a shell tool) is outside OpenCode's permission checks. Route
isolation therefore still relies on the step environment, process ownership and
the MCP servers' own authorization.

Normal catalog validation remains Blesbok's responsibility. Never use the offline
flag to claim live catalog validation. All examples are generic; the integration
fixture generates its own loopback provider and synthetic credentials.

## Configuration files

Klipspringer has no general user-level launch configuration file. One launch is configured by the `--run-config` envelope (or the equivalent flags), and the role's environment declaration travels in the packet. A run also reads the standardized operator identity file `$XDG_CONFIG_HOME/klipspringer/identity.json` (default `~/.config/klipspringer/identity.json`) when present, whose `github` object supplies the fleet's `IDENTITY_*` variables. Accepted `github` keys are `implementation-username`, `commit-username`, `commit-email`, `review-username`, `merge-username`, and `issue-management-username`; `version` is ignored, and a missing or malformed file silently yields no variables (read only by `run`, not `capture`/`collect`). The old `<storage-root>/.config/identity.json` path remains a deprecated fallback and emits a warning when used; the standardized path wins when both exist. Identity variables are injected before `child-environment` is applied, and `child-environment` does not refuse `IDENTITY_*`, so a step declaration can override them. The explicit `--permissions`, `--mcp-config`/`--mcp-worktree` and (for `capture`) `--reader-config` inputs are read once at startup.

Running the CLI exits `0` for `--help`/`--config` help, `2` for invalid arguments, an invalid `run --run-config` envelope, `env` with an invalid run configuration, or guardian misuse, and `1` for operation/runtime failures. The parser still registers a retired `validate-launch-spec` operation with no handler, which exits `1`.

It also reads the optional operator limits file `$HOME/.config/server-limits.json` when present. The full shared operator document may also carry `host`, `step`, `workloadCGroups`, `goCheck` and `concurrency` sections owned by other components; Klipspringer reads and validates its `shell` section, while unknown top-level fields are still refused:

```json
{
  "version": 1,
  "shell": {
    "blockedPrograms": ["toolchain-cli"],
    "message": "Direct toolchain commands are blocked; use the sanctioned alternative."
  }
}
```

`blockedPrograms` names simple non-empty programs without path separators or whitespace; duplicates are refused. An absent file means no blocked programs. A present malformed file (invalid JSON, unknown fields, trailing content, an unsupported version or an invalid name) refuses the launch before any child starts. The launcher injects the resolved policy as runtime-owned `KLIP_SHELL_POLICY` into OpenCode's environment after applying `child-environment`, so a step declaration cannot overwrite it; `KLIP_SERVER_LIMITS_PATH` overrides the limits-file path for the launcher only (for example in tests). `shell.message` is the refusal shown when a direct shell command invokes a blocked program; an empty message uses a generic refusal.

The envelope is closed and versioned:

```json
{"version": 1, "options": {"...": "..."}, "parameters": {"...": "..."}}
```

Options that shape the child environment and its paths:

| Option | Meaning |
|---|---|
| `projectDirectory` | the project directory; `{{projectDirectory}}` expands to it. The deprecated `cwd` key is used only when `projectDirectory` is absent. |
| `tmpdir` | an existing private directory used as `TMPDIR` and `{{scratchDirectory}}`; does not change `tmpdir-root` |
| `tmpdir-root` | the root under which the per-run operational directory (`working`, including XDG dirs, OpenCode config/data/state/cache and database) is created (default `/dev/shm`) |
| `child-environment` | repeated `NAME=mode:value` entries |

`child-environment` modes are `replace`, `prepend`, `append`, `unset` and `pass`. Values may use `{{home}}`, `{{projectDirectory}}` and `{{scratchDirectory}}`; any other token is refused. Runtime-owned names (`OPENCODE_*`, `KLIPSPRINGER_*`, `KLIP_*`, `BLESBOK_*`, `SASSABY_*`), authority markers (`CMA_*`), specific loader hooks (`LD_PRELOAD`, `LD_LIBRARY_PATH`, `LD_AUDIT`, `DYLD_INSERT_LIBRARIES`, `DYLD_LIBRARY_PATH`, `NODE_OPTIONS`, `PYTHONPATH`, `PYTHONSTARTUP`, `PERL5OPT`, `RUBYOPT`, `BASH_ENV`, `ENV`, …) and credential names are refused by name.

## The question tool

A route has no interactive operator, so the built-in `question` tool would wait
forever. Klipspringer's capture plugin replaces it with one that routes the
question to Hartebeest's **question callback**:

- the plugin creates a correlation ID and writes `question.json` in the step
  directory with that ID, the step and the question;
- when Hartebeest passed a callback socket (`KLIP_HARTEBEEST_SOCKET` and
  `KLIP_HARTEBEEST_TOKEN`), the plugin POSTs `{step, correlationId, question}` to
  `/question` on that Unix socket. Hartebeest starts a one-shot arbiter
  Klipspringer instance for the question and returns its decision;
- an `answer` is written to `query.response.json` with the same correlation and
  returned to the model. The step continues;
- an `escalate` / `stop` decision, or a missing/unavailable arbiter, is a refusal:
  the plugin writes the versioned `escalation.json` record in the step directory
  with the **same** correlation ID:

  ```json
  {"version": 1, "correlationId": "…", "step": "planned-1", "at": "…",
   "question": "…", "decision": "escalate", "reason": "…",
   "owner": "human:…", "response": {}}
  ```

- the plugin then interrupts the session with `session.interrupt({resume:false})`.
  The step stops; it does not continue and ask again. A second question after a
  refusal is refused locally, without another callback.
- with no callback socket, the question escalates directly; there is no in-step
  model responder. `escalation.json` is the contract Hartebeest consumes.
  `question.json` and `query.response.json` remain Klipspringer's step records.

The arbiter is a separate, read-only Klipspringer instance launched by
Hartebeest. It sets `KLIP_ARBITER=1`, disables the question tool with
`KLIP_QUESTION_DISABLED=1`, and lists its readable run/evidence trees in
`KLIP_ARBITER_READ_PATHS`. It may read those trees and the route checkout; it
cannot write, edit, run shell commands, ask questions, or use MCP servers. The
arbiter has no owner authority: plan approval, scope, risk, credentials and
design choices are escalated, never answered.

## Permission asks

A route has no interactive operator for OpenCode's permission prompt either.
The capture plugin therefore treats a workspace source read as safe: a `read`
of a non-protected file inside the route checkout is changed from `ask` to
`allow` by the `permission.evaluate` hook. Protected paths (`.env`, `.env.*`,
`.git`, credentials, keys and similar material) are never auto-allowed.

When the optional `~/.config/server-limits.json` shell policy declares blocked
programs, the same `permission.evaluate` hook denies a `shell` action whose
resource command directly invokes one of them before execution, naming the
configured alternative in `shell.message` (or a generic refusal when it is
empty). Leading variable assignments, common wrapper commands (`env`, `command`,
`exec`, `nohup`, `nice`, `ionice`, `timeout`, `xargs`), `sh`/`bash`/`zsh`/`dash`
`-c` strings, `eval` command strings and statically extractable `$()` and
backtick substitutions are inspected. A blocked name that is merely an argument,
search pattern or quoted text (`rg 'go build' docs`, `echo "go test"`, `grep
govulncheck file`) is not denied. Common direct forms are inspected, but
`env -S`/`--split-string` arguments and interpreter options that take an argument
(such as bash `-O extglob -c`) are not inspected, so those forms can evade the
blocked-name check. `shell.create.before` refuses the same commands
as a backstop. Denied evaluations are still emitted as `permission.evaluate`
telemetry.

An arbiter is stricter: every non-read action is denied, a read is allowed only
inside the workspace or the explicit `KLIP_ARBITER_READ_PATHS` trees, and
credentials and keys stay refused even there. The session database under the
listed run tree is readable because it is part of the step's log.

Every permission ask that remains unresolved is recorded in
`permission.json` in the step directory, emitted as `permission.escalated`, and
rejected through `permission.reply` with a named blocker; there is no interactive
wait and no silent pending request. The rejection message instructs the model to
record the blocker and end the step, but the plugin does not itself interrupt the
session (unlike the question escalation path, which calls `stopStep`/interrupt).
No model—including the arbiter—is a permission authority.


## Architecture and process ownership

```text
Klipspringer supervisor / collector
  ├── guardian process group → Blesbok → configured model provider
  ├── guardian process group → OpenCode V2 server
  │                            └── Klipspringer server plugin
  │                                 └── acknowledged events → collector
  ├── periodic API reconciliation / volatile SSE capture
  └── raw journal → local supervision / tool telemetry; @session via Blesbok
```

OpenCode and Blesbok each get a new owned process group. A small guardian watches
the supervisor's PID **and start ticks and boot ID**. It terminates its entire
process group if the supervisor disappears or the executable exits, including
remaining grandchildren. Normal shutdown interrupts the session, takes final API
snapshots, stops OpenCode while its plugin can still flush, then stops Blesbok,
drains stdout/stderr readers and closes the collector. TERM is followed by bounded
KILL escalation. Executable identities and exit codes are captured separately from
guardian identities and exit codes. Existing OpenCode servers and the attached
Sassaby daemon are never adopted or stopped.

The guardian also covers supervisor SIGKILL. It cannot contain arbitrary programs
that deliberately escape their process group/session, or survive kernel failure.
Use a cgroup/container when that stronger containment is required. Shutdown
records distinguish observed executable exit codes from termination requests.

OpenCode uses a private operational directory under the configured scratch root
`tmpdir-root` is the root under which the per-run operational directory (`working`,
including XDG dirs, OpenCode config/data/state/cache and database) is created
(default `/dev/shm`); `--tmpdir` supplies an existing private directory used as
`TMPDIR` and `{{scratchDirectory}}` and does not change `tmpdir-root`.
isolated XDG/config/cache locations, a private database and a restricted
environment.
Provider credentials are passed only to Blesbok; OpenCode gets the local gateway
token. Project configuration and external Claude configuration are disabled.
The generated configuration remains at `$OPENCODE_CONFIG_DIR/opencode.json`;
`OPENCODE_CONFIG_DIR` and `XDG_CONFIG_HOME` both name the private `config`
directory. OpenCode honors that explicit directory. Stateless generation resolves
models in a separate location rooted there. Before reporting readiness,
Klipspringer initializes that location through `/api/model`, waits for its
`plugin.ready` acknowledgement, and requires a catalog containing the selected
Blesbok model and no other providers. Failure times out initialization; no
inference is retried or sent during this check. The catalog is retained as
`opencode.base.models`.

Operational state can contain unredacted model/tool data, so it is not part of the
durable evidence archive. It is removed after normal shutdown. An unclean host or
supervisor failure can leave this directory until reboot/manual cleanup, or until
the next launch's stale-scratch sweep removes an hour-old directory whose owner is
gone; a disk-backed root is not tmpfs and can be swapped. Configure encrypted/no
swap where the threat model requires it. Klipspringer is not a sandbox for the
workspace itself.

## Instructions and effective model inputs

The required manifest is Blesbok's version-1 contract:

- `role` identifies a configured agent.
- `sources` declares unique lowercase source IDs, root paths relative to the
  manifest or absolute paths, and optional exact Git revision pins.
- `files` declares IDs, source-relative paths and SHA-256 of source bytes.
- `entrypoints`, `references` and `order` describe the complete directed reference
  closure and loading order. Every file must be reachable and ordered once.

**The manifest author must enumerate every referenced skill and guide, including
nested references.** Blesbok validates the declared closure, hashes, containment
and revision pins; it does not infer dependencies from natural-language prose.
A missing *declared* file or an invalid graph/hash refuses startup. Neither
project can establish that an undeclared prose reference was included.

Blesbok snapshots before opening its gateway. Klipspringer verifies the stored
hashes, copies that immutable redacted snapshot into its own run, records resolved
source roots, and loads the files in declared order into the selected agent's
system instructions. The manifest preserves source hashes, stored hashes,
redaction flags, Git HEAD and dirty state where Git is available. Without Git,
revision is absent; dirty=false alone is not proof of a clean repository.

Availability and actual use remain different evidence. The plugin captures
`session.context` (effective system parts, messages and tool definitions), prompt,
title, generation and compaction hooks, including changes on subsequent requests.
`model.http.request` captures the actual serialized outbound request; Blesbok
preserves actual provider payloads after its transformations. The collector also
snapshots OpenCode context and instruction entries. Hook records can precede a
later hook's modification; serialized HTTP/provider requests establish what was
actually sent. Raw instruction source edits during a run do not replace the
initial snapshot; use a new run for a new source bundle.

## Capture surfaces

| Source | Captured evidence |
| --- | --- |
| V2 session hooks | Prompts, context/system/tool definitions, auxiliary generation/title, compaction, retries and idle/background state |
| Model HTTP hooks | Session/kind/model identity, full request body, headers after redaction, response status and Blesbok request ID |
| Tool hooks and execute wrapper | Inputs, message/call IDs, progress, pre-truncation-wrapper result where available, completed/error status and errors |
| Shell hook | Command, cwd, shell, timeout and redacted environment |
| Permission hook and API/export | Evaluations that reach the hook, requests/decisions and persisted outcomes |
| API polling | All paginated sessions, complete exports, context, instruction entries, permissions, shell metadata and cursor-paged combined output |
| `/api/event` | Available live SSE frames, including streaming deltas, with explicit disconnect/gap records |
| Process pipes | OpenCode and Blesbok stdout/stderr, separately tagged, with observed timestamps |
| Blesbok | Full inbound/provider requests and responses, stream frames, attempts, usage, costs when supplied and provider/routing failures; and the gateway's own committed journal lines, delivered to this run's collector as `blesbok.event` records with each digest re-verified |
| Attachments | Explicit local file references, OpenCode shell full-output markers and base64 data attachments, subject to capture-root policy |

The gateway's journal arrives through its record sink, which Klipspringer
configures on a socket it binds before starting the gateway: the gateway's
first postings wait in the accept queue rather than being refused. Delivery is
the gateway's own non-fatal path — an unreachable collector is a logged sink
failure in the gateway, never a failed request, and a run with no collector is
exactly what it was. The launcher-only emergency switch `KLIP_DISABLE_RECORD_SINK`
(non-empty) suppresses the gateway's record-sink arguments and makes
`blesbok.event` delivery incomplete; it is distinct from the normal non-fatal
collector-unavailable behavior.

The collector preserves complete available files, not only transcript previews.
Files are captured immediately from tool result references; shell output API pages
use absolute byte cursors. Default capture roots are the selected workspace,
owned transient runtime and OpenCode's reported temporary-output directory.
Explicit outside/missing references produce `attachment.unavailable` records.
Remote URLs are recorded, not fetched; authenticated/expired remote attachments
may therefore remain unreconstructible. Symlink escapes are rejected and opened
file descriptors are checked against approved roots. These roots authorize reads;
keep them narrow. File references can point to files changed concurrently, so
hashes describe the captured bytes, not a filesystem snapshot transaction.

Every run supplies `--registry-leaf`, `--issue-ref` and `--step`. With
`--storage-root`, Klipspringer writes its own per-agent records locally and never
appends them to the Sassaby leaf:

- `<state-dir>/supervision.json` — the supervisor's process-table view of the
  agent process, written every 10 s and atomically replaced, plus a closing
  snapshot written after the instance tree has been stopped so the last value
  states the end rather than racing it. The shape is the former `@supervision`
  row (`v`, `ts`, `issue`, `run`, `host`, `step`, `instance`, `agent`, `pid`,
  `alive`, `rssBytes`, `cpuTicks`, `lastJournalSeq`, `lastJournalAgeMs`,
  `openFiles`).
- `<log-dir>/tools.jsonl` — one append-only JSON row per tool-call phase
  (`start | input | end`). A row projected from the journal cites `srcSeq` and
  the digest of the journaled payload; an in-flight `input` row cites neither,
  because it projects no journal row. In-flight rows are sampled every 10 s by
  the supervisor and take the growth of the open call from Blesbok's
  `state/liveness.json` — the event stream publishes nothing while an input is
  being generated. Input and output bodies are never copied: sizes, digests,
  status and the tool's own one-line description are all a row may carry.
  Open calls are surfaced with phase `start | input | run` and an age; a call
  whose arguments never finish is bounded by a 3-minute open limit, and a call
  executing in its tool is bounded by the tool execution budget
  (2h default, `KLIP_TOOL_EXEC_TIMEOUT` override). Past that budget the run
  stops naming the call instead of waiting forever.

`--state-dir` and `--log-dir` override the derived issue paths; when absent,
the defaults are `<storage-root>/<project>/<issue>/state` and
`<storage-root>/<project>/<issue>/logs/<run-id>/telemetry`. Klipspringer passes the
same flags to Blesbok. When no storage flag is supplied, the legacy behavior is
preserved for old runs and tests: the two records are appended to
`<leaf>/@tools` and `<leaf>/@supervision`. Give new launches the storage flags;
without them, the legacy leaf path remains available for old runs and tests.

The `@session` ready row records the absolute `readyFile` the launcher supplied,
so a supervisor that knows only the Sassaby mount can find the instance's control
handle through `_live/<key>` → leaf → `@session`. The leaf is an argument, never
derived here: a run that is not told where to write is refused, because an
instance serves one issue. The `@session` append remains Blesbok's, including its
`_live` claim. When `--step` is supplied, Klipspringer enables Blesbok's agent
log on that leaf and starts the gateway **closed**: no request is served until
the guardian reports the OpenCode process identity and Klipspringer declares it
(pid, start
ticks, boot id) with a control credential OpenCode does not hold. A leaf without
a step refuses the launch, because the step is part of the identity Blesbok
requires at initialization.

## Storage layout

Klipspringer and Blesbok keep separate runs identified by their own process IDs;
the `blesbok.run` event links them. Date and time come from one UTC instant;
`HHMMSSsffffffZ` avoids Sassaby's field-reference syntax.

```text
<state-root>/
  raw/<host>/<utc-date>/<utc-time>-<pid>-<role>/
    manifest.json
    .lock
    coordinator.json                     coordinator preparation only
    configuration.json                   sanitized accepted supervisor inputs
    instructions/manifest.json
    instructions/files/<source-id>/<original-path>
    journal/s000000000000.jsonl           append-only, 64 records / 4 MiB
    payload/s000000000000.bin             append-only, 4 MiB
  live/<host>/<pid>-<role>               optional owned local symlink

<storage-root>/<project>/<issue>/
  state/supervision.json                 Klipspringer's atomic snapshot
  state/liveness.json                    Blesbok's atomic snapshot
  logs/<run-id>/telemetry/tools.jsonl       Klipspringer tool telemetry
  logs/<run-id>/telemetry/control-events.jsonl  control audit
  logs/<run-id>/telemetry/...               Blesbok provider/summary telemetry
```

Klipspringer writes/reads only these storage paths; `plans/<run-id>/` and
`evidence/<run-id>/` belong to other adapter/consumer tools and are not created
by this module. `state/liveness.json` is supplied by Blesbok and consumed by the
tools writer.

New Go runs declare `rawFormatVersion: 3` and `registrySchemaVersion: 1` in their
manifest. The former `registryProjectionVersion` marker is no longer written;
legacy manifests that carry it remain readable. Raw events contain version, runId,
role, sequence, eventId, kind, timestamp, fingerprint and digest, with either
inline structured data or a raw payload reference. Structured data over 8 KiB
uses a payload reference. Each payload descriptor contains length, SHA-256 and
ordered ranges with file, offset, length and SHA-256. Read exact ranges and verify
both range and combined hashes; never concatenate entire shared payload files.
Empty payloads use no ranges. Numbers and arbitrary JSON object keys retain their
values. Redaction precedes encoding; serialized structured data is not passed
through opaque redaction again.

Sassaby no longer receives a capture-event projection. There is no `registry-v2/`
tree and no `projection-v1/` tree; the raw journal is authoritative and is never
copied into a registry row. Without `--storage-root`, the legacy `@tools` and
`@supervision` rows are still appended to the leaf; with it, both are local
files. The issue leaf still carries Blesbok's `@session` identity and `_live`
claim. Use sequence for ordering; persistence timestamps and source observations
remain distinct. Every non-stream raw record and its payload extents are fsynced
before the event is acknowledged. The running-stream kinds (`blesbok.event`,
`live.event`, `process.output`, `api.snapshot`) are written through the page
cache; only their directory entry is synced.

Replay validates the entire raw history, attachment ranges and snapshot lineage.
It refuses torn, changed, missing or redirected data. Reopen resumes the last
bounded segment instead of creating one file per event. Go opens only format-3
runs. Historical formats are left untouched; no migration, historical hash
reinterpretation or backward-compatible replay is included. Use the owning
retained runtime for an older run.

API snapshots use format-3 full checkpoints or hash-bound structural deltas.
Checkpoints contain path, sha256 and body; deltas contain path, baseSHA256, sha256
and operations. Paths are arrays of object keys or zero-based array indices.
Operations set a value, remove an object key, append an array suffix or shorten an
array. Root replacement and type changes are explicit. The decoder preserves
number tokens, rejects malformed Unicode and duplicate keys, and uses deterministic
compact JSON for hashing. At most 1,024 operations are admitted; large changes or
accumulated deltas use a new full checkpoint. Restore requires the exact preceding
snapshot. Missing predecessors, wrong hashes and stale snapshot writers refuse.

The optional live alias is a local symlink under `<state-root>/live/`; it is
verified on creation and removed only if its exact owned target still matches.
Crashed-run aliases may remain; verify host, PID, start ticks and boot ID before
cleanup. Blesbok keeps ownership of its own raw storage format; it no longer
publishes a per-run projection.

## Correlation and reconstruction

Join Klipspringer's `blesbok.run` with the gateway manifest's `run`. Session hooks
carry OpenCode `sessionID`; prompt/tool hooks also carry message IDs and tool-call
`id`. Each actual model HTTP request gets a unique `X-Klipspringer-Call-Id` and
session header. The response hook records Blesbok's `X-Modelrouter-Request-Id` as
`blesbokRequestID`. Join that to Blesbok `req_id` records and provider attempts.
Retries have separate HTTP call IDs. Do not equate a tool call with a model request;
use the session/message history for that relationship. Auxiliary requests include
`kind` (`primary`, `title`, `compaction`, `generate`) where OpenCode supplies it.

Stateless `/api/experimental/generate/text` succeeds through the configured
Blesbok provider after base-context initialization. It does not invoke session
HTTP hooks. Its inbound/provider/outbound payloads and status are recorded in
Blesbok under one `req_id`; no Klipspringer session identity is fabricated.

A missing upstream ID stays absent; the collector does not invent a correlation.
Usage/cost values are preserved as reported, not calculated prices or proof of a
provider's final invoice. Only provider-exposed reasoning content is captured.

## Recovery and visible failures

Plugin events use a stable UUID across retries and wait for an acknowledgement.
The raw record and any referenced payload are fsynced before acknowledgement.
Repeated IDs/content return the original sequence; ID reuse with different content
is rejected. The journal reconstructs deduplication and shell cursors on reopening.
An exclusive advisory lock prevents two collectors from writing one run or
validating a run while it remains open.

Raw journal write failures stop acceptance and cause supervisor failure/shutdown.
An event that cannot be redacted is not stored; the collector records a
deterministic `collector.gap` (`source: event-redaction`, `reason:
redaction-refused`, `recoverable: false`, `eventKind`) and acknowledges the hook
with 202 so one malformed event does not end the run. A
registry or mount failure no longer gates capture acknowledgement: the raw event
is durable, and Klipspringer writes no projection row. API polling failures and
live-event disconnections produce explicit gap records. Idle event streams stay
connected; only connection and response-header setup have a short timeout.
Shutdown interrupts the owned stream socket before joining the collector. Later
complete API snapshots can recover persisted state, but not every lost streaming
delta. A plugin cannot continue normally after its bounded acknowledgement retries
fail. A process killed between an external action and its result hook can leave an
unmatched tool call.

After the run stops, validate Klipspringer's raw journal read-only:

```sh
klipspringer verify --run-dir "$root/raw/<klipspringer-run>"
```

Klipspringer verify validates sequence, identity, configuration, attachment and
large-payload hashes and writes nothing. Corruption is an error; no automatic
tail truncation is done. Unpublished atomic-write temporary remnants are
unpublished files, not acknowledged events. Keep them for forensic inspection
after a crash. Keep raw data in backups. There is no automatic retention/deletion
policy.

`collect --run-dir ... --sassaby-root ... --opencode-url ... --port ...
--registry-leaf ... --step ...` reopens an
inactive run and reconciles a **surviving** server. Supply `KLIP_COLLECTOR_TOKEN`,
`KLIP_OPENCODE_PASSWORD`, redaction values and the original capture roots. It owns
no external processes. Stable IDs and cursors survive collector reopening.
The integrated supervisor normally stops its managed servers if it dies; this
command does not resurrect a dead OpenCode process or replay its tools. It is
useful for separately managed collection and recovery, not a promise of continuous
capture across a full supervisor crash. Credentials are deliberately not archived.

OpenCode 2.7.0 stateless generation is initialized through the base model catalog
before readiness. The integration suite verifies stateless generation, session
generation and compaction through Blesbok.

Use `--attribution-issue` with `--attribution-entry-point` to bind issue work;
`--attribution-work-path` (a caller-defined hierarchy such as
`fleet/train/car`) and `--attribution-run-id` preserve caller identifiers. They
are recorded at gateway launch and sent on model requests. The header names are
declared here, once: the gateway is launched with the same `-attribution-header`
mapping the plugin receives, so neither side carries a copy of a name the other
must match. The dispatcher must set `--state-root` to its approved agent-records root.

## Secret policy and reconstruction limits

“Raw” means captured evidence **after redaction**. Recognized credential fields,
authorization/cookie headers, private-key blocks, known provider/environment secret
values and common encoded spellings are removed before raw and local records are
written.
Additional secret values must be named with `--redact-env`; avoid credentials in
prompts. Source hashes refer to original bytes; stored hashes refer to redacted
bytes. Binary attachments are preserved after known-byte redaction; arbitrary
embedded/compressed/encrypted secrets cannot be classified reliably.

This is not a general secret-discovery system. Unknown credentials, unusual
encodings and secrets split across independent events can escape detection.
Raw and local records must remain private. Do not publish archives simply because
redaction ran. OpenCode's operational database and the tools' workspace files are
outside the sanitized evidence store; the former is isolated on tmpfs.

Known observation limits, verified or intentionally bounded:

- OpenCode's global event stream is volatile. It is supplementary evidence.
- In a fresh isolated probe, experimental session-log reads returned only
  `log.synced` on repeated reads and after restart, while persisted messages
  survived. Klipspringer does **not** depend on this endpoint for retention.
- Some streaming deltas/progress do not exist in OpenCode's durable event schema.
  Deltas seen live are retained; missed deltas cannot be recovered from that log.
- Shell API output combines stdout/stderr. Server process pipes are separated;
  shell-tool output is not mislabelled as separate streams.
- Tool hooks do not expose every filesystem operation inside an arbitrary shell
  command. Tool invocation evidence is not a syscall audit trail.
- Configured permission denials may bypass the permission-evaluation hook. Tool
  errors, session exports and permission API state provide complementary evidence;
  a missing evaluation record is not proof that access was allowed.
- Tools/plugins may perform stateless or private network/model operations outside
  session hooks. The adapter records supported session auxiliary calls; it cannot
  claim interception of arbitrary plugin networking. Provider isolation restricts
  standard configured OpenCode model paths, not arbitrary code.
- Files deleted before capture, remote attachments, a hard crash before durable
  capture, unknown process identities and unexposed reasoning remain gaps.
- No deterministic reproduction of a remote model's output is promised.

## Validation and development

```sh
make check
make test
make build
make test-install
SASSABY=/absolute/path/to/sassaby \
BLESBOK=/absolute/path/to/blesbok \
OPENCODE=/absolute/path/to/opencode \
make test-integration
```

`make check` runs formatting, vet, public-header checks, plugin checks and shell
syntax checks. `make test-install` exercises the installer contract. Repository
workflow and development setup are documented in [AGENTS.md](AGENTS.md),
[.agents/workflow.md](.agents/workflow.md) and
[.agents/repository.md](.agents/repository.md). Integration
uses the compiled Go CLI, real OpenCode 2.7.0 and
Blesbok, disposable Sassaby mounts, loopback mock providers and synthetic secrets.
It covers owned execution, capture/collect, auxiliary generation, compaction,
stateless correlation, permission denial, retained history and native restart.
FUSE tests require `/dev/fuse` and `fusermount3`. No paid model calls are made.
Go's temporary test directories are cleaned on success; retain test output and
hash-bound receipts externally when evidence is required.

See VALIDATION.md and the baseline-to-Go test map for measured results and limits.
The root module and the consuming review engine remain separate modules and
require separate checks. Never use a user's live mount for destructive outage/corruption tests.

## Status and versioning

`v0.x`, pre-release: the adapter and the raw journal work, and the contract they
implement is versioned (each run's manifest records `rawFormatVersion` and
`registrySchemaVersion`; the old `registryProjectionVersion` marker is read but no
longer written). No compatibility promise is published yet; a breaking change may
land in a minor release, and its commit message says so.

The importable packages are the ones outside `internal/`, and each documents every
exported identifier on pkg.go.dev:

- [journal](https://pkg.go.dev/github.com/ayode-institute/klipspringer/journal)
- [owned](https://pkg.go.dev/github.com/ayode-institute/klipspringer/owned)
- [rawjson](https://pkg.go.dev/github.com/ayode-institute/klipspringer/rawjson)
- [envpolicy](https://pkg.go.dev/github.com/ayode-institute/klipspringer/envpolicy)
- [plugin](https://pkg.go.dev/github.com/ayode-institute/klipspringer/plugin)

Everything under `internal/` is private and may change in any release. Report
problems against the current `main`; [SECURITY.md](SECURITY.md) states what is
supported and how to report a vulnerability privately.

## Capture for an externally owned runtime

`klipspringer capture` starts acknowledged collection before a trusted
launcher starts OpenCode. Supply `--state-root`, `--sassaby-root`, `--role`,
`--gateway-ready-file`, `--instruction-snapshot`, `--ready-file`,
`--opencode-ready-file`, `--parent-pid`, `--registry-leaf` and `--step`
and approved `--capture-root` paths. Add `--storage-root` to write supervision
and tool telemetry locally; `--state-dir` and `--log-dir` override the derived
directories. A trusted coordinator also supplies
`--runtime-directory` naming its private runtime root. `--reader-config` supplies
the reader policy and the exact original-file grants (at most 16,384);
`--capture-inputs` accepts a trusted JSON
list of exact canonical input files, allowing external patches and validation
artifacts without granting their parent directories. The coordinator generates
this list from its authorized native read targets. Capture initialization rejects
symlinks in an exact grant and verifies the opened regular file still has the
authorized pathname. Later versions of that file remain capturable; a replacement
symlink cannot authorize another path. The collector token and native password
arrive through `KLIP_COLLECTOR_TOKEN` and `KLIP_OPENCODE_PASSWORD`.

The leaf and step address the external agent's `@session` identity; the leaf's
ready row supplies the agent, instance and canonical issue. Capture and collect
refuse a launch without them. With `--storage-root`, the capture process writes
tool lifecycle and process-table telemetry to its local state/log directories;
without it, the legacy `@tools`/`@supervision` collections are still appended for
old runs. A `collect` restart resumes the open tool call rather than writing a
second start.

The collector verifies and copies the instance-owned instruction snapshot, publishes its
loopback endpoint, ordered instruction text and embedded `pluginURL` in the private
ready file, and
waits for the caller's runtime connection receipt (`url` and `pid`). The caller
validates the returned canonical plugin URL under its own capture-plugin directory,
loads that plugin, retains ownership of native process and permission
checks. The coordinator closes capture while the native event source remains
alive, then stops its owned native process. External capture never terminates it. Capture refuses a
missing, corrupt or differently scoped snapshot. Parent loss stops capture;
this mode does not own or terminate the caller's native process.

For owned runs, `--tmpdir` accepts an existing private directory owned by the
caller. The dispatcher uses it to preserve its socket-path length bound. Without
that option, scratch is created inside the supervisor's private temporary tree.

## License

[MIT](LICENSE). Source headers carry the ĀYŌDÈ notice and
`SPDX-License-Identifier: MIT`. See [CONTRIBUTING.md](CONTRIBUTING.md) and
[SECURITY.md](SECURITY.md). No runtime third-party code is vendored; dependency
installers distribute their own licenses. Preserve those notices when packaging.

## About ĀYŌDÈ

ĀYŌDÈ is a public benefit corporation dedicated to advancing youth through
opportunities in digital education. As part of that public mission, we develop our
internal tooling in the open and release it under the [MIT License](LICENSE), so
that what we build for our own programs can be inspected, reused and improved by
anyone.

This project is one of the components we have chosen to release; our educational
platform and client applications are proprietary. Learn more at
[ayode.institute](https://ayode.institute).
