# Technical Solution: Hardening the Antigravity `tmux_session` Driver

## Problem Statement

See `docs/specs/features/tmux-antigravity-hardening/problem.md` (`PRM.01`, `PRM.03`-`PRM.07`, including `PRB.01` and `PRB.02`) and `docs/specs/features/tmux-antigravity-hardening/prd.md` (`FRQ.01`, `FRQ.03`-`FRQ.08`, and `SCN.01`-`SCN.02`, `SCN.04`-`SCN.10`).

Subfleet's Antigravity `tmux_session` driver and its session-settlement path currently exhibit six verified runtime, diagnostic, and teardown defects:
- Interactive `agy` launches do not suppress background CLI self-updates by default (`PRM.01` / `FRQ.01`).
- Idle settlement skips native SQLite terminal error checks whenever partial assistant text was emitted earlier in the turn (`PRM.03` / `FRQ.03`).
- Poisoned native conversations settle into a resumable `idle` state with generic `turn_failed`, letting host agents retry broken sessions (`PRM.04` / `FRQ.04`).
- Operator diagnostics omit key `CortexErrorDetails` fields, never inspect the session's private `--log-file` on turn failure, and do not log settled turn failures with their cause in daemon logs (`PRM.05` / `FRQ.05`).
- Backgrounded tool calls remain stuck in a flat FIFO `pending_calls` slice, desynchronizing all subsequent `tool_result` pairings and leaving completed rows stuck as running (`PRM.06` / `FRQ.06`, `FRQ.07`).
- Session teardown signals only a live pane leader's PGID and skips dead panes, leaving detached PTY/PGID child processes running as orphans (`PRM.07` / `FRQ.08`).

All changes must preserve Clean Architecture boundaries (`docs/arch.md`, `AGENTS.md`), keep backend-specific behavior inside the Antigravity profile rather than `internal/usecase/session` or generic `internal/driver/tmux`, keep MCP tool replies free of internal diagnostics (`docs/mcp-contract.md`), and support both Linux and macOS hosts.

## Proposed Solution

The solution hardens `internal/driver/tmux`, `internal/driver/tmux/antigravity`, and `internal/usecase/session` through six targeted, domain-neutral changes plus user documentation updates in `docs/operation.md`. Each area maps directly to approved requirements and critical scenarios without altering the MCP contract, adding new external dependencies, or migrating SQLite/OpenAPI schemas.

### 1. Profile Default Launch Environment (`FRQ.01`, `SCN.01`, `SCN.02`)

**General approach:** Declare static default environment variables on `tmux.ProfileRegistration` (populated by the Antigravity profile with `AGY_CLI_DISABLE_AUTO_UPDATE=true`) and merge them beneath operator-authored `backend.Env` before freezing the launch snapshot and probing the executable.

**Current system facts:** `internal/driver/tmux/launch.go` builds `launchSnapshot.Env` from `backend.Env` and fallback host `PATH` only, before calling `common.ProbeExecutable` to resolve the version-routed `tmux.Profile`. `internal/driver/tmux/service.go` similarly passes `backend.Env` when probing in `CheckAvailability`. Binary inspection of `agy 1.5.25` (`updater.triggerUpdateShared`) confirms it checks `os.Getenv("AGY_CLI_DISABLE_AUTO_UPDATE") == "true"` (exact lowercase `"true"`).

**Design and data flow:**
- **Ownership:** `internal/driver/tmux` owns environment merging and snapshot persistence; `internal/driver/tmux/antigravity` owns the Antigravity-specific default (`AGY_CLI_DISABLE_AUTO_UPDATE=true`). Generic `tmux` code never hardcodes Antigravity environment names.
- **Precedence (`ONE READING`):** For both `PrepareLaunch` (frozen into `launchSnapshot.Env`, inherited unchanged by `Launch` and `PrepareResume`) and `CheckAvailability` version probing, environment entries merge in strict precedence order:
  1. Profile registration default environment variables.
  2. Operator-configured `backend.Env` entries (any explicitly configured key, including an empty string value, overrides the profile default).
  3. Inherited host `PATH` only when neither profile defaults nor `backend.Env` defines `PATH`.
  4. Runtime `SUBFLEET_*` metadata added at `tmux new-session` spawn time.
- **Immutability:** Freezing the merged environment in `launchSnapshot.Env` preserves existing resume semantics (`PrepareResume` continues to use the saved snapshot without re-reading YAML). Existing persisted sessions created prior to this change retain their saved `launchSnapshot.Env`.

**Options compared:**
- *Chosen - static defaults on `tmux.ProfileRegistration`:* `ProfileRegistration` already holds all pre-probe static profile defaults (`DefaultBin`, `DefaultDataDir`, `DefaultAgentsDir`). Because `captureLaunch` builds `snapshot.Env` before `ProbeExecutable` selects a version-routed `Profile`, `ProfileRegistration` is the only placement available to both availability probing and launch preparation without duplicating defaults.
- *Rejected - adding a method to version-routed `tmux.Profile`:* Unavailable before version probing finishes, leaving `CheckAvailability` and initial `ProbeExecutable` unprotected from background self-updates.
- *Rejected - hardcoding `AGY_CLI_DISABLE_AUTO_UPDATE` in `internal/driver/tmux`:* Violates Clean Architecture by leaking Antigravity-specific behavior into the generic `tmux` driver.

