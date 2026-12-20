# Technical Solution: Unified Web Workbench Headers, Explicit Wait Cancellation, and Host-Aware Wait Limits

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md) (`FRQ.01`–`FRQ.06`, `NRQ.01`–`NRQ.03`).

## Proposed Solution

The solution consists of three cohesive tracks that preserve Clean Architecture dependency inversion, acyclic package imports, and existing project conventions.

---

### Track 1: Explicit Canceled State for Journaled Calls (`FRQ.05`)

Model call cancellation as a first-class boolean on `managed_calls` and `delegation.Action` (parallel to `timed_out`), rather than writing `"context canceled"` into `session_activity.diagnostic`.

#### 1.1 Classification Rule (`internal/usecase/mcp` and `internal/controller/mcp`)

- Add `Canceled bool` to `delegation.Action` (`internal/domain/delegation/action.go`).
- Preserve shutdown cause at admission in `internal/controller/mcp/service.go`:
  - Change `admitTool` from `context.WithCancel(ctx)` to `context.WithCancelCause(ctx)` and cancel with `errors.New(shuttingDown)` inside `BeginShutdown()`.
  - **Reason:** Previously, `BeginShutdown()` canceled admitted contexts with plain `context.Canceled`, making daemon shutdown indistinguishable from caller cancellation whenever `status.Wait` returned `ctx.Err()` before hitting `<-s.shutdown`. With `WithCancelCause`, `context.Cause(ctx)` preserves the shutdown error.
- Make completion classification a private scenario decision inside `internal/usecase/mcp/call.go` (`classifyCompletion(reqCtx context.Context, wait mo.Option[WaitResult], cause error) CallCompletion`) evaluated **before** `context.WithoutCancel(ctx)`:
  - If `cause == nil`: successful completion (`Wait: wait`, `Canceled: false`, `Diagnostic: ""`).
  - If `cause == context.Canceled` (strict operation-error equality) **and** `errors.Is(context.Cause(reqCtx), context.Canceled)`: caller cancellation (`Wait: mo.None[WaitResult]()`, `Canceled: true`, `Diagnostic: ""`). This accepts both bare request cancellation and the cause that Go MCP SDK v1.9.1 wraps when it handles `notifications/cancelled`.
  - Otherwise (any typed `delegation.RejectionError` such as `StartOutcomeUnknown` / `SendDeliveryUnknown`, any typed/uncertain `execution.FailureError` whose cause wraps cancellation, any joined multi-error, `status.errClosing`, or a `BeginShutdown()`-canceled request whose `context.Cause(reqCtx)` is the shutdown error): real failure (`Wait: mo.None[WaitResult]()`, `Canceled: false`, `Diagnostic: diagnosticError.Error()`, using the shutdown cause when `cause == context.Canceled`).
  - **Reason for strict operation-error equality:** `execution.FailureError` (for example, a stop interrupting a dispatched follow-up) and `errors.Join(...)` unwrap `context.Canceled` without being `delegation.RejectionError`. Strict equality guarantees uncertain side effects and mixed failures are never hidden as ordinary cancellations.
- Replace the multi-argument `CallJournal.FinishCall` signature in `internal/usecase/mcp/interfaces.go` with one `CallCompletion` aggregate:
  ```go
  // CallCompletion captures the mutually exclusive terminal disposition of one journaled call.
  type CallCompletion struct {
      Wait       mo.Option[WaitResult]
      Canceled   bool
      Diagnostic string
  }
  ```
  - `WaitSubagents` passes `mo.Some(result)` on success; `StartSubagent`, `SendSubagent`, and managed workflow mutations pass `mo.None[WaitResult]()`.
  - `repository/execution` remains purely storage-focused with zero error-classification logic.

#### 1.2 Storage and Migration (`internal/repository/sqlite`, `execution`, `inspection`)

- Add SQLite migration `internal/repository/sqlite/migrations/021_call_canceled.sql`:
  ```sql
  ALTER TABLE managed_calls ADD COLUMN canceled INTEGER NOT NULL DEFAULT 0;
  ```
