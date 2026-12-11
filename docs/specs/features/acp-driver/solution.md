# Technical Solution: ACP Driver with Antigravity and Generic Profiles

## Problem Statement

See `docs/specs/features/acp-driver/problem.md` (`PRM.01`), `docs/specs/features/acp-driver/terms.md`, and `docs/specs/features/acp-driver/prd.md` (`FRQ.01`-`FRQ.05`, `NRQ.01`-`NRQ.02`, `SCN.01`-`SCN.07`).

Subfleet currently runs Antigravity (`agy`) exclusively through interactive `tmux` terminal emulation, which cannot guarantee stable, predictable session execution. The solution adds a structured stdio ACP driver (`type: acp`) alongside the existing `tmux` option (`type: tmux`), built as a reusable protocol core with a dedicated `antigravity` profile and a built-in `generic` profile for uncustomized standard ACP CLIs.

## Proposed Solution

### 1. Overview and Module Architecture (`FRQ.01`, `FRQ.05`)

Subfleet introduces a new `acp` driver kind alongside `pi_rpc`, `codex_app_server`, and `tmux_session`, and adopts a uniform two-level backend configuration model (`type` + `profile`) for multi-CLI drivers (`acp` and `tmux`). All shared protocol transport, framing, handshake, session lifecycle, cancellation, and standard update translation live in `internal/driver/acp`, while CLI-specific behavior lives in thin profile packages plugged into `internal/driver/acp` through a consumer-owned profile contract.

- **Domain, Glossary, and Configuration (`internal/domain/driver`, `internal/config`, `internal/app`, `docs/terms.md`)**:
  - `internal/domain/driver` defines the `acp` driver kind and the `generic` profile kind alongside the existing `antigravity` profile kind. `docs/terms.md` updates the `profile` definition from `tmux_session`-only to any multi-CLI driver.
  - `internal/config` resolves the authored `type` field (`pi`, `codex`, `tmux`, `acp`) to `driver.Kind` and passes `profile` (required for `tmux`, optional with default `generic` for `acp`, rejected on `pi` and `codex`) into the selected driver's configuration decoder. The previous flat `type: antigravity` shorthand is removed in the same change (no backwards compatibility is needed), and all documentation, examples, and tests move to `type: tmux` + `profile: antigravity`.
  - `internal/app` assembles the ACP profile registry (`generic` and `antigravity`), injects `<state_dir>/acp-logs` explicitly into the Antigravity ACP profile registration (and sweeps stale files in `<state_dir>/acp-logs` on daemon startup, because ACP has no cross-restart process adoption), and wires the ACP configuration decoder, availability checker, session driver, saved-launch reader, and `daemon.ManagedAgentManager` into the daemon.
- **Shared ACP Driver (`internal/driver/acp`)**:
  - Owns shared ACP configuration dispatch, `session.Driver` orchestration, managed-agent file lifecycle for profiles that support tool-restricted managed definitions, and the consumer-owned profile contract and registration model (profile packages depend on `internal/driver/acp`, never the reverse, and `internal/driver/acp` contains zero profile-kind switches).
  - Delegates profile-owned responsibilities through the profile contract: profile-specific backend and role YAML decoding (consuming profile fields before `CheckEmpty()` and returning opaque profile settings), `SavedSelections` extraction, availability probing and saved-binding resolution (abstracting SemVer compatibility routing vs unversioned executable probing), optional managed-definition rendering, optional per-launch diagnostic log file preparation and handle-close cleanup, launch arguments and default environment, client capabilities and session metadata, incoming permission handling, tool-call normalization, turn outcome classification, and idle update filtering.
  - Separates wire framing (LF-delimited JSON-RPC 2.0 over stdio with non-JSON stdout line tolerance), session acquisition/resumption, turn submission/steering/cancellation, incoming server request dispatch, and `session/update` normalization into focused per-operation subpackages, mirroring `internal/driver/codex` and `internal/driver/tmux`.
