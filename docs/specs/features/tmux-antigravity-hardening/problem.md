# Problem Statement

## Key definitions and abbreviations

See `docs/terms.md` for `backend`, `driver`, `profile`, `host agent`, `orchestrator`, `session`, `turn`, `settlement`, `watch`, and `driver event`.

- **poisoned session**: A saved Antigravity conversation whose state is permanently corrupted (such as a corrupted thought signature, leaked placeholder model key, or failed agent rebuild) and can no longer accept new turns, requiring a fresh session.
- **backgrounded tool call**: An Antigravity tool invocation (typically `run_command` exceeding `WaitMsBeforeAsync`) that transitions to an asynchronous background task instead of completing inline before the next model step.

## Context

Subfleet runs Antigravity subagents through its `tmux_session` driver (`internal/driver/tmux` and `internal/driver/tmux/antigravity`), launching interactive `agy` inside a `tmux` pane against `~/.gemini/antigravity-cli`, observing progress through `<dataDir>/brain/<id>/.system_generated/logs/transcript_full.jsonl`, `conversation_summaries.db`, and `conversations/<id>.db`, and releasing panes by signaling the pane leader's POSIX process group.

Cross-checking Subfleet's `tmux_session` implementation against proven Antigravity handling in Cloudroom, T3 Code, and Orca (`docs/artefacts/antigravity-acp-drivers-analysis.md`) together with a live `agy 1.5.25` incident (`sf-35`, conversation `b98336de-faa0-41f3-889d-15d9fef02047`, recorded in `docs/specs/issues/antigravity-background-tool-call-desync/problem.md`) exposed six concrete defects and operational gaps in `tmux_session` mode.

## Observed Problem

