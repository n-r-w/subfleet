# Problem Statement

**ISS.04 · Open.** Codex CLI async user-messaging tools (`send_message_to_user_async` and `request_user_input_async`) remain callable in delegated Codex subagent sessions, causing silent loss of blockers or caveats when overwritten by a later `final_answer` and risking turn stalls when a subagent waits for an interactive reply that cannot arrive.

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `orchestrator`, `backend`, `driver`, `subagent`, `session`, `turn`), see [docs/terms.md](../../../terms.md). For Codex integration terms (`orchestrator client`, `delegated session`, `hook trust`, `CODEX_HOME`), see [codex-orchestrator/terms.md](../../features/codex-orchestrator/terms.md).

- **Async user-messaging tools**: Codex CLI native tools `send_message_to_user_async` and `request_user_input_async`, exposed when the active model advertises them in `experimental_supported_tools`. Both return `{"accepted": true}` immediately without ending the turn and emit an `agentMessage` item with `phase: "final_answer"` and `delivery: "async"`.
- **Non-interactive delegated session**: A Subfleet subagent session (`SUBFLEET_SESSION_ID` set in process environment) where the orchestrator is the sole point of contact with the user and observes subagent output only when a turn settles via `subagent_wait`.

## Context

Subfleet delegates scoped tasks from an orchestrator to isolated, non-interactive background subagents across backends (Codex, Antigravity, Pi, and ACP CLIs). The orchestrator waits for turn completion through `subagent_wait` and decides whether to reply via `subagent_send` or communicate with the user. Subfleet already enforces this boundary for Codex's synchronous `item/tool/requestUserInput` server request in `internal/infra/driver/codex/requests/server_requests.go`, immediately refusing it with `"Interactive user input is unsupported in non-interactive Subfleet sessions"`.

Newer Codex models advertise `send_message_to_user_async` and `request_user_input_async` in `experimental_supported_tools` of Codex's model catalog. Setting `features.send_message_to_user_async = false` in `$CODEX_HOME/config.toml` does not remove `send_message_to_user_async` from model requests when the model catalog lists it; only overriding `model_catalog_json` with a filtered snapshot hides it, which breaks automatic upstream model catalog updates. Meanwhile, Codex's built-in model instructions direct the model to use `send_message_to_user_async` for critical blockers, caveats, and user-facing questions, not to repeat already-sent text in `final`, and to keep blocking questions pending until a reply arrives (with `sleep_tool` enabled by default).

## Observed Problem

- PRM.01: Delegated Codex subagents can call `send_message_to_user_async` (and `request_user_input_async` if enabled), receive `{"accepted": true}` from Codex, and proceed under the false assumption that a human or parent received the message, breaking Subfleet's non-interactive delegation contract.
  - PRB.01: Silent loss of caveats, questions, or blockers. A subagent reports an important caveat, discrepancy, or question via `send_message_to_user_async`, then follows Codex's built-in no-duplication instruction and ends the turn with a brief `final_answer` (or omits the caveat from `final`). Because `internal/infra/driver/codex/settlement/turn_settled.go` ignores `delivery`, the later `final_answer` overwrites `answerText.final` and the orchestrator receives only the brief final text via `subagent_wait`. Examples: in five observed autonomous `codex exec` runs, the model called `send_message_to_user_async` unprompted to report a git snapshot discrepancy before continuing to a full final report; in a loopback `codex app-server --stdio` fixture (`codex 0.178.0`), an async message followed by a short `final_answer` disappeared from `turn/completed` (`itemsView: "summary"`), leaving only the short final message.
  - PRB.02: Potential stall on blocking questions. A subagent hits a blocker, asks a required question via `send_message_to_user_async`, receives `{"accepted": true}`, and follows Codex's built-in instruction to keep the question pending without proceeding on dependent work (using `sleep_tool`, which is `stable: true` by default). Because the orchestrator is blocked in `subagent_wait` and never sees the async message, no reply can arrive until timeout or manual interruption.
  - PRB.03: Unmarked async fallback on partial turns. When a subagent sends an async message and the turn completes without any subsequent `final_answer`, `turn/completed` (`itemsView: "summary"`) returns the `delivery: "async"` item and `turn_settled.go` treats it identically to an explicit final answer because `nativeItem` omits `delivery`.

## Affected Audience

- Orchestrators and operators delegating tasks to Codex subagents through Subfleet (regardless of whether the top-level orchestrator runs in Codex, Antigravity, Claude Code, or Pi).
- Developers relying on automatic Codex model catalog updates who cannot freeze `model_catalog_json`.