- **ACP Profiles (`internal/driver/acp/generic`, `internal/driver/acp/antigravity`)**:
  - `internal/driver/acp/generic` implements baseline standard ACP behavior with no CLI-specific flags, environment overrides, managed definition files, diagnostic log files, or vendor parsers.
  - `internal/driver/acp/antigravity` implements Antigravity's version-routing table (`common.Compatibility`), CLI launch defaults (`--dangerously-skip-permissions`, `--disable-telemetry`, `AGY_CLI_DISABLE_AUTO_UPDATE=true`) and extra-argument guards, managed `.md` agent definition rendering (when `tools` or `exclude_tools` are set), private `--log-file` creation and handle-close removal under `<state_dir>/acp-logs`, safe capability policy, non-approval question interception, Antigravity protocol-level error/poisoned-session classification, resume re-application, and tool-call normalization, organized into per-operation subpackages named after the operation rather than CLI version.
  - All Antigravity ACP-specific behavior stays strictly inside `internal/driver/acp/antigravity`; `acp/antigravity` does not read Antigravity's internal SQLite conversation databases and does not import `internal/driver/tmux/antigravity`.
- **Shared Cross-Driver Primitives (`internal/driver/common`)**:
  - **Process-tree teardown (`NRQ.01`)**: The OS-aware launch-marker process-tree teardown helper currently private to `internal/driver/tmux` is promoted into `internal/driver/common` (parameterized by excluded PIDs so `tmux` passes its server PID and stdio processes pass none) so `common.Process` and `internal/driver/tmux` share one implementation without duplicating OS scanning code.
  - **Bounded log-tail reader**: A small protocol-agnostic bounded offset log-tail reader is shared in `internal/driver/common` between `tmux/antigravity` and `acp/antigravity` instead of duplicating file-tailing I/O.

#### Architectural Comparisons and Choices

- **Custom lightweight JSON-RPC 2.0 ACP client over `encoding/json/v2` + `common.Process` vs external Go ACP SDK**:
  - *Chosen*: Lightweight ACP client in `internal/driver/acp` built directly on `encoding/json/v2` and `common.Process`, consistent with `internal/driver/codex` and `internal/driver/pi`.
  - *Reason*: Keeps zero new external dependencies, adheres to the project's `encoding/json/v2` requirement, directly supports non-JSON stdout tolerance, vendor `_meta` extensions, concurrent steering, and Subfleet's barrier-acknowledged `DriverEvent` loop.
  - *Rejected*: External Go ACP SDK. Adds a new dependency that does not align with `encoding/json/v2` or Subfleet's actor-channel model and would still require wrapping for vendor quirks.
- **Per-session standalone `agy acp` subprocess vs shared `agy acp --process-per-session` pool vs per-session `--app-data-dir`**:
  - *Chosen*: One standalone `agy acp` subprocess (`common.Process`) per active Subfleet session against the user's standard Antigravity installation, matching `pi_rpc`, `codex_app_server`, and current Orca (`main` `15d37d09`, which removed its ACP shared-server pool).
  - *Evidence*: Isolated live probe on local `agy 1.5.25` confirmed that two concurrent standalone `agy acp` processes sharing a pre-initialized Antigravity state directory completed in parallel (`end_turn`, independent session IDs) with zero `database is locked`, `corrupt_on_open`, or crash-recovery log entries, and `session/resume` restored without history replay. By contrast, per-session `--app-data-dir` failed authentication unless Subfleet copies and manages OAuth token files per session, and a shared `--process-per-session` front process cannot carry per-session `SUBFLEET_CALLER`, `SUBFLEET_SESSION_ID`, `SUBFLEET_DEPTH` environment variables or per-role `--agent` flags without an out-of-band side channel.
  - *Trade-off / accepted limitation*: Cold-starting two concurrent `agy acp` processes against a completely empty, never-initialized state directory can log a one-time `summary_store` schema-init lock race (which self-heals on open). Normal signed-in Antigravity installations already have an initialized directory, so this does not affect real operation.
