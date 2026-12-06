# Implementation Decisions: ACP Driver

This document records implementation-level decisions made within the confirmed boundaries of `target-picture.md` while keeping the validated specifications (`problem.md`, `terms.md`, `prd.md`, `solution.md`) intact.

## DEC.01: Concurrent steering error handling within `usecase/session` event contract

- **Context**: `solution.md` describes steering a running ACP turn by publishing `SteeringQueued` on dispatch and later transferring ownership via `SteeringDelivered` on a step boundary. In `internal/usecase/session`, `SteeringFailed` is a durable domain event synthesized by `actor.settle` / `actor.finishQueued` (not a `DriverEventKind`), and emitting `SubmissionRejected` after `SteeringQueued` has committed (`a.queued == true`, `a.startReply == nil`) either leaves `a.queued` stuck `true` (with `RefusalError`) or fails the running turn immediately (without `RefusalError`).
- **Decision**: Keep `internal/usecase/session` unchanged and map ACP steering outcomes strictly onto its existing `DriverEventKind` transitions:
  1. If writing the concurrent steer `session/prompt` request fails synchronously before `SteeringQueued` is published, emit `SubmissionRejected` wrapped in `session.RefusalError` so the running turn continues undisturbed.
  2. Once `SteeringQueued` is published, if the steer RPC fails asynchronously with a JSON-RPC error before `SteeringDelivered`, clear pending steer tracking in the ACP handle (so later step boundaries do not emit `SteeringDelivered`), emit an `Output` event with `Kind: Diagnostic` containing the exact steer RPC error, and allow the original prompt to finish normally. When the original prompt completes and emits `TurnSettled`, `actor.settle` sees `a.queued == true` and atomically commits the original turn's outcome together with `SteeringFailed` for the unconfirmed steer and detaches cleanly.
  3. If the pre-steer prompt finishes before `SteeringDelivered`, emit `TurnSettled` so `actor.settle` commits the prior turn and `SteeringFailed` for the queued steer.
  4. If a step boundary (`usage_update`) arrives while the steer is pending, emit `SteeringDelivered`, transfer active prompt ownership to the steered RPC, retire any completion of the superseded pre-steer RPC without settling, and settle once the steered RPC completes.

## DEC.02: Block-level coalescing of ACP streaming chunks

- **Context**: `internal/controller/watch/history.go` renders one `◆ Answer` or `◇ Thinking` entry per `Output` event and deduplicates the final settled `Response` against `strings.Join(h.answer, "\n")`. Both `pi` and `codex` emit logical block-level `Output` events rather than per-token deltas.
- **Decision**: Coalesce contiguous `agent_message_chunk` (`text`) and `agent_thought_chunk` (`thinking`) frames in `internal/driver/acp` into logical buffers and flush on content-kind transition (such as `thinking` to `text` or `text` to `tool_call`), on step boundary (`usage_update`), and immediately before `TurnSettled`. On `profile: antigravity`, apply retry-notice filtering (`⚠ Model produced invalid output.`) and failure-notice inspection to coalesced text blocks before emitting `Output`, preventing premature leakage of retry/error notices into `text` history and ensuring clean `watch` rendering and deduplication.

## DEC.03: Two-phase `internal/app` wiring and post-bind `acp-logs` sweep

- **Context**: `app.LoadConfig` constructs stateless driver config decoders before `cfg.StateDir` is loaded, while `app.New` initializes the runtime with `cfg.StateDir`, opens SQLite, and binds the loopback TCP listener.
- **Decision**: Mirror `tmux.New` by passing `logsDir` (`filepath.Join(cfg.StateDir, "acp-logs")`) into `acp.New(logsDir, acpProfiles())` while sharing one stateless `acpProfiles()` factory between `app.LoadConfig` and `app.New`. Sweep stale files in `<state_dir>/acp-logs` during `app.New` only after `repository.New` and loopback TCP `listen` succeed, so a second daemon that fails to bind the port cannot delete live log files belonging to a running daemon.

## DEC.04: Lazy session initialization under `submitCtx` and `Interrupt` deadline ceiling

- **Context**: In `internal/usecase/session`, `Launch` runs under long-lived `handleCtx`, whereas `Submit` runs under `submitCtx` (which `Stop` cancels immediately when a turn has not yet been accepted) and `Interrupt` runs under `drainCtx` with `releaseTimeout = 2s`.
- **Decision**: Perform ACP `initialize` + `session/new` lazily on first `Submit` (under `submitCtx`, matching `internal/driver/codex`) and `initialize` + `session/resume`/`session/load` inside `ConfirmResume` (under `resumeCtx`). Bound `Interrupt` by the lesser of caller `ctx` deadline and the driver's cancellation deadline; if the peer fails to settle within that bound, terminate the subprocess and its process tree immediately so no orphaned process remains.

## DEC.05: Source-compatible `common.StartProcess` opt-in and `reap()` ordering

- **Context**: `pi_rpc` and `codex_app_server` are out of scope for changes, while `acp` requires opt-in launch-marker process-tree teardown shared with `tmux`.
- **Decision**:
  1. Promote the OS-aware launch-marker process-tree helper from `internal/driver/tmux` to `internal/driver/common` (parameterized by launch marker key/value and excluded PIDs), fixing the grace-vs-parent context timeout handling so `SIGKILL` is always sent to surviving owned processes even if the parent context expires during the `SIGTERM` grace wait.
  2. Extend `common.StartProcess` with variadic `opts ...ProcessOption` (such as `WithLaunchMarkerTeardown()`), keeping all existing `pi` and `codex` call sites unchanged.
  3. In `common.Process.reap()`, run the bounded launch-marker descendant sweep after `cmd.Wait()` and `signalGroup(SIGKILL)` and before waiting on `<-stderrDone`, so detached descendants holding stderr pipes are terminated before the 1s `exitDrain` wait.

## DEC.06: Failure `Diagnostic` emission before `TurnSettled`

- **Context**: In `internal/usecase/session/transitions.go`, `actor.settle` invokes `a.finishQueued` without `a.commitObservation` when `a.queued == true`, which would drop diagnostics attached only to `TurnSettled.ProgressBatch`.
- **Decision**: Emit Antigravity failure `Diagnostic` records as an `Output` event immediately before publishing `TurnSettled` so failure diagnostics are always persisted regardless of steering queue state.

## DEC.07: Managed-agent filename prefix and `ifaceguard` conformance

- **Context**: `solution.md` specifies the ACP managed-agent prefix `subfleet-acp-<role>-<hash>.md`. Inspection of `internal/driver/tmux` confirmed that `tmux.Prune` only removes files recorded in its own `s.installed` map (created exclusively via `os.Link` by `tmux.Materialize`), and `tmux`'s `managedName` regex is only used to validate saved `tmux` snapshots.
- **Decision**: Retain `subfleet-acp-<role>-<hash>.md` as specified in `solution.md` (strictly tracking daemon-created files in `acp`'s own installed map with `os.SameFile` + SHA-256 verification). Follow `ifaceguard.cfg` strictly across all new packages: name profile registration constructors `Registration()` (concrete return type) and add explicit `var _ Interface = ...` compile-time assertions for every implementation.

## DEC.08: Specification synchronization note

- **Context**: `prd.md` lists `QST.01` and `QST.02` in Open Questions, both of which were resolved via isolated live probes on `agy 1.5.25` and documented as closed in `solution.md`.
- **Decision**: Keep `prd.md` unchanged per the validated-documents boundary in `target-picture.md` and follow the resolved answers recorded in `solution.md`.
