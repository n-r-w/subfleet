# Implementation Decisions: ACP Driver

This document records implementation-level decisions made within the confirmed boundaries of `target-picture.md` while keeping the validated specifications (`problem.md`, `terms.md`, `prd.md`, `solution.md`) intact.

## DEC.01: Concurrent steering error handling within `usecase/session` event contract

- **Context**: `solution.md` describes steering a running ACP turn by publishing `SteeringQueued` on dispatch and later transferring ownership via `SteeringDelivered` on a step boundary. In `internal/usecase/session`, `SteeringFailed` is a durable domain event synthesized by `actor.settle` / `actor.finishQueued` (not a `DriverEventKind`), and emitting `SubmissionRejected` after `SteeringQueued` has committed (`a.queued == true`, `a.startReply == nil`) either leaves `a.queued` stuck `true` (with `RefusalError`) or fails the running turn immediately (without `RefusalError`).
- **Decision**: Keep `internal/usecase/session` unchanged and map ACP steering outcomes strictly onto its existing `DriverEventKind` transitions:
  1. If writing the concurrent steer `session/prompt` request fails synchronously before `SteeringQueued` is published, emit `SubmissionRejected` wrapped in `session.RefusalError` so the running turn continues undisturbed.
  2. Once `SteeringQueued` is published, if the steer RPC fails asynchronously with a JSON-RPC error before `SteeringDelivered`, clear pending steer tracking in the ACP handle (so later step boundaries do not emit `SteeringDelivered`), emit an `Output` event with `Kind: Diagnostic` containing the exact steer RPC error, and allow the original prompt to finish normally. When the original prompt completes and emits `TurnSettled`, `actor.settle` sees `a.queued == true` and atomically commits the original turn's outcome together with `SteeringFailed` for the unconfirmed steer and detaches cleanly.
  3. If the pre-steer prompt finishes before `SteeringDelivered`, emit `TurnSettled` so `actor.settle` commits the prior turn and `SteeringFailed` for the queued steer.
  4. If a step boundary (`usage_update`) arrives while the steer is pending, emit `SteeringDelivered`, transfer active prompt ownership to the steered RPC, retire any completion of the superseded pre-steer RPC without settling, and settle once the steered RPC completes.
- **Accepted limitation**: Keeping `internal/usecase/session` unchanged means that in the rare case of an asynchronous steer RPC rejection after `SteeringQueued` committed and before `SteeringDelivered`, `actor.settle` passes only Turn 1's `result.Failure` to `finishQueued`, so Turn 2's `View.Failure` reports `steering_delivery_unconfirmed` (`Uncertain: true`) while the exact steer RPC error is preserved in durable `Diagnostic` history (and if Turn 1 is stopped before completion, `queuedFailure` settles Turn 2 as `Stopped`); additionally, `a.queued` remains `true` until Turn 1 finishes.

## DEC.02: Block-level coalescing of ACP streaming chunks

- **Context**: `internal/controller/watch/history.go` renders one `◆ Answer` or `◇ Thinking` entry per `Output` event and deduplicates the final settled `Response` against `strings.Join(h.answer, "\n")`. Both `pi` and `codex` emit logical block-level `Output` events rather than per-token deltas.
- **Decision**: Coalesce contiguous `agent_message_chunk` (`text`) and `agent_thought_chunk` (`thinking`) frames in `internal/driver/acp` into logical buffers and flush on content-kind transition (such as `thinking` to `text` or `text` to `tool_call`), on step boundary (`usage_update`), and immediately before `TurnSettled`. On `profile: antigravity`, apply retry-notice filtering (`⚠ Model produced invalid output.`) and failure-notice inspection to coalesced text blocks before emitting `Output`, preventing premature leakage of retry/error notices into `text` history and ensuring clean `watch` rendering and deduplication.

## DEC.03: Two-phase `internal/app` wiring and driver-owned post-bind `acp-logs` sweep

