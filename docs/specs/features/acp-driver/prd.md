# Idea: ACP Driver with Antigravity and Generic Profiles

## Definitions

See `docs/terms.md` for project-wide terms (`backend`, `driver`, `host agent`, `orchestrator`, `session`, `turn`, `settlement`, `managed agent`, `resumption`, `watch`) and `docs/specs/features/acp-driver/terms.md` for feature-specific terms (`ACP`, `backend type`, `profile`, `generic profile`, `poisoned session`) and the user-facing vs internal terminology mapping.

## Context and Problem

See `docs/specs/features/acp-driver/problem.md` (`PRM.01`).

## Goal

Enable stable, predictable Antigravity (`agy`) subagent sessions in Subfleet through an additional structured ACP driver (while keeping the existing `tmux` option available), built as a reusable standard-ACP driver with a dedicated `antigravity` profile and a built-in `generic` profile for uncustomized ACP-compatible CLIs.

## Affected Scenarios

- Operator configures an Antigravity ACP backend (`type: acp`, `profile: antigravity`), an uncustomized ACP-compatible CLI (`type: acp`, `profile: generic` or omitted), and an Antigravity `tmux` backend (`type: tmux`, `profile: antigravity`) in Subfleet YAML.
- Host agent starts, observes structured progress from, sends follow-ups or steers, interrupts, and resumes delegated sessions on an `acp` backend without requiring `tmux`.
- Operator inspects ACP session progress, tool calls, and failure/recovery diagnostics in `watch` and the operator HTTP API.
- Subfleet maintainer later adds a dedicated profile for another ACP-compatible CLI without duplicating ACP protocol handling.

## Scope and Non-Scope

- **In scope**:
  - Two-level backend configuration (`type` + `profile`) for multi-CLI backend types, introducing `type: acp` (`profile: antigravity` and default `profile: generic`) and unifying the existing `tmux` Antigravity backend under `type: tmux` + `profile: antigravity`.
  - Shared ACP stdio JSON-RPC driver implementing Subfleet's session lifecycle without `tmux`.
  - Built-in `generic` profile for standard ACP-compatible CLIs without dedicated customization.
  - Dedicated `antigravity` ACP profile handling Antigravity-specific launch, role delivery, capabilities/permissions, hidden error and poisoned-session classification, resume quirks, and tool payload normalization.
  - Clean process-group teardown and bounded handling of stalled/offline ACP subprocesses.
- **Out of scope**:
  - Removing or deprecating the existing `tmux` Antigravity mode.
  - Dedicated CLI-specific ACP profiles for CLIs other than Antigravity (such as OpenCode, Cursor, Kimi, Droid, Hermes, or Devin) in this delivery; they use the `generic` profile until dedicated profiles are added later.
  - Process adoption across daemon restarts for ACP sessions (ACP follows the standard stdio driver lifecycle: close on daemon shutdown or idle TTL, resume later via saved native session ID).
  - Changes to `pi_rpc` or `codex_app_server` drivers.

## Requirements

### Functional Requirements

- [X] FRQ.01: When loading or reloading configuration, Subfleet SHALL accept a two-level backend declaration where `type` selects the protocol family (`pi`, `codex`, `tmux`, `acp`) and `profile` selects the CLI-specific strategy for multi-CLI types: `type: acp` accepts `profile: antigravity` or defaults to `profile: generic` (explicit or omitted), while `type: tmux` accepts `profile: antigravity` so the existing `tmux` Antigravity option remains available alongside ACP. Subfleet SHALL reject unknown `type` or `profile` values and invalid `type`/`profile` combinations before startup or reload takes effect.
  - Origin: `PRM.01`; user-confirmed mandatory constraints (additional ACP driver alongside `tmux` Antigravity, two-level `type` + `profile` configuration with `generic` default for `acp`, no backwards-compatibility constraint).
  - Goal: Give operators a clear, uniform way to configure Antigravity over ACP, arbitrary ACP CLIs via `generic`, and Antigravity over `tmux`.
  - Feasibility: Confirmed. `internal/config/catalog.go` already resolves each backend into `(driver.Kind, driver.ProfileKind)` and dispatches validation to driver decoders.

- [X] FRQ.02: When running a session on any `type: acp` backend (under either `profile: antigravity` or `profile: generic`), Subfleet SHALL execute availability probing, connection initialization, session creation and resumption (binding the native session identifier on open), role selection application (model, reasoning/thinking level, and instructions where supported), prompt submission, concurrent steering or turn interruption, structured progress streaming (`text`, `thinking`, `tool_call`, `tool_result`, `diagnostic`), and terminal turn settlement (`completed`, `failed`, or `stopped`) directly over the CLI's stdio ACP interface without requiring `tmux` or terminal emulation.
  - Origin: `PRM.01`.
  - Goal: Eliminate `tmux` dependency, TUI readiness heuristics, keystroke delivery, presence-lock discovery, and transcript-file polling fragility for Antigravity and other ACP CLIs.
  - Feasibility: Confirmed. Local `agy 1.5.25` exposes `agy acp --stdio`, `internal/driver/common/process.go` manages stdio subprocesses, and `session.Driver` / `DriverEvent` already serve structured stdio drivers (`pi_rpc`, `codex_app_server`).

