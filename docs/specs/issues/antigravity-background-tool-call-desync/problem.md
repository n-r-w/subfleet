# Problem Statement

**ISS.02 · Open.** Antigravity `tmux_session` runtime defects: backgrounded tool calls desynchronize `tool_result` correlation, detached child process groups survive `tmux` teardown, and concurrent `agy` processes contend on the shared state directory.

## Key definitions and abbreviations

See [the glossary](../../../terms.md) for `backend`, `driver`, `profile`, `session`, `turn`, `watch`, and `driver event`.

- **native transcript**: Append-only JSONL journal written by Antigravity CLI at `<dataDir>/brain/<conversation_id>/.system_generated/logs/transcript_full.jsonl`, read incrementally by Subfleet's Antigravity `tmux_session` observer.
- **backgrounded tool call**: An Antigravity tool invocation (typically `run_command` exceeding `WaitMsBeforeAsync`) that transitions to an asynchronous background task instead of finishing inline before the next model turn.
- **pending call queue**: The FIFO slice of synthetic `tool_id` values (`pending_calls` in `sessions.observation_json`) tracked by the Antigravity observation checkpoint to pair `tool_call` events with later `tool_result` events.
- **detached child process group**: A descendant process (and its children) spawned by a `tmux_session` CLI in a new PTY or POSIX process group whose PGID differs from the `tmux` pane leader's PGID.
- **shared Antigravity state directory**: The default Antigravity CLI runtime directory (`~/.gemini/antigravity-cli`) holding conversation SQLite databases (`conversations/<id>.db`, `-wal`, `-shm`), presence locks, and transcripts across all interactive `agy` processes for the same user.

## Context

Subfleet currently runs Antigravity subagents through its `tmux_session` driver (`internal/driver/tmux` + `internal/driver/tmux/antigravity`), launching interactive `agy` inside a `tmux` pane against the shared `~/.gemini/antigravity-cli` state directory, observing turn progress by tailing `transcript_full.jsonl` with synthetic `tool_id` values (`<byte_offset>:<call_index>`), and cleaning up panes by signaling the pane leader's POSIX process group.

External reference orchestrators analyzed in [the Antigravity and ACP driver analysis](../../../artefacts/antigravity-acp-drivers-analysis.md) (Cloudroom, T3 Code, and Orca) avoid `tmux` and `transcript_full.jsonl` parsing by running `agy acp` (where tool calls carry native `toolCallId` values). Because an ACP driver is a separate future track for Subfleet, these operational defects must be resolved directly in `tmux_session` mode.

## Observed Problem

- PRM.01: When an Antigravity session executes any tool call that moves into a background task, operators inspecting the session in `watch` or through the operator HTTP API receive corrupted tool execution state for the remainder of the turn: completed tool calls appear stuck as running, and subsequent completions and errors are attributed to the wrong earlier tool calls. Operators cannot distinguish real hangs from normal progress and waste time investigating phantom stalls or misattributed tool errors.
  - PRB.01: An operator checks `watch` (or session history) to see whether recent tool calls in a running Antigravity session have completed or are still in flight. After any tool call transitions to a background task, each subsequent turn leaves more recent tool calls permanently shown as unfinished (`○`) because the observer never removes the backgrounded call from its pending call queue. Example: in observed session `sf-35` (`orch-13: sf-1`, Antigravity `1.5.25`), five `run_command` calls moved to background tasks (native steps `37`, `41`, `49`, `52`, and `58`), leaving 11 entries in `pending_calls` and rendering all recent `run_command` and `read_file` rows as unfinished (`○`) even after the calls had completed.
  - PRB.02: An operator inspects which tool call succeeded or failed with a specific error message. After a backgrounded tool call remains at the head of the pending call queue, every subsequent `DONE` or `ERROR` tool record closes the wrong earlier `tool_id` from the front of the FIFO queue, attaching error messages to calls that succeeded and marking failed calls as succeeded. Example: in session `sf-35`, after `task-37` (`tool_id` `188670:0`) moved to the background, the `DONE` result for existing file `internal/driver/tmux/antigravity/compatibility.go` (step `39`) closed `188670:0`, and the `ERROR` result (`file does not exist`) for missing file `internal/driver/common/compatibility.go` (step `40`) was emitted against `192461:0` (`internal/driver/tmux/antigravity/compatibility.go`), displaying `read_file failed: file does not exist` on a file that exists while marking the missing file's read as succeeded (`✓`).