- In `internal/repository/execution/call.go` (`FinishCall(ctx, id, completion)`):
  - Single transaction:
    - If `completion.Canceled`: `UPDATE managed_calls SET canceled=1 WHERE id=?` and append `session_activity` `tool_result` with empty diagnostic (`NULL`).
    - Else if `completion.Diagnostic != ""`: append `tool_result` with `completion.Diagnostic` (no wait/target updates).
    - Else if `wait, ok := completion.Wait.Get(); ok`: existing `timed_out` and `call_targets` updates and `tool_result` with empty diagnostic (`NULL`).
    - Else (non-wait success): append `tool_result` with empty diagnostic (`NULL`).
- In `internal/repository/inspection/actions.go`:
  - Select `t.canceled` into `Action.Canceled` (only verified delegation actions `start`, `send`, `wait` project into `WebAction`; managed workflow mutations share the storage rule without widening the verified delegation set).
  - In `actionAt(...)` (forward stream projection before the `Returned` cursor): clear `action.Canceled = false` alongside `Returned`, `Diagnostic`, and `TimedOut`.

#### 1.3 Operator API (`api/operator/main.tsp` and `internal/controller/web`)

- Add `canceled?: boolean;` to `model WebAction` in `api/operator/main.tsp`.
- Run `task generate` to regenerate `openapi.yaml`, `types.gen.go`, `webapi/server.gen.go`, and `web/src/api/schema.gen.ts`.
- In `internal/controller/web/activity.go` (`mapAction`): set `Canceled: new(true)` when `a.Canceled` is true (`nil` otherwise).

---

### Track 2: Universal Host-Aware `subagent_wait` Timeout Policy (`FRQ.06`, `NRQ.01`)

Keep the wait timeout rule in `domain/delegation`, managed binding propagation in `usecase/execution` + `usecase/orchestrator` + `usecase/mcp`, MCP JSON Schema and error formatting in `controller/mcp`, and host-specific numeric ceilings strictly inside `infra/driver/*`.

```text
infra/driver/acp/antigravity (150s)  ─┐
infra/driver/codex (3540s)           ─┼─▶ WaitLimitedDriver.ManagedWaitLimit(prepared)
infra/driver/pi (3540s)              ─┘         │
                                                ▼
usecase/execution/chat_handle.go ──▶ ManagedProof.SetWaitLimit(maxWait)
                                                │ updates live s.listings[attempt]
                                                ▼
usecase/orchestrator/binding.go  ──▶ live bridgeListing (preserved on RetryProof)
                                                │ VerifyBinding(proof)
                                                ▼
usecase/mcp.VerifyBinding        ──▶ ManagedPrincipal{WaitPolicy: delegation.NewWaitPolicy(maxWait)}
                                                │
                  ┌─────────────────────────────┴─────────────────────────────┐
                  ▼                                                           ▼
controller/mcp (tools/list)                                   usecase/mcp (WaitSubagents)
reads principal.WaitPolicy.Default()/.Max()                   creds.WaitPolicy.Resolve(req.Timeout)
-> dynamic InputSchema (default, maximum)                     -> concrete time.Duration -> BeginCall + status.Wait
```

#### 2.1 Domain Rule (`internal/domain/delegation/wait.go`)

- Store only the optional ceiling on `WaitPolicy` so its zero value is safely unbounded and no derived state can drift:
  ```go
  // defaultWaitTimeout is the default observation window for subagent_wait when no tighter host limit applies.
  const defaultWaitTimeout = 1800 * time.Second

  // WaitPolicy defines the effective default and optional upper bound for wait timeouts.
  type WaitPolicy struct {
      max mo.Option[time.Duration]
  }

  func NewWaitPolicy(maxWait mo.Option[time.Duration]) WaitPolicy
  func (p WaitPolicy) Default() time.Duration           // min(defaultWaitTimeout, max) when bounded, else defaultWaitTimeout
  func (p WaitPolicy) Max() mo.Option[time.Duration]    // bounded ceiling when positive, else None
  func (p WaitPolicy) Resolve(requested mo.Option[time.Duration]) (time.Duration, error)
  ```
