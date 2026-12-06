# Idea: Hardening the Antigravity `tmux_session` Driver

## Definitions

See `docs/terms.md` and `problem.md` (`Key definitions and abbreviations`) for `backend`, `driver`, `profile`, `host agent`, `orchestrator`, `session`, `turn`, `settlement`, `watch`, `driver event`, `poisoned session`, and `backgrounded tool call`.

## Context and Problem

See `docs/specs/features/tmux-antigravity-hardening/problem.md` (`PRM.01`, `PRM.03`-`PRM.07`, including `PRB.01` and `PRB.02`).

## Goal

Eliminate runtime reliability, diagnostic, and teardown defects in Subfleet's Antigravity `tmux_session` driver so delegated sessions run with predictable CLI behavior, report accurate turn and tool outcomes, prevent retries on poisoned sessions, and clean up detached child processes on teardown.

## Affected Scenarios

- Launching an interactive Antigravity `tmux_session` without background CLI self-updates (`PRM.01`).
- Settling an Antigravity turn that fails with a database-only terminal error after emitting partial assistant text (`PRM.03`).
- Handling follow-up `send` requests and operator diagnostics after a poisoned session or `VALIDATION_REQUIRED` failure (`PRM.04`, `PRM.05`).
- Tracking and displaying tool-call completion and error status in `watch` and the operator HTTP API when one or more tool calls move to background tasks (`PRB.01`, `PRB.02`).
- Stopping, closing, or releasing a `tmux_session` whose CLI spawned descendant commands in separate PTYs or POSIX process groups (`PRM.07`).

## Scope and Non-Scope

**In scope:**
- Subfleet's `tmux_session` driver (`internal/driver/tmux`) and its `antigravity` profile (`internal/driver/tmux/antigravity`).
- Session settlement transitions and operator diagnostics (`watch`, operator HTTP API, logs) where poisoned-session status or actionable failure details are surfaced.
- Documentation updates recording the subscription-only authentication limitation, shared state directory limitation, and account-managed telemetry limitation for Antigravity in `tmux_session` mode.

**Out of scope:**
- Disabling Antigravity CLI telemetry per launch (`--disable-telemetry` / `--disable_telemetry` exist only in `agy acp`; interactive `agy 1.5.25` exposes no telemetry flag, environment variable, or `--settings` override and syncs telemetry from Antigravity account settings; `--disable-telemetry` belongs to the separate `ACP` mode track).
- `GEMINI_API_KEY` authentication (Subfleet supports subscription-based Antigravity authentication only; this limitation is documented explicitly in user/operator documentation).
- Isolating Antigravity's shared `~/.gemini/antigravity-cli` state directory across concurrent `tmux_session` processes (documented as a `tmux_session` limitation; multi-session isolation belongs to the separate `ACP` mode track).
- Suppressing the unverified-version warning for `agy 1.5.25` in `compatibility.go`.
- Non-`tmux` drivers (`pi`, `codex`) and a future ACP driver (`internal/driver/acp`).
- Async `mcp_config.json` warmup checks, `.gemini/skills` / `.agents/skills` workspace artifacts, `agy usage` quota reporting, and hypothetical `⚠` assistant-text notices in interactive transcripts.
- Antigravity CLI internal defects outside Subfleet's control.

## Requirements

### Functional Requirements

- [X] FRQ.01: Interactive Antigravity sessions launched by Subfleet run with Antigravity background self-updates disabled by default, while allowing an explicit operator environment override to take precedence.
  - Origin: `PRM.01`; `docs/artefacts/antigravity-acp-drivers-analysis.md` (Track 1: `AGY_CLI_DISABLE_AUTO_UPDATE=true`).
  - Goal: Prevent unmanaged mid-use CLI version drift after launch probing.
  - Feasibility: Confirmed. `internal/driver/tmux` controls the environment passed to `tmux new-session`, and `agy 1.5.25` checks `os.Getenv("AGY_CLI_DISABLE_AUTO_UPDATE") == "true"` in `updater.triggerUpdateShared`.

- [X] FRQ.03: When an Antigravity turn reaches idle after emitting partial assistant text and Antigravity's native conversation store contains a terminal error step newer than the last attributed turn step, Subfleet settles the turn as failed rather than completed and never returns the partial text as a completed answer.
  - Origin: `PRM.03`; `docs/artefacts/antigravity-acp-drivers-analysis.md` (Track 1: `shouldCheckTerminalDBError` / `step_type = 17`).
  - Goal: Prevent host agents from receiving truncated partial output as a completed result when a turn ended in a terminal error.
  - Feasibility: Confirmed. `internal/driver/tmux/antigravity/observation` already tracks the last attributed step index and calls `status.ReadTerminalError`, which reads `step_type = 17` terminal rows from `conversations/<id>.db`.