**Scenario verification:** `SCN.01` observes `AGY_CLI_DISABLE_AUTO_UPDATE=true` in the spawned CLI process when unset in backend config; `SCN.02` observes the operator's configured value taking precedence.

### 2. Unconditional Terminal Conversation-Store Error Check on Drained Idle (`FRQ.03`, `SCN.04`)

**General approach:** Remove the empty-answer gate from `shouldCheckTerminalDBError` in `internal/driver/tmux/antigravity/observation` so every drained idle settlement inspects `conversations/<id>.db` for a terminal `step_type = 17` error newer than the turn's last attributed step, overriding any partial assistant text.

**Current system facts:** In `internal/driver/tmux/antigravity/observation/transcript_sqlite.go`, `shouldCheckTerminalDBError` returns `false` whenever `checkpoint.Answer != ""`, causing `checkpoint.settle` to return partial assistant text as `completed` even when a newer terminal error row exists in `conversations/<id>.db`. `Acknowledge` and `applyRecord` already maintain `checkpoint.LastStep` as the highest attributed native step index for the active turn, and `status.ReadTerminalError` queries only the latest row strictly greater than `afterStep` (`idx > ? AND step_type = 17 AND status = 3`).

**Design and data flow:**
- **Check condition (`ONE READING`):** On drained idle (`!Killed`, native summary idle, transcript fully drained at EOF with no new terminal record on the same poll), check `status.ReadTerminalError` whenever `LastStep` is known and the turn is eligible to settle naturally (`!Interrupted || TerminalBeforeInterrupt`), regardless of whether `Answer` is non-empty.
- **Override behavior:** When a newer terminal error (`idx > *LastStep`) is present in `conversations/<id>.db`, `applyTerminalError` records the failure diagnostic, clears any partial `Answer` so it cannot settle as `completed`, advances `LastStep` to the error step index, and appends a `Diagnostic` progress entry. Subsequent settlement produces a `failed` outcome with no response text.
- **Prior-turn isolation:** Requiring `idx > *LastStep` ensures terminal error rows from earlier turns in the same conversation are never misattributed to the current turn, because `Acknowledge` advances `LastStep` to the current turn's `USER_INPUT` step index.

**Options compared:**
- Only one clean method exists: `conversations/<id>.db` is already opened read-only without mutating WAL files by `status.ReadTerminalError`, and removing the `Answer != ""` guard adds one single-row indexed SQLite query once per completed turn (sub-millisecond local read).

**Trade-off and accepted race:** Normal completed turns incur one additional read-only single-row SQLite lookup at settlement time; the latency is negligible compared to the 250 ms polling interval and eliminates false `completed` outcomes on partial text. In the rare timing race where an explicit `stop` interrupts a turn after partial text was written (`TerminalBeforeInterrupt = true`) and immediately before Antigravity writes a DB-only `step_type = 17` error, existing `applyTerminalError` clears `TerminalBeforeInterrupt` so the turn settles as `stopped` rather than `failed`; this race is accepted without extra state machinery.

**Scenario verification:** `SCN.04` settles as `outcome: failed` without returning partial text over MCP, while recording the failure in session history, the operator HTTP API, and `watch`.

### 3. Poisoned-Session Non-Resumable Settlement (`FRQ.04`, `SCN.05`)

**General approach:** Add a domain-neutral non-resumable classification to the turn-settlement contract between drivers and `internal/usecase/session` so that when a profile classifies a failed turn as having permanently invalidated the native conversation, the session actor transitions the session to `error`, detaches and releases its handle, and rejects all subsequent `send` requests.

**Current system facts:** In `internal/usecase/session/transitions.go`, every `TurnSettled` failure sets `View.Status = state.Idle` with failure code `turn_failed` and keeps the live handle attached. In `internal/usecase/session/runtime.go`, `canSubmit` permits follow-up `send` whenever `a.handle != nil` and rejects continuation with `mcp.SessionNotResumable` (`"This session cannot continue."`) once the session is in `state.Error` with no live handle. Both `release.go` (`retainedReleaseUpdate`) and `recovery.go` (`recoveryStatus`) already preserve `state.Error` across handle release and daemon restart.

**Design and data flow:**
- **Cross-layer contract (`ONE READING`):** Extend the driver settlement result (`tmux.Result` and `usecase/session.Settlement`) with a domain-neutral indication that the turn failure left the conversation non-resumable (defaulting to resumable for existing drivers such as `pi` and `codex`).
- **Actor transition on non-resumable settlement:** When `actor.settle` receives a non-resumable failure:
  1. It commits `TurnFinished` with `Status = error`, `Outcome = failed`, and machine-readable failure code `session_corrupted` (distinct from transient `turn_failed`). If a steering-capable driver settles with `Status = error` while a queued follow-up exists, `finishQueued` / `queuedFailure` preserves `Status = error` rather than downgrading it to `suspended`.
  2. It detaches the handle (`a.detach()`), which fences the handle epoch, clears the `watch` attach hint, cancels handle observation, and schedules asynchronous `Close` of the terminal pane while keeping committed `Status = error`.
  3. `actor.canSubmit` also explicitly rejects follow-up `send` whenever `View.Status == error`, preventing any race between settlement and handle detachment.