- `Resolve`:
  - `requested` is `None` -> returns `p.Default(), nil`.
  - `requested` is `Some(d)`: rejects `d <= 0` or (`max, ok := p.max.Get(); ok && d > max`) with typed domain error `WaitTimeoutError{Policy: p}`.

#### 2.2 Driver Optional Capability and Live Binding (`internal/usecase/execution`, `internal/usecase/orchestrator`, `internal/infra/driver/*`)

- In `internal/usecase/execution/managed_interfaces.go`:
  - Add optional capability interface beside `ManagedDriver`:
    ```go
    // WaitLimitedDriver is an optional ManagedDriver capability for hosts that enforce
    // a finite per-call MCP tool timeout on injected managed bridges.
    type WaitLimitedDriver interface {
        ManagedWaitLimit(prepared PreparedLaunch) mo.Option[time.Duration]
    }
    ```
- In `internal/usecase/execution/interfaces.go`:
  - Add `SetWaitLimit func(mo.Option[time.Duration])` to `ManagedProof`.
- In `internal/usecase/execution/chat_handle.go` (`openAttempt`):
  - After `prepared` is selected (covering fresh create, resume, recovery, provisional fallback, and cold reopen of previously saved records) and **before** `d.OpenManaged(...)`:
    ```go
    var maxWait mo.Option[time.Duration]
    if limited, ok := d.(WaitLimitedDriver); ok {
        maxWait = limited.ManagedWaitLimit(prepared)
    }
    if a.proof.SetWaitLimit != nil {
        a.proof.SetWaitLimit(maxWait)
    }
    ```
- In `internal/usecase/orchestrator/binding.go`:
  - Add `maxWait mo.Option[time.Duration]` directly onto `bridgeListing`.
  - `SetWaitLimit(limit)`: under `s.mu`, updates only an existing live entry in `s.listings[attempt]`, preserving `verifier` and `publish` and never recreating a retired entry.
  - `RetryProof()`: carries `old.maxWait` from the retiring listing into the replacement `bridgeListing`.
  - `VerifyBinding()`: returns `MaxWait: listing.maxWait` on `mcp.VerifiedBinding`.