- **Context**: `app.LoadConfig` constructs stateless driver config decoders before `cfg.StateDir` is loaded, while `app.New` initializes the runtime with `cfg.StateDir`, opens SQLite, and binds the loopback TCP listener. `solution.md` mentions injecting `<state_dir>/acp-logs` into the Antigravity profile registration and sweeping stale files on daemon startup.
- **Decision**: Mirror `tmux.New` by passing `logsDir` (`filepath.Join(cfg.StateDir, "acp-logs")`) into `acp.New(logsDir, acpProfiles())` (which passes `logsDir` to profiles that opt into private diagnostic logs) so one stateless `acpProfiles()` factory serves both `app.LoadConfig` and `app.New`. Place the stale-file sweep in a driver-owned startup method on the ACP service, invoked by `app.New` only after `repository.New` and loopback TCP `listen` succeed so `internal/app` performs no filesystem I/O directly and a second daemon failing to bind the port cannot delete live log files belonging to a running daemon.

## DEC.04: Lazy session initialization under `submitCtx` and single-owner subprocess teardown

- **Context**: In `internal/usecase/session`, `Launch` runs under long-lived `handleCtx`, whereas `Submit` runs under `submitCtx` (which `Stop` cancels immediately when a turn has not yet been accepted). During stop/release (`actor.releaseHandle`), `usecase/session` calls `handle.Interrupt(drainCtx)` with `releaseTimeout = 2s`, cancels `handleCtx`, and then unconditionally calls `handle.Close()`. Calling `common.Process.Close()` twice returns `os.ErrClosed`, which would transition a cleanly stopped session into `state.Error`.
- **Decision**: Perform ACP `initialize` + `session/new` lazily on first `Submit` (under `submitCtx`, matching `internal/driver/codex`) and `initialize` + `session/resume`/`session/load` inside `ConfirmResume` (under `resumeCtx`). Keep `handle.Close()` (guarded to be idempotent) as the single owner of subprocess and process-tree termination (matching `codex` and `pi`). `Interrupt(ctx)` only sends `session/cancel` and drains frames up to the lesser of caller `ctx` deadline and the driver's cancellation deadline, letting `handle.Close()` perform teardown immediately afterward.

## DEC.05: Shared `internal/driver/common` primitives (process-tree teardown, log-tail reader, and managed-definition store)

- **Context**: `pi_rpc` and `codex_app_server` are out of scope for changes, while `acp` and `tmux` both need OS-aware launch-marker process-tree teardown, bounded offset log-tail reading, and atomic symlink-safe managed agent `.md` definition storage/pruning.
- **Decision**:
  1. Promote the OS-aware launch-marker process-tree helper from `internal/driver/tmux` to `internal/driver/common` (parameterized by launch marker key/value and excluded PIDs), fixing the grace-vs-parent context timeout handling so `SIGKILL` is always sent to surviving owned processes even if the parent context expires during the `SIGTERM` grace wait.
  2. Extend `common.StartProcess` with variadic `opts ...ProcessOption` (such as `WithLaunchMarkerTeardown()`), keeping all existing `pi` and `codex` call sites unchanged.
  3. In `common.Process.reap()`, run the bounded launch-marker descendant sweep after `cmd.Wait()` and `signalGroup(SIGKILL)` and before waiting on `<-stderrDone`, so detached descendants holding stderr pipes are terminated before the 1s `exitDrain` wait.
  4. Promote the bounded offset log-tail reader from `internal/driver/tmux/antigravity` into `internal/driver/common`.
  5. Promote the protocol-agnostic atomic managed-definition file store (`os.Link`, symlink defense, `os.SameFile` + SHA-256 verification, pruning) from `internal/driver/tmux` into `internal/driver/common`, parameterized by filename prefix (`subfleet-` for `tmux`, `subfleet-acp-` for `acp`), so `tmux` and `acp` share one implementation without ~250 lines of duplication.

## DEC.06: Failure `Diagnostic` emission before `TurnSettled`

- **Context**: In `internal/usecase/session/transitions.go`, `actor.settle` invokes `a.finishQueued` without `a.commitObservation` when `a.queued == true`, which would drop diagnostics attached only to `TurnSettled.ProgressBatch`.
- **Decision**: Emit Antigravity failure `Diagnostic` records as an `Output` event immediately before publishing `TurnSettled` so failure diagnostics are always persisted regardless of steering queue state.