- **Resumable vs non-resumable boundary (`ONE READING`):** Only poisoned-session failures set the non-resumable flag and transition to `Status = error`. Account verification failures (`VALIDATION_REQUIRED`) and transient API/quota errors remain resumable (`Status = idle`, `Outcome = failed`, `Failure.Code = "turn_failed"`) so the session can continue once the operator completes verification or retries.
- **External behavior across interfaces:**
  - **MCP (`docs/mcp-contract.md`):** `wait` returns `{"session_id": "...", "outcome": "failed"}` with no error text; `status` reports `status: "error", outcome: "failed"`; subsequent `send` returns tool error `{"error": "This session cannot continue."}` (`SessionNotResumable`), with zero internal diagnostics leaked.
  - **Operator HTTP API and `watch`:** Session summary shows `status: "error"`, `outcome: "failed"`, and `failure.code: "session_corrupted"` with the preserved operator diagnostic message.
  - **Daemon restart recovery:** Because `status = error` is persisted atomically in SQLite, `recoveryStatus` keeps the session `error` after a daemon restart.

**Options compared:**
- *Chosen - domain-neutral non-resumable flag on `Settlement` / `tmux.Result`:* Keeps Antigravity-specific error patterns strictly inside `internal/driver/tmux/antigravity` while letting `internal/usecase/session` own lifecycle state transitions cleanly for any driver.
- *Rejected - matching Antigravity error strings inside `internal/usecase/session`:* Violates Clean Architecture and `AGENTS.md` Architecture Principle 4 by coupling the use case to Antigravity protocol strings.
- *Rejected - emitting `ObservationLost` or `ProcessExit` for poisoned sessions:* Misrepresents a settled native backend failure as an observation or process fault, corrupting session history event kinds.

### 4. Rich Error Decoding, Log Correlation, and Operator Diagnostics (`FRQ.04`, `FRQ.05`, `SCN.05`, `SCN.06`)

**General approach:** Expand Antigravity error decoding to inspect all relevant `CortexErrorDetails` protobuf fields and the active turn's private `--log-file` tail on failure, classify poisoned-session and `VALIDATION_REQUIRED` failures in the Antigravity profile, surface actionable details through existing `Failure` and `Diagnostic` channels without altering the Operator OpenAPI/SQLite schemas, and log failed turn settlements in daemon logs.

**Current system facts:**
- Primary-source descriptor inspection of `agy 1.5.25` confirmed `CortexStepErrorMessage` (step payload field `24`) contains `error` (`CortexErrorDetails`, field `3`), `should_show_model` (field `4`), and `should_show_user` (field `5`). Inside `CortexErrorDetails`, the real protobuf fields are: `1` `user_error_message`, `2` `short_error`, `3` `full_error`, `4` `is_benign`, `5` `details`, `6` `error_id`, `7` `error_code`, `8` `structured_error_parts` (nested `StructuredErrorPart` with `1` `text` and `4` `url`), `9` `model_error_message`, `10` `rpc_error_details`, `11` `sherlog_link`, and `12` `user_error_number`.
- `internal/driver/tmux/antigravity/status/conversation_error.go` currently decodes only fields `1`, `2`, and `9` (dropping `3` `full_error`, `5` `details`, `8` `structured_error_parts`, and `10` `rpc_error_details`).
- `internal/driver/tmux` already owns a private per-launch `--log-file` path (`h.log`, persisted in `retainedRuntime.LogPath`), but passes it only to `profile.Ready` at startup and never to observation.
- `internal/usecase/session/transitions.go` (`actor.settle`) logs settled turns with `slog.InfoContext` showing only `session_id` and `outcome`, omitting the failure code and error text from daemon logs.

**Design and data flow:**
- **Complete `CortexErrorDetails` decoding (`internal/driver/tmux/antigravity/status`):**
  - Decode fields `1` (`user_error_message`), `2` (`short_error`), `3` (`full_error`), `5` (`details`), `8` (`structured_error_parts` -> `text` and `url`), `9` (`model_error_message`), and `10` (`rpc_error_details`).
  - Select the most informative primary error text while preserving compatibility with concise errors (preferring non-empty `full_error`, then `short_error`, then `model_error_message`, then `user_error_message`, plus any non-redundant text from `structured_error_parts`).
  - Extract verification URLs from `structured_error_parts` (`url` field), JSON `validation_url` keys inside `details` or `rpc_error_details`, or URL text embedded in the decoded error strings.
  - **Separate DB-only lookup vs JSONL error enrichment (`ONE READING`):** Keep the latest-row check (`idx > *LastStep` on the newest step row) for detecting DB-only errors (`FRQ.03`) so an older error step never overrides a newer successful step. For enriching an already-observed JSONL `ERROR_MESSAGE` recorded at dedicated `ErrorStep` (stored separately from `LastStep` so later records such as `SYSTEM_MESSAGE` do not overwrite it), add an inclusive error-step lookup filtering by `idx >= ErrorStep`, `step_type = 17`, and `status = 3` (taking the newest matching row) so richer `CortexErrorDetails` fields omitted from the terse JSONL record are captured even if a non-error step follows step `E`.