- PRM.02: When a `tmux_session` subagent spawns commands in detached child process groups (such as Antigravity `run_command` PTYs or `timeout`-wrapped commands), stopping or closing the session leaves those descendant processes running as orphans on the host. Operators and orchestrators who close a session to recover from a stuck command or reclaim resources still have orphaned processes consuming CPU, holding terminals, or locking shared files and databases until killed manually. Scenario: an operator or orchestrator stops or releases a `tmux_session` whose CLI has an active or stuck descendant command in a separate process group. Step at which it breaks: `releaseGroup` and `reapGroup` in `internal/driver/tmux/terminal.go` send `SIGTERM`/`SIGKILL` only to `-group` of the live `tmux` pane leader's PGID (and skip signaling completely when the pane is already dead), so processes in other PGIDs never receive termination signals and survive `kill-pane`. Example: in session `sf-35`, the `tmux` pane leader was `agy` (PID/PGID `2549462`), while its `run_command` (`task-37`) ran `bash` in a new PTY and PGID `2552315`, which spawned `timeout` in PGID `2552462` and `agy --mode bogus` (PID `2552464`); signaling `-2549462` cannot reach PGID `2552315` or `2552462`.
- PRM.03: Because Subfleet launches every Antigravity `tmux_session` against the user's shared `~/.gemini/antigravity-cli` state directory without isolation, concurrent `agy` processes (parallel Antigravity subagents, the user's own interactive `agy` session, or a command invoking `agy`) can trigger Antigravity crash-recovery and POSIX SQLite lock contention against active conversation databases. Active subagent turns stall for tens of seconds per step, stop flushing WAL updates, and suffer cascading retries that waste minutes of developer time and risk interfering with the user's own `agy` sessions. Scenario: two or more `agy` processes run concurrently against the same `~/.gemini/antigravity-cli` directory while a Subfleet Antigravity session is active. Step at which it breaks: `internal/driver/tmux/antigravity/registration.go` binds every session to `~/.gemini/antigravity-cli` and `internal/driver/tmux/antigravity/launch/interactive_args.go` launches `agy` with no state-directory isolation, allowing any other `agy` process on the host to open and lock the active session's `conversations/<id>.db` files. Example: in session `sf-35`, a child `agy --mode bogus` (PID `2552464`) started against `~/.gemini/antigravity-cli`, opened live conversation `b98336de-faa0-41f3-889d-15d9fef02047.db`, and took POSIX write locks on `b98336de-faa0-41f3-889d-15d9fef02047.db-shm` (byte ranges `120-121` and `123`); once stopped (`T`), it held those locks indefinitely, freezing `.db-wal` at step `38`, stalling each subsequent step in `sf-35` by 25-35 seconds on SQLite lock timeouts, and costing roughly 10 minutes across five repeated `go test` attempts.

## Affected Audience

- Local developers monitoring Antigravity sessions in `subfleet watch`.
- Orchestrators and operator clients reading committed `tool_call` / `tool_result` events or managing session lifecycle through the operator HTTP API and MCP tools.
- Local developers running their own interactive `agy` CLI sessions or multiple concurrent Antigravity subagents on the same host.

## Evidence

Verified in source code, [the Antigravity and ACP driver analysis](../../../artefacts/antigravity-acp-drivers-analysis.md), and a live Antigravity `1.5.25` incident (`sf-35`, conversation `b98336de-faa0-41f3-889d-15d9fef02047`):

1. **Native transcript structure (`transcript_full.jsonl`) (`PRM.01`)**:
   - Line 37 (`step_index: 36`, `PLANNER_RESPONSE`, `source: "MODEL"`): emitted `tool_calls` with one `run_command` (no native call ID field; only `name` and `args`).
   - Line 38 (`step_index: 37`, `GENERIC`, `source: "MODEL"`, `status: "RUNNING"`): recorded `"Tool is running as a background task with task id: b98336de-faa0-41f3-889d-15d9fef02047/task-37"`. No later `GENERIC` record with `status: "DONE"` was written for step `37`.
   - Line 39 (`step_index: 38`, `PLANNER_RESPONSE`): emitted 5 tool calls (`read_file` on `internal/driver/tmux/antigravity/compatibility.go`, `read_file` on `internal/driver/common/compatibility.go`, and 3 `run_command` calls).
   - Line 40 (`step_index: 39`, `GENERIC`, `status: "DONE"`): returned lines 1-36 of `internal/driver/tmux/antigravity/compatibility.go` (file exists on disk).
   - Line 41 (`step_index: 40`, `GENERIC`, `status: "ERROR"`, `error: "file does not exist"`): failed on `internal/driver/common/compatibility.go` (file does not exist on disk).
   - Line 42 (`step_index: 41`, `GENERIC`, `status: "RUNNING"`): backgrounded `task-41`; its completion arrived later on line 45 (`step_index: 44`) as `type: "SYSTEM_MESSAGE"`, `source: "SYSTEM"`, `status: "DONE"` (`sender=b98336de-faa0-41f3-889d-15d9fef02047/task-41`).
   - Lines 50 (`step_index: 49`), 53 (`step_index: 52`), and 59 (`step_index: 58`) repeated the same `GENERIC` `status: "RUNNING"` pattern, with completions arriving via `SYSTEM_MESSAGE` on lines 54 and 57.