## Evidence

Verified on Codex CLI `0.178.0` (and prior capture on `0.177.4`) and Subfleet source code:

1. **Codex model catalog and built-in model instructions (`PRM.01`)**:
   - `$CODEX_HOME/models_cache.json` lists `"request_user_input_async"` and `"send_message_to_user_async"` under `experimental_supported_tools`.
   - With `features.send_message_to_user_async = false` and `tools.experimental_request_user_input.enabled = false` in `config.toml`, `request_user_input_async` is omitted from model requests, while `send_message_to_user_async` remains exposed in the top-level `functions` tool list alongside `exec` and `wait`.
   - `codex features list` reports `sleep_tool` as `stable` and `true`.
   - Codex's embedded model instructions state: use `send_message_to_user_async` for user-facing questions, blockers, and findings without ending the turn; if an answer or approval is required, keep the question pending until a reply arrives; and do not send equivalent text through both `send_message_to_user_async` and `final`.
   - Five autonomous `codex exec` rollouts recorded the model calling `send_message_to_user_async` unprompted to flag a git commit resolution mismatch and then continuing to produce its final answer.
2. **Verified `codex app-server --stdio` wire behavior (`codex 0.178.0`, loopback Responses API fixture)**:
   - Calling `send_message_to_user_async` emits `item/started` and `item/completed` for `{"type":"agentMessage","phase":"final_answer","delivery":"async","text":"..."}` and returns `{"accepted":true}` to the model.
   - Confirmed in `codex app-server generate-json-schema`: `AgentMessageThreadItem` exposes `delivery` (`"async"` or `null`).
   - On `turn/completed` (`itemsView: "summary"`):
     - When a later regular `final_answer` (`delivery: null`) is emitted, `turn.items` contains only the later `final_answer` (omitting the earlier async item).
     - When no later `final_answer` is emitted, `turn.items` contains the `delivery: "async"` item.
3. **Verified Codex `PreToolUse` hook interception (`codex 0.178.0`, loopback Responses API fixture)**:
   - A trusted `PreToolUse` command hook with matcher `^(send_message_to_user_async|request_user_input_async)$` runs only on those two tools (an `exec_command` / `Bash` call in the same turn did not trigger the hook).
   - When the hook inspects `SUBFLEET_SESSION_ID` and returns `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"..."}}`, Codex blocks the call before execution, returns `Tool call blocked by PreToolUse hook: <reason>. Tool: send_message_to_user_async` as `function_call_output`, and emits zero `delivery: "async"` `agentMessage` items.
   - When `SUBFLEET_SESSION_ID` is unset (top-level user Codex sessions), returning empty output allows the call normally (`{"accepted":true}`).
4. **Subfleet source code**:
   - `internal/infra/driver/codex/requests/server_requests.go:36-37`: refuses synchronous `item/tool/requestUserInput` for non-interactive Subfleet sessions.
   - `internal/infra/driver/codex/launch/app_server_stdio.go:126-139`: spawns `codex app-server --stdio` with `proc.AgentEnv(req.Agent, req.ID, req.Depth)`, setting `SUBFLEET_SESSION_ID`.
   - `internal/infra/driver/codex/settlement/turn_settled.go:222-285`: `nativeItem` omits `delivery`, and `answerText.record` overwrites `a.final` with each subsequent `phase == "final_answer"` item.
   - `internal/controller/hook/codex/adapter.go:28-37`, `internal/controller/hook/codex/hook.go`, and `internal/usecase/setup/codex/rules.go:70-114`: currently implement and install only `session-start` and `post-tool` hooks for Codex.

## Impact

**HIGH.**

- Delegated Codex subagents can silently drop critical caveats, blockers, or questions from the response returned by `subagent_wait` whenever a later `final_answer` overwrites the async item.
- Delegated Codex subagents asking a blocking question via `send_message_to_user_async` receive `{"accepted":true}` and can stall waiting for a user reply that Subfleet cannot deliver.

## Current State

- Subfleet installs `SessionStart` and `PostToolUse` hooks via `subfleet setup codex`, with no `PreToolUse` hook for blocking async user-messaging tools in delegated sessions.
- Delegated Codex subagents calling `send_message_to_user_async` receive `{"accepted":true}` from Codex.
- `internal/infra/driver/codex/settlement/turn_settled.go` ignores `delivery` on `agentMessage` items: async messages appear only in operator progress transcripts and are either overwritten by a later `final_answer` or silently returned as the final response if no later `final_answer` occurs.

## Desired State