- **Single failure-finalization stage with turn-scoped `--log-file` inspection (`internal/driver/tmux` + `internal/driver/tmux/antigravity/observation`):**
  - Pass the handle's private launch log path into profile observation (`Begin` and `Restore`, via a profile-neutral observation context argument on `tmux.Profile`).
  - At turn `Begin`, record the current byte size of the private launch log in the observation checkpoint (ignoring absent files safely).
  - During incremental transcript scanning (`applyRecord`), keep immediate `Diagnostic` emission only for non-terminal retry notices (`API error (attempt ...)`). For terminal JSONL `ERROR_MESSAGE` records, record the raw error text and `ErrorStep` in the checkpoint without emitting `Diagnostic` prematurely.
  - Run one unified failure-finalization stage inside `Observer` before returning a failed `tmux.Result` on both `drainedIdle` and `Killed` paths:
    1. Merge any richer `CortexErrorDetails` from `conversations/<id>.db` (`idx >= ErrorStep` for JSONL errors, or `idx > *LastStep` for DB-only errors).
    2. Whenever the merged error payload has not yet provided both a verification URL and a poisoned-session classification, perform one bounded read of bytes written to the private launch log since the turn's baseline offset to inspect for both `VALIDATION_REQUIRED` / `validation_url` and poisoned-session patterns. Reading strictly from the turn baseline prevents stale entries from earlier turns from bleeding into later failures.
    3. Classify the failure as a **poisoned session** (setting the non-resumable settlement flag) when any inspected error source matches `INVALID_THINKING_SIGNATURE`, `Corrupted thought signature`, `MODEL_PLACEHOLDER_`, or `Failed to rebuild agent`, or as **account verification required** when any inspected source contains `VALIDATION_REQUIRED` or an extracted `validation_url`.
    4. **Enriched operator message (`ONE READING`):** Preserve the complete original error text verbatim, appending a clear verification URL line (`Verification URL: <url>`) when an extracted URL is not already present in the message, and appending an explicit non-resumable notice when the session is poisoned (instructing the operator to start a new session).
    5. Attach the single enriched `Diagnostic` entry to `tmux.Result`'s settlement-only progress (see Section 5) alongside `Result.Failure` so `handle.sample` commits one enriched `Diagnostic` atomically with `TurnFinished` only after `paneReady` confirms settlement (preventing premature or duplicate `Diagnostic` rows across `session_events`, `GET /api/v1/sessions`, `GET /api/v1/sessions/{id}/events`, and `watch`, whose existing `detailRows` wraps multiline text and preserves URLs cleanly).
- **Daemon logging (`internal/usecase/session/transitions.go`):**
  - When `actor.settle` commits a failed turn, emit a structured `slog.WarnContext` log containing `session_id`, `code` (`session_corrupted` or `turn_failed`), `status`, and `error` (the complete preserved failure message, including any verification URL or poisoned-session notice). Keep the existing `slog.InfoContext` settlement log for completed/stopped turns.
- **MCP isolation:** `internal/controller/mcp` already excludes `Failure` details from `wait`, `status`, and `SessionNotResumable` replies (`docs/mcp-contract.md`); no internal error text, code, or verification URL is ever returned over MCP.

**Options compared:**
- *Chosen - enrich existing `Failure` (`code`, `message`), `Diagnostic` events, and `slog.WarnContext` without adding OpenAPI/SQLite schema fields:* Every required operator surface (`session_events`, `GET /api/v1/sessions`, `GET /api/v1/sessions/{id}/events`, `watch`, and daemon logs) already transports and renders `Failure.Code`, `Failure.Message`, `Session.Status`, and `Diagnostic` text end-to-end. Avoids adding Antigravity-specific fields (`validation_url`, `poisoned`) to the global domain model, SQLite JSON schema, TypeSpec OpenAPI contract, and generated code.
- *Rejected - adding dedicated `validation_url` / `poisoned` / `related_diagnostics` fields to `domain/session.FailureError`, SQLite, and `api/operator/main.tsp`:* Adds cross-layer schema churn and leaks Antigravity-specific concepts into the generic operator contract when no requirement demands separate machine-parsed URL fields.

**Scenario verification:** `SCN.05` transitions poisoned sessions to `status: error`, sets `failure.code: session_corrupted`, surfaces explicit non-resumable guidance across all four operator channels, keeps MCP replies clean, and rejects subsequent `send`; `SCN.06` surfaces `VALIDATION_REQUIRED` and its verification URL across all four operator channels while keeping MCP replies free of internal diagnostics.

### 5. Step-Indexed Tool-Call Tracking and Background Task Lifecycle (`FRQ.06`, `FRQ.07`, `SCN.07`, `SCN.08`)

**General approach:** Replace the flat FIFO `pending_calls` slice in `internal/driver/tmux/antigravity/observation` with step-indexed pending foreground tool-call tracking paired with a checkpointed background-task map keyed by Antigravity `task_id`, resolving background completions via `SYSTEM_MESSAGE` / `manage_task` records and closing any still-open backgrounded calls upon turn settlement.