- **Protocol-only ACP error classification + private log fallback vs reading Antigravity SQLite `conversations/<id>.db`**:
  - *Chosen*: Classify Antigravity ACP turn failures solely from ACP protocol signals (`stopReason`, JSON-RPC errors, and `⚠` assistant notices), reading the turn-private `--log-file` tail only to extract `validation_url` on `Verification Required` or recover poisoned-session details (following Orca and Cloudroom).
  - *Reason*: Keeps `internal/driver/acp/antigravity` completely free of reverse-engineered internal SQLite/protobuf storage dependencies (directly serving `PRM.01`), removes any need for `data_dir` configuration on ACP Antigravity backends, and avoids introducing a cross-driver vendor package.
  - *Trade-off / accepted limitation*: If `agy acp` ever terminates a turn with empty text, no `⚠` notice, no RPC error, and no log entry while writing a silent `step_type = 17` SQLite row (an edge case only T3 Code guards against), it settles as an empty completed turn. Keeping Antigravity's small frontmatter renderer, `validation_url` extractor, and poisoned-session string matchers local to `internal/driver/acp/antigravity` also accepts a minor risk of pattern drift across `tmux` and `acp` in exchange for zero cross-driver vendor packages and zero coupling between `acp` and `tmux`.

### 2. Configuration Decoding, Probing, and Saved Bindings (`FRQ.01`, `FRQ.02`, `FRQ.03`, `FRQ.04`)

