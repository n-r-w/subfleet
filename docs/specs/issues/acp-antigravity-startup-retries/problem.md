# ISS.58: Antigravity ACP startup retries lack observability, waste attempts on negative cache, and leak bridge processes

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Managed Antigravity chat**: An interactive orchestrator conversation launched and managed by the Subfleet daemon over `acp` with the `antigravity` profile (`agy acp`).
- **Model catalog startup retry**: Repeated `session/new` (or `session/resume`) calls issued before the first prompt when Antigravity returns no selectable models in `configOptions`.
- **Negative cache window**: The short period during which Antigravity's in-process `availableModels` / `loadCodeAssistResponse` cache immediately replays a recent `loadCodeAssist` failure without making a new upstream network call.
- **Managed MCP bridge (`subfleet mcp`)**: Per-session stdio MCP subprocess spawned by `agy` to connect a managed session back to the local Subfleet daemon.

## Context

When starting a managed Antigravity ACP chat, `agy` boots its language server, authenticates via OAuth, fetches `loadCodeAssist` and `fetchAvailableModels`, preloads the session's `subfleet mcp` bridge, and returns selectable models in `session/new`. Normally this completes in ~2 seconds. When `loadCodeAssist` hits a transient network failure (such as a 10-second `net/http: TLS handshake timeout`), `agy` returns a session without models and caches the failure briefly; Subfleet retries `session/new` using `startup_retry_*` until models are advertised.

## Observed Problem

- PRM.01: During prolonged Antigravity ACP startup retries, neither Web Workbench nor `subfleet.log` indicates that startup is retrying or why readiness is delayed, making a recovering 25+ second launch indistinguishable from a hang.
  - PRB.01: An operator starts a managed Antigravity chat while `loadCodeAssist` experiences a ~10.8-second TLS handshake timeout and Subfleet performs 3 startup retries (~26 seconds total). Throughout the delay, Web Workbench shows only a static `Preparing <configuration>…` progress row and a pulsing icon, while `subfleet.log` records no startup lifecycle or retry entries (only an unverified CLI version warning).
- PRM.02: Default startup retry timing wastes early attempts inside Antigravity's negative cache window and leaves tight margins against both the attempt cap and the outer managed readiness deadline.
  - PRB.02: After `loadCodeAssist` fails and `agy` caches the error, Subfleet retries at +2 s and +6 s cumulative delay; both attempts fail in milliseconds from cache, leaving only the 4th and final attempt (+14.95 s after failure) to succeed. One additional transient network error (or a slightly shorter first attempt against a 15 s cache TTL) fails chat startup with unused timeout budget, and retry cycles approaching 60 s can be preempted by the outer managed readiness timer with a generic timeout message instead of Antigravity's catalog error.
- PRM.03: Discarded fresh `session/new` attempts are never closed, leaving leaked per-attempt `subfleet mcp` subprocesses, open daemon TCP/MCP sessions, active update streams, and empty conversations in Antigravity for the entire lifetime of the chat.
  - PRB.03: After a managed Antigravity chat recovers on the 4th `session/new` attempt, the 3 discarded attempts leave 3 idle `subfleet mcp` child processes (~26 MiB RSS each, ~79 MiB total) holding `ESTABLISHED` TCP connections to the local Subfleet daemon alongside 3 conversation update streams and 3 empty (`step_count=0`) conversations in Antigravity storage until the `agy` process exits.

## Affected Audience

Operators running managed Antigravity ACP chats in Web Workbench (and operators diagnosing delayed startups via `subfleet.log`), especially under intermittent upstream TLS/network latency. Delegated Antigravity ACP subagents share the same silent `openSessionBeforePrompt` retry loop for logging and retry-timing behavior.

## Evidence

