# Technical Solution: Any-Only Subagent Wait and Single-Delivery Result Semantics

## Problem Statement

See [prd.md](prd.md) and [mockup.html](mockup.html).

`subagent_wait` currently supports a `mode` (`"all"` / `"any"`) parameter defaulting to `"all"` and performs stateless reads from SQLite, causing two operational problems:
- Blocking for the slowest sibling in `"all"` mode increases idle latency, delays failure handling, and raises timeout and prompt-cache expiration risk.
- Calling `subagent_wait` again on an already-finished session replays the full turn result instead of waiting for remaining active siblings or reporting the session inactive.

Additional design constraints verified against the current codebase:
- Stopped unaccepted follow-ups (`CandidateStop`, recorded via `execution_attempts.stopped_by`) have no row in `turn_results`; their result identity is `(session_id, attempt_id)` (`ResultAttempt`).
- Resident actors currently do not maintain `delegation.View.ResultAttempt` across `CreateSession`, `AcceptPrompt`, or `UnconfirmedSteering`, whereas cold reads populate it via `viewrow.Columns`.
- `usecase/status.Service` currently holds only read-only `inspection.Service` (`db.Reader`) and `usecase/live.Service`; atomic single-delivery claiming requires transactional writes on `db.writer` without violating Clean Architecture dependency direction.
- Live SQLite write faults (`live.Service.faults`) may occur when only a specific table/event write failed (for example, `session_events` trigger rollback) while `execution_attempts` remains writable; delivery state must have a single durable authority across restarts.
- MCP `subagent_stop` has four execution paths (cold stop, cold-load stop, resident suspended/error stop, and active/idle handle release), while operator Web UI stop (`stopped_by: "user"`) shares `execution.Service.control` and must NOT consume parent delivery.
- Web Monitor (`GET /api/v1/web/sessions/{id}` and session SSE streams) enables `projector.SetVerifiedActions(...)`, hiding native `subagent_wait` transcript entries and rendering verified `WebAction` rows in `TranscriptView.tsx` instead of `SubagentCallBody.tsx`. Today `WebActionTarget` carries no response text.

## Proposed Solution

Remove `mode` (`Any`) end to end so `subagent_wait` always returns as soon as at least one active session settles; track durable single-delivery per attempt solely on `execution_attempts.delivered_at_ms`; enforce unread-result protection atomically inside `AdmitAttempt`; claim deliveries atomically via a narrow consumer-owned `DeliveryClaimer` interface backed by SQLite's serialized `IMMEDIATE` writer with rollback-on-contention; maintain `ResultAttempt` as a strict domain invariant across resident actor transitions; and project wait outcomes, historical responses (resolved strictly by `(session_id, attempt)`), and inactive sessions across Web Workbench, Web Monitor, and TUI `watch`.

### 1. Persistent Delivery State and SQLite Migration (`023_wait_delivery.sql`)

Add one forward-only Goose migration `internal/repository/sqlite/migrations/023_wait_delivery.sql`:
- `ALTER TABLE execution_attempts ADD COLUMN delivered_at_ms INTEGER;`
- `ALTER TABLE managed_calls DROP COLUMN wait_any;`
- `ALTER TABLE call_targets ADD COLUMN inactive INTEGER NOT NULL DEFAULT 0;`

Why `execution_attempts.delivered_at_ms` is the single durable delivery authority:
- Every deliverable outcome in Subfleet maps to a unique `(session_id, attempt_id)` represented by `delegation.View.ResultAttempt`:
  - Accepted turns, failed starts, and `SteeringFailed` map to `PromptAttempt = (SELECT max(p.attempt_id) FROM execution_attempts p WHERE p.session_id=s.id AND p.prompt_number=s.prompt_number)`.
  - Stopped unaccepted follow-ups (`CandidateStop`) have no `turn_results` row and map directly to `sessions.attempt_id`.
  - Live `WriteFault` overlays settle an uncommitted turn at `sessions.attempt_id` (`v.Version.AttemptID`), whose `execution_attempts` row already exists in SQLite.
- Storing `delivered_at_ms` solely on `execution_attempts` avoids any secondary in-memory delivery map: if a live write fault is delivered via `subagent_wait` and the daemon later restarts and reconciles that attempt to `failed` (`CommitTurn` -> `advanceAttempt`, which never clears `delivered_at_ms`), the attempt stays delivered after restart (`NRQ.01`).
- New attempts admitted via `subagent_send` (`AdmitAttempt`) insert fresh `execution_attempts` rows with `delivered_at_ms = NULL`. If a follow-up attempt is refused before acceptance without setting `CandidateStop`, `sessions.prompt_number` stays on the prior turn and `PromptAttempt` retains that prior turn's `delivered_at_ms`.