- [X] FRQ.04: When an Antigravity turn fails because the native conversation is a poisoned session (for example, a corrupted thought signature, a leaked placeholder model key, or a failed agent rebuild), Subfleet transitions the session to a non-resumable error state so subsequent follow-up requests to that session are rejected instead of retried.
  - Origin: `PRM.04`; `docs/artefacts/antigravity-acp-drivers-analysis.md` (Track 1: poisoned-session detection).
  - Goal: Prevent host agents from wasting follow-up turns continuing conversations that can never succeed.
  - Feasibility: Confirmed. `internal/usecase/session` already supports a non-resumable `Error` session status that rejects subsequent `send` calls.

- [X] FRQ.05: When an Antigravity turn fails due to an account verification requirement (`VALIDATION_REQUIRED`) or a poisoned session, Subfleet preserves and surfaces actionable operator diagnostics in session history, the operator HTTP API, `watch`, and daemon logs - including the verification URL whenever Antigravity provides one and an explicit indication when the session is poisoned and cannot be resumed - while keeping internal diagnostics out of MCP tool replies.
  - Origin: `PRM.05`; `docs/artefacts/antigravity-acp-drivers-analysis.md` (Track 1: `VALIDATION_REQUIRED` / `validation_url` and poisoned-session diagnostics).
  - Goal: Give operators direct recovery details without manual inspection of native Antigravity files, while preserving the agent-facing MCP contract (`docs/mcp-contract.md`).
  - Feasibility: Confirmed. Antigravity's error protobuf (`CortexErrorDetails`) and private `--log-file` are already accessible to `driver/tmux/antigravity`, and Subfleet's operator API, `watch`, and logs already surface failure details separately from MCP replies.

- [X] FRQ.06: When an Antigravity tool call transitions to a background task during a turn, Subfleet updates tool-call tracking so that subsequent completed tool calls transition out of the running state in session history, the operator HTTP API, and `watch`, and a backgrounded call does not remain permanently unfinished once its background task completes or the turn settles.
  - Origin: `PRB.01`; `docs/specs/issues/antigravity-background-tool-call-desync/problem.md` (`PRM.01` / `PRB.01`).
  - Goal: Keep tool execution progress accurate for operators monitoring turns with backgrounded tool calls.
  - Feasibility: Confirmed. `internal/driver/tmux/antigravity/observation` already consumes `transcript_full.jsonl` records (`PLANNER_RESPONSE`, `GENERIC`, and `SYSTEM_MESSAGE`) and emits `tool_call`/`tool_result` progress events consumed by `watch` and the operator HTTP API.

- [X] FRQ.07: After an Antigravity tool call transitions to a background task, Subfleet attributes each subsequent tool completion and tool error to the specific tool call that produced it so success status, failure status, and error text appear on the matching tool call in session history, the operator HTTP API, and `watch`.
  - Origin: `PRB.02`; `docs/specs/issues/antigravity-background-tool-call-desync/problem.md` (`PRM.01` / `PRB.02`).
  - Goal: Eliminate misattributed tool completions and false tool errors in operator history and `watch`.
  - Feasibility: Confirmed. `internal/driver/tmux/antigravity/observation` owns tool-call correlation between `PLANNER_RESPONSE` tool calls and subsequent transcript records.

- [X] FRQ.08: When a `tmux_session` is stopped, closed, or its retained runtime resource is released, Subfleet terminates descendant processes spawned by that session - including commands running in separate PTYs or POSIX process groups different from the `tmux` pane leader's PGID - whether the pane leader is still running or has already exited, without signaling unrelated host processes.
  - Origin: `PRM.07`; `docs/specs/issues/antigravity-background-tool-call-desync/problem.md` (`PRM.02`).
  - Goal: Prevent orphaned descendant commands from consuming host resources or holding locks after session teardown.
  - Feasibility: Confirmed. `internal/driver/tmux` owns session launch, `Close`, and `ReleaseResource` and can track and terminate session-owned descendants across process groups using OS-level grouping or ancestry verification.

### Non-Functional Requirements

No separate non-functional requirements beyond the functional requirements and existing Subfleet architectural invariants (`docs/arch.md`, `docs/mcp-contract.md`).

## Justification of Requirements