2. **Persisted Subfleet state (`~/.local/state/subfleet/subfleet.db`, session `sf-35`) (`PRM.01`)**:
   - `session_events` seq `79` emitted `tool_result` for `188670:0` (`is_error: false`) when step `39` (`read_file` of `compatibility.go`) completed.
   - `session_events` seq `80` emitted `tool_result` for `192461:0` (`is_error: true`, `text: "file does not exist"`) on the existing file `internal/driver/tmux/antigravity/compatibility.go`.
   - `session_events` seq `124` emitted `tool_result` for `199366:3` (a `run_command` from `19:14:14`) when step `60` (`read_file` from `19:23:08`) completed.
   - `sessions.observation_json` retained 11 unclosed entries in `pending_calls` (`["215169:0","215169:1","218416:0","220605:0","221754:0",...,"221754:6"]`) while `watch` displayed those rows with unfinished `○` markers.
3. **Transcript observer source code (`PRM.01`)**:
   - `internal/driver/tmux/antigravity/observation/checkpoint.go:199-215` (`applyPlanner`): appends one synthetic `tool_id` per `r.Calls` entry into `c.Calls`.
   - `internal/driver/tmux/antigravity/observation/checkpoint.go:124-142` (`applyRecord`): pops `c.Calls[0]` only when `r.Type == "GENERIC" && r.Source == "MODEL" && len(c.Calls) != 0 && (r.Status == "DONE" || r.Status == "ERROR")`. `GENERIC` records with `status: "RUNNING"` and `SYSTEM_MESSAGE` records are ignored.
   - `internal/driver/tmux/antigravity/transcript/full_jsonl.go:42-54`: `RecordBody` decodes `step_index`, `type`, `source`, `thinking`, `content`, `error`, `status`, and `tool_calls`.
   - `internal/controller/watch/history.go:166-172`: `watch` updates a rendered tool row by matching `prompt` and `tool_id`, so shifted `tool_id` values directly cause both misattributed results and permanently open `○` rows.
4. **Detached child process groups and `tmux` teardown (`PRM.02`)**:
   - Live process inspection of `sf-35` showed `agy` (PID `2549462`, PGID `2549462`) -> `bash` (PID `2552315`, PGID `2552315`, new PTY) -> `timeout` (PID `2552462`, PGID `2552462`) -> `agy --mode bogus` (PID `2552464`, PGID `2552462`, state `T`).
   - `internal/driver/tmux/pane.go:103-107` records only the pane leader's PGID (`t.group = group` where `group == p.pid`).
   - `internal/driver/tmux/terminal.go:205-248` (`releaseGroup` / `reapGroup`) signals only `-group` (and returns `nil` without signaling when `p.dead == true`).
   - `docs/artefacts/antigravity-acp-drivers-analysis.md:74,133-134` previously concluded `reapGroup` covered child cleanup based on Cloudroom's MCP-server case (children sharing the pane leader's PGID), which did not account for detached `run_command` PTY process groups.
