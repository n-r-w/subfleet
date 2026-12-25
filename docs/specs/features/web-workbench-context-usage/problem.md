# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

- **Context window usage**: The latest known count of tokens occupying a conversation's active context window alongside the active model's token capacity.
- **Managed chat**: A Web Workbench conversation started and operated directly through Subfleet rather than observed passively from an external CLI.

## Context

Operators use Web Workbench to run long, multi-turn coding and planning sessions across managed assistants (ACP backends including Antigravity, Pi, and Codex). As a conversation accumulates prompts, tool outputs, file reads, and images, its active context window fills toward the model's capacity limit. Deciding whether to send another large prompt, attach images, trigger `/compact`, or start a fresh chat depends on knowing roughly how full the context window currently is.

## Observed Problem

- **PRM.01**: Operators working in Web Workbench managed chats have no visibility into how full the active context window is, either during live work or when returning to an already-started chat, forcing blind decisions before sending follow-up messages or attachments.
  - **PRB.01**: Blind context growth during active sessions. An operator iterates with a managed assistant across many turns and tool calls in Web Workbench. Because the composer shows no context fill indicator, the operator cannot see that the session is approaching capacity until a turn degrades, triggers unexpected auto-compaction, or fails with a context-limit error. Examples: attaching multiple screenshots or pasting a long diagnostic log into a chat that is already near capacity instead of compacting or opening a fresh chat first.
  - **PRB.02**: Missing context state when reopening an ongoing chat. An operator switches back to a previously started managed chat after working on another task, after an idle period, or after restarting the daemon. Without persisted context usage shown immediately in the composer, the operator has to guess how much room remains before typing the next prompt. Examples: returning to a long-running planning chat the next day and deciding whether to continue in-place or compact first.

## Affected Audience

- Operators running interactive managed chats in Web Workbench across ACP (Antigravity and generic ACP), Pi, and Codex backends.

## Evidence

- [docs/roadmap.md](../../../roadmap.md#rm25implemented-context-window-usage-telemetry-in-managed-drivers-operator-api-and-web-workbench-composer) records `RM25` noting that operators cannot see remaining context before sending another message or attachment and that ACP currently ignores token usage fields on `usage_update`.
- Installed managed CLIs already expose context window utilization signals in their protocols: Codex (`codex 0.179.0`) emits `thread/tokenUsage/updated` with `last.totalTokens` and `modelContextWindow`, Pi (`pi 1.10.0`) exposes `contextUsage` via `get_session_stats` and per-message `usage` plus `model.contextWindow`, and ACP v1 defines `session/update` (`usage_update`) with `used` and `size`.
- Web Workbench currently exposes no context usage field in the Operator API or composer UI.

## Impact

- **MEDIUM (Operator workflow friction)**: Operators cannot anticipate context saturation before sending new prompts or images, leading to avoidable failed turns, unscheduled auto-compaction, or unnecessary fresh chats when ample room still remains.
- **LOW (Visibility gap on resume)**: Returning to an existing chat gives no immediate orientation on session weight until after sending a new turn.

## Current State

- Web Workbench managed chats show model, thinking level, queue, and submission controls in the composer, with no indication of context window utilization.
- Managed drivers do not propagate context window usage or capacity to Subfleet chat state, durable storage, or the Operator API.

## Desired State

Whenever a managed chat's backend reports context window usage and capacity, the Web Workbench composer displays an unobtrusive, immediately readable orientation cue of current context fill (with exact token numbers on demand), updating live during work and remaining visible immediately whenever an already-started chat is reopened.

## Problem Boundary

- Covers managed chats in the Web Workbench composer across Subfleet's managed drivers (ACP, Pi, and Codex).
- Treats context usage as an orientation estimate for operator decisions, not strict billing or token accounting.
- Excludes external (read-only) sessions, delegated subagent detail views, chat list cards, cost/billing tracking, and synthetic client-side token estimation when a backend does not report context usage.

## Assumptions

- Operators want approximate, immediately scannable orientation on remaining context headroom rather than billing-grade token accounting or per-turn token breakdowns.
- Some ACP backends or custom models may not emit context usage or capacity; omitting the indicator cleanly in those cases is acceptable.

## Open Questions

No open questions.