| What does not work now | Requirements that fix it |
|---|---|
| `PRM.01`: Launch environment omits background self-update suppression, allowing `agy` to self-update after version probing. | `FRQ.01` |
| `PRM.03`: `shouldCheckTerminalDBError` skips `status.ReadTerminalError` when `Answer != ""`, settling partial text as `completed` despite a newer terminal DB error step. | `FRQ.03` |
| `PRM.04`: Every `TurnSettled` failure leaves the session `idle` (resumable), so host agents continue calling `send` on poisoned sessions. | `FRQ.04` |
| `PRM.05`: Error decoding inspects only protobuf fields `1`, `2`, `9` without extracting verification URLs, classifying poisoned sessions, or checking `--log-file` on failure, leaving operators without actionable recovery details. | `FRQ.05` |
| `PRB.01`: `applyRecord` ignores `GENERIC` `RUNNING` and `SYSTEM_MESSAGE`, leaving backgrounded calls in `pending_calls` so subsequent tool rows stay permanently unfinished (`○`) in `watch` and history. | `FRQ.06` |
| `PRB.02`: Stale head entries in `pending_calls` shift subsequent `GENERIC` `DONE`/`ERROR` results onto earlier `tool_id` values, misattributing successes and errors. | `FRQ.07` |
| `PRM.07`: `releaseGroup` / `reapGroup` signal only the live pane leader's PGID and skip dead panes, leaving detached PTY/PGID descendants running as orphans after teardown. | `FRQ.08` |

Sufficiency: Each row has requirements.
Necessity: Each requirement stands in a row.

## Critical Scenarios

- SCN.01: Interactive Antigravity launch disables background self-updates by default
  - Requirements: `FRQ.01` (default launch behavior)
  - Level: external. The spawned Antigravity CLI process receives the launch environment disabling background self-updates.
  - Area: Subfleet daemon, `tmux_session` driver with `antigravity` profile, spawned Antigravity CLI process.
  - Flow: A host agent starts an Antigravity session whose backend configuration does not set an auto-update override -> Subfleet prepares and launches the interactive CLI inside `tmux` -> the spawned Antigravity CLI process receives the environment disabling background self-updates.

- SCN.02: Explicit operator auto-update override takes precedence over profile default
  - Requirements: `FRQ.01` (operator environment override)
  - Level: external. The spawned Antigravity CLI process receives the operator-configured value instead of the default.
  - Area: Subfleet daemon, `tmux_session` driver with `antigravity` profile, spawned Antigravity CLI process.
  - Flow: A host agent starts an Antigravity session whose backend configuration explicitly sets the auto-update environment variable -> Subfleet prepares and launches the interactive CLI inside `tmux` -> the spawned Antigravity CLI process receives the operator's configured value rather than the profile default.

- SCN.04: Turn with partial assistant text followed by a newer terminal conversation-store error settles as failed
  - Requirements: `FRQ.03`
  - Level: external. The host agent observes `outcome: failed` without the partial answer via MCP, and the operator sees the failure in session history, the operator HTTP API, and `watch`.
  - Area: Subfleet daemon, `tmux_session` driver with `antigravity` profile, Antigravity native transcript and conversation store, session storage, MCP API, operator HTTP API, `watch`.
  - Flow: During an active Antigravity turn, the CLI writes partial assistant text without tool calls to the native transcript, then writes a terminal error step newer than the last attributed turn step to the native conversation store and transitions to idle without a transcript error record -> Subfleet observes idle state and inspects the native conversation store -> Subfleet settles the turn as `failed`, records the failure for operators, and reports `outcome: failed` without returning the partial text to the host agent.

- SCN.05: Poisoned Antigravity session transitions to non-resumable error state with operator diagnostics
  - Requirements: `FRQ.04`, `FRQ.05` (poisoned-session variant)
  - Level: external. The host agent observes `outcome: failed` and rejected follow-up `send` calls via MCP, while the operator sees explicit poisoned-session diagnostics in session history, the operator HTTP API, `watch`, and daemon logs.
  - Area: Subfleet daemon, `tmux_session` driver with `antigravity` profile, Antigravity native error sources, session actor, SQLite storage, MCP API, operator HTTP API, `watch`, daemon logs.
  - Flow: An Antigravity turn fails with a poisoned-session error (such as a corrupted thought signature, a leaked placeholder model key, or a failed agent rebuild) -> Subfleet settles the turn as `failed`, transitions the session to a non-resumable error state, surfaces operator diagnostics explicitly indicating that the session is poisoned and cannot be resumed across session history, the operator HTTP API, `watch`, and daemon logs, and keeps internal diagnostics out of MCP replies -> when the host agent later calls `send` on that session, Subfleet rejects the follow-up request instead of retrying the poisoned conversation.