**Current system facts:**
- `internal/driver/tmux/antigravity/observation/checkpoint.go` appends synthetic `tool_id` values (`<byte_offset>:<index>`) to a flat FIFO slice `Calls` on `PLANNER_RESPONSE` and pops `Calls[0]` only on `GENERIC` (`source == "MODEL"`) with `status == "DONE"` or `"ERROR"`. `GENERIC` `RUNNING` and `SYSTEM_MESSAGE` records are ignored.
- Primary-source inspection of `agy 1.5.25`'s embedded transcript logic and live incident `sf-35` verified exact native transcript behavior:
  1. A `PLANNER_RESPONSE` at `step_index = P` emitting `tool_calls[0..N-1]` pairs each call `i` to the `GENERIC` record at `step_index = P + 1 + i` (even when an invalid tool call logs out of order ahead of valid siblings).
  2. When a tool call moves to the background, Antigravity writes `GENERIC` (`source: "MODEL"`, `status: "RUNNING"`) at `step_index = P + 1 + i` with content containing `background task with task id: <task_id>` (e.g., `<conv_id>/task-37`) and never writes a second `GENERIC` `DONE` record for that step.
  3. Background task completion arrives later as `SYSTEM_MESSAGE` (`source: "SYSTEM"`) carrying a message envelope (`[Message] ... sender=<task_id> ... content=Task id "<task_id>" ...`), or a bulk stop notice (`sender=system`, `[Notice] All your (?:subagents and )?background tasks have been stopped`), or a completed `manage_task` `GENERIC` call with `Action == "kill"` targeting `TaskId`.
  4. `CortexStepStatus` defines additional non-running terminal/aborted statuses (`CANCELED`, `HALTED`, `INTERRUPTED`, `INVALID`, `CLEARED`).

**Design and data flow:**
- **Checkpoint data structures (`internal/driver/tmux/antigravity/observation`):**
  - Replace the single flat `pending_calls` slice with two durable checkpoint collections (persisted in `sessions.observation_json` so tracking survives daemon restarts via `Restore`):
    1. **Pending foreground calls:** records each emitted call's synthetic `tool_id`, tool name, optional kill target metadata (for `manage_task` `Action == "kill"`), and its expected native `step_index` (`planner_step_index + 1 + i`, when `PLANNER_RESPONSE` carries `step_index`).
    2. **Active background tasks:** maps each background `task_id` (or step-based fallback key if a `RUNNING` record omits a `task_id`) to its corresponding synthetic `tool_id`.
- **Pairing `GENERIC` records (`FRQ.07`):**
  - When a `GENERIC` (`source == "MODEL"`) record arrives:
    - If `record.StepIndex` is present, look up the pending foreground call whose expected step index equals `*record.StepIndex`.
    - Only if `record.StepIndex` is absent (for compatibility with minimal synthetic transcripts), fall back to the oldest pending foreground call without a step index.
    - Remove the matched call from the pending foreground collection so it can never shift later calls.
  - Handle the matched `GENERIC` status:
    - `DONE`: emit `ToolResult` with `Failed = false` for the matched `tool_id`. If the matched call was `manage_task` with `Action == "kill"` and a `TaskId`, also resolve and remove the matching entry (by exact `task_id` or `/<TaskId>` suffix) from active background tasks by emitting its closing `ToolResult`.
    - `ERROR`, `INVALID`, `CANCELED`, `HALTED`, `INTERRUPTED`, `CLEARED`: emit `ToolResult` with `Failed = true` and `Text` from `record.Error` (falling back to the status name if `Error` is empty) for the matched `tool_id`.
    - `RUNNING`: extract `task_id` from `record.Content` (`background task with task id: (\S+)`) and move the matched `tool_id` into active background tasks without emitting `ToolResult` yet (keeping the call accurately shown as running `○` while the background task is genuinely in flight, while unblocking all subsequent foreground calls).
- **Resolving `SYSTEM_MESSAGE` records (`FRQ.06`):**
  - When a `SYSTEM_MESSAGE` (`source == "SYSTEM"`) record arrives, unwrap any leading `<SYSTEM_MESSAGE>` wrapper and parse the `[Message] ... sender=<sender> ... content=<body...>` envelope:
    - If `sender` matches an entry in active background tasks and the message body reports that `Task id "<sender>"` finished, failed, timed out, or was stopped, remove that entry from active background tasks and emit `ToolResult` for its `tool_id` (marking `Failed = true` if the notice reports an error/non-zero exit or failure, and `Failed = false` otherwise, with concise status text on failure).
    - If `sender == "system"` and the body matches the bulk tasks-stopped notice, close all remaining active background tasks by emitting `ToolResult` for each and clearing the map.
