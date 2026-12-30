# Analysis Results: Antigravity ACP Startup Retry Observability, Timing, and Resource Cleanup

This analysis investigates Subfleet's behavior during prolonged Antigravity (`agy`) readiness waits on managed chat startup ([ISS.58](problem.md)), traces the event and logging path from `openSessionBeforePrompt` to `subfleet.log` and Web Workbench, evaluates retry timing and discarded-session resource leaks, and proposes a minimal, proportionate set of improvements.

## Scope

- **In scope**:
  - Observability path from `internal/infra/driver/acp/antigravity/session.go` (`openSessionBeforePrompt`) through `internal/usecase/execution`, `internal/usecase/live`, `internal/usecase/webmonitor`, `api/operator/main.tsp`, and `web/src/components/task/TaskActivity.tsx`, as well as daemon logging (`subfleet.log`).
  - Behavior of `startup_retry_*` defaults and their interaction with `agy`'s negative cache and `chatActor`'s outer `readinessTimeout`.
  - Resource impact of unclosed discarded `session/new` attempts inside `agy` and on the local Subfleet daemon.
- **Out of scope**:
  - Implementing code changes or modifying Antigravity itself.
  - Modifying durable chat transcript schemas or Antigravity's private on-disk storage (`brain/`, `conversation_summaries.db`).
  - In-turn `verification_retry_*` handling (already logged via `slog.WarnContext`).

## Key definitions and abbreviations

- **Managed chat actor (`chatActor`)**: Per-chat coordinator in `internal/usecase/execution` that runs `a.open(...)` concurrently with its event pump (`a.pump()`).
- **Ephemeral live signal (`live.Service`)**: In-memory, epoch-scoped state in `internal/usecase/live` that triggers SSE `task_changed` notifications and overlays live status onto `GetTask` without writing to SQLite.
- **`startup_retry_*`**: Antigravity ACP profile settings (`startup_retry_max_attempts`, `startup_retry_initial_delay_seconds`, `startup_retry_multiplier`, `startup_retry_timeout_seconds`) controlling pre-prompt session open retries.

## Executive Summary

Investigation of the `orch-2089` startup incident (~26 s vs ~2.2 s for `orch-2088`) and the Subfleet codebase identified three distinct gaps:

1. **Silent startup retries**: `openSessionBeforePrompt` emits neither `slog` entries nor driver status events during backoff, and Web Workbench renders a static `Preparing <configuration>…` string throughout `Starting`.
2. **Ineffective default backoff and racing timeouts**: Default delays (`2s`, `4s`, `8s`, `max_attempts=4`) fire attempts 2 and 3 inside Antigravity's negative `availableModels` cache window (`> 6.86s`, `<= 14.95s`), leaving no margin beyond attempt 4, while `startup_retry_timeout_seconds=60` races against `chatActor`'s hardcoded `readinessTimeout=60s`.
3. **Real resource leak on discarded fresh attempts**: Each failed `session/new` attempt leaves a live `subfleet mcp` child process (~26 MiB RSS) with an `ESTABLISHED` TCP connection to the local Subfleet daemon (plus an update stream and empty conversation in `agy`) for the entire lifetime of the chat.

**Impact**: MEDIUM.
**Recommended next step**: Adopt `OPT.01` (structured retry logging), `OPT.02` (ephemeral `startup_status` in Web Workbench following the `BackgroundProgress` pattern), and `OPT.03` (backoff/timeout default tuning); run the targeted `agy 1.6.5` `session/close` verification before adopting `OPT.04`; explicitly avoid the heavier alternatives listed in `OPT.05`.

## Background and Context

Antigravity ACP sessions can return from `session/new` or `session/resume` with an empty model catalog (`configOptions` lacking a model selector) when `loadCodeAssist` fails transiently on startup. [ISS.13](../acp-antigravity-resume-empty-model-catalog/problem.md) extended `openSessionBeforePrompt` to cover both fresh and resumed launches, using `github.com/cenkalti/backoff/v7` and `modelCatalogStartupError` log-tail inspection. That fix prevented submitting prompts to empty-catalog sessions, but left the retry loop opaque to operators and did not address per-attempt side effects inside `agy`.

## Method and Data Sources