- **Configuration decoding (`ONE READING` ownership)**:
  - `type: tmux` requires an explicit `profile` (currently `antigravity`).
  - `type: acp` defaults `profile` to `generic` when omitted and accepts `generic` or `antigravity`.
  - `type: pi` and `type: codex` reject any `profile` field during decoding.
  - `internal/driver/acp` validates shared backend settings (`bin` resolution against the profile's default executable, `extra_args` delegation, `env`) and delegates all profile-specific backend and role YAML keys to the selected profile before checking for unknown keys, storing opaque profile settings in the launch snapshot and delegating `SavedSelections` extraction to the profile.
  - Under `type: acp` + `profile: generic`: `bin` is required (no default binary name); `extra_args` are passed verbatim without CLI-specific restrictions; Antigravity-only fields (`agents_dir`, `use_agent`) are rejected as unknown keys; `tools` and `exclude_tools` on roles are rejected at decode time because baseline ACP provides no standard tool-allowlist mechanism; optional role `mode` is accepted as an opaque string forwarded to standard ACP mode controls.
  - Under `type: acp` + `profile: antigravity`: `bin` defaults to `agy`; `agents_dir` defaults to `~/.gemini/config/agents` (used when roles configure `tools` or `exclude_tools`); `data_dir` is not accepted because ACP does not read Antigravity SQLite databases; `extra_args` validation rejects transport-conflicting and TUI-only flags (such as `--stdio`, `--log-file`/`--cli_log_file`, `--resume`, `--mode`, `--settings`, `--worker`, `--process-per-session`, and `--agent` when a role already selects an agent); role `use_agent` is mutually exclusive with `instructions`, `instructions_file`, `tools`, and `exclude_tools`; optional role `mode` rejects Antigravity-unsupported ACP mode names (`yolo`, `auto_edit`) and accepts only ACP modes advertised by `agy 1.5.25` (`default`, `accept-edits`, `auto`, `plan`).
- **Availability probing and saved-binding resolution (`ONE READING` decision)**:
  - The ACP profile registration abstracts availability probing, launch handler binding, and saved-binding validation (`ValidateSaved` and resume `Launch`) behind profile-owned operations rather than embedding `common.Compatibility` directly in `internal/driver/acp`.
  - **Antigravity profile**: Delegates probing, launch binding, and saved-binding resolution to `common.Compatibility` against `agy --version` (with `AGY_CLI_DISABLE_AUTO_UPDATE=true` merged as profile default env unless overridden in `backend.Env`), enforcing minimum version `1.5.15` and marking `1.5.25` verified.
  - **Generic profile**: Probes executable resolution via `common.LookPath` using the backend's effective `PATH` without requiring strict SemVer `--version` output (third-party ACP CLIs and wrapper scripts vary widely in `--version` format), binds a fixed generic handler identifier with an empty installed version, and validates that fixed handler identifier during `ValidateSaved` across daemon restarts and on session resumption. Protocol compatibility is verified during the ACP `initialize` handshake (`protocolVersion: 1`).

### 3. Shared ACP Transport, Handshake, and Session Lifecycle (`FRQ.02`, `FRQ.03`, `NRQ.02`)

- **Serialized handle loop and `session.AgentHandle` contract (`ONE READING` decision)**:
  - Mirrors `internal/driver/codex` with one stdout frame scanner goroutine and one serialized protocol-owner goroutine per session handle, ensuring deterministic JSON-RPC correlation, strict `DriverEvent` ordering, and proper acknowledgment barriers. Non-JSON stdout lines (such as CLI startup banners) are tolerated and logged as diagnostics rather than breaking framing.
  - Because ACP's `session/prompt` returns its JSON-RPC response only when the entire turn completes while `usecase/session`'s command worker runs `AgentHandle.Submit` synchronously before any `Interrupt` or steering `Submit` can execute, `AgentHandle.Submit` does NOT block waiting for the `session/prompt` response:
    - When idle: `Submit` publishes `InputSent`, writes the `session/prompt` JSON-RPC request asynchronously (tracking its request ID as the active prompt), publishes `TurnAccepted` once dispatched, and returns immediately so the worker remains responsive to `Interrupt` and follow-up steering. If the peer returns a JSON-RPC error response for that in-flight request after `TurnAccepted` committed, the protocol loop settles the accepted turn as `Settlement.Failure`.
    - When a turn is already active on a peer/profile supporting concurrent steering (including Antigravity `1.5.0+`): `Submit` publishes `InputSent`, dispatches the concurrent `session/prompt` (tracking its request ID as the pending steer), publishes `SteeringQueued`, and returns immediately. On the next step boundary (`usage_update` or steer acknowledgment), the protocol loop publishes `SteeringDelivered` transferring turn ownership to the steered prompt. While steered, any early completion of the superseded pre-steer `session/prompt` request is retired without settling the turn, and the final completion of the active steered `session/prompt` emits the single `TurnSettled`; if the pre-steer request settles before steering was delivered, the protocol loop settles the prior turn so `usecase/session` settles the unconfirmed queued steer cleanly; if the steer RPC itself fails with an error before delivery, it emits `SubmissionRejected` (or `SteeringFailed` if delivery is uncertain) while the original prompt continues.
    - When a turn is already active on a peer/profile without concurrent steering (default on `generic` unless advertised): `Submit` rejects the overlapping submission cleanly via `SubmissionRejected` with an error wrapped in `session.RefusalError` so `usecase/session` keeps the active turn running without detaching the handle.
- **Handshake (`initialize`)**:
  - Sends `protocolVersion: 1`, Subfleet client identity, and headless client capabilities (`fs.readTextFile: false`, `fs.writeTextFile: false`, `terminal: false`) so all ACP CLIs use their native file-editing and shell execution tools.
  - Rejects peers returning an incompatible protocol version and retains negotiated `agentCapabilities` (including session capabilities and `_meta`) on the active handle.
- **Session open and resumption**:
  - New session calls `session/new` with the resolved physical working directory, an empty `mcpServers` list (Subfleet relies on local environment inheritance and `SUBFLEET_*` variables rather than injecting MCP URLs), and profile-provided session `_meta`. Immediately binds the returned `sessionId` via `BackendSessionBound`.
  - Resumption (`ConfirmResume`) prefers `session/resume` when advertised by the agent or preferred by the profile (confirmed on `agy 1.5.25` to skip history replay), falling back to `session/load` when `loadSession` is advertised. During `session/load`, replayed historical `session/update` notifications are suppressed so Subfleet does not duplicate persisted history. The resumed session ID is checked against the saved `BackendID`; if neither resume nor load is supported, resumption fails cleanly with a clear error.
- **Model, reasoning (`thinking`), and mode application**:
  - Resolves options from the session's advertised `configOptions` by standard category first (`category == "model"`, `category == "thought_level"`, `category == "mode"` - all verified on `agy 1.5.25`), falling back to standard option IDs (`model`, `thought_level`, `mode`), optional profile-provided vendor fallback IDs (`thinking_level` on `profile: antigravity` via `OptionFallbackProfile`), and legacy `session/set_model` / `session/set_mode` methods when `configOptions` are absent. Matching by category makes option selection resilient to ID drift across CLI versions.
  - On `profile: antigravity`, configured `thinking` (and `model` when set) are always re-applied after `session/resume` to prevent `agy` from falling back to its default reasoning level.
- **Standing instructions and tool restrictions delivery**:
  - **Generic profile**: Passes instructions via native session system-prompt support if advertised in capabilities; otherwise prepends `<system_instructions>` as a text block on the first prompt of a new session (omitted on resumed sessions).
  - **Antigravity profile** (verified by live isolated probe on `agy 1.5.25`, which confirmed both `_meta.antigravity.systemPrompt.append: true` and strict `tools` frontmatter enforcement via `agy acp --agent <name>`):
    - When `use_agent` is set: passes `--agent <name>` directly (no managed file written).
    - When `tools` or `exclude_tools` are set (with or without instructions): materializes an Antigravity `.md` managed agent definition (YAML frontmatter + instruction body) in `agents_dir` using a disjoint ACP filename prefix (`subfleet-acp-<role>-<hash>.md`) and passes `--agent <generated-name>`. Using a disjoint prefix ensures `tmux.Prune` (`subfleet-<role>-<hash>.md`) and `acp.Prune` (`subfleet-acp-<role>-<hash>.md`) never delete each other's files with zero changes to `usecase/daemon`, `usecase/session`, or `repository/session`.
    - When only `instructions` or `instructions_file` are set (without `tools`, `exclude_tools`, or `use_agent`): delivers instructions natively via `_meta.antigravity.systemPrompt.append` on `session/new` (persisted by `agy` across restarts, avoiding unnecessary managed files on disk), falling back to first-prompt delivery only if an Antigravity build omits the append capability.
- **Non-interactive permissions and incoming server requests (`FRQ.03`, `FRQ.04`)**:
  - Because Subfleet subagents run headlessly without an interactive terminal user:
    - **Antigravity profile**: Always launches `agy acp` with `--dangerously-skip-permissions` (matching `tmux` Antigravity) to bypass routine permission prompts. For any residual `session/request_permission` request that still arrives: first inspects `toolCallId` - any request starting with `interaction_` (Antigravity's non-approval user-question channel) is NEVER auto-approved (Subfleet replies `cancelled` and emits a `Diagnostic` progress entry recording the question context); ordinary tool permission requests select `allow_once` (avoiding `allow_always` options annotated with `agy.security.warning`).
    - **Generic profile**: Adds no CLI-specific permission flags (operators can supply any CLI flags via `extra_args`), and resolves incoming `session/request_permission` requests by selecting the first available `allow_once` (or `allow_always`) option, returning `cancelled` if no allow option is offered.
  - Unknown incoming server RPC methods receive a JSON-RPC method-not-found error so the peer never stalls waiting for a reply.
- **Streaming updates and cancellation (`FRQ.02`, `NRQ.02`)**:
  - Standard `session/update` entries map to `session.Progress` (`agent_message_chunk` -> `text`, `agent_thought_chunk` -> `thinking`, `tool_call` -> `tool_call`, terminal `tool_call_update` -> `tool_result`). On `profile: antigravity`, mixed-case tool keys (`CommandLine`/`command_line`/`commandLine`, `Cwd`/`WorkingDirectory`/`working_dir`, `combinedOutput`/`combined_output`, `exitCode`/`exit_code`) are normalized before constructing `Progress` records and computing `Subject`.
  - Unsolicited `session/update` frames and vendor child-session updates arriving while idle (after a turn has settled) are ignored safely without altering session state.
  - `Interrupt` sends `session/cancel` and waits up to a bounded cancellation deadline for `session/prompt` to settle with `cancelled` (`Settlement.Stopped`). Handshake, session open/resume, and cancellation are each bounded by explicit deadlines; if an ACP peer stalls past its deadline (for example, offline `session/load` or an ignored `session/cancel`), Subfleet terminates the subprocess and its process tree and settles/fails the operation with preserved original error diagnostics.

### 4. Antigravity Turn Settlement, Hidden Errors, and Poisoned Sessions (`FRQ.04`)

- On `profile: generic`, turn settlement follows standard ACP outcomes: JSON-RPC error -> `Failed`, `stopReason == "cancelled"` -> `Stopped`, `stopReason == "refusal"` -> `Failed`, normal completion -> `Completed` with accumulated assistant text.
- On `profile: antigravity`, turn settlement adds Antigravity's protocol-level outcome classifier on top of standard ACP outcomes (without reading Antigravity's internal SQLite databases):
  - At launch, Antigravity's profile creates a per-launch private log file under the injected `<state_dir>/acp-logs` directory (`0700` permissions), passes it via `--log-file`, and deletes it through the profile's handle-close cleanup hook (`generic` creates no log files; daemon startup sweeps stale files in `<state_dir>/acp-logs`).
  - Before dispatching `session/prompt`, records the turn-private `--log-file` byte offset.
  - Filters Antigravity's internal retry notice (`⚠ Model produced invalid output.`) so retries are never misclassified as failures.
  - On `end_turn` or `refusal`, checks accumulated assistant notice text against known Antigravity quota, verification, executor, and network `⚠` error prefixes; when `Verification Required` is reported (or poisoned-session details are truncated), reads the turn-private `--log-file` tail from the recorded offset to extract `validation_url` or full failure details.
  - Any detected upstream failure settles as `Settlement.Failure` with preserved original diagnostics (including `Verification URL` for `VALIDATION_REQUIRED`) and a `Diagnostic` progress entry.
  - Any poisoned-session failure (`INVALID_THINKING_SIGNATURE`, `Corrupted thought signature`, `MODEL_PLACEHOLDER_*`, `Failed to rebuild agent`, or post-rebuild `Session not found`) sets `Settlement.NonResumable = true`, transitioning the session to non-resumable error state so host agents start a fresh session instead of retrying.

### 5. Process-Tree Teardown (`NRQ.01`)

- The OS-aware launch-marker process-tree discovery and termination helper from `internal/driver/tmux` is promoted to `internal/driver/common` (parameterized by excluded PIDs) and exposed as an opt-in capability on `common.StartProcess`.
- Only drivers that opt in (enabled for `acp`; `pi_rpc` and `codex_app_server` remain unchanged per `prd.md` Non-Scope) inject a unique launch-marker environment variable on spawn.
- `common.Process` keeps a single owner for descendant teardown: `Close()` closes `stdin`, signals the leader's POSIX process group (`-pid`), and waits on `<-p.done`; after the leader exits, `reap()` performs the single bounded launch-marker descendant sweep (`SIGTERM`, bounded grace period, then `SIGKILL`, capped by an internal timeout so `<-p.done` cannot hang indefinitely), ensuring child MCP servers and detached shell commands spawned by ACP CLIs cannot survive session close, idle TTL expiration, or daemon shutdown.

### 6. Critical Scenario Coverage

- `SCN.01`: Covered by two-level `type` + `profile` parsing in `internal/config` and profile-owned YAML validation in `internal/driver/acp` and `internal/driver/tmux`.
- `SCN.02`: Covered by `internal/driver/acp` + `internal/driver/acp/antigravity` SemVer availability probing, `AGY_CLI_DISABLE_AUTO_UPDATE=true`, `--dangerously-skip-permissions`, stdio lifecycle without `tmux`, role instructions / managed tool restrictions, streaming/normalization, concurrent steering/cancel, and `session/resume` with model/thinking re-application.
- `SCN.03`: Covered by `internal/driver/acp/generic` executable-only probing and fixed-handler saved binding, verbatim args, advertised or first-prompt instruction fallback, non-interactive permission handling, and advertised resume/load.
- `SCN.04`: Covered by headless `clientCapabilities` (`fs.writeTextFile: false`, `terminal: false`) and Antigravity's `interaction_*` non-approval interception alongside `--dangerously-skip-permissions` + `allow_once` residual permission handling.
- `SCN.05`: Covered by Antigravity's retry-notice filtering, hidden `end_turn` error notice detection with private `--log-file` `validation_url` extraction, `NonResumable` poisoned-session marking, and idle unsolicited-update suppression.
- `SCN.06`: Covered by opt-in launch-marker process-tree teardown owned cleanly in `internal/driver/common.Process` (`reap()`).
- `SCN.07`: Covered by bounded deadlines on handshake, session open/resume, and cancellation with forced subprocess termination and preserved diagnostics.

## Overengineering and Overspecification Considerations

### Elements Added Beyond Minimal Change and Their Reasons

- **Shared `internal/driver/acp` + pluggable `Profile` contract (`generic` and `antigravity`)**: Required by `FRQ.03` and `FRQ.05` (two real profiles delivered now: `generic` and `antigravity`, with clean extensibility for future ACP CLIs).
- **Promotion of process-tree teardown from `internal/driver/tmux` to `internal/driver/common` (opt-in on `StartProcess`)**: Required by `NRQ.01` and Clean Architecture (two real consumers: `tmux` and `acp`, avoiding OS-specific `/proc` / `ps` duplication while leaving `pi_rpc` and `codex_app_server` untouched).
- **Managed `.md` agent definitions only for roles with `tools`/`exclude_tools` (disjoint ACP filename prefix)**: Required by `FRQ.04.2` after live probing confirmed `agy acp --agent` enforces `tools` frontmatter, while instruction-only roles use `_meta.antigravity.systemPrompt.append` without writing disk files.
- **Deliberately omitted**: Antigravity SQLite conversation database decoding in ACP mode (rejected to avoid coupling ACP to internal storage schemas and to avoid a cross-driver vendor package), shared `agy acp --process-per-session` daemon pool (proven unnecessary by live concurrency probe and removed by Orca itself), per-session `--app-data-dir` token copying (proven to break file-token auth without copying credentials), dedicated profiles for non-Antigravity ACP CLIs (out of scope), ACP session adoption across daemon restarts (out of scope), `/compact` slash-command orchestration (Subfleet has no compaction MCP operation), and client-side terminal/filesystem RPC handlers (Subfleet is a headless orchestrator, not an IDE).

### Details Deliberately Left to Implementation

- Exact internal Go type names, interface method signatures, struct field layouts, and helper function boundaries inside `internal/driver/acp` and `internal/driver/common`.
- Concrete default timeout durations for handshake, session open/resume, cancel waits, and bounded descendant sweep (chosen to match Subfleet's existing driver conventions such as `codex` RPC timeouts).
- Exact launch-marker environment variable name and private ACP log filename format under `<state_dir>/acp-logs`.
- Unit and integration test fixture structure and mockgen wiring.

## Open Questions

No open questions remain. Both `QST.01` (`agy acp --agent` tool enforcement) and `QST.02` (concurrent standalone `agy acp` process behavior) were resolved through isolated live probes on local `agy 1.5.25`.

## References

- `docs/specs/features/acp-driver/problem.md` - Approved problem statement (`PRM.01`).
- `docs/specs/features/acp-driver/terms.md` - Approved user-facing vs internal terminology.
- `docs/specs/features/acp-driver/prd.md` - Approved requirements (`FRQ.01`-`FRQ.05`, `NRQ.01`-`NRQ.02`) and critical scenarios (`SCN.01`-`SCN.07`).
- `docs/artefacts/antigravity-acp-drivers-analysis.md` - Cross-project ACP and Antigravity analysis (Cloudroom, T3 Code, Orca).
- `docs/arch.md` - Subfleet Clean Architecture and driver wiring conventions.
- `internal/driver/codex/` - Existing structured stdio JSON-RPC driver pattern in Subfleet.
- `internal/driver/tmux/` and `internal/driver/tmux/antigravity/` - Existing multi-CLI driver + profile pattern and process-tree teardown.
- `internal/driver/common/` - Shared process, version-routing (`Compatibility`), instruction, and tool primitives.