- **Closing remaining backgrounded calls on confirmed turn settlement (`FRQ.06`, `SCN.08`):**
  - Keep incremental observation progress (`Observation.Progress`) separate from settlement-closing progress by adding a settlement-only progress list on `tmux.Result` (used both for closing remaining open backgrounded calls and for the finalized failure `Diagnostic` in Section 4).
  - When `checkpoint.settle` builds a candidate `tmux.Result` (whether `completed`, `failed`, or `stopped`), compute closing `ToolResult` entries for any still-open entries in active background tasks (with `Failed = false` and a concise note that the call remained in background when the turn settled) into `Result`'s settlement-only progress list **without** mutating `Observation.Progress` or clearing the checkpoint's background-task map prematurely. Foreground calls that never received a `GENERIC` record are not synthesized as succeeded.
  - **Interrupted turn progress with active background tasks (`ONE READING`):** Treat non-empty active background tasks recorded in the checkpoint as turn progress in `checkpoint.settle`, so an interrupted turn with open backgrounded calls settles through `checkpoint.settle` and carries its closing `ToolResult` entries even if `conversation_summaries.db` has not yet incremented `step_count`.
  - In `internal/driver/tmux/observation.go` (`handle.sample`), append `Result`'s settlement-only progress to `event.ProgressBatch` **only** when `settled` remains `true` after `handle.paneReady` confirms terminal readiness. If `paneReady` vetoes settlement on an idle poll, `CheckpointSaved` commits only real incremental progress and retains the intact background-task map so any late `SYSTEM_MESSAGE` arriving before the editor redraws is still attributed accurately. Once settlement is confirmed, `handle.sample` commits `event.ProgressBatch` atomically with `TurnFinished` (`commitObservation`) and clears `h.active`.

**Options compared:**
- *Chosen - step-index correlation plus background-task map in `checkpoint` (counting active background tasks as interrupted progress):* Matches `agy 1.5.25`'s own correlation invariant (`step_index - planner_step_index - 1`), handles both backgrounded calls and out-of-order parallel tool calls without SQLite polling overhead, preserves real `SYSTEM_MESSAGE` completion/failure attribution, closes open backgrounded calls reliably on interrupted turns, and survives daemon restart.
- *Rejected - determining interrupted turn progress solely from `conversation_summaries.db` (`step_count` / busy transitions):* An explicit interruption arriving after `GENERIC` `RUNNING` is logged to `transcript_full.jsonl` but before `conversation_summaries.db` increments `step_count` would make `checkpoint.settle` return empty and fall through to `interruptActive`'s generic empty `Stopped` settlement, leaving backgrounded tool rows permanently stuck in the running (`○`) state.
- *Rejected - popping FIFO `Calls[0]` and immediately emitting a synthetic `ToolResult` on `GENERIC` `RUNNING`:* Still misattributes out-of-order parallel tool calls (which `agy` explicitly emits for invalid siblings), and marks genuinely running background tasks as done before they finish, discarding their real completion/failure status.
- *Rejected - reading tool steps from `conversations/<id>.db` on each poll:* Unnecessary SQLite contention against live `agy` when `transcript_full.jsonl` already provides `step_index`, `status`, `content`, and `SYSTEM_MESSAGE`.

**Trade-off:** Background task failure detection from `SYSTEM_MESSAGE` relies on Antigravity's text envelope (`Command exited with code N` where `N != 0` or failure phrasing) because `SYSTEM_MESSAGE` records themselves carry `status: "DONE"` even when the underlying command exited non-zero. Unrecognized completion text defaults safely to `Failed = false` while preserving the completion transition out of running (`○`).

**Scenario verification:** `SCN.07` attributes every subsequent foreground `DONE` and `ERROR` record to its exact `tool_id` in `session_events`, the operator HTTP API, and `watch`; `SCN.08` transitions backgrounded tool calls out of `○` either when their `SYSTEM_MESSAGE` arrives or when the turn settles.

### 6. Detached Descendant Process Teardown (`FRQ.08`, `SCN.09`, `SCN.10`)

**General approach:** Tag every `tmux` launch with a unique per-launch inherited environment marker reusing the already-persisted random launch target (`t.name`), and update `internal/driver/tmux` teardown (`Close` and `ReleaseResource`) to discover and terminate all session-owned descendants across separate PTYs and POSIX process groups via both live ancestry walking and per-launch environment-marker scanning on Linux and macOS.

**Current system facts:**
- `internal/driver/tmux/terminal.go` generates a cryptographic 130-bit random target name (`sf-<26 base32 chars>`) per launch, persists it in `retainedRuntime.Target` before calling `tmux new-session`, and passes `-e` environment assignments to `tmux new-session`.
- `internal/driver/tmux/pane.go` records only the live pane leader's PGID (`t.group = p.pid`), and `releaseGroup` / `reapGroup` in `terminal.go` signal only `-group` while `!p.dead`, returning `nil` immediately when `p.dead == true` or when the pane is missing.
- Live incident `sf-35` demonstrated `agy` (PGID `2549462`) -> `bash` (new PTY, PGID `2552315`) -> `timeout` (PGID `2552462`) -> child (PID `2552464`, state `T`), unreachable via `-2549462`.
- When the pane leader exits before teardown (`SCN.10`), detached descendants are reparented to PID 1 (`init` / `systemd --user` / `launchd`), severing the `PPID` chain from the pane leader.

**Design and data flow:**
- **Launch-time tagging (`internal/driver/tmux/terminal.go`):**
  - Pass an additional per-launch environment entry (`SUBFLEET_TMUX_LAUNCH=<t.name>`) via `tmux new-session -e` alongside existing `SUBFLEET_*` variables.
  - Because `t.name` is already unique per launch (a resumed session creates a new launch target) and already persisted and validated in `retainedRuntime.Target`, no changes to `retainedRuntime` JSON or SQLite storage are needed.