- Incident comparison in local Subfleet logs (`agy 1.6.5`, 2026-12-30):
  - Normal start (`orch-2088`, `~/.local/state/subfleet/acp-logs/antigravity-orch-2088-1655304141.log`): `session/new` received at `14:34:00.863`, `loadCodeAssist` + `fetchAvailableModels` succeeded and advertised 23 models by `14:34:03.079` (~2.2 s); live process tree has 1 `subfleet mcp` child process.
  - Delayed start (`orch-2089`, `~/.local/state/subfleet/acp-logs/antigravity-orch-2089-2212258375.log`): `session/new` #1 received at `14:56:18.940`; `Cache(loadCodeAssistResponse)` failed at `14:56:29.197` (+10.2 s) with `net/http: TLS handshake timeout`; `session/new` #1 returned empty models at `14:56:29.942`; retries #2 (`14:56:31.944`, +2.75 s after failure) and #3 (`14:56:36.053`, +6.86 s after failure) immediately replayed the cached `availableModels` error in <1 ms; retry #4 (`14:56:44.144`, +14.95 s after failure) refreshed upstream and advertised 23 models at `14:56:44.939` (~26 s total).
  - Daemon log (`~/.local/state/subfleet/subfleet.log` around `14:56:18 +03:00`): contained only `WARN unverified CLI version` (`14:56:18.866`) and zero entries for startup retries, delay cause, or managed chat readiness.
  - Live OS inspection of `orch-2089` (`agy` PID `3659343`, 17+ minutes after startup) showed 4 live `subfleet mcp --url http://127.0.0.1:7337` children (~26.2-26.5 MiB RSS each) all holding `ESTABLISHED` TCP sockets to `127.0.0.1:7337`, matching the 4 `session/new` attempts (`176ffcf1-...`, `3ac9ed63-...`, `3cbd31f2-...`, and final `1a9970dc-...`).
- Current implementation references:
  - [session.go](../../../../internal/infra/driver/acp/antigravity/session.go#L72-L127): `launchSession.OpenSession` and `openSessionBeforePrompt` run `backoff.Retry` with no `backoff.WithNotify`, no `slog` logging, no status callback, and no cleanup of discarded `session/new` sessions.
  - [config.go](../../../../internal/infra/driver/acp/antigravity/config.go#L92-L105) and [chat_actor.go](../../../../internal/usecase/execution/chat_actor.go#L196): `defaultStartupRetry` sets `MaxAttempts=4`, `InitialDelaySeconds=2`, `Multiplier=2`, `TimeoutSeconds=60`, while `chatActor.pump` enforces a concurrent `readinessTimeout = 60s` starting before `OpenSession`.
  - [TaskActivity.tsx](../../../../web/src/components/task/TaskActivity.tsx#L109-L119): while `chat.status === 'starting'`, the progress row renders static `Preparing <configuration>…`.
  - [handshake.go](../../../../internal/infra/driver/acp/handshake/handshake.go#L173-L178): `sessionCapabilities.close` advertised by `agy 1.6.5` is neither parsed nor invoked.

## Impact

MEDIUM. Operators lose visibility during multi-second startup stalls (leading to unnecessary retries or deletion of chats that are actively recovering), transient TLS blips have a high chance of exhausting all startup retries against Antigravity's negative cache, and each recovered retry cycle leaks ~26 MiB RSS and an open daemon MCP session per discarded attempt for the rest of the chat's lifetime.

## Current State

Antigravity ACP startup retries run silently inside `openSessionBeforePrompt` with defaults `2s / 4s / 8s` (4 attempts, 60 s timeout competing with `chatActor`'s 60 s `readinessTimeout`), Web Workbench displays static `Preparing <configuration>…` until completion or failure, `subfleet.log` records no startup retry events, and discarded fresh `session/new` sessions remain open inside `agy`.

## Desired State

Operators can see why a delayed Antigravity ACP startup is waiting (both in `subfleet.log` and in Web Workbench's live starting indicator without polluting durable chat history), default retry intervals avoid burning multiple attempts inside Antigravity's negative cache while staying safely inside the outer readiness budget, and discarded fresh `session/new` attempts do not leak live bridge processes or daemon connections when the peer supports session closure.

## Problem Boundary

Covers Antigravity ACP startup readiness retries (observability in `subfleet.log` and Web Workbench, retry timing/timeout alignment, and cleanup of discarded fresh `session/new` attempts). Resumed sessions (`session/resume`), Antigravity's internal `brain/` or `conversation_summaries.db` storage, and in-turn verification retries (`verification_retry_*`) are outside this problem boundary except where `session/close` must explicitly avoid closing resumed conversations.

## Assumptions

- Antigravity's negative cache TTL for failed `loadCodeAssistResponse` / `availableModels` refreshes is in the ~10-15 second range, as bracketed by `orch-2089` (`> 6.86s` and `<= 14.95s`).
- `agy 1.6.5` advertises `sessionCapabilities.close: {}` in its `initialize` response; whether `session/close` actually terminates the preloaded per-session `subfleet mcp` child process and cancels its update stream is not yet verified.

## Open Questions

- QST.01: Does calling ACP `session/close` on `agy 1.6.5` terminate the session's preloaded `subfleet mcp` subprocess and stop its conversation update stream? Obtaining this answer determines whether invoking `session/close` on discarded fresh attempts actually eliminates the ~26 MiB/attempt process and TCP-session leak; without it, adding `session/close` risks adding protocol handling without resolving the resource leak.