Subfleet keeps its strictly turn-based, non-interactive delegation model for Codex subagents without overriding Codex's model catalog and without duplicating Codex-specific prohibitions across role prompt files:

1. **Deterministic denial via `PreToolUse` hook**: `subfleet hook codex pre-tool` denies `send_message_to_user_async` and `request_user_input_async` whenever `SUBFLEET_SESSION_ID` (`env.BoundSession`) is set, instructing the subagent to return questions, blockers, or findings in its final response to the caller; top-level user Codex sessions (`SUBFLEET_SESSION_ID` unset) remain unaffected. `subfleet setup codex` installs, trusts (`hooks.state`), and `--uninstall` removes this `PreToolUse` hook group with matcher `^(send_message_to_user_async|request_user_input_async)$`.
2. **Driver-side settlement fallback**: In `internal/infra/driver/codex/settlement/turn_settled.go`, `nativeItem` decodes `delivery`, tracks `delivery: "async"` messages separately from regular `final_answer` items (deduplicated across live `item/completed` events and `turn/completed` snapshot replay), and preserves them in the settled `response` so no async message is silently overwritten when Codex runs as a subagent backend without `subfleet setup codex` hooks installed.

## Problem Boundary

**Inside boundary:**
- Adding `pre-tool` event support (`internal/domain/client/client.go`, `internal/controller/hook/codex/`, and CLI wiring) scoped to `SUBFLEET_SESSION_ID`, with fail-open behavior when `SUBFLEET_SESSION_ID` is unset or stdin is malformed.
- Registering, trusting in `hooks.state`, and uninstalling the `PreToolUse` hook group (matcher `^(send_message_to_user_async|request_user_input_async)$`) in `subfleet setup codex` (`internal/usecase/setup/codex/` and `internal/infra/setup/codex/`).
- Decoding `delivery` and preserving `delivery: "async"` text across live observation and terminal snapshot replay in `internal/infra/driver/codex/settlement/turn_settled.go` without losing text on later `final_answer` or duplicating replayed items.
- Unit and integration tests covering `pre-tool` hook handling, `setup codex` install/uninstall with `hooks.state` trust re-keying, and Codex turn settlement for async-only and async-followed-by-final turns.

**Outside boundary:**
- Forwarding mid-turn async messages to the orchestrator during `subagent_wait` (Subfleet stays strictly turn-based across all backends).
- Overriding Codex's `model_catalog_json` (automatic upstream model catalog updates stay enabled).
- Adding Codex-specific tool prohibitions to Subfleet subagent role prompt files.
- Altering async user-messaging behavior in top-level user Codex sessions (`SUBFLEET_SESSION_ID` unset).

## Assumptions

- Codex CLI continues invoking trusted `PreToolUse` hooks matching `^(send_message_to_user_async|request_user_input_async)$` before executing either tool and honoring `permissionDecision: "deny"` with `permissionDecisionReason` (verified on Codex `0.178.0` for `send_message_to_user_async`; not yet verified with a live call to `request_user_input_async`).
- Operators who use Codex as a Subfleet subagent backend without running `subfleet setup codex` rely on the `turn_settled.go` preservation fallback; hard pre-execution blocking requires the Codex hooks installed by `subfleet setup codex`.

## Open Questions

- QST.01: How should `settlement/turn_settled.go` format the settled `response` when a turn produces both one or more `delivery: "async"` messages and a subsequent regular `final_answer` (for example, joining them in chronological order with blank lines vs. labeling the async messages)?
  - Purpose: Keep the orchestrator-facing `response` clean, unambiguous, and deduplicated across live items and `turn/completed` replay without inventing noisy framing.
  - Goal: Ensure no substantive content from an async message is lost while keeping normal turns unchanged.
  - If unanswered: Formatting choices during implementation could either obscure which text came mid-turn or clutter responses unnecessarily.
- QST.02: Should `subfleet` emit a health/readiness hint (similar to `forwardingWarning` in `internal/infra/driver/codex/forwarding.go`) when a Codex backend is configured without the Subfleet `PreToolUse` hook installed in `$CODEX_HOME/hooks.json`?
  - Purpose: Decide whether operators running Codex strictly as a subagent backend (e.g., under Antigravity, Claude Code, or Pi without `subfleet setup codex`) should be informed that pre-execution blocking is inactive and only the settlement fallback applies.
  - Goal: Balance operator visibility against keeping backend health checks minimal and non-noisy.
  - If unanswered: Operators using Codex only as a subagent backend might not realize they can enable hard blocking via `subfleet setup codex`.