- PRM.01: Operators and host agents running Antigravity sessions risk unexpected mid-use CLI behavior changes or session breakage because `agy` can self-update in the background after Subfleet probes the binary. Scenario: an operator or host agent starts an Antigravity session expecting it to run on the probed CLI version. Step at which it breaks now: during launch environment construction (`internal/driver/tmux/launch.go:77,119-127`), Subfleet passes only `backend.Env`, `PATH`, and `SUBFLEET_*` variables because `tmux.Profile` has no profile environment hook, leaving `AGY_CLI_DISABLE_AUTO_UPDATE=true` unset unless manually configured in YAML. Examples: Cloudroom (`antigravity-status.ts`) and Orca (`antigravity-acp-launch-spec.ts`) observed `agy 1.5.20+` running unmanaged background self-updates unless `AGY_CLI_DISABLE_AUTO_UPDATE=true` (exact `"true"`, not `"1"`) is set.
- PRM.03: Host agents receive a `completed` turn outcome containing truncated partial text instead of `failed` when an Antigravity turn emits partial assistant text and then terminates with a database-only error, causing the host agent to act on an invalid result. Scenario: a host agent waits on a delegated Antigravity turn that fails after producing partial assistant text without a JSONL `ERROR_MESSAGE` record. Step at which it breaks now: at idle settlement in `internal/driver/tmux/antigravity/observation/transcript_sqlite.go:164-169`, `shouldCheckTerminalDBError` returns `false` whenever `o.checkpoint.Answer != ""`, skipping `status.ReadTerminalError` so `checkpoint.settle` settles the partial `Answer` as `completed` (unlike JSONL `ERROR_MESSAGE`, which already overrides `Answer` in `checkpoint.go:109-115`). Examples: T3 Code (`AntigravityTurnOutcome.ts`) checks `conversations/<id>.db` for new `step_type = 17` rows after turn completion regardless of prior assistant text.
- PRM.04: Host agents waste follow-up turns sending prompts to a poisoned session that can never succeed instead of starting a new session. Scenario: a host agent calls `send` to continue an Antigravity session after a turn failed because the native conversation entered a permanently corrupted state. Step at which it breaks now: at turn settlement (`internal/usecase/session/transitions.go:250-266`) and Antigravity error decoding (`internal/driver/tmux/antigravity/status/conversation_error.go`), every `TurnSettled` failure leaves the session in `idle` (resumable) with generic code `turn_failed`, without distinguishing poisoned-session errors from transient turn errors. Examples: `INVALID_THINKING_SIGNATURE` / `Corrupted thought signature`, `unknown model key MODEL_PLACEHOLDER_*`, and `Failed to rebuild agent: ...` documented in T3 Code (`AntigravityTurnOutcome.ts`) and Orca (`antigravity-executor-error.ts`).
- PRM.05: Operators inspecting a failed Antigravity turn in `watch`, the operator HTTP API, or Subfleet logs lack actionable recovery details for account verification or poisoned-session failures and must manually search native `agy` files and logs. Scenario: an operator opens `watch` or logs after a turn fails with `VALIDATION_REQUIRED` or a poisoned-session error to determine what action to take. Step at which it breaks now: `internal/driver/tmux/antigravity/status/conversation_error.go:129-152` decodes only protobuf fields `1` (`shortErr`), `2` (`fullErr`), and `9` (`userErr`) inside `24 -> 3` without extracting separate verification URL fields or classifying poisoned sessions, and the private `--log-file` is read only during startup readiness (`readiness/prompt_screen.go`) and never inspected on turn failure. Examples: `VALIDATION_REQUIRED` (HTTP 403 / `PERMISSION_DENIED`) carrying `validation_url` in error payloads or `agy` logs (Cloudroom `antigravity.rs`, T3 Code `AntigravityTurnOutcome.ts`), and poisoned-session failures (`INVALID_THINKING_SIGNATURE`, `MODEL_PLACEHOLDER_*`, `Failed to rebuild agent`).
- PRM.06: When an Antigravity session executes any backgrounded tool call, operators inspecting the session in `watch` or through the operator HTTP API receive corrupted tool execution state for the remainder of the turn and waste time investigating phantom stalls or false tool errors.
  - PRB.01: An operator checks `watch` or session history to see whether recent tool calls in a running Antigravity session have finished or are still in flight. Step at which it breaks now: `applyRecord` in `internal/driver/tmux/antigravity/observation/checkpoint.go:124-142` ignores `GENERIC` records with `status: "RUNNING"` and `SYSTEM_MESSAGE` records, never removing the backgrounded call from the FIFO `pending_calls` slice (`c.Calls`), so subsequent completions leave trailing tool rows permanently unfinished (`○`) in `watch` (`internal/controller/watch/history.go:166-195`). Examples: in session `sf-35` (`agy 1.5.25`), five `run_command` calls moved to background tasks (steps `37`, `41`, `49`, `52`, `58`), leaving 11 entries in `pending_calls` and showing completed `run_command` and `read_file` rows as unfinished (`○`).
  - PRB.02: An operator inspects which tool call succeeded or failed with a specific error message. Step at which it breaks now: because a backgrounded call remains at the head of `pending_calls`, every later `GENERIC` `DONE` or `ERROR` record pops and closes the wrong earlier `tool_id`, attaching error messages to calls that succeeded and marking failed calls as succeeded. Examples: in session `sf-35`, after `task-37` (`188670:0`) moved to the background, the `DONE` result for existing file `internal/driver/tmux/antigravity/compatibility.go` (step `39`) closed `188670:0`, and the `ERROR` (`file does not exist`) for missing file `internal/driver/common/compatibility.go` (step `40`) was attributed to `192461:0` (`compatibility.go`), displaying `read_file failed: file does not exist` on an existing file while marking the missing file read as succeeded (`✓`).
- PRM.07: Stopping or closing a `tmux_session` leaves descendant commands spawned in separate PTYs or POSIX process groups running as orphans on the host, continuing to consume resources or hold file and database locks until killed manually. Scenario: an operator or orchestrator stops or releases a `tmux_session` whose CLI spawned a command in a detached process group (such as an Antigravity `run_command` PTY or `timeout`-wrapped command). Step at which it breaks now: `internal/driver/tmux/pane.go:103-107` records only the pane leader's PGID (`t.group = p.pid`), and `releaseGroup` / `reapGroup` in `internal/driver/tmux/terminal.go:205-248` signal only `-group` while the pane is live (and skip signaling completely when `p.dead == true`), so descendant processes in other PGIDs never receive termination signals and survive `kill-pane`. Examples: in session `sf-35`, pane leader `agy` (PID/PGID `2549462`) spawned `bash` (PID/PGID `2552315`, new PTY) -> `timeout` (PID/PGID `2552462`) -> `agy --mode bogus` (PID `2552464`, state `T`); signaling `-2549462` could not reach PGID `2552315` or `2552462`.

## Affected Audience

- Local developers monitoring Antigravity sessions in `subfleet watch` and managing Subfleet configuration and host resources.
- Host agents and orchestrators delegating tasks and follow-up turns to Antigravity subagents over MCP.

## Evidence