- Incident ACP logs: `~/.local/state/subfleet/acp-logs/antigravity-orch-2089-2212258375.log` (problematic ~26 s start) and `~/.local/state/subfleet/acp-logs/antigravity-orch-2088-1655304141.log` (normal ~2.2 s start), plus `~/.local/state/subfleet/subfleet.log` around `2026-12-30 14:56:18 +03:00`.
- Live process and socket inspection (`ps`, `pgrep`, `ss -tpn`, `/proc/<pid>/fd`) of running `agy` processes for `orch-2089` (PID `3659343`) and `orch-2088` (PID `3631634`).
- Code inspection across ACP driver, execution usecase, live signals, webmonitor projection, Operator TypeSpec contract, and Web Workbench UI.
- **Data limitation**: Antigravity's internal negative-cache TTL and `session/close` implementation were not inspected in `agy` source; cache TTL is bounded empirically from `orch-2089` timestamps, and `session/close` cleanup behavior remains a testable hypothesis.

## Observations

- In `antigravity-orch-2089-2212258375.log`, `agy 1.6.5` advertised `sessionCapabilities: {"resume":{},"close":{},"load":{},"list":{},"additionalDirectories":{},"fork":{}}` in its `initialize` response (line 4).
- `session/new` #1 started at `14:56:18.940`; OAuth succeeded at `14:56:18.989`; `Cache(loadCodeAssistResponse)` failed at `14:56:29.197` (+10.2 s) with `Post "https://daily-cloudcode-pa.googleapis.com/v1internal:loadCodeAssist": net/http: TLS handshake timeout`; `session/new` #1 completed without models at `14:56:29.942`.
- `session/new` #2 arrived at `14:56:31.944` (+2.00 s after #1, +2.75 s after the `loadCodeAssistResponse` failure) and failed in ~107 ms (`Cache(availableModels)` replayed the TLS timeout error in <1 ms with no upstream HTTP call).
- `session/new` #3 arrived at `14:56:36.053` (+4.00 s after #2, +6.86 s after failure) and failed in ~90 ms with the same cached error.
- `session/new` #4 arrived at `14:56:44.144` (+8.00 s after #3, +14.95 s after failure), triggered fresh `loadCodeAssist` (0.4 s) and `fetchAvailableModels` (0.24 s) calls, and advertised 23 models at `14:56:44.939`.
- Every `session/new` attempt logged `Preloading 1 MCP servers of the session`, `Created conversation <uuid>`, and `Starting conversation update stream for <uuid>`.
- In `subfleet.log`, the only entry for `orch-2089` startup was `WARN unverified CLI version` at `14:56:18.866`.
- Live process inspection 17+ minutes after `orch-2089` started showed 4 running `subfleet mcp --url http://127.0.0.1:7337` children of `agy` PID `3659343` (RSS `26216`, `26300`, `26396`, `26464` KiB), each with an `ESTABLISHED` TCP socket to `127.0.0.1:7337`. By contrast, `orch-2088` had 1 `subfleet mcp` child.
- [session.go](../../../../internal/infra/driver/acp/antigravity/session.go#L72-L127) calls `backoff.Retry` without `backoff.WithNotify` and without any `slog` call or event emission.
- [retry.go](../../../../internal/infra/driver/acp/retry.go#L20-L25) logs `slog.WarnContext` for in-turn verification retries, whereas [logging.go](../../../../internal/usecase/execution/logging.go#L83-L264) logs lifecycle events only for subagent `actor`, not for managed `chatActor`.
- [chat_actor.go](../../../../internal/usecase/execution/chat_actor.go#L158-L209) runs `a.open(...)` concurrently while `a.pump()` actively reads `a.events`, and starts a hardcoded `readinessTimeout = 60 * time.Second` timer (line 196).
- [chat_events.go](../../../../internal/usecase/execution/chat_events.go#L31-L87) rejects durable `Output` events during `Starting`, while handling ephemeral `BackgroundProgressChanged` in memory via `Signals.PublishBackgroundProgress` without database writes.
- [live/background.go](../../../../internal/usecase/live/background.go#L19-L52), [task_stream.go](../../../../internal/usecase/webmonitor/task_stream.go#L292-L346), and [tasks.go](../../../../internal/usecase/webmonitor/tasks.go#L455-L470) propagate ephemeral epoch-scoped state through `watchedTaskDigest` -> SSE `task_changed` -> `GetTask`.
- [TaskActivity.tsx](../../../../web/src/components/task/TaskActivity.tsx#L109-L119) renders `Preparing <configuration>…` in `.sf-chat-progress` whenever `chat.status === 'starting'`.
- [binding.go](../../../../internal/usecase/orchestrator/binding.go#L69-L88) rotates the bridge proof on retry and deletes the old `listings` map key, while [mcp.go](../../../../cmd/subfleet/mcp.go#L44-L57) keeps its upstream HTTP session alive until its stdio pipe closes.
- [lf_jsonrpc.go](../../../../internal/infra/driver/acp/framing/lf_jsonrpc.go#L16-L37) and [handshake.go](../../../../internal/infra/driver/acp/handshake/handshake.go#L173-L178) do not parse `sessionCapabilities.close` or define `session/close`.

## Analysis and Interpretations

- **Why logs and UI stay blind during startup retries**:
  - `modelCatalogStartupError` already extracts the specific cause (`model catalog unavailable: TLS handshake timeout`) on each failed attempt, but `openSessionBeforePrompt` only returns it to `backoff.Retry`, discarding it once a later attempt succeeds. Adding `backoff.WithNotify` exposes each retry immediately with zero protocol restructuring.
  - Because `chatActor.pump()` already consumes `a.events` during `a.open(...)`, an ephemeral driver event during `Starting` can update Web Workbench live via the exact same in-memory `live.Service` -> `watchedTaskDigest` -> `task_changed` -> `.sf-chat-progress` path already proven by `BackgroundProgress`, without touching SQLite or durable chat history.
  - During Attempt 1 itself (~10.8 s before `session/new` #1 returns), Subfleet cannot observe `agy`'s internal TLS wait without continuously tailing `acp-logs` mid-RPC; visibility naturally begins once Attempt 1 completes and retries start.
  - Evidence: Code inspection of [session.go](../../../../internal/infra/driver/acp/antigravity/session.go#L72-L127), [outcome_catalog.go](../../../../internal/infra/driver/acp/antigravity/outcome_catalog.go#L21-L28), [chat_actor.go](../../../../internal/usecase/execution/chat_actor.go#L158-L209), [chat_events.go](../../../../internal/usecase/execution/chat_events.go#L31-L87), and [TaskActivity.tsx](../../../../web/src/components/task/TaskActivity.tsx#L109-L119).
- **Why default `startup_retry_*` timing is fragile against `agy`'s negative cache**:
  - With `InitialDelaySeconds=2`, `Multiplier=2`, `MaxAttempts=4`, cumulative wait times after Attempt 1 are `+2s`, `+6s`, `+14s`. Because `agy`'s negative cache TTL is `> 6.86s` and `<= 14.95s`, Attempts 2 and 3 almost certainly fail from cache, burning half the attempt budget and spawning 2 unnecessary `subfleet mcp` processes.
  - Attempt 4 (+14.95 s) succeeded on the last allowed try; a single repeat network blip or slightly faster Attempt 1 against a 15 s TTL would fail launch around 25-36 s despite a 60 s `startup_retry_timeout_seconds`.
  - Meanwhile, `startup_retry_timeout_seconds=60` matches `chatActor`'s `readinessTimeout=60s` even though `readinessTimeout` starts earlier and also covers `PrepareManaged`, `initialize`, `applyManagedSession`, and `awaitBridge`. Any retry run approaching 60 s will lose Antigravity's specific error behind the generic readiness timeout.
  - Evidence: Timestamp math from `antigravity-orch-2089-2212258375.log`, [config.go](../../../../internal/infra/driver/acp/antigravity/config.go#L92-L105), and [chat_actor.go](../../../../internal/usecase/execution/chat_actor.go#L196).
- **Why unclosed discarded `session/new` attempts are a meaningful resource leak**:
  - Empty `brain/` directories and `step_count=0` rows in `conversation_summaries.db` are minor clutter on their own (though `agy` reconciles all ~1907 summaries on boot).
  - The real cost is in-process and OS resources: each discarded managed `session/new` attempt leaves a ~26 MiB `subfleet mcp` subprocess alive with an open TCP socket and active MCP HTTP session on the Subfleet daemon, plus an active conversation update stream in `agy`, for hours until the chat exits.
  - Because `session/resume` retries reuse the user's real persisted conversation ID, any `session/close` cleanup must apply strictly to discarded **fresh** `session/new` attempts, never to `session/resume`.
  - Evidence: Live `ps`/`ss` inspection of `orch-2089` vs `orch-2088`, [managed.go](../../../../internal/infra/driver/acp/managed.go#L107-L152), and [mcp.go](../../../../cmd/subfleet/mcp.go#L44-L57).

## Hypotheses and Tests

- **Hypothesis H1 (`session/close` tears down per-session bridge processes in `agy 1.6.5`)**:
  - *Claim*: Calling ACP `session/close` with `sessionId` on a discarded fresh `session/new` session in `agy 1.6.5` terminates its preloaded `subfleet mcp` child process (closing its TCP socket to the daemon) and stops its conversation update stream.
  - *If true*: Adding best-effort `session/close` for discarded fresh `session/new` attempts eliminates the ~26 MiB/attempt process and TCP-session leak.
  - *If false*: Calling `session/close` does not free the leaked `subfleet mcp` process, so adding the RPC provides negligible value and should be skipped (relying on tuned retry delays in `OPT.03` to minimize wasted attempts instead).
  - *How to test*: Against a live `agy acp` 1.6.5 process (using a harmless dummy stdio MCP server in `session/new`), call `session/new`, verify the child MCP process is alive, send `session/close` for that `sessionId`, and observe whether the child process exits and whether the `agy` log shows stream teardown.
  - *Expected confirmation signal*: Dummy MCP child exits promptly after `session/close` returns `OK`.
  - *Falsification signal*: `session/close` returns an error or returns `OK` while the dummy MCP child remains running until `agy` exits.
  - *Effort*: Low (~10 minutes).

## Options and Trade-offs

- **OPT.01: Structured logging in `subfleet.log` for startup retries (and managed chat open lifecycle)**
  - *Approach*: Use `backoff.WithNotify` in [session.go](../../../../internal/infra/driver/acp/antigravity/session.go#L94-L127) to emit `slog.WarnContext` on each retry (`session_id`, `attempt`, `max_attempts`, `next_delay`, `error`, discarded `backend_session_id`) and `slog.InfoContext` when startup recovers after retries (`attempts`, `duration`, `backend_session_id`). Optionally add `INFO` open-ready / `WARN` open-failed logs with `duration` in `chatActor`.
  - *Pros*: Immediate root-cause visibility in `subfleet.log` for both managed chats and delegated subagents; tiny, localized change with zero API or UI surface impact.
  - *Cons*: Does not by itself inform a Web Workbench user looking only at the browser UI.
  - *Risks*: Negligible.
  - *Cost/effort*: Small.
  - *When to choose*: Always (baseline improvement).

- **OPT.02: Ephemeral live startup status in Web Workbench (reusing the `BackgroundProgress` pattern)**
  - *Approach*: Pass an optional status callback into `acp.SessionOpener` (keeping `antigravity` decoupled from `usecase/execution`); emit an ephemeral `DriverEvent` during `Starting`; store the latest status string in `live.Service` keyed by `(taskID, epoch)` and clear it on leaving `Starting` or retiring the epoch; expose optional `startup_status?: string` on `WebChat` in [main.tsp](../../../../api/operator/main.tsp#L1804); render it in the existing `.sf-chat-progress` row in [TaskActivity.tsx](../../../../web/src/components/task/TaskActivity.tsx#L116-L119) while `chat.status === 'starting'` (for example, `Retrying startup (2/4 in 4s): model catalog unavailable: TLS handshake timeout`).
  - *Pros*: Directly resolves the user-facing blind spot in Web Workbench; zero SQLite schema changes; zero pollution of durable chat transcripts; matches [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md#L91); follows an already-proven daemon-to-UI architecture (`BackgroundProgress`).
  - *Cons*: Touches multiple layers (ACP driver, `usecase/execution`, `usecase/live`, `usecase/webmonitor`, TypeSpec/generated API, `TaskActivity.tsx`); still shows static `Preparing <configuration>…` during the first ~10 s before Attempt 1 completes.
  - *Risks*: Low (strictly additive optional field; epoch-scoped invalidation prevents stale text).
  - *Cost/effort*: Medium-small.
  - *When to choose*: When live operator visibility in Web Workbench during delayed starts is desired without cluttering chat history.

- **OPT.03: Tune `startup_retry_*` defaults and decouple timeout budgets**
  - *Approach*: Raise default `startup_retry_initial_delay_seconds` from `2` to `4` or `5` (with `multiplier=2`, `max_attempts=4` -> delays `4s, 8s, 16s` summing to `+4s, +12s, +28s`, or `5s, 10s, 20s` summing to `+5s, +15s, +35s`), and ensure `startup_retry_timeout_seconds` sits cleanly below `chatActor`'s `readinessTimeout` (for example `45s` vs `60s`, or `60s` vs `75s`).
  - *Pros*: Zero added code complexity; avoids burning 2 attempts inside `agy`'s negative cache; preserves a genuine spare retry if a second transient error occurs; prevents `readinessTimeout` from masking Antigravity's specific error; immediately cuts leaked bridge processes from 3 to 1-2 even without `OPT.04`.
  - *Cons*: If a fast non-TLS boot race occurs where models appear after 1-2 s, the first retry waits 4-5 s instead of 2 s (small trade-off for a rare failure path).
  - *Risks*: Low; requires updating default-value expectations in config tests and docs (`docs/setup-prompt.md`, `docs/examples/config.full.yaml`).
  - *Cost/effort*: Small.
  - *When to choose*: Always alongside `OPT.01`.

- **OPT.04: Best-effort `session/close` for discarded fresh `session/new` attempts (conditional on H1)**
  - *Approach*: Parse `sessionCapabilities.close` in [handshake.go](../../../../internal/infra/driver/acp/handshake/handshake.go#L173-L178), add `MethodSessionClose = "session/close"` and `handshake.CloseSession`, and invoke it best-effort (bounded by `p.timeouts.Cancel = 2s`, logging failures at `WARN`/`DEBUG`) only when discarding a fresh `session/new` result before retrying (never for `session/resume`).
  - *Pros*: Eliminates the ~26 MiB RSS + open TCP/MCP daemon session leak per discarded attempt if H1 holds.
  - *Cons*: Adds a new ACP RPC method and cleanup callback wiring; useless if `agy` does not kill the per-session MCP bridge on `session/close`.
  - *Risks*: Low if strictly gated on `fresh` (`saved == ""`) and `caps.SupportsClose` with a bounded short timeout.
  - *Cost/effort*: Small-medium.
  - *When to choose*: Only after H1 confirms `agy 1.6.5` tears down the preloaded `subfleet mcp` child on `session/close`.

- **OPT.05: Heavier alternatives explicitly rejected**
  - *Durable `Diagnostic` rows in chat history*: Rejected because transient startup retries that succeed should not permanently clutter a clean chat transcript, and `chat_events.go` intentionally excludes attempt-scoped `Output` during `Starting`.
  - *Background tailing of `acp-logs` during Attempt 1*: Rejected because polling/parsing private CLI logs mid-RPC adds fragility and tight coupling to `agy` log formatting solely to explain the first ~10 s TLS wait.
  - *Direct cleanup of `brain/` or `conversation_summaries.db`*: Rejected because mutating Antigravity's private storage risks corruption and breaks encapsulation.
  - *Restarting the `agy` process on empty model catalog*: Rejected because respawning tears down and restarts all global MCP servers (`asteria`, `playwright`, `fetch`, `yandex`, `classifier`) without fixing transient upstream TLS latency.
  - *Adaptive error-specific retry state machine*: Rejected because tuning `startup_retry_initial_delay_seconds` (`OPT.03`) already handles the negative-cache window with zero extra branching.

## Recommendation

Adopt **`OPT.01` + `OPT.02` + `OPT.03`** as the core fix, verify **H1** against `agy 1.6.5` to decide whether to include **`OPT.04`**, and explicitly reject **`OPT.05`**.

- `OPT.01` and `OPT.03` provide immediate operational and reliability value with minimal code.
- `OPT.02` closes the Web Workbench user-facing visibility gap cleanly by reusing the existing `BackgroundProgress` ephemeral live-signal architecture without database migrations or transcript noise.
- `OPT.04` addresses a verified ~79 MiB / 3-socket leak in `orch-2089`, gated on confirming `agy`'s `session/close` actually reaps the preloaded MCP bridge process.

## Action Plan

1. **P1 (Verification)**: Run Hypothesis H1 check against `agy 1.6.5` to verify whether `session/close` terminates preloaded per-session MCP bridge subprocesses (resolves `QST.02`).
2. **P2 (Scope alignment)**: Confirm target scope (`OPT.01 + OPT.02 + OPT.03 + optional OPT.04` vs backend-only first) and exact backoff/timeout defaults (`QST.01`, `QST.03`).
3. **P3 (Implementation - logging & retry tuning)**: Add `backoff.WithNotify` retry logging (`OPT.01`) and update `startup_retry_*` defaults + `readinessTimeout` margin (`OPT.03`), plus unit/integration tests and config docs.
4. **P4 (Implementation - UI live status)**: Add ephemeral `startup_status` propagation through `DriverEvent`, `live.Service`, `webmonitor`, `api/operator/main.tsp`, and `TaskActivity.tsx` (`OPT.02`) with backend and Vitest/E2E tests.
5. **P5 (Conditional cleanup)**: If H1 passes, add best-effort `session/close` on discarded fresh `session/new` attempts (`OPT.04`) with unit and integration coverage verifying resumed sessions are never closed.

## Assumptions

- `agy`'s negative cache TTL for failed `loadCodeAssistResponse` / `availableModels` refreshes is <= 15 seconds (consistent with `orch-2089` recovering at +14.95 s). Will be confirmed indirectly across future logged retries.
- Existing Web Workbench SSE consumers tolerate a new optional `startup_status?: string` field on `WebChat` without breaking changes (frontend and daemon are co-deployed).

## Open Questions

### QST.01: Target scope for initial implementation

- **Purpose**: Decide whether to implement the full recommended set (`OPT.01 + OPT.02 + OPT.03`, plus `OPT.04` if H1 passes) in one pass or start with backend-only changes (`OPT.01 + OPT.03 + conditional OPT.04`) before adding the `WebChat.startup_status` API/UI field. Without this decision, implementation could either over-deliver UI/OpenAPI changes or leave the Web Workbench visibility gap unaddressed.
- **Impact**: MEDIUM.
- **Expected answer**: Selection between full set (`OPT.01 + OPT.02 + OPT.03 + conditional OPT.04`) and backend-only subset.
- **Work done so far**: Mapped all affected backend, TypeSpec, and Web Workbench layers and verified reuse of the existing `BackgroundProgress` pattern.
- **Resolution**: To be decided before creating requirements/technical solution or starting implementation.

### QST.02: Actual behavior of `session/close` in `agy 1.6.5`

- **Purpose**: Confirm whether `agy 1.6.5` terminates the preloaded per-session `subfleet mcp` child process and update stream when Subfleet sends `session/close`. Without this answer, `OPT.04` could add protocol code that does not actually stop the ~26 MiB/attempt process leak.
- **Impact**: MEDIUM.
- **Expected answer**: Verified yes/no from running the H1 probe against `agy 1.6.5`.
- **Work done so far**: Confirmed `agy 1.6.5` advertises `sessionCapabilities.close: {}` and verified 3 leaked `subfleet mcp` processes in `orch-2089`.
- **Resolution**: Run the H1 test before implementing `OPT.04`.

### QST.03: Exact default values for `startup_retry_*` and `readinessTimeout`

- **Purpose**: Select the default retry cadence (`4s / 8s / 16s` vs `5s / 10s / 20s` for `MaxAttempts=4`) and timeout separation (`startup_retry_timeout_seconds=45` vs raising `chatActor` `readinessTimeout` to `75s`). Without aligning both timers, near-60 s retry failures continue to be masked by the generic readiness timeout.
- **Impact**: LOW.
- **Expected answer**: Chosen default pair for `startup_retry_initial_delay_seconds` and timeout separation.
- **Work done so far**: Calculated exact retry timestamps against `orch-2089` and inspected both `config.go` and `chat_actor.go`.
- **Resolution**: Decide alongside `QST.01` before editing defaults and config documentation.

## References

- [ISS.58 problem statement](problem.md) - Observed symptoms, incident evidence, and problem boundary.
- [ISS.13 problem statement](../acp-antigravity-resume-empty-model-catalog/problem.md) - Prior work extending Antigravity model-catalog startup retries to fresh default-model and resumed launches.
- [UI Date, Time, Duration, Icons, Status, and Entity Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md) - Rules placing transient preparation status strictly in the bottom live progress row.
- [session.go](../../../../internal/infra/driver/acp/antigravity/session.go) - `OpenSession` and `openSessionBeforePrompt` retry loop.
- [outcome_catalog.go](../../../../internal/infra/driver/acp/antigravity/outcome_catalog.go) - `loadCodeAssist` TLS timeout detection.
- [config.go](../../../../internal/infra/driver/acp/antigravity/config.go) - `startup_retry_*` defaults and validation.
- [managed.go](../../../../internal/infra/driver/acp/managed.go) - Managed ACP open/resume flow and `resetManagedHandshake`.
- [chat_actor.go](../../../../internal/usecase/execution/chat_actor.go) - Managed chat startup goroutine, event pump, and `readinessTimeout`.
- [chat_events.go](../../../../internal/usecase/execution/chat_events.go) and [live/background.go](../../../../internal/usecase/live/background.go) - Existing ephemeral epoch-scoped live telemetry path.
- [TaskActivity.tsx](../../../../web/src/components/task/TaskActivity.tsx) - Web Workbench `.sf-chat-progress` rendering during `Starting`.