- SCN.06: Account verification failure exposes verification URL in operator diagnostics without leaking internals to MCP
  - Requirements: `FRQ.05` (`VALIDATION_REQUIRED` variant)
  - Level: external. The operator sees the failure and verification URL in session history, the operator HTTP API, `watch`, and daemon logs; the host agent receives a standard MCP failure reply without internal diagnostics.
  - Area: Subfleet daemon, `tmux_session` driver with `antigravity` profile, Antigravity native conversation store and startup log, session actor, SQLite storage, MCP API, operator HTTP API, `watch`, daemon logs.
  - Flow: An Antigravity turn fails because account verification is required (`VALIDATION_REQUIRED`) and Antigravity emits a verification URL -> Subfleet settles the turn as `failed` and preserves the verification URL in operator diagnostics -> the operator sees the failure and verification URL in session history, the operator HTTP API, `watch`, and daemon logs, while the host agent's MCP reply reports failure without internal diagnostics.

- SCN.07: Foreground tool calls after a backgrounded tool call settle with accurate statuses and error attribution
  - Requirements: `FRQ.06` (subsequent foreground calls), `FRQ.07`
  - Level: external. Visible to the operator in session history, the operator HTTP API, and `watch`.
  - Area: Subfleet daemon, `tmux_session` driver with `antigravity` profile, Antigravity native transcript, session storage, operator HTTP API, `watch`.
  - Flow: During an active Antigravity turn, a tool call transitions to a background task, and the model subsequently executes additional foreground tool calls where one succeeds and another fails with an error -> Subfleet observes the background transition and the subsequent tool results -> every subsequent completed tool call transitions out of the running state, the succeeded call is marked succeeded, and the error text is attributed to the failed call rather than shifted onto an earlier call in session history, the operator HTTP API, and `watch`.

- SCN.08: Backgrounded tool call leaves the running state when its background task completes or the turn settles
  - Requirements: `FRQ.06` (backgrounded call lifecycle)
  - Level: external. Visible to the operator in session history, the operator HTTP API, and `watch`.
  - Area: Subfleet daemon, `tmux_session` driver with `antigravity` profile, Antigravity native transcript, session storage, operator HTTP API, `watch`.
  - Flow: During an active Antigravity turn, a tool call transitions to a background task and later completes asynchronously (or the turn settles after the call moved to the background) -> Subfleet observes the background completion or turn settlement -> the backgrounded tool call no longer remains permanently unfinished in session history, the operator HTTP API, and `watch`.

- SCN.09: Stopping or closing a live `tmux_session` terminates detached child processes in separate PTYs or process groups
  - Requirements: `FRQ.08` (live pane leader)
  - Level: external. Observable in the host OS process table after teardown.
  - Area: Subfleet daemon, `tmux_session` driver, `tmux` server, host OS processes.
  - Flow: An active `tmux_session` spawns a descendant command in a separate PTY or POSIX process group (different from the pane leader's PGID) while an unrelated host process is also running -> the operator or orchestrator stops or closes the session (or releases its retained runtime resource) -> Subfleet terminates the pane leader and its detached descendant processes so no session-owned processes remain running, while leaving the unrelated host process unaffected.

- SCN.10: Closing or releasing a `tmux_session` after the pane leader has exited terminates surviving detached descendants
  - Requirements: `FRQ.08` (exited pane leader)
  - Level: external. Observable in the host OS process table after teardown.
  - Area: Subfleet daemon, `tmux_session` driver, `tmux` server, host OS processes.
  - Flow: A `tmux_session` spawns a descendant command in a separate PTY or POSIX process group, and the pane leader exits before teardown while the detached descendant continues running (alongside an unrelated host process) -> Subfleet closes the handle or releases the retained runtime resource -> Subfleet terminates the surviving session-owned descendant processes without signaling the unrelated host process.

## Open Questions

No open questions.

## Technical Supplement

No technical supplement entries at this stage.

## References

- `docs/specs/features/tmux-antigravity-hardening/problem.md`
- `docs/artefacts/antigravity-acp-drivers-analysis.md`
- `docs/specs/issues/antigravity-background-tool-call-desync/problem.md`
- `docs/terms.md`
- `docs/arch.md`
- `docs/mcp-contract.md`
- `docs/operation.md`