- Source inspection of `internal/driver/tmux/{interfaces.go,launch.go,service.go,pane.go,terminal.go,observation.go}`, `internal/driver/tmux/antigravity/{registration.go,compatibility.go}`, `launch/interactive_args.go`, `readiness/prompt_screen.go`, `observation/{transcript_sqlite.go,checkpoint.go}`, `transcript/full_jsonl.go`, `status/conversation_error.go`, `internal/usecase/session/transitions.go`, and `internal/controller/watch/history.go` at `HEAD` (`23eb965`).
- Local read-only CLI inspection: `agy --version` (`1.5.25`), `agy --help` (omits `--disable-telemetry`, `--gemini-dir`, `--app-data-dir`), `agy acp --help` (lists `--disable-telemetry`, `--gemini-dir`, `--app-data-dir`), and read-only binary string inspection of `/home/rvnikulenk/.local/bin/agy` showing `disable-telemetry`, `telemetryEnabled`, `gemini-dir`, and `app-data-dir`.
- Existing unit and integration test runs (`go test -race -count=1 ./internal/driver/tmux/...` and `go test -tags=integration -race -count=1 ./internal/driver/tmux/...`), all passing on synthetic fixtures.
- Live `agy 1.5.25` incident `sf-35` (conversation `b98336de-faa0-41f3-889d-15d9fef02047`) documented in `docs/specs/issues/antigravity-background-tool-call-desync/problem.md`, including `transcript_full.jsonl` lines 37-59, `subfleet.db` `session_events` seq `79`/`80`/`124`, `pending_calls` (11 stale entries), process tree `2549462 -> 2552315 -> 2552462 -> 2552464`, and `/proc/locks` POSIX WRITE locks on `.db-shm`.
- External reference findings from Cloudroom, T3 Code, and Orca summarized in `docs/artefacts/antigravity-acp-drivers-analysis.md`.

## Impact

**HIGH.**

- **Orphaned detached child processes (`PRM.07`, HIGH)**: Hung or backgrounded commands survive session close and continue consuming host resources or holding locks until manually killed.
- **False `completed` outcome on DB-only terminal error (`PRM.03`, HIGH)**: Host agents silently accept truncated partial text from a failed turn as a completed result.
- **Repeated retries on poisoned sessions (`PRM.04`, MEDIUM)**: Host agents waste follow-up turns continuing a conversation that can never succeed.
- **Corrupted tool status on backgrounded calls (`PRM.06`, MEDIUM)**: Operators see permanently unfinished tool rows and misattributed tool errors in `watch` and persisted `session_events`.
- **Background CLI self-update drift (`PRM.01`, MEDIUM)**: Uncontrolled `agy` self-updates can change CLI behavior relative to the probed version mid-use.
- **Missing actionable operator error details (`PRM.05`, MEDIUM)**: Operators lose time manually inspecting native `agy` files and logs for `validation_url` or poisoned-session causes.

## Current State

- `internal/driver/tmux/launch.go` builds `launchSnapshot.Env` from `backend.Env` and `PATH` only; `tmux.Profile` has no default environment hook and `AGY_CLI_DISABLE_AUTO_UPDATE` is unset.
- `internal/driver/tmux/antigravity/observation/transcript_sqlite.go:164-169` skips `status.ReadTerminalError` whenever `o.checkpoint.Answer != ""`.
- `internal/driver/tmux/antigravity/status/conversation_error.go:129-152` decodes only protobuf fields `24 -> (5 == 1, 3 -> [1, 2, 9])` into one plain string without URL extraction or poisoned-session classification; `--log-file` is read only during startup readiness.
- `internal/usecase/session/transitions.go:250-266` transitions every `TurnSettled` failure to `Status: Idle` with code `turn_failed`.
- `internal/driver/tmux/antigravity/observation/checkpoint.go:124-142,199-215` enqueues a synthetic `tool_id` for each tool call into `c.Calls` and dequeues `c.Calls[0]` only on `GENERIC` `DONE`/`ERROR`, ignoring `GENERIC` `RUNNING` and `SYSTEM_MESSAGE`.
- `internal/driver/tmux/pane.go:103-107` and `terminal.go:205-248` signal only the live pane leader's PGID (`-group`) and skip signaling when `p.dead == true`.

## Desired State

Operators and host agents running Antigravity sessions in `tmux_session` mode operate without background CLI self-update drift; turns ending with a terminal error never report `completed` with partial text; poisoned sessions are not retried by host agents; operators receive actionable failure details in `watch`, HTTP API, and logs; tool-call statuses and errors stay accurately attributed when calls move to background tasks; and stopping or closing a `tmux_session` leaves no orphaned detached descendant processes.

## Problem Boundary

**Inside boundary:**
- Subfleet's `tmux_session` driver (`internal/driver/tmux`) and its `antigravity` profile (`internal/driver/tmux/antigravity`), together with session settlement and operator diagnostics where poisoned-session status or failure details are surfaced.
- Subscription-authenticated interactive `agy` sessions.

