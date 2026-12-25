# Show background command results in Web Workbench

## Definitions

See [background command results terms](terms.md).

## Context and Problem

See the [problem statement](problem.md).

## Goal

Keep every background command represented as one accurate command row in Web Workbench history that clearly distinguishes running in the background from finishing, pairs out-of-order results back to the original command with actual output and success or failure, and persists cleanly across reloads without synthesizing new turns.

## Affected Scenarios

Starting one or more background commands alongside other tool work, multiple background commands finishing out of order (including mixed success and failure and identical command strings), commands finishing across model continuations or steering within the same request, chat reload and pagination after completion, and stopping or failing a chat before a background command finishes.

## Scope and Non-Scope

In scope:
- Backend-neutral representation of a tool call running in the background across domain, persistence, inspection, Operator API, and Web Workbench timelines (managed chat and delegated subagent detail).
- Pi driver support (managed and delegated) for distinguishing `background-tools` background launches from completions and pairing `background-task-result` completion entries back to the original tool invocation.
- Antigravity tmux alignment so commands that transition to background share the same backend-neutral running-in-background state while preserving existing completion pairing and settlement behavior.
- Web Workbench display of active background state, paired completion output/status/duration on the original row, and unsettled no-result state when an attempt ends without a completion report.

Out of scope:
- Automatic orchestrator resumption and the bottom chat progress row (covered by RM41).
- ACP v2 autonomous/background work (covered by RM38) and synthetic background-process detection in drivers whose protocol does not report a separate launch and completion lifecycle.
- Backfilling historical chats recorded before this change, or exposing arbitrary backend temporary spill files outside existing file-link rules.
- Parsing assistant prose to infer command results.

## Requirements

### Functional Requirements

- [ ] FRQ.01 (Decided under delegated authority): When a backend confirms that a command has started in the background rather than finished, record it as an active background command on the original tool invocation instead of settling it as a completed tool result with launch receipt text.
- [ ] FRQ.02 (Decided under delegated authority): In Web Workbench chat and subagent timelines, distinguish a command running in the background from both a finished command and an ordinary foreground call using the active tool icon, live elapsed duration, and a concise `Background` qualifier; keep running background commands individually visible rather than folding them into a collapsed step group while still executing.
- [ ] FRQ.03 (Decided under delegated authority): When the backend reports a background command result, pair it to the original command invocation by backend task identity (not command text or completion order), even when multiple commands run concurrently, share identical command text, or finish out of order, and even across model continuations or steering within the same active request.
- [ ] FRQ.04 (Decided under delegated authority): On completion, update the original command row in place with its final success or failure status, real elapsed duration from start to completion, and actual command output (or error output on failure, and a clean empty-output indicator when the command succeeded with no output) alongside the original command arguments, clearing the `Background` qualifier.
- [ ] FRQ.05 (Decided under delegated authority): Persist the background state and paired completion result in Subfleet history so reloading, reconnecting, or paginating chat history preserves the command output and outcome without relying on the agent to repeat the output and without treating the completion event as a new user prompt, assistant turn, or standalone system turn.
- [ ] FRQ.06 (Decided under delegated authority): Ignore unrelated backend custom entries (such as automatic subagent result messages) in the background-command result matcher, and keep normal foreground commands and immediate launch failures unchanged.
- [ ] FRQ.07 (Decided under delegated authority): If the owning attempt or turn settles (for example, after Stop or terminal failure) while a background command has not reported a completion result, stop showing it as active and mark it with a calm `No result` qualifier without rendering a false completion status or folding it into a succeeded step group.

### Non-Functional Requirements

- [ ] NRQ.01 (Decided under delegated authority): Keep all shared domain, storage, webmonitor, Operator API, and Web Workbench logic backend-neutral; isolate Pi and Antigravity wire parsing inside their respective drivers.
- [ ] NRQ.02 (Decided under delegated authority): Preserve raw backend completion evidence in durable storage and raw Operator event records while presenting clean normalized command output in Web Workbench.
- [ ] NRQ.03 (Decided under delegated authority): Conform to Web Workbench time/metadata and control guidelines across dark and light themes and narrow and desktop viewports.

## Justification of Requirements

- FRQ.01, FRQ.02, and FRQ.07 close PRM.01 and PRM.02 by clearly separating launch, active background execution, completion, and unsettled termination.
- FRQ.03, FRQ.04, and FRQ.05 directly satisfy RM39's requirement to show output and success or failure alongside the original command even out of order, preserved in chat history without agent repetition or extra turns.
- FRQ.06 prevents regressions for foreground commands, launch errors, and RM41 automatic subagent delivery entries sharing the same Pi `entry_appended` stream.
- NRQ.01 through NRQ.03 enforce Clean Architecture, diagnostic preservation, and UI consistency.

## Critical Scenarios

See [test scenarios](scenarios.md).

## Open Questions

None.

## Technical Supplement

No additional supplement required; see [solution.md](solution.md).

## References

- `docs/roadmap.md` (`RM39`, `RM41`).
- `docs/guidelines/ui-time-and-metadata.md` and `docs/guidelines/ui-controls-and-navigation.md`.
- [Visual mockup](mockup.html).