- Driver implementations (with compile-time interface assertions):
  - `internal/infra/driver/acp`: optional profile interface `WaitLimitedProfile` (`ManagedWaitLimit() mo.Option[time.Duration]`) in `interfaces.go`. `acp.Service` implements `executionuc.WaitLimitedDriver` by delegating to the resolved profile.
    - `internal/infra/driver/acp/antigravity`: returns `mo.Some(150 * time.Second)` (30s margin below Antigravity 1.6.1's hardcoded 180s `callToolTimeout` on ACP-injected `mcpServers`).
    - `internal/infra/driver/acp/generic`: does not implement it (`mo.None`).
  - `internal/infra/driver/codex`: implements `WaitLimitedDriver`, returning `mo.Some(3540 * time.Second)` (60s margin below `managed_bridge.go`'s `tool_timeout_sec = 3600`).
  - `internal/infra/driver/pi`: implements `WaitLimitedDriver`, returning `mo.Some(3540 * time.Second)` (60s margin below `managed_extension.js`'s `timeout: 3600`).

#### 2.3 Usecase and MCP Controller Integration (`internal/usecase/mcp`, `internal/controller/mcp`)

- **Strict dependency inversion:**
  - `controller/mcp` owns `Usecase` and never imports `usecase/mcp`; `usecase/mcp` implements `controller/mcp.Usecase`.
  - `usecase/mcp.VerifyBinding` constructs `delegation.NewWaitPolicy(verified.MaxWait)` and sets `WaitPolicy delegation.WaitPolicy` on `controller/mcp.ManagedPrincipal`. For non-managed callers, the zero-value `delegation.WaitPolicy{}` cleanly evaluates to `Default() == 1800s` and `Max() == None`.
  - `controller/mcp` never computes wait policy rules: `filterTools` reads `principal.WaitPolicy.Default()` and `principal.WaitPolicy.Max()` to format `tools/list`, and `caller(ctx)` copies `principal.WaitPolicy` onto `Caller`.
- **SDK static default-injection fix (verified in `go-sdk@v1.9.1/mcp/tool.go`):**
  - Remove `"default": 1800` from the statically registered `waitInputSchema` in `internal/controller/mcp/turns.go` (keeping `timeout_seconds` as optional `{"type": "number", "exclusiveMinimum": 0}` and keeping `mode`'s `"default": "all"`). Omitted `timeout_seconds` arrives as `in.Seconds == nil`.
- **Dynamic `tools/list` schema (`internal/controller/mcp/prompts.go` and `turns.go`):**
  - Decorate `subagent_wait` **before** the `principal.continues(tool.Name)` early-append branch (or in a pass after filtering) so sessions with existing children never skip schema decoration.
  - Clone `*tool` and build a fresh `InputSchema` (`*jsonschema.Schema` with a fresh `Properties` map and fresh `timeout_seconds` property—never mutating shared SDK state):
    - Unbounded (`Max() == None`): `default: 1800`, no `maximum`, description states `(default 1800)`.
    - Bounded (`Max() == Some(150s)`): `default: 150`, `maximum: 150`, description states `(default 150, max 150)`.
    - Bounded (`Max() == Some(3540s)`): `default: 1800`, `maximum: 3540`, description states `(default 1800, max 3540)`.
- **Two distinct `WaitRequest` contracts:**
  - `controller/mcp.WaitRequest.Timeout` is `mo.Option[time.Duration]` (preserving omission vs explicit value at the transport boundary).
  - `usecase/mcp.WaitRequest.Timeout` (consumed by `status.Wait`) stays concrete `time.Duration`.
  - `waitInput.validate()` checks syntax/format only (non-empty `session_ids`, valid `mode`, finite positive representable float `seconds` if non-nil, rounding up with `math.Ceil` to whole nanoseconds before converting to `mo.Some(time.Duration(nanos))`).
  - `usecase/mcp.WaitSubagents` verifies owner, resolves `timeout, err := creds.WaitPolicy.Resolve(req.Timeout)` before `beginCall`, stores that concrete `timeout` in `Invocation.Timeout` (`managed_calls.timeout_ns`), and passes it to `s.status.Wait(...)`.
  - On `delegation.WaitTimeoutError`, `controller/mcp` maps it to a typed invalid-argument tool error stating the effective allowed range.
  - Update `docs/mcp-contract.md` to reflect host-bounded wait defaults and maximums.

---

### Track 3: Unified Web Workbench Headers, Wait Rendering, and AntD Theming (`FRQ.01`–`FRQ.04`, `FRQ.05` UI)

See [mockup.html](mockup.html).

#### 3.1 Chat Header and Archived State (`TaskHeader.tsx`, `ArchivedBar.tsx`, `TaskActivity.tsx`, `TaskLifecycleMenu.tsx`)

- **`TaskHeader.tsx`:**
  - Remove the `.sf-pill` status badge from `.sf-task-head-actions`.
  - Keep `.sf-task-head-actions` strictly for 26 px interactive controls:
    - Operational group (when present): `↓ Latest` (when scrolled), `Resume chat` / `Retry launch` (when recoverable), `■ Stop` (when stoppable).
    - Vertical divider `.sf-head-sep` only when both operational and lifecycle groups are present.
    - Lifecycle group (when `confirmed`, i.e., mounted):
      - Active (`!task.archived`): two direct framed 26×26 icon buttons (`Archive` and `Delete permanently`), with tooltips and accessible labels. Clicking `Archive` calls `lifecycle.item('archiveTask', task)`. Clicking `Delete permanently` calls `lifecycle.item('deleteTask', task)` when `itemHasActiveWork(task)` (`LifecycleModal`), otherwise opens `ConfirmItemDelete` (`placement="bottomRight"`) anchored to the Delete button.
      - Archived (`task.archived`): `Restore` (primary 26 px button with icon) and the same `Delete permanently` 26×26 icon button wrapped in `ConfirmItemDelete` (`placement="bottomRight"`).
  - Move non-live terminal states (`Stopped`, `Failed`, `Launch failed`, `Archived`) into `.sf-task-meta` at the leading position as `.sf-meta-state[data-tone=...]` before workflow/configuration/path/`N active`.
  - Fix `iconState` so `working` and `waiting` share one consistent active icon state (`Working`), `failed` is red, `stopped` is amber, `ready` is muted.
- **`ArchivedBar.tsx`:** Render only a quiet read-only footer strip (`Archived chat · read-only` / `Archived session · read-only`) with no buttons.
- **`TaskActivity.tsx`:** Return `'Waiting for subagents…'` in `chatProgress(snapshot)` when `chat.status === 'working'`, not preparing/dispatching, and `snapshot.task.waiting` is true. Keep `.sf-chat-progress` in one uniform muted color (`var(--sf-text-muted)`). Verify empty-history startup does not duplicate `Preparing chat…`.
- **`TaskLifecycleMenu.tsx`:** Keep `TaskLifecycleMenu` for sidebar rows (`Chats.tsx`) and keep `ConfirmItemDelete` shared across header Delete and sidebar menus with `Escape` focus restoration.

#### 3.2 Subagent Detail Header, Keyed BranchStop Wrapper, and Transcript Toolbar (`MonitorShell.tsx`, `SessionHeader.tsx`, `Stop.tsx`, `TranscriptView.tsx`)

- **Unified `Stop` button (`Stop.tsx`):** Root and branch `Stop` share the same 26 px danger button with `<span className="sf-stop-sq" aria-hidden="true" />` and concise label `Stop` (plus `Stopping…`, `Cancel`, `Retry stop`).
- **Session-keyed branch header wrapper and leaf confirmation guard:**
  - Introduce a component keyed by `key={sessionId}` so navigating between sibling subagents resets local review dialog, leaf popconfirm, and observed receipt state cleanly.
  - Place `stop.button` inside `.sf-review-actions` at top-right immediately before `← Back` (separated by `.sf-head-sep`), keeping `← Back` on the right edge closest to the Activity sidebar (Fitts's law).
  - For a leaf branch stop (`session !== undefined && preview.descendants === 0`), wrap the branch `Stop` button in a controlled AntD `Popconfirm` (`placement="bottomRight"`, `title="Stop this subagent?"`, `okText="Stop"`, `okButtonProps={{ danger: true }}`, `cancelButtonProps={{ autoFocus: true }}`, `Escape` restores focus to the `Stop` button) so an accidental click next to `← Back` cannot immediately interrupt work (`ISS.27`). Branches with active descendants (`preview.descendants > 0`) continue opening the existing scope-review `Modal`. Root chat `Stop` behavior is unchanged (leaf root stop submits directly; root with active descendants opens the scope-review `Modal`).
  - Render `stop.status` (Modal + `.sf-stop-status` live feedback) immediately below `.sf-detail-head` as a stable sibling outside the action cluster so feedback and retained-subagent recovery persist after `stop.button` disappears.
  - Keep `.sf-detail-head` and `← Back` rendered during loading, missing, wrong-owner, or external detail.
- **`SessionHeader.tsx` and `styles.css`:** Remove `.sf-detail-stop` separate row. Place `SessionStatus`, purple role tag, optional active workflow tag, backend, model/thinking, dir, and created/duration in the compact metadata strip. Keep write-fault and failure `Alert` banners inside scrollable `.sf-detail-content`.
- **`TranscriptView.tsx` and `styles.css`:** Make `.sf-transcript-toolbar` a compact quiet utility strip (`padding: 4px 12px`, subtle bottom border) with quiet text-style utility buttons (`type="text"` / `.sf-btn-quiet`, 22 px) for `Top`, `Latest`, and `Expand all` / `Collapse all`.

#### 3.3 Canceled Wait Rendering (`Delegation.tsx`)

- Outcome precedence:
  1. `action.diagnostic` -> red `Error` (`data-state="failed"`) + `Technical details`.
  2. `action.canceled` -> muted `Canceled` (`data-state="canceled"`), no `Technical details`.
  3. `action.timed_out` -> amber `Timed out` (`data-state="Waiting"`).
  4. `wait && action.returned !== undefined` -> `<N> result(s)` / `<N> of <M> results`.
  5. `action.returned === undefined && !action.effect` -> `Pending`.
- Show ` · ${results}` inside wait `<details>` when `action.timed_out || action.canceled || action.diagnostic`.

#### 3.4 Scoped Ant Design Overlay Theming (`App.tsx`, `workbench.css`)

- Keep `App.tsx`'s `ConfigProvider` using `darkAlgorithm` / `defaultAlgorithm` without duplicating `--sf-*` hex literals into global tokens.
- Apply compact component-level sizing for `Dropdown`, `Popover`, and `Modal`, and style body-portaled overlays via existing root `--sf-*` CSS variables in `workbench.css`:
  - `.ant-dropdown-menu` and `.ant-dropdown-menu-item` matching `.ant-select-dropdown` and `.sf-select-option`.
  - AntD 6.7.4 Popover/Popconfirm container `.ant-popover-container` (not legacy `.ant-popover-inner`), arrow `--ant-popover-arrow-background-color: var(--sf-surface)`, border `1px solid var(--sf-border)`.
  - `.ant-modal-content` / `.ant-modal-header` using `--sf-surface` and `--sf-border`.
- Scope calm open-trigger styling to menu triggers (`.ant-btn-text[aria-haspopup="menu"][aria-expanded="true"]`), preserving pressed filter/toggle styling.

## Performance and Resource Considerations

- `021_call_canceled.sql` adds one `INTEGER NOT NULL DEFAULT 0` column via SQLite metadata `ALTER TABLE`.
- `ManagedProof.SetWaitLimit` updates one `mo.Option[time.Duration]` field on an existing in-memory `bridgeListing`.
- `filterTools` clones `subagent_wait` with a fresh `InputSchema` per `tools/list` request (same pattern as existing `init` cloning).
- `task check` wall time will be measured against the pre-change baseline (threshold: <=10% growth).

## Rollout and Data Migration

- SQLite migration `021_call_canceled.sql` runs automatically on startup with `DEFAULT 0`. Historical rows with `diagnostic = "context canceled"` are left untouched because historical text alone cannot distinguish safe wait cancellations from uncertain side-effect commands.
- OpenAPI/TypeSpec change (`WebAction.canceled?: boolean`) is additive and generated via `task generate`; `task build-web` updates embedded frontend assets.
- Pre-existing saved managed chats immediately receive `ManagedWaitLimit` on reopen because `openAttempt` resolves it from the live `ManagedDriver`.

## Security Considerations

- No impact on authentication, authorization, secret handling, or Antigravity authentication isolation.
- `MaxWait` is resolved internally between the trusted driver and `orchestrator.Service`, never supplied by untrusted caller parameters.

## Overengineering and Overspecification Considerations

- **Avoided overengineering:** No new CLI flag or HTTP header on `subfleet mcp`; no `prepared_json` migration for `MaxWait`; no retroactive SQL rewriting of historical `"context canceled"` strings; no duplicated hex color palette in `App.tsx`; no speculative `field.Maximum` advice in `arguments.go`.
- **Left to implementer:** Exact icon components for Archive / Restore / Delete matching the 26×26 framed hierarchy, exact CSS class names for dividers and quiet transcript buttons, and exact `WaitTimeoutError` advice wording within `docs/mcp-contract.md`.

## Open Questions

None.

## References

- [problem.md](problem.md) — problem statement.
- [prd.md](prd.md) — requirements and critical scenarios.
- [plan.md](plan.md) — delivery plan.
- [mockup.html](mockup.html) — conceptual UI mockup.
- [ISS.27](../../issues/web-session-back-stop/problem.md) — prior Back/Stop adjacency issue.