5. **Shared state directory contention (`PRM.03`)**:
   - `/proc/locks` and `/proc/2552464/fd` during `sf-35` confirmed stopped child `agy --mode bogus` (PID `2552464`) held POSIX WRITE locks on `b98336de-faa0-41f3-889d-15d9fef02047.db-shm` (inode `26786344`, byte ranges `120-121` and `123`), while `.db-wal` stopped updating at `19:09:06` (step `38`).
   - `internal/driver/tmux/antigravity/registration.go:20` sets `defaultDataDir = "~/.gemini/antigravity-cli"`, and `internal/driver/tmux/antigravity/launch/interactive_args.go:63-83` (`BuildArguments`) passes no state-directory isolation flags.
   - Local `agy --help` (`1.5.25`) does not list `--gemini-dir` or `--app-data-dir` on the root interactive command (unlike `agy acp --help`).
   - `docs/artefacts/antigravity-acp-drivers-analysis.md:26,96-97,145` documents across Orca and T3 Code that concurrent standalone `agy` processes sharing one state directory run crash-recovery against each other; Orca mitigates this via a shared `agy acp --process-per-session` pool and T3 Code via `agy acp --gemini-dir <profileDir> --app-data-dir antigravity-acp`.

## Impact

**HIGH.**

- **Tool state corruption (`PRM.01`, MEDIUM)**: Operators observing any Antigravity session where at least one tool call exceeds `WaitMsBeforeAsync` lose accurate visibility into running, succeeded, and failed tool calls; misattributed errors mislead debugging and persist permanently in `session_events`. Turn settlement itself is not directly blocked by `pending_calls`, because `checkpoint.settle` relies on native summary idle status and `c.Answer`.
- **Orphaned descendant processes (`PRM.02`, HIGH)**: Stopping or closing a `tmux_session` fails to clean up hung or backgrounded commands running in detached PTYs/process groups, leaving orphaned processes on the developer's machine that can continue consuming resources or holding locks until found and killed manually.
- **Shared state directory stalls (`PRM.03`, HIGH)**: Concurrent `agy` processes sharing `~/.gemini/antigravity-cli` can lock active conversation databases during crash-recovery, stalling turns by tens of seconds per step, interrupting WAL persistence, wasting minutes of execution time, and risking interference with the user's own `agy` sessions.

## Current State

- In `internal/driver/tmux/antigravity/observation/checkpoint.go`, `applyPlanner` enqueues a synthetic `tool_id` (`<offset>:<index>`) into `c.Calls` for every tool call in a `PLANNER_RESPONSE`. `applyRecord` only dequeues `c.Calls[0]` on `GENERIC` records with `source == "MODEL"` and `status` equal to `"DONE"` or `"ERROR"`. When Antigravity backgrounds a tool call, it writes `GENERIC` with `status == "RUNNING"` and later writes `SYSTEM_MESSAGE` (`source == "SYSTEM"`, `status == "DONE"`). Neither record dequeues or updates `c.Calls`, so each backgrounded call leaves a stale entry that shifts all subsequent `tool_result` pairings and leaves trailing rows permanently unfinished (`○`) in `watch` (`internal/controller/watch/history.go:166-172`).
- In `internal/driver/tmux/terminal.go` and `pane.go`, `releaseGroup` captures only the pane leader's PGID (`t.group = p.pid`) and `reapGroup` sends `SIGTERM` -> `SIGKILL` only to `-group` while the pane is live (`!p.dead`). Descendant processes spawned in separate PTYs or process groups (such as Antigravity `run_command` shells or `timeout` children) are not tracked or signaled during teardown.
- In `internal/driver/tmux/antigravity/registration.go` and `launch/interactive_args.go`, every Antigravity `tmux_session` launches against the user's shared `~/.gemini/antigravity-cli` directory with no isolation from other `agy` processes running on the same machine.

## Desired State

Operators and orchestrators running Antigravity sessions in `tmux_session` mode see accurate per-call status and error attribution even when tool calls run in the background, stopping or closing a `tmux_session` reliably cleans up descendant commands including those spawned in detached PTYs/process groups, and concurrent `agy` processes do not stall or lock each other's active Subfleet conversation databases.

## Problem Boundary

**Inside boundary:**
- Tool-call and tool-result correlation in Subfleet's Antigravity `tmux_session` transcript observer (`internal/driver/tmux/antigravity/observation/` and `transcript/`) and the resulting `tool_call`/`tool_result` events rendered by `watch` and served by the operator HTTP API.
- `tmux_session` descendant process teardown in `internal/driver/tmux/` for processes spawned in detached PTYs or separate process groups.
- State-directory sharing and concurrent-process lock contention for Antigravity `tmux_session` launches (`internal/driver/tmux/antigravity/`).