**Outside boundary:**
- Disabling Antigravity CLI telemetry per launch (`--disable-telemetry` / `--disable_telemetry` exist only in `agy acp`; interactive `agy 1.5.25` exposes no telemetry flag, environment variable, or `--settings` override and instead syncs telemetry from Antigravity account settings; `--disable-telemetry` belongs to the separate `ACP` mode track).
- `GEMINI_API_KEY` authentication (Subfleet supports subscription-based Antigravity operation only; this boundary is an explicit product limitation).
- Isolating Antigravity's shared `~/.gemini/antigravity-cli` state directory across concurrent `tmux_session` processes (known `tmux_session` limitation; multi-session isolation belongs to the separate `ACP` mode track).
- Unverified-version warning on `agy 1.5.25` in `compatibility.go` (acceptable as long as no actual compatibility defect occurs).
- Non-`tmux` drivers (`pi`, `codex`) and the separate future ACP driver (`internal/driver/acp`).
- Unconfirmed or out-of-scope items from external orchestrators: async `mcp_config.json` warmup, `.gemini/skills` / `.agents/skills` directories, `agy usage` quota reporting, and hypothetical `⚠` assistant-text notices in interactive `transcript_full.jsonl`.
- Antigravity CLI's own internal bugs outside Subfleet's control (such as truncated `run_command` stdout buffering or its `SIGTERM` handling when stopped).

## Assumptions

- Antigravity `1.5.25` emits `GENERIC` records in `tool_calls` order for synchronous foreground calls and never emits a second `GENERIC` `DONE` record after emitting `GENERIC` `RUNNING` for the same step.
- Setting `AGY_CLI_DISABLE_AUTO_UPDATE=true` suppresses background self-updates in interactive `agy 1.5.25` without altering readiness, presence-lock, or transcript behavior.

## Open Questions

- QST.01: What is the complete set of `status` values that `agy 1.5.25` emits on `GENERIC` records (beyond `"DONE"`, `"ERROR"`, and `"RUNNING"`), and can a backgrounded step emit a later `GENERIC` record in addition to or instead of `SYSTEM_MESSAGE`?
  - Purpose: Identify all native transcript transitions affecting queued tool calls.
  - Goal: Avoid leaving another `GENERIC` status unhandled in tool-call correlation.
  - If unanswered: Tool-call queue drift could still occur on other statuses (such as canceled, skipped, or timed-out records).
- QST.02: When a single `PLANNER_RESPONSE` contains multiple parallel foreground tool calls, can `agy 1.5.25` write their `GENERIC` records to `transcript_full.jsonl` out of `tool_calls` order?
  - Purpose: Determine whether `PRM.06` also occurs on parallel foreground calls without background tasks.
  - Goal: Establish the full scope of tool-call correlation failure.
  - If unanswered: Out-of-order foreground tool completions could still misattribute `tool_result` events.
- QST.03: Does `conversations/<id>.db` or any field in `transcript_full.jsonl` store a native tool-call ID linking `PLANNER_RESPONSE.tool_calls[i]` to its `GENERIC` / `SYSTEM_MESSAGE` record?
  - Purpose: Confirm what primary correlation signals exist in Antigravity's native artifacts.
  - Goal: Know whether native correlation exists before designing requirements and a technical solution.
  - If unanswered: Later design cannot tell whether exact native IDs are available or ordering/task-ID matching is necessary.
- QST.04: In interactive `agy 1.5.25`, where does `VALIDATION_REQUIRED` place `validation_url` (inside protobuf `fullErr` field `2`, in another protobuf field of `step_type = 17`, or only in `--log-file`)?
  - Purpose: Confirm whether `validation_url` is already captured by existing `fullErr` decoding or lost today (`PRM.05`).
  - Goal: Confirm the exact broken step of `PRM.05` for `VALIDATION_REQUIRED`.
  - If unanswered: We cannot verify whether `status/conversation_error.go` already surfaces `validation_url` or drops it.
- QST.06: On Linux and macOS, how does `agy 1.5.25` spawn `run_command` child processes (direct child in a new PTY/PGID vs reparented helper), and do those descendants remain reachable through the `tmux` pane process tree while `agy` is alive and after `agy` exits?
  - Purpose: Establish the exact process ancestry for `PRM.07`.
  - Goal: Confirm which detached descendant processes remain identifiable as belonging to the `tmux` session at teardown.
  - If unanswered: Later design cannot verify whether process-tree inspection suffices or OS-level grouping is required.