### 2. Domain Model, `ResultAttempt` Invariant, and View Projection (`internal/domain/delegation`, `internal/repository/execution/viewrow`)

- **`delegation.View` (`internal/domain/delegation/prompt.go`, `result.go`):**
  - Add `Delivered bool` (delivery state of the prompt's `ResultAttempt`) and `CandidateDelivered bool` (delivery state of `sessions.attempt_id`, used for `CandidateStop` and live `WriteFault`). Keeping delivery state on `delegation.View` keeps parent-observation semantics out of driver `execution.State`.
  - Establish a single authoritative **`ResultAttempt` invariant** across both SQLite reads and in-memory resident actor transitions (aligned at every lifecycle point from reservation onward):
    - `repository/execution.CreateSession` keeps `view.ResultAttempt = mo.None[int64]()` before acceptance or settlement (matching SQL `viewrow` prior to `turn_started_at_ms`/`outcome`).
    - `View.AcceptPrompt(number)` sets `v.ResultAttempt = mo.Some(v.Version.AttemptID)` and clears `v.Delivered = false` and `v.CandidateDelivered = false`.
    - First-attempt terminal settlement (`Fail` or `Stop` when `v.ResultAttempt.IsNone()`) sets `v.ResultAttempt = mo.Some(v.Version.AttemptID)`.
    - `View.UnconfirmedSteering(cause)` sets `v.ResultAttempt = mo.Some(v.Version.AttemptID)` and clears `v.Delivered = false`.
    - Refusals without `CandidateStop` preserve `v.ResultAttempt` (retaining the prior prompt's owner); `actor.submit` clears `a.view.CandidateDelivered = false` on `Admit`.
    - `View.Current()` projects:
      - When `v.CandidateStop.IsSome()`: `v.ResultAttempt = mo.Some(v.Version.AttemptID)` and `v.Delivered = v.CandidateDelivered`.
      - When `v.Version.AttemptID > 1 && v.Attempt.Pending() && v.Outcome.IsSome()` (shadowed pending follow-up): `v.ResultAttempt = mo.None[int64]()` and `v.Delivered = false`.
    - `View.CurrentWithFault(snapshot, includeSettled)`: when applying a live fault to an unsettled view (`applied == true`), selects **one coherent `(ResultAttempt, Delivered)` pair** matching what recovery will settle:
      - When `v.Attempt == execution.Queued || current.ResultAttempt.IsNone()` (queued steering whose recovery settles `SteeringFailed` on the candidate attempt, or first-start reservation before a prompt owner exists): sets `current.ResultAttempt = mo.Some(v.Version.AttemptID)` and `current.Delivered = v.CandidateDelivered`.
      - Otherwise (for example, a running prompt after a refused steer where `v.Version.AttemptID` advanced but `pa` still owns the running prompt): retains `current.ResultAttempt` and `current.Delivered` from the prompt owner `pa` so read marker, claim key, and recovery target always reference the exact same row.
  - Add pure helper methods on `View`:
    - `InactiveForWait() bool` (`v.Outcome.IsSome() && v.Delivered`)
    - `DeliverableForWait() bool` (`v.Outcome.IsSome() && !v.Delivered`)
- **`delegation.RejectionReason` (`internal/domain/delegation/rejection.go`):**
  - Add `UnreadResult` rejection reason for `subagent_send` when a settled visible result has not yet been delivered.
- **`delegation.Action` / `delegation.Target` (`internal/domain/delegation/action.go`):**
  - Remove `Action.Any bool`.
  - Add `Target.Inactive bool` (no UI response text is added to `domain/delegation`).
- **`viewrow` (`internal/repository/execution/viewrow/view.go`):**
  - Join the prompt-owning attempt row **once** in `CurrentResult` so `PromptAttempt` is not evaluated twice:
    ```sql
    LEFT JOIN execution_attempts pa ON pa.session_id=s.id
      AND (s.turn_started_at_ms IS NOT NULL OR s.outcome IS NOT NULL)
      AND pa.attempt_id=` + PromptAttempt + `
    ```
  - Select `pa.attempt_id` into `view.ResultAttempt`, `coalesce(pa.delivered_at_ms IS NOT NULL, 0)` into `view.Delivered`, and `coalesce(a.delivered_at_ms IS NOT NULL, 0)` into `view.CandidateDelivered`.

### 3. Unread-Result Guard on `subagent_send` (`internal/repository/execution/attempts.go`, `internal/usecase/execution/runtime.go`, `internal/controller/mcp/presentation.go`)

- Inside `repository/execution.Service.AdmitAttempt` (within its serialized `IMMEDIATE` SQLite transaction, before updating `sessions`, inserting into `execution_attempts`, or recording `activity.Effect`):
  - Read the session's current row via the shared `viewrow.Columns + viewrow.CurrentResult` projection (`viewrow.Scan`) and apply the single domain selector `view.Current().DeliverableForWait()`:
    - If `view.Current().DeliverableForWait()` is true (the visible result — whether a stopped candidate or a settled prompt — is unread): return `delegation.UnreadResult.WithDiagnostic("session has an unread result")`.
    - Because `View.Current()` evaluates `CandidateStop` exclusively before the shadowed predecessor prompt, a delivered `CandidateStop` (including on migrated pre-023 sessions whose hidden predecessor had `delivered_at_ms IS NULL`) never falsely rejects follow-up sends.
    - Running/starting sessions (`Outcome == None`) and inactive sessions (`Delivered == true`) have `DeliverableForWait() == false` and proceed normally.
- Because `actor.canSubmit(sendCommand)` runs before `AdmitAttempt`, non-resumable (`Error`) sessions still return `SessionNotResumable` and pending-steering sessions still return `PreviousMessagePending`.
- In `actor.submit` (`internal/usecase/execution/runtime.go:250`): treat `delegation.RejectionError` from `AdmitAttempt` like `mcp.ErrStaleCall` / `branch.ErrFenced` — reply via `a.replyStart(err)` and return **without** calling `a.writeFailed(...)`, leaving the session and any live handle untouched.
- In `rejectionAgentAdvice` (`internal/controller/mcp/presentation.go`): map `delegation.UnreadResult` to `"This message was not sent because the session has an unread result. Call subagent_wait before sending a follow-up."`.

### 4. Wait Observation, Atomic Claiming, Contention Rollback, and Commit Boundary (`internal/usecase/status`, `internal/repository/execution`)

#### Dependency Boundaries
- `internal/usecase/status/interfaces.go` defines:
  - `DeliveryClaim`: `{ SessionID string; AttemptID int64 }`.
  - `ErrClaimContended`: sentinel error returned when any requested claim in a batch was already delivered concurrently.
  - `DeliveryClaimer`: `ClaimDeliveries(ctx context.Context, claims []DeliveryClaim, at time.Time) error`.
- `internal/repository/execution.Service` implements `status.DeliveryClaimer` (`var _ status.DeliveryClaimer = (*Service)(nil)`). Dependency direction is `repository/execution -> usecase/status`; verified acyclic via `go list`.
- `internal/app/service.go` wires `status.New(queries, executionStore, observations, executor.Shutdown(), time.Now)`.
- `usecase/live.Service` needs no new fault-delivery map or methods.

#### Shared Conditional SQL Primitive and Atomic Claim Transaction (`repository/execution`)
- Define one repository-private helper `markAttemptDelivered(ctx, tx, sessionID, attemptID, atMs) (bool, error)`:
  ```sql
  UPDATE execution_attempts
  SET delivered_at_ms = ?
  WHERE session_id = ? AND attempt_id = ? AND delivered_at_ms IS NULL
  ```
  returning `rowsAffected == 1`.
- `ClaimDeliveries(ctx, claims, at)` executes inside one `s.db.Transact(ctx, ...)` (`MaxOpenConns(1)`, `_txlock=immediate`):
  - Calls `markAttemptDelivered` for every claim in `claims`.
  - If **any** claim returns `claimed == false`, immediately returns `status.ErrClaimContended`, rolling back the **entire** transaction so zero partial claims persist.
  - Immediately before returning `nil` from the transaction callback, checks `if err := ctx.Err(); err != nil { return err }` so a caller cancellation prior to commit rolls back all claims cleanly.
  - If SQLite itself fails to persist the claim (for example, unwritable DB during a live write fault), returns the storage error rather than returning an unpersisted result.

#### Wait Loop, Initial Classification, and Commit Boundary (`internal/usecase/status/read.go`)
Remove `Any` from `mcp.WaitRequest`; add `InactiveLocalIDs []string` to `mcp.WaitResult` and `mcpcontroller.WaitResult`.

In `status.Service.Wait(ctx, owner, req, onProgress)`:
1. Deduplicate `ids := lo.Uniq(req.LocalIDs)` once up front (preserving caller order).
2. **Loop & mandatory initial / post-contention classification:** Run at least one completed ownership and classification read initially, and one completed refresh read after any `ErrClaimContended` rollback:
   a. Subscribe before read: `wake := s.live.SubscribeChanges()`.
   b. Read owned snapshot + live fault overlay:
      - For a **mandatory** classification read (initial pass or post-contention refresh), read with the **parent `ctx`** (so observation deadline expiry mid-read cannot skip ownership validation, all-inactive classification, or refreshed `inactive_session_ids`) and evaluate `timely := s.canObserve(observation)` separately after the read completes.
      - For ordinary subsequent wakeups while waiting on active sessions, read with `observation` so a slow query during ordinary wait expiry does not extend past the deadline; if interrupted solely by `observation.Done()` while `ctx.Err() == nil`, break to timeout using `lastInactive`.
      - `selectBatch` validates every requested `id` exists under `owner` before any claiming; any missing/foreign ID immediately fails with `delegation.UnknownOwnedSession(id)` without mutating delivery state.
   c. Partition `batch` in requested `ids` order:
      - `candidates`: views with `DeliverableForWait()` (`Outcome.IsSome() && !Delivered`).
      - `inactive`: local IDs of views with `InactiveForWait()` (`Outcome.IsSome() && Delivered`).
      - `waiting`: count of views with `Outcome.IsNone()`.
      - Update `lastInactive = inactive` whenever the snapshot is timely or comes from a mandatory initial/post-contention read.
      - Track progress changes across `(LastSeq, Status, Outcome, Delivered)`.
   d. **If `len(candidates) == 0 && waiting == 0`** (all requested sessions are inactive):
      - Return immediately: `WaitResult{TimedOut: false, Results: []delegation.View{}, InactiveLocalIDs: inactive}`.
   e. **If `!timely`** (deadline expired without timely claimable candidates):
      - Break out of the loop and return timeout with `lastInactive` (never claiming newly observed post-deadline results).
   f. **If `len(candidates) > 0`** (at least one active session settled before the deadline):
      - If `changed && onProgress != nil`: emit `onProgress(observation, mcp.WaitProgress{Settled: len(candidates), Total: waiting + len(candidates)})` **before** claiming, so cancellation during progress transport cannot consume results.
      - Re-check `ctx.Err()` and `s.canObserve(observation)` right before claiming.
      - Build `claims` using checked `attempt, ok := view.ResultAttempt.Get()` (returning an explicit error if unexpectedly absent, never panicking with `MustGet()`) and call `s.claimer.ClaimDeliveries(ctx, claims, s.now())`:
        - On `errors.Is(err, ErrClaimContended)`: the reader snapshot was stale due to a concurrent `subagent_wait` or `subagent_stop`; zero rows were committed. Mark the next iteration as a mandatory post-contention refresh and `continue` immediately (without sleeping on `<-wake`!), re-reading the fresh consistent snapshot with `ctx`. If the deadline has now expired on that refresh, it returns all-inactive (if no active sessions remain) or `timed_out: true` with current `inactive_session_ids` without claiming post-deadline candidates.
        - On any other error (including `ctx.Err()`): return the error cleanly.
        - On `nil`: **server-side delivery commit point reached.** Return `WaitResult{TimedOut: false, Results: candidates, InactiveLocalIDs: inactive}` immediately with no further blocking I/O inside `Wait`.
   g. **If `len(candidates) == 0 && waiting > 0`:**
      - If `changed && onProgress != nil`: emit `onProgress(observation, mcp.WaitProgress{Settled: 0, Total: waiting})`.
      - Block on `select { case <-observation.Done(): case <-s.shutdown: return errClosing; case <-wake: }`.
3. After loop exits on deadline: check `ctx.Err()`, then return `WaitResult{TimedOut: true, Results: []delegation.View{}, InactiveLocalIDs: lastInactive}`.

Explicit commit boundary semantics (addressing cancellation):
- Cancellation before or during `ClaimDeliveries` rolls back the SQLite transaction and marks nothing delivered.
- Once `ClaimDeliveries` commits in SQLite, delivery is irreversible; `usecase/mcp.Service.WaitSubagents` journals `FinishCall` via `context.WithoutCancel(ctx)` (logging any journal error without failing the reply) and returns the claimed result to the MCP transport. Late client disconnect during transport write cannot retract a committed delivery (matching existing Subfleet mutating tools documented in `docs/mcp-contract.md:196`).

### 5. `subagent_stop` vs Operator Web UI Stop (`internal/usecase/execution`, `internal/repository/execution`)

Factor one parent-consumption rule in `usecase/execution` (`shouldConsumeStopOutcome(stoppedBy string, outcome execution.Outcome) bool`: true iff `stoppedBy == branch.Parent && (outcome == execution.Stopped || outcome == execution.Failed)`) and reuse `markAttemptDelivered` across both atomic turn commits and already-settled stops:

1. **Active turn, pending follow-up (`CandidateStop`), or drained failure during parent `releaseStop` (`actor.go`, `release.go`, `repository/execution/turns.go`):**
   - Add `ConsumeDelivery bool` to `executionuc.TurnUpdate`.
   - Gate stop-time delivery consumption explicitly at the release decision, NOT unconditionally on every error commit:
     - In `finishRelease` (`release.go`), `handle.Interrupt` and `handle.Close` have already completed before `applyDrain` or `commitRelease` commits to SQLite. Compute `consumeStop := request.reason == releaseStop && a.stoppedBy == branch.Parent && request.loss == nil && result.err == nil && result.closeErr == nil && a.storageFault() == nil` and store it on `request.consumeOnCommit`.
     - Therefore, when an interrupt fails without a terminal (`result.err != nil`, as in `stop_without_terminal`) or a handle loss/close error will cause `subagent_stop` to return an MCP tool error instead of an outcome, `request.consumeOnCommit` is **`false`** — the committed `Failed` turn stays undelivered so a subsequent `subagent_wait` can report it.
     - When `request.consumeOnCommit` is **`true`** (meaning `subagent_stop` will return a normal `{"outcome": "..."}` reply once SQLite commits): `actor.attribute(u *TurnUpdate)` sets `u.ConsumeDelivery = true` (and `u.View.Delivered = true`) for any `u.RecordsResult()` with `shouldConsumeStopOutcome(a.stoppedBy, u.View.Outcome.OrEmpty())` (covering `applyDrain` genuine `Failed`/`Stopped`, `commitStop` `Stopped`, and `finishQueued` `SteeringFailed`), leaving naturally drained `Completed` turns and all operator stops (`a.stoppedBy == branch.User`) unconsumed.
     - In `recordSubmissionFailure` (`actor.go:84-101`): when stopping an unaccepted non-steering follow-up (`a.release != nil && a.release.reason == releaseStop && u.View.CandidateStop.OrEmpty() == branch.Parent`), set `u.ConsumeDelivery = true` (and `u.View.CandidateDelivered = true`) so a concurrent `subagent_wait` observes the canceled candidate as inactive atomically before `ExecutionCommitted` wakes it.
   - In `repository/execution.Service.commitUpdate`: when `update.ConsumeDelivery` is true, resolve the target attempt (`view.Version.AttemptID` for `CandidateStop`, else `PromptAttempt` for `update.PromptNumber` so a prior refused follow-up never shifts the target) and call `markAttemptDelivered` inside the **same SQLite transaction** (before `live.ExecutionCommitted` wakes concurrent `subagent_wait` calls).
   - Set `request.consumed = true` only **after** a `CommitTurn` with `ConsumeDelivery == true` succeeds, so `commitRelease` does not execute a redundant late-consume write.
2. **Already-settled parent stops — cold stop, canceled cold-load, resident suspended/error, and idle-handle release (`control.go`, `runtime.go`, `release.go`):**
   - Add `ConsumeDelivery(ctx context.Context, sessionID string, attemptID int64, at time.Time) error` on `executionuc.SessionRepository` (implemented by `repository/execution.Service` using `markAttemptDelivered` inside `s.db.Transact`; uses `time.Now()` in `usecase/execution`, matching existing actor timestamps).
   - For cold stops and canceled cold-load stops in `enqueue` (`control.go:174-190`): return the cold `delegation.View` out of `enqueue` (releasing `s.mu` before SQLite I/O). In `control`, if `shouldConsumeStopOutcome(cmd.stoppedBy, outcome)` and `!current.Delivered`, check `attempt, ok := current.ResultAttempt.Get()` (returning an explicit error if missing) and call `s.repo.ConsumeDelivery(ctx, current.ID, attempt, time.Now())` before returning `outcome`.
   - For resident suspended/error stops (`runtime.go:161-173`): ONLY when `fault == nil && cmd.kind == stopCommand && shouldConsumeStopOutcome(cmd.stoppedBy, outcome)`, check `attempt, ok := current.ResultAttempt.Get()` and call `a.manager.repo.ConsumeDelivery(ctx, a.view.ID, attempt, time.Now())` before replying.
   - For idle-handle releases (`release.go:203-225`): ONLY when `request.consumeOnCommit && !request.consumed && a.view.Outcome.IsSome() && shouldConsumeStopOutcome(a.stoppedBy, outcome)`, check `attempt, ok := current.ResultAttempt.Get()` and call `a.manager.repo.ConsumeDelivery(ctx, a.view.ID, attempt, time.Now())` after `commitRelease` succeeds (never on idle expiry, shutdown, operator stop, or when `result.err`/`result.closeErr` already turned the stop into an error).

### 6. MCP Tool Contract and Call Journaling (`internal/controller/mcp`, `internal/usecase/mcp`, `repository/execution/call.go`, `docs/mcp-contract.md`)

- **MCP input schema & validation (`internal/controller/mcp/turns.go`, `presentation.go`, `interfaces.go`):**
  - Remove `"mode"` from `waitInputSchema` (`additionalProperties: false` rejects `"mode"` via SDK schema validation; `argumentSchema.advice` formats the safe agent hint).
  - Remove `Mode` from `waitInput`, remove `waitAll`/`waitAny`/`invalidMode`/`logKeyMode`, and remove `Any` from `mcpcontroller.WaitRequest`, `mcpuc.WaitRequest`, and `mcpuc.Invocation`.
  - Keep `readOnlyAnnotations()` (`ReadOnlyHint: true`, `OpenWorldHint: false`) on `subagent_wait` per approved product requirement (`FRQ.01`).
  - Update `waitDescription`, `sendDescription`, `stopDescription`, and `docs/mcp-contract.md` (`## subagent_wait`, `## subagent_send`, `## subagent_stop`, and the static-schema error example in `## Tool errors and operator diagnostics`).
- **MCP output (`internal/controller/mcp/turns.go`):**
  ```go
  type waitOutput struct {
      TimedOut           bool         `json:"timed_out,omitempty"`
      Results            []turnOutput `json:"results"`
      InactiveSessionIDs []string     `json:"inactive_session_ids,omitempty"`
      Notice             string       `json:"notice,omitempty"`
  }
  ```
  - Always allocate `Results` as a non-nil slice (`[]` in JSON).
  - When `len(result.InactiveLocalIDs) > 0`, populate `InactiveSessionIDs` and set `Notice` to `waitInactiveNotice = "Inactive sessions have no running task and no unread result; no response will arrive."`; omit both when empty.
- **Call journaling (`internal/repository/execution/call.go`, `internal/repository/inspection/actions.go`):**
  - `BeginCall`: stop writing `wait_any`.
  - `FinishCall`: for each `localID` in `result.InactiveLocalIDs`, execute `UPDATE call_targets SET inactive=1 WHERE call_id=? AND local_id=?`.
  - `readActions`: drop `t.wait_any` and scan `coalesce(g.inactive, 0)` into `target.Inactive`.
  - `actionAt` (`internal/repository/inspection/actions.go:90-104`, used by forward task history pages): clear `target.Inactive = false` alongside `target.Outcome` when `action.Returned.OrEmpty() > cursor`.

### 7. Operator/Web API, Web Monitor Verified Wait Projection, Transcript, Web UI, and TUI `watch`

- **TypeSpec & codegen (`api/operator/main.tsp` + `task generate`):**
  - `WebAction`: remove `any: boolean;`.
  - `WebActionTarget`: add `inactive?: boolean;` and:
    ```tsp
    @extension("x-omitempty", false)
    @extension("x-omitzero", true)
    response?: string;
    ```
    (generates `Response *string` with `json:"response,omitzero"`, distinguishing empty completed `""` from absent `nil`).
  - `TranscriptSubagentWaitResult`: add `stopped_by?: string;`.
  - `TranscriptSubagentCall`: remove `mode?: string;` and add `wait_inactive_session_ids?: string[];`.
- **Web Monitor Verified Wait Response Projection (`internal/repository/inspection`, `internal/usecase/webmonitor`, `internal/controller/web`):**
  - Keep one visible verified row in Web Monitor (`TranscriptView.tsx`) and preserve existing `SetVerifiedActions` deduplication untouched.
  - Add consumer contract key `WaitTargetKey{SessionID string; Attempt int64}` and `WaitResponses map[WaitTargetKey]string` on `webmonitor.SessionHistory` (NOT on `domain/delegation` and NOT queried by Workbench's `ReadTaskHistory`).
  - In `repository/inspection.Service.ReadSessionHistory`: within the same read transaction that reads session history and verified `Actions`, for all `subagent_wait` targets with `Outcome == Completed`, `SessionID.IsSome()`, and `Attempt.IsSome()`, resolve historical response text via:
    ```sql
    SELECT a.session_id, a.attempt_id, r.response
    FROM execution_attempts a
    JOIN turn_results r ON r.session_id = a.session_id AND r.prompt_number = a.prompt_number
    WHERE r.response IS NOT NULL AND ...
    ```
    bound strictly to `(session_id, attempt)` so later turns on the child session never alter historical wait responses and empty string `""` is preserved by map presence (never truncating session actions by native `AfterSeq`).
  - Wrap verified actions passed from `webmonitor` to `controller/web` in a controller-owned `SessionAction{Action delegation.Action; TargetResponses map[int]string}` using one shared enrichment helper across `GetSessionDetail` (`service.go`) and all stream emission sites (`stream.go`, keeping raw `delegation.Action` slices for `projector.SetVerifiedActions`), so snapshots, direct session SSE, reconnect replay, and browser task-stream/refetch paths expose consistent wait responses.
  - `controller/web/activity.go`: keep `mapActionValue` for Workbench (zero response text), and add `mapSessionActionValue` that attaches `TargetResponses` onto `WebActionTarget.Response`.
- **Transcript & TUI `watch` (`internal/usecase/transcript`, `internal/usecase/watch`, `internal/controller/watch`):**
  - `transcript/subagent.go`: remove `subagentArgMode` / `Mode` parsing (historical events containing `"mode"` are ignored cleanly without rewriting stored rows); parse `stopped_by` on `results` entries and `inactive_session_ids` into `WaitInactiveSessionIDs`.
  - Propagate `WaitInactiveSessionIDs` and `StoppedBy` through `webmonitor`, `controller/web`, `usecase/watch/history.go`, and `controller/watch/viewdata/entry.go`, removing `Mode` and `Any`.
  - In `watch/render/subagent.go` and `subagent_expanded.go`: remove `Mode` field, add `Inactive` field when `WaitInactiveSessionIDs` is non-empty, show `stopped_by` attribution (`coder: stopped by user`), and render collapsed summaries (`coder: completed · inactive: investigator`, `investigator: inactive`, `timed out · inactive: investigator`).
- **Web UI (`web/src/components/`, `web/src/utils/format.ts`, `web/src/state/taskHistory.ts`, CSS):**
  - Extract a small shared `WaitResultsList` helper rendering framed `.sf-block` result cards (`[role] [outcome/stopped_by]` + `Copy` button + capped height ~220px with `Show all (N lines)` / `Show less` toggle for tall responses, displaying `(empty response)` when `response === ""` and omitting the body when `response === undefined`), reused by both Monitor's verified wait detail view and `SubagentCallBody.tsx`.
  - **Web Workbench (`Delegation.tsx`, `workbench.css`):** compact timeline row without response bodies; header uses `Waited` / `Waiting` + `.sf-step-preview` target suffix hidden when `[open]` (title-only expanded header per `mockup.html`); status badge shows `Inactive` (muted `data-state="inactive"`), `${settled} result(s) · ${inactive} inactive`, `${settled} of ${total} results`, `Timed out`, `Canceled`, `Error`, or `Pending`; expanded meta shows `Timeout ${formatElapsed(...)}` (with `· ${inactive} inactive` on mixed timeout, removing `Any`/`All`); target lines show `Inactive` when `t.inactive`.
  - **Web Monitor (`TranscriptView.tsx`, `SubagentCallBody.tsx`, `format.ts`, `taskHistory.ts`, `styles.css`):**
    - In `TranscriptView.tsx`: render verified `subagent_wait` actions (`row.action.tool === 'subagent_wait'`) using the Monitor detail variant matching `mockup.html` (single-line title-only expanded header, compact scalar `Timeout` + optional `Timed out` tag, `Waiting targets` only for remaining non-inactive/non-settled targets, framed `WaitResultsList` with `Copy` & `Show all`, and `Inactive sessions` chips with static operator caption `"No running task or unread result."`), and suppress the expanded target preview on native `subagent_wait` panels as well.
    - In `SubagentCallBody.tsx`: remove `Mode`; for `subagent_wait`, omit duplicated `Operation`/`State` rows, use compact `Timeout` + `WaitResultsList` + `Inactive sessions` + `Waiting targets`.
    - In `format.ts` and `taskHistory.ts`: remove `mode`; add `wait_inactive_session_ids` to `hasSubagentCallBody`; do **not** carry over prior `wait_inactive_session_ids` in `combineSubagentCall` (`next.wait_inactive_session_ids` replaces previous result state rather than inheriting stale inactive IDs).

## Performance and Resource Considerations

- `ClaimDeliveries` performs one conditional primary-key `UPDATE` per newly settled candidate inside a single SQLite `IMMEDIATE` transaction, only when at least one active session has settled (never during waiting poll wakeups, all-inactive returns, or timeouts).
- `viewrow.CurrentResult` adds one correlated `execution_attempts` join for `PromptAttempt` (shared for both `ResultAttempt` and `Delivered`) and reads `delivered_at_ms` from the already-joined candidate alias `a`.
- `ReadSessionHistory` performs one batched `turn_results` lookup only for completed `subagent_wait` targets in Web Monitor session detail/stream requests; Workbench task history queries remain unaffected.
- Any-only waiting reduces average `subagent_wait` hold time when parallel subagents finish at different speeds.

## Rollout and Data Migration

- Forward-only Goose migration `023_wait_delivery.sql` runs automatically on daemon startup before serving requests.
- Existing pre-upgrade `execution_attempts` rows default to `delivered_at_ms = NULL` (undelivered) and existing `call_targets` rows default to `inactive = 0`; historical `managed_calls`, `session_events`, and `managed_events` rows are preserved without rewriting, and historical transcript entries containing `"mode"` are ignored cleanly.
- Per project policy (no backwards compatibility), callers passing `"mode"` are rejected immediately by MCP JSON Schema validation (`additionalProperties: false`).
- Downgrading to a pre-023 binary is unsupported (Goose migration check rejects older binaries against newer DB schema versions).

## Security Considerations

- `selectBatch` validates ownership of every requested `session_id` under the authenticated `owner` **before** `ClaimDeliveries` runs (including on tiny/expired deadlines), preventing cross-orchestrator probing or mutation of delivery state.
- `AdmitAttempt` validates session ownership (resolved via `control` before enqueue) and unread-result guard inside the serialized writer transaction before mutating `sessions`.
- Schema rejection of `"mode"` uses `argumentSchema.advice`, avoiding echoing unknown caller-supplied keys or values.

## Overengineering and Overspecification Considerations

- **Single delivery table (`execution_attempts.delivered_at_ms`):** Covers `turn_results`, `CandidateStop`, and live `WriteFault` without a new table or an in-memory delivery map.
- **Optimistic rollback on claim contention (`ErrClaimContended`):** Keeps read polling on the WAL reader pool while guaranteeing linearizable `(results, inactive_session_ids)` snapshots under concurrent `subagent_wait` / `subagent_stop` calls, without moving domain/fault logic into the repository.
- **Monitor-only response resolution (`webmonitor.SessionHistory.WaitResponses`):** Gives Web Monitor exact historical wait responses per `(session_id, attempt)` without adding UI fields to `domain/delegation` or inflating Workbench payloads.
- **Not forwarding MCP `notice` prose through storage/Operator API:** Human-facing UIs render static operator copy from structured `inactive_session_ids`, keeping agent-facing and human-facing copy decoupled.
- **Scoped UI changes to `subagent_wait`:** Framed response blocks (`Copy` + height cap) and expanded title-only header apply only to `subagent_wait`, leaving generic tool-call expansion refactoring out of scope.
- **Details left to implementers:** Exact CSS class naming and height-cap threshold (~10 lines / ~220px matching [mockup.html](mockup.html)), exact SQL helper decomposition inside `repository/execution` and `repository/inspection`, and individual legacy E2E test updates where tests previously relied on replaying delivered results via `subagent_wait`.

### Recorded Design Decisions and Accepted Limits

- **MCP `ToolAnnotations` kept as `readOnlyAnnotations()` (`ReadOnlyHint: true`, `OpenWorldHint: false`):** An architectural review noted that single-delivery makes repeated `subagent_wait` calls non-idempotent and recommended `writeAnnotations(true, false, false)`. This recommendation was deliberately rejected in favor of keeping `readOnlyAnnotations()` (`FRQ.01`): from the calling agent and operator's perspective, `subagent_wait` strictly observes delegated work without modifying workspace files, processes, or subagent execution, and advertising `destructiveHint: true` would misrepresent its risk profile in MCP clients.
- **Server-side delivery commit boundary (`FRQ.02`, `FRQ.04`):** Because MCP has no post-response client acknowledgment, committing `ClaimDeliveries` in SQLite is the irreversible delivery point; cancellation prior to commit rolls back cleanly, while cancellation after commit during transport write or detached `FinishCall` journaling cannot retract delivery (consistent with `docs/mcp-contract.md:196`). Similarly, on MCP `subagent_stop`, errors known before committing a turn settlement (`request.loss`, `result.err`, `result.closeErr`, `storageFault`) suppress delivery consumption (`request.consumeOnCommit == false`), whereas once a parent `CandidateStop` commits in `recordSubmissionFailure` or a drained `Failed` commits in `applyDrain` (preserving atomic `SCN.10` wakeup consistency with concurrent `subagent_wait`), a subsequent `handle.Close()` error or secondary `SessionSuspended`/`RuntimeReleased` write failure does not retract the committed delivery marker.
- **One-time upgrade cutover:** Pre-023 settled turns default to `delivered_at_ms = NULL` (undelivered) once upon upgrading; no retroactive history backfill is performed.

## Open Questions

No open questions.

## References

- [PRD](prd.md) - Approved requirements and critical scenarios.
- [Conceptual UI mockup](mockup.html) - Approved UI hierarchy and states across Web Workbench, Web Monitor Transcript, and TUI `watch`.
- [MCP tool contract](../../../mcp-contract.md) - Public MCP tool schemas and output specifications.
- [Roadmap](../../../roadmap.md) - RM19 roadmap entry.