**Outside boundary:**
- Non-`tmux` drivers (`pi`, `codex`) and future ACP mode (`internal/driver/acp`, analyzed separately in `docs/artefacts/antigravity-acp-drivers-analysis.md`).
- Unrelated Track 1 hardening items from `docs/artefacts/antigravity-acp-drivers-analysis.md` (auto-update suppression `AGY_CLI_DISABLE_AUTO_UPDATE`, `--disable-telemetry`, `1.5.25` version registration, and `step_type = 17` / poisoned-session error classification).
- Antigravity CLI's own internal bugs outside Subfleet's control (such as truncated `run_command` stdout buffering or its `SIGTERM` handling when stopped).

## Assumptions

- Antigravity `1.5.25` emits `GENERIC` records for tool calls in the same order as `tool_calls` within a single `PLANNER_RESPONSE` when they execute synchronously, and never emits a second `GENERIC` record with `status: "DONE"` for a step that already emitted `GENERIC` with `status: "RUNNING"`. (Not yet verified across all Antigravity tool types or other CLI versions.)
- Normal concurrent Subfleet Antigravity `tmux_session` runs (not only stopped nested `agy` invocations) can experience crash-recovery contention when sharing `~/.gemini/antigravity-cli`, as reported for standalone `agy` processes in Orca and T3 Code. (Requires live verification on interactive `agy 1.5.25`, see `QST.04`.)

## Open Questions

- QST.01: What is the complete set of `status` values that Antigravity CLI can emit on `GENERIC` records (beyond `"DONE"`, `"ERROR"`, and `"RUNNING"`), and can a backgrounded step ever emit a subsequent `GENERIC` record in addition to or instead of `SYSTEM_MESSAGE`?
  - Purpose: Establish all native transcript transitions that affect a queued tool call.
  - Goal: Ensure no other non-terminal or terminal `GENERIC` status causes the same queue drift.
  - If unanswered: A fix limited to `"RUNNING"` could still drift on other statuses (for example canceled, skipped, or timed-out tool records).
- QST.02: When a single `PLANNER_RESPONSE` contains multiple parallel tool calls, can Antigravity write their `GENERIC` records to `transcript_full.jsonl` out of `tool_calls` order (for example, a faster second call completing before a slower first call)?
  - Purpose: Verify whether FIFO ordering holds for concurrent foreground tool calls even without background tasks.
  - Goal: Determine whether tool-result misattribution also occurs on parallel foreground calls, not only on backgrounded commands.
  - If unanswered: Parallel tool calls in a single turn could still have their `DONE`/`ERROR` results swapped in `watch` and `session_events`.
- QST.03: Does Antigravity's per-conversation SQLite database (`conversations/<id>.db`) or any other field in `transcript_full.jsonl` store a stable tool-call identifier or explicit link between `PLANNER_RESPONSE.tool_calls[i]` and the corresponding `GENERIC` / `SYSTEM_MESSAGE` step?
  - Purpose: Confirm what primary correlation signals exist in Antigravity's persisted artifacts.
  - Goal: Establish the factual basis for correlating tool calls and background task completions without guesswork.
  - If unanswered: Later solution design will not know whether exact correlation is available natively or must rely on step ordering and task-ID matching.
- QST.04: Does interactive `agy 1.5.25` (outside `agy acp`) accept state-directory isolation flags (such as `--gemini-dir`, `--app-data-dir`, or `--cli_dir_name`, which appear in `agy acp --help` but not `agy --help`) or environment overrides, and do two normal parallel interactive `agy` sessions trigger crash-recovery or SQLite lock contention when sharing `~/.gemini/antigravity-cli`?
  - Purpose: Determine both whether `PRM.03` reproduces during normal parallel `tmux_session` runs and what isolation surface interactive `agy` exposes while preserving authentication and managed agent definitions.
  - Goal: Confirm the exact trigger conditions and platform constraints for `PRM.03` before designing a solution.
  - If unanswered: The severity of `PRM.03` under normal multi-agent usage remains unverified, and solution design could rely on CLI flags that interactive `agy` does not support.
- QST.05: On Linux and macOS, how does Antigravity spawn `run_command` child processes (direct child in a new PTY/PGID vs. daemonized/reparented helper), and do those descendants remain reachable through the `tmux` pane process tree at teardown time (both while `agy` is alive and after `agy` exits)?
  - Purpose: Establish the exact process ancestry of detached child process groups in `tmux_session` mode.
  - Goal: Confirm which descendant processes stay identifiable as belonging to the `tmux` session during teardown.
  - If unanswered: Later solution design cannot verify whether process-tree inspection covers all detached `run_command` children or whether OS-level grouping (such as cgroups or subreaper tracking) is needed.