- **Dual-signal ownership discovery (`internal/driver/tmux`):**
  - Encapsulate OS-specific process-table and environment inspection behind small build-tagged files in `internal/driver/tmux` (matching `internal/repository/projectdir`'s existing `linux` / `darwin` split):
    - **Linux (`//go:build linux`):** Read same-UID process metadata (`PID`, `PPID`, `PGID`) and NUL-delimited exact environment entries directly from `/proc/<pid>/stat` (or `/proc/<pid>/status`) and `/proc/<pid>/environ`, tolerating vanished processes (`ENOENT` / `ESRCH`) during scanning. No external binaries required.
    - **macOS (`//go:build darwin`):** Enumerate same-UID process metadata and environments in one call via `/bin/ps -ax -u <uid> -eww -o pid=,ppid=,pgid=,command=` (matching Subfleet's existing macOS utility pattern in `internal/driver/tmux/antigravity/discovery/presence_lock.go` with zero `go.mod` changes) and match the exact whitespace-delimited token `SUBFLEET_TMUX_LAUNCH=<t.name>`. Cross-compilation with `GOOS=darwin` plus parser unit tests is sufficient verification from Linux hosts.
  - Retain the validated `tmux` server PID (`#{pid}`) on `paneIdentity` during `parsePaneIdentity` so teardown can exclude it reliably.
  - **Preserving unverified-reservation guard (`ONE READING`):** In `terminal.close`, keep the existing creation-identity check (`t.owned.id == ""`) first so reservation-only records without verified pane creation continue returning an error immediately without scanning or signaling any process (preserving the unverified-reservation invariant tested by `tests/cases/recovery/reservation_only.jsonc`). Only after `t.owned.id != ""` is verified (and `t.name` matches `savedTarget`) does teardown build the owned process set strictly for processes belonging to the current UID (`os.Getuid()`), explicitly excluding Subfleet's own PID/ancestors and the `tmux` server PID:
    1. **Live ancestry walk (when `readPane` confirms the owned pane is live, `!p.dead`):** Start from verified live `p.pid` and add all transitive descendants by `PPID`. This catches even descendants that explicitly cleared their environment (`env -i`).
    2. **Per-launch environment-marker scan (always run after `t.owned.id != ""` is verified, whether the pane is live, dead `p.dead == true`, already gone `missingTarget`, or replaced `errOwnedPaneChanged`):** Find every same-UID process carrying the exact `SUBFLEET_TMUX_LAUNCH=<t.name>` marker, then add all transitive descendants of those matched processes by `PPID`.
- **Safe termination sequence (`ONE READING`):**
  - Never signal a POSIX process group (`-pgid`) blindly if that PGID could belong to an unrelated process (such as Subfleet's own PGID or the `tmux` server's PGID). Signal `-pgid` only for PGIDs whose group leader is in the owned set (or where every inspected process in that PGID is in the owned set), and signal all remaining owned PIDs individually.
  - Terminate in phases:
    1. Send `SIGCONT` followed by `SIGTERM` to owned PGIDs and owned PIDs (`SIGCONT` wakes job-control stopped `T` processes so they can handle `SIGTERM` instead of ignoring it).
    2. Wait up to the grace window (`groupGrace`), polling until all discovered targets report `ESRCH`.
    3. Re-scan once for any surviving or newly forked owned processes; for any remaining owned PGIDs/PIDs, send `SIGKILL` and wait for `ESRCH` (bounded by `closeTimeout`).
  - Run descendant termination before `delete-buffer` and `kill-pane` when the pane exists, and still run marker-based descendant termination whenever `t.owned.id != ""` and `readPane` reports `p.dead == true`, `missingTarget`, or `errOwnedPaneChanged`.

**Options compared:**
- *Chosen - dual-signal discovery (live ancestry + per-launch inherited env marker) with Linux `/proc` and macOS `/bin/ps -eww` readers:* Works on Linux and macOS, requires zero external Go dependency changes and zero systemd/root privileges, lets Apple's `/bin/ps` handle Darwin's `KERN_PROCARGS2` layout, handles detached PTYs and nested PGIDs, survives pane-leader exit (`SCN.10`) and daemon restart (`ReleaseResource`), preserves unverified-reservation safety, and guarantees unrelated host processes are never signaled.
- *Rejected - custom Darwin `KERN_PROCARGS2` sysctl binary parsing (`unix.SysctlRaw` via `golang.org/x/sys` promoted to direct in `go.mod`):* Requires changing `go.mod` and maintaining a Darwin-specific binary buffer parser without live macOS runtime testing, while offering no practical advantage over `/bin/ps -eww` for matching a whitespace-free 130-bit random per-launch token.
- *Rejected - running marker-based process scanning before verifying `t.owned.id != ""`:* Breaks the unverified-reservation invariant (`tests/cases/recovery/reservation_only.jsonc`) by scanning and signaling processes for a reservation whose pane creation was never committed.
- *Rejected - Linux `systemd-run --user --scope` / cgroup v2:* Unsupported on macOS, fails in Linux containers/environments without a `systemd --user` D-Bus session, and changes pane PID ownership (breaking `parsePaneIdentity` and `discovery.DiscoverIdentity`, which inspect `pane_pid` presence locks).
- *Rejected - `PPID` ancestry walk alone:* Fails `SCN.10` because once the pane leader exits, detached descendants are reparented to PID 1 and lose their `PPID` link to the pane leader.

**Accepted limitation:** If a detached descendant **both** scrubs its entire inherited environment (`env -i` / `clearenv`) **and** survives after the pane leader has already exited (reparented to PID 1 before teardown), neither live ancestry nor environment-marker scanning can attribute it to the session. While the pane leader is live (`SCN.09`), live ancestry walking still terminates environment-scrubbed descendants.

**Scenario verification:** `SCN.09` terminates both the live pane leader and all detached PTY/PGID descendants without signaling unrelated host processes; `SCN.10` terminates surviving detached descendants after the pane leader has already exited without signaling unrelated host processes.

### 7. Documentation Updates (`docs/operation.md`)

Update the Antigravity backend notes in `docs/operation.md` (user-facing documentation, keeping internal implementation details out) to state three explicit `tmux_session` limitations:
- Antigravity sessions use subscription-based CLI authentication only (`GEMINI_API_KEY` is not supported).
- Interactive `agy` sessions share the configured `data_dir` (default `~/.gemini/antigravity-cli`); running concurrent Antigravity sessions or another interactive `agy` process against the same `data_dir` can contend on shared conversation databases.
- CLI telemetry in interactive `agy` is governed by the user's Antigravity account settings rather than per-launch CLI flags.

## Overengineering and Overspecification Considerations

Evaluated against `overengineering-rules`:
- **Profile default env on `ProfileRegistration` (Element):** Justified by `FRQ.01` and Clean Architecture (keeps Antigravity-specific `AGY_CLI_DISABLE_AUTO_UPDATE=true` out of generic `internal/driver/tmux`).
- **Domain-neutral non-resumable flag on `Settlement` / `tmux.Result` (Element):** Justified by `FRQ.04` and Clean Architecture (prevents hardcoding Antigravity error patterns in `internal/usecase/session`).
- **Turn-baseline log offset for `--log-file` inspection on failure (Element):** Justified by `FRQ.05` (`SCN.06`) to prevent stale `validation_url` entries from earlier turns contaminating unrelated failures in later turns, at trivial cost (storing one integer byte offset in the existing checkpoint).
- **Dual-signal process discovery (live ancestry + env marker) with Linux/macOS build-tagged readers (Element):** Justified by `FRQ.08` (`SCN.09` and `SCN.10`) across Subfleet's two supported OSes (Linux and macOS); live ancestry alone fails `SCN.10`, and env marker alone misses `env -i` children under `SCN.09`.
- **Deliberately omitted elements:** No OpenAPI/TypeSpec or SQLite schema migrations (`Failure` contract stays unchanged); no `go.mod` dependency changes (macOS uses `/bin/ps -eww` instead of promoting `golang.org/x/sys` for direct `KERN_PROCARGS2` binary parsing); no Linux-only `systemd-run` / cgroup wrapper; no backwards-compatibility shim for old saved `launchSnapshot` or old `observation_json` checkpoints (`AGENTS.md` Architecture Decision 1).

**Details deliberately left to the implementer:**
- Exact Go identifier names, internal helper decomposition, and private file organization inside existing packages (within `AGENTS.md` 500-line file guideline and per-operation subpackage layout).
- Exact regular expression or parser mechanics for extracting `validation_url`, `task_id`, and `SYSTEM_MESSAGE` envelopes, as long as all documented native formats in `agy 1.5.25` are matched accurately.
- Exact bounded read size limit when reading the turn tail of the private `--log-file` on failure.
- Exact polling interval inside `closeTimeout` when waiting for signaled descendant processes to exit.
- Exact wording of supplementary operator diagnostic suffixes, provided they preserve the original error text verbatim, include any extracted verification URL, and explicitly state when a poisoned session cannot be resumed.

## Open Questions

No open questions. All technical dependencies (`AGY_CLI_DISABLE_AUTO_UPDATE` exact `"true"` check, `CortexErrorDetails` protobuf field numbers, `agy 1.5.25` `step_index - planner_step_index - 1` tool correlation and `SYSTEM_MESSAGE` background task envelopes, and Linux/macOS process inspection surfaces) were verified against primary sources.

## References

- `docs/specs/features/tmux-antigravity-hardening/problem.md` - Approved Problem Statement (`PRM.01`, `PRM.03`-`PRM.07`).
- `docs/specs/features/tmux-antigravity-hardening/prd.md` - Approved Light PRD and Critical Scenarios (`FRQ.01`, `FRQ.03`-`FRQ.08`, `SCN.01`-`SCN.02`, `SCN.04`-`SCN.10`).
- `docs/artefacts/antigravity-acp-drivers-analysis.md` - Comparative analysis of Antigravity handling in Cloudroom, T3 Code, and Orca.
- `docs/specs/issues/antigravity-background-tool-call-desync/problem.md` - Live `sf-35` incident evidence for backgrounded tool calls and detached child process groups.
- `docs/arch.md` - Subfleet Clean Architecture and module boundaries.
- `docs/mcp-contract.md` - Agent-facing MCP tool contract and diagnostic separation rules.
- `docs/operation.md` - User/operator guide to be updated with Antigravity `tmux_session` limitations.