## DEC.07: Managed-agent prefix, optional profile capabilities, and `ifaceguard` conformance

- **Context**: `solution.md` specifies the ACP managed-agent prefix `subfleet-acp-<role>-<hash>.md`. Inspection of `internal/driver/tmux` confirmed that `tmux.Prune` only removes files recorded in its own `s.installed` map (created exclusively via `os.Link` by `tmux.Materialize`), and `tmux`'s `managedName` regex is only used to validate saved `tmux` snapshots. Furthermore, `generic` and future simple ACP profiles need neither managed definition files nor private diagnostic log files.
- **Decision**: Retain `subfleet-acp-<role>-<hash>.md` as specified in `solution.md` using the shared `common` managed-definition store (`DEC.05`). Model optional managed-definition rendering and optional per-launch diagnostic log file preparation/cleanup as optional capability interfaces or optional registration hooks on the ACP profile contract so `internal/driver/acp/generic` carries no empty no-op stubs. Follow `ifaceguard.cfg` strictly across all new packages: name profile registration constructors `Registration()` (concrete return type) and add explicit `var _ Interface = ...` compile-time assertions for every implementation.

## DEC.08: Specification synchronization note

- **Context**: `prd.md` lists `QST.01` and `QST.02` in Open Questions, both of which were resolved via isolated live probes on `agy 1.5.25` and documented as closed in `solution.md`.
- **Decision**: Keep `prd.md` unchanged per the validated-documents boundary in `target-picture.md` and follow the resolved answers recorded in `solution.md`.

## DEC.09: Launch-marker process-tree teardown boundary (accepted limitation)

- **Context**: Behavior assessment of `UNT.01` (`FND.01`) noted that a detached child process that both creates a new POSIX session/process group AND explicitly strips/replaces its entire inherited environment (removing the launch marker) can survive `common.Process.Close()` without error.
- **Decision**: Reject adding an OS-specific out-of-band containment mechanism (such as cgroups or job wrappers) and accept the launch-marker boundary established in `solution.md` Section 5. Standard POSIX child processes (child MCP servers, shell commands) inherit their parent environment and are terminated cleanly by `-pgid` and launch-marker descendant sweeping; adding cross-platform kernel containment for env-scrubbing detached daemons would exceed scope and overengineer a local developer tool.

## DEC.10: Rejected optional test-polish findings in `UNT.02`

- **Context**: Code-quality assessment of `UNT.02` raised two optional test-style findings in `internal/config/catalog_test.go` (`FND.01`: narrowing `.AnyTimes()` to `.Times(1)` on the mock decoder; `FND.02`: collapsing blank-profile table rows).
- **Decision**: Rejected both optional findings as low-impact test polish that would require another edit/verification cycle without improving coverage or catching any defect.

## DEC.11: Steering delivery boundary and turn-output retention in `UNT.03`

- **Context**: Behavior assessment of `UNT.03` raised `FND.11` / `QST.01` (whether a steer RPC completing with `end_turn` before a `usage_update` step boundary confirms steering delivery) and `QST.02` (unbounded turn-output accumulation across multiple 16 MiB frames).
- **Decision**:
  1. Keep `usage_update` as the step boundary for `SteeringDelivered` in `UNT.03` (`generic` disables concurrent steering); validate early steer-reply semantics against Antigravity's protocol behavior in `UNT.04`.
  2. The original 16 MiB frame bound now applies only to outgoing managed ACP prompts. Read incoming stdout records through LF, as in Codex and Pi, without truncating records or imposing a total turn-output cap.

## DEC.12: Round 2 `UNT.03` behavior-assessment dispositions