- [X] FRQ.03: When a backend uses `type: acp` with `profile: generic` (explicit or omitted), Subfleet SHALL run the configured executable and arguments using standard ACP behavior without CLI-specific flags, environment overrides, or vendor-specific parsers: opening and resuming sessions via advertised ACP session methods, applying configured model and reasoning options through standard ACP configuration or model controls, delivering role instructions through an advertised native mechanism or falling back to first-prompt delivery when no native system-prompt channel is advertised, and resolving standard ACP permission requests non-interactively without blocking a session indefinitely on terminal approval.
  - Origin: User-confirmed mandatory constraint (universal mode for connecting any standard ACP-compatible CLI without writing a dedicated customization).
  - Goal: Allow connecting arbitrary ACP-compatible CLIs out of the box.
  - Feasibility: Confirmed. Proven by Cloudroom (`GENERIC_ACP_DIALECT`) and T3 Code (`makeAcpAdapterV2`) over standard ACP methods.

- [X] FRQ.04: When a backend uses `type: acp` with `profile: antigravity`, Subfleet SHALL apply Antigravity-specific ACP handling so sessions run reliably without silent misinterpretation or unintended CLI drift:
  1. Suppress Antigravity background self-updates by default (unless explicitly overridden in backend `env`) and enforce Antigravity CLI version compatibility checks.
  2. Deliver configured role instructions reliably across session start and resumption (and tool restrictions if enforced by `agy acp`, subject to `QST.01`), and re-apply configured model/reasoning settings whenever Antigravity resets them on session resumption.
  3. Advertise only client capabilities safe for Antigravity (preserving Antigravity's native editing and avoiding unsupported client terminal execution), and never auto-approve non-approval user-question permission requests as tool approvals.
  4. Classify Antigravity turn outcomes accurately: upstream failures reported inside a normal turn completion (including quota exhaustion, account verification requirements with verification URL, executor or network errors, and poisoned sessions) SHALL settle as `failed` with preserved actionable diagnostics, poisoned sessions SHALL be marked non-resumable so host agents do not retry permanently broken conversations, and Antigravity internal retry notices SHALL NOT be misclassified as turn failures.
  5. Normalize Antigravity tool-call payloads into Subfleet's structured progress records and safely ignore unsolicited post-turn background updates arriving while the session is idle.
  - Origin: `PRM.01`; user-confirmed mandatory constraint (Antigravity as the first dedicated ACP profile); `docs/artefacts/antigravity-acp-drivers-analysis.md`.
  - Goal: Guarantee reliable, predictable Antigravity execution over ACP with accurate failure, recovery, and progress semantics.
  - Feasibility: Open (`QST.01`, `QST.02`). Core ACP behavior and Antigravity quirks are verified from Cloudroom, T3 Code, Orca, and local `agy 1.5.25` `--help`; exact `agy 1.5.25` enforcement of `--agent` tool allowlists (`QST.01`) and concurrent session contention behavior (`QST.02`) require a live isolated probe before finalizing the technical solution.

- [X] FRQ.05: The ACP driver SHALL isolate shared ACP protocol transport, framing, handshake, session lifecycle, cancellation, and standard update translation from CLI-specific profile logic behind an explicit profile boundary so that supporting a new ACP CLI with custom behavior requires only adding and registering a new profile without duplicating ACP protocol handling or changing session use cases.
  - Origin: User-confirmed mandatory constraint (shared ACP driver with separate per-agent customization and universal mode).
  - Goal: Keep Antigravity as one profile of a reusable ACP driver rather than a hardcoded Antigravity-only driver.
  - Feasibility: Confirmed. Matches Subfleet's existing `tmux` driver + profile architecture and Clean Architecture driver boundary.

### Non-Functional Requirements

- [X] NRQ.01: When an ACP session closes, terminates after an error or interrupt, expires on idle TTL, or shuts down with the daemon, Subfleet SHALL terminate the spawned ACP CLI and any child processes it started (such as child MCP servers or shell commands) so no orphaned processes remain running or holding conversation locks.
  - Origin: `PRM.01`.
  - Goal: Maintain host resource hygiene and prevent locked conversation databases across repeated sessions.
  - Feasibility: Confirmed. `internal/driver/common/process.go` spawns stdio processes in an independent POSIX process group and signals `-pid` on exit/close; detached descendant cleanup primitives also exist in the codebase.

- [X] NRQ.02: When an ACP subprocess stalls or fails to reply during handshake, session open/resume, or turn cancellation (for example, when upstream servers are unreachable), Subfleet SHALL bound the wait, terminate the stalled subprocess, and report the failure with preserved original diagnostics rather than hanging the session indefinitely.
  - Origin: `PRM.01`.
  - Goal: Keep session operations predictable and diagnosable even under network outages or unresponsive CLIs.
  - Feasibility: Confirmed. Subfleet's session actor and `common.Process` support context-bounded operations and process termination.

## Justification of Requirements

| What does not work now | Requirements that fix it |
|---|---|
| PRM.01: Antigravity is bound exclusively to interactive `tmux_session` (`internal/config/catalog.go`), requiring `tmux` and depending on fragile TUI readiness heuristics, keystrokes, presence locks, and internal transcript polling without a reliable structured alternative | FRQ.01 (`type: acp` + `profile: antigravity`, keeping `type: tmux` + `profile: antigravity`), FRQ.02 (structured stdio ACP lifecycle without `tmux`), FRQ.04 (Antigravity-specific launch, role, permission, error/poisoned-session classification, resume, and tool normalization), NRQ.01 (clean process-group teardown), NRQ.02 (bounded waits and diagnostics on stalled/offline peers) |
| User constraint: Subfleet needs a reusable ACP driver that supports both CLI-specific customizations (starting with Antigravity) and an out-of-the-box `generic` profile for arbitrary uncustomized ACP CLIs under a uniform two-level `type` + `profile` model | FRQ.01 (two-level `type` + `profile` with `generic` default), FRQ.03 (`generic` profile behavior for standard ACP CLIs), FRQ.05 (separation of shared ACP protocol core from profiles) |

Sufficiency: Each row has requirements that close it completely.
Necessity: Every requirement (`FRQ.01`-`FRQ.05`, `NRQ.01`-`NRQ.02`) and each of its variants appears in at least one row.

## Critical Scenarios

- SCN.01: Two-level backend configuration acceptance and rejection
  - Requirements: `FRQ.01` (`type: acp` with `profile: antigravity` and `profile: generic` or omitted; `type: tmux` with `profile: antigravity`; rejection of unknown or incompatible `type`/`profile` combinations)
  - Level: external
  - Area: Configuration loader, driver configuration decoders, daemon startup and reload
  - Flow: An operator loads or reloads a configuration declaring an Antigravity ACP backend, a generic ACP backend (both with omitted `profile` and explicit `profile: generic`), and a `tmux` Antigravity backend; Subfleet accepts all of them and exposes their configured roles. When the configuration contains an unknown `type`, an unknown `profile`, or a `profile` incompatible with its backend `type`, Subfleet rejects the configuration before startup or reload takes effect.

- SCN.02: End-to-end Antigravity ACP session lifecycle without `tmux`
  - Requirements: `FRQ.02`, `FRQ.04` (default auto-update suppression with env override and version check, role instructions and model/reasoning across start and resumption, tool-call payload normalization)
  - Level: external
  - Area: Availability probing, ACP driver (`antigravity` profile), session runtime, durable session history, MCP and operator APIs
  - Flow: On a host without `tmux`, an operator probes and runs a delegated session on an Antigravity ACP backend (`type: acp`, `profile: antigravity`). Subfleet verifies CLI version compatibility, suppresses background self-updates unless explicitly overridden, opens a native ACP session without terminal emulation, binds the native session identifier, applies configured role settings (instructions, model, reasoning), streams structured progress (`text`, `thinking`, normalized `tool_call` and `tool_result`), handles concurrent steering and turn interruption (`stopped`), settles normal turns (`completed`), and resumes the saved session after suspension while re-applying configured model and reasoning settings.

- SCN.03: Generic ACP profile session with an uncustomized standard ACP CLI
  - Requirements: `FRQ.02`, `FRQ.03` (standard ACP execution without CLI-specific flags or parsers, advertised or first-prompt instruction delivery, non-interactive permission handling)
  - Level: external
  - Area: ACP driver (`generic` profile), session runtime, MCP and operator APIs
  - Flow: An operator configures an arbitrary standard-compliant ACP CLI under `type: acp` without a dedicated profile (`profile` omitted or `generic`). A host agent starts a session with role instructions and model/reasoning selections; Subfleet launches the configured executable without CLI-specific flags or environment overrides, delivers role instructions through an advertised native mechanism or first-prompt fallback when no native channel exists, resolves standard permission requests non-interactively without hanging, streams structured progress, settles the turn, and resumes the saved session through advertised ACP session methods.

- SCN.04: Antigravity ACP safe capabilities and non-approval user questions
  - Requirements: `FRQ.04` (safe client capability advertisement, never auto-approving non-approval user-question permission requests)
  - Level: external
  - Area: ACP driver (`antigravity` profile), session runtime, operator diagnostics
  - Flow: During an Antigravity ACP session, Subfleet advertises only capabilities that preserve Antigravity's native editing behavior and avoid unsupported client terminal execution. When Antigravity sends a non-approval user-question request over the permission channel, Subfleet does not auto-approve it as a tool approval and handles it without silently confirming an unasked choice.

- SCN.05: Antigravity ACP hidden failures, poisoned sessions, retries, and idle background updates
  - Requirements: `FRQ.04` (hidden upstream failures with preserved diagnostics and verification URL, poisoned-session non-resumable marking, internal retry notices not misclassified, unsolicited post-turn updates ignored while idle)
  - Level: external
  - Area: ACP driver (`antigravity` profile), session actor, durable session history, MCP and operator APIs
  - Flow: When an Antigravity turn emits an internal retry notice and then completes normally, Subfleet settles it as `completed`. When an Antigravity turn reports an upstream failure inside a normal turn completion (such as quota exhaustion, account verification with verification URL, or an executor/network error), Subfleet settles the turn as `failed` with preserved actionable diagnostics. When the failure indicates a poisoned session, Subfleet settles as `failed` and marks the session non-resumable so subsequent follow-ups do not retry the broken conversation. When unsolicited background updates arrive after turn settlement while the session is idle, Subfleet ignores them without corrupting session state or starting a phantom turn.

- SCN.06: Clean process-group teardown on ACP session exit and daemon shutdown
  - Requirements: `NRQ.01`
  - Level: external
  - Area: ACP driver subprocess lifecycle, OS process groups and child processes, daemon shutdown
  - Flow: An active ACP session spawns child processes (such as child MCP servers or shell commands). When the session closes after normal completion, error, interruption, idle TTL expiration, or daemon shutdown, Subfleet terminates both the ACP CLI and its child processes so no orphaned processes remain running or holding conversation locks.

- SCN.07: Bounded recovery on stalled or offline ACP subprocesses
  - Requirements: `NRQ.02`
  - Level: external
  - Area: ACP driver transport and lifecycle, session actor, operator diagnostics
  - Flow: An ACP subprocess becomes unresponsive during handshake, session open/resume, or turn cancellation (for example, while upstream servers are unreachable). Subfleet bounds the wait, terminates the stalled subprocess, and settles or fails the operation with preserved original error diagnostics instead of blocking the session indefinitely.

- FRQ.05: no scenario. Separation between the shared ACP protocol core and CLI-specific profiles is a structural architecture boundary verified by code structure and profile registration rather than an external runtime flow.

## Open Questions

### QST.01: Does `agy acp --agent <name>` enforce managed agent `tools`/`exclude_tools` allowlists on local `agy 1.5.25`?
- Purpose: Determine whether the `antigravity` ACP profile can support `tools` and `exclude_tools` via managed agent files (as in `tmux` mode), or whether `agy acp` ignores `tools` frontmatter (requiring instructions via `_meta.antigravity.systemPrompt.append` and rejecting or documenting `tools`/`exclude_tools`).
- Impact: HIGH.
- Expected answer: Verified runtime result from a live isolated probe on `agy 1.5.25` testing prompt adherence and tool restrictions under `agy acp --agent`.
- What has been done: Confirmed `--agent` is listed in `agy 1.5.25` `agy acp --help` and forwarded by Orca; static inspection cannot prove runtime `tools` frontmatter enforcement.

### QST.02: How do concurrent `agy acp` sessions behave on local `agy 1.5.25` with Subfleet's per-session `SUBFLEET_*` environment variables?
- Purpose: Determine whether concurrent standalone `agy acp` processes contend on shared `~/.gemini/antigravity-cli` crash recovery (as Orca documented on earlier releases), and whether `--gemini-dir` / `--app-data-dir` isolation preserves authentication cleanly, so we can decide the concurrency model for Antigravity ACP before writing the technical solution.
- Impact: HIGH.
- Expected answer: Verified runtime verdict from a live isolated concurrency probe on `agy 1.5.25` comparing standalone `agy acp`, isolated `--gemini-dir`, and `--process-per-session`.
- What has been done: Confirmed `--process-per-session`, `--gemini-dir`, and `--app-data-dir` in `agy 1.5.25` `agy acp --help`; reviewed Orca's shared server pool, T3 Code's `--gemini-dir` isolation, and Subfleet's `common.AgentEnv`.

## Technical Supplement

No technical supplement entries at this stage.

## References

- `docs/specs/features/acp-driver/problem.md`
- `docs/specs/features/acp-driver/terms.md`
- `docs/artefacts/antigravity-acp-drivers-analysis.md`
- `docs/terms.md`
- `docs/arch.md`