- **Context**: Round 2 behavior assessment of `UNT.03` raised five items: `systemPrompt` JSON shape, symlinked `cwd`, `WriteFrame` ignoring `os.ErrNoDeadline`, `session/set_config_option` value-type / missing options, and stalled-resume / stderr E2E assertions.
- **Decision**:
  1. **Accepted & fixed**: Updated standard ACP v1 `systemPrompt` to the exact specification schema `{"mode":"append","content":[{"type":"text","text":"..."}]}` (verified against `agentclientprotocol.com/protocol/v1/session-setup`), removed `os.ErrNoDeadline` suppression in `WriteFrame` (matching `internal/driver/codex`) with finite deadlines on all writes, treated empty `configOptions: []` as absent for legacy fallback, and added stalled `session/resume` + Operator stderr assertions in `stalled_recovery.jsonc`.
  2. **Rejected (verified against primary sources)**:
     - Symlinked `cwd` on `session/new`: `internal/usecase/session/start.go` (`prepareStart`) already canonicalizes `req.CWD` via `s.dirs.ResolveWorkingDirectory` into `LaunchRequest.PhysicalCWD` before calling any driver (matching `pi`, `codex`, and `tmux`).
     - `type` field on `session/set_config_option` and unadvertised optional selectors: per `agentclientprotocol.com/protocol/v1/session-config-options`, `type` is only sent for `boolean` config options (not `select` options like `model`, `thought_level`, `mode`), and skipping unadvertised optional controls matches `FRQ.02` ("where supported") and ACP graceful degradation.

## DEC.13: `UNT.04` behavior-assessment dispositions and accepted boundaries

- **Context**: Behavior assessment of `UNT.04` raised `FND.01`-`FND.08`, two rare risks (`common.ManagedDefinitionStore` map race and retry notice without separator), and three open questions (`QST.01` `agents_dir` vs `--gemini-dir`, `QST.02` early steer reply before `usage_update` and steer log cutoff, `QST.03` `session/resume` omitting reasoning option).
- **Decision**:
  1. **Accepted & fixed**: Applied `FND.01`-`FND.08` and added `sync.Mutex` synchronization to `common.ManagedDefinitionStore` (`Record`, `Empty`, `Prune`) to eliminate concurrent cold-launch restore data races.
  2. **Accepted boundaries (no live real-`agy` runtime probe per `target-picture.md` boundaries)**:
     - `agents_dir` continues to default to `~/.gemini/config/agents` independently of `--gemini-dir`, matching `solution.md` Section 2 and `tmux/antigravity`.
     - Concurrent steering continues to transfer turn ownership on `usage_update` (keeping the turn log offset stable across steering without discarding early log bytes) per `DEC.11` and `docs/artefacts/antigravity-acp-drivers-analysis.md` line 122.
     - `session/resume` option re-application continues to use standard category/ID lookup (`DEC.12`), matching `agy 1.5.25`'s advertised `category: "thought_level"`.
     - A retry notice concatenated directly into the same text chunk without a newline or step boundary is accepted without blanket substring stripping of ordinary assistant chunks.

## DEC.14: Rejected optional JSONC duplication finding in `UNT.04`

- **Context**: Code-quality assessment of `UNT.04` raised optional finding `FND.03` noting that four Antigravity JSONC cases repeat expected payload values in both a `Verify` step and `assert.response`.
- **Decision**: Rejected as low-impact test-style polish that keeps the `itestkit` case assertions explicit and self-contained.

## DEC.15: `UNT.04` follow-up (`ae5f0f0`) assessment dispositions

- **Context**: Round 2 verification of `UNT.04` follow-up fixes (`ae5f0f0`) confirmed all five strongly recommended findings (`FND.02`, `FND.05`, `FND.06`, `FND.07`, `FND.09`) resolved and noted two remaining minor test-scope items in `FND.08` (idle-TTL expiration with private log cleanup, and isolating daemon `PATH` in addition to backend `PATH`); follow-up `code-quality` raised two optional items (`FilterBlock` test helper and one JSONC `Verify` payload repetition).
- **Decision**:
  1. Accepted the two minor `FND.08` test-scope notes without adding further harness complexity: idle-TTL expiration closes through the same `releaseHandle` -> `handle.Close()` path already proven by stop/shutdown tests, and `internal/driver/acp` never imports `internal/driver/tmux` or invokes `tmux`.
  2. Rejected both optional follow-up code-quality findings as low-impact test-style polish.
