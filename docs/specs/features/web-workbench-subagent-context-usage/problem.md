# Problem Statement

## Key definitions and abbreviations

See [web-workbench-context-usage/terms.md](../web-workbench-context-usage/terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

- **Context window usage**: The latest known count of tokens occupying a session's active context window alongside the active model's token capacity.
- **Delegated subagent**: A subagent session started and driven by an orchestrator (or parent subagent) through Subfleet and inspected in Web Workbench's Subagents list and Subagent Detail view.

## Context

Web Workbench displays live and persisted context window usage for managed main chats, helping operators judge remaining context headroom before continuing a conversation. In multi-agent tasks, however, most long-running exploration, coding, and verification work happens inside delegated subagents that run across multiple turns and accumulate large tool outputs, file reads, and transcripts.

## Observed Problem

- **PRM.01**: Operators monitoring delegated subagents in Web Workbench have no visibility into any subagent's context window utilization, either while the subagent is running or after it settles, preventing them from spotting context pressure across active work or diagnosing context-saturated subagents.
  - **PRB.01**: Invisible context pressure inside an open subagent chat. When an operator opens a subagent's detail view to monitor a long-running turn or inspect why a subagent stalled, degraded, or ran out of context, the header shows runtime, working directory, and timing, but nothing about how full the subagent's context window is. Examples: opening a `coder` or `behavior-assessor` subagent that has accumulated dozens of tool outputs and having no indication that it is already at `94%` capacity.
  - **PRB.02**: Blind fleet monitoring across the `Subagents` list. When an orchestrator runs several subagents in parallel or across nested delegations, the right-panel `Subagents` list gives no at-a-glance cue of which subagents are approaching context limits, forcing operators to guess or wait for a failure before intervening or stopping runaway work. Examples: overseeing four active subagents in the right panel where one subagent silently reaches `100%` context while the others stay healthy.

## Affected Audience

- Operators monitoring and reviewing delegated subagents in Web Workbench across ACP (Antigravity and generic ACP), Codex, and Pi backends.

## Evidence

- Managed chats already collect, persist, and display context window usage end to end ([web-workbench-context-usage](../web-workbench-context-usage/prd.md)), while delegated subagents were explicitly excluded from that scope.
- Subfleet's delegated ACP, Codex, and Pi drivers run on the same underlying protocols that emit context usage telemetry (`usage_update`, `thread/tokenUsage/updated`, `get_session_stats` / `message_end`), yet delegated sessions currently ignore `ContextUsageUpdated` and do not persist or expose context usage in `WebSessionSummary` or `WebSessionDetail`.
- Neither `SessionHeader` nor `SessionsPane` in Web Workbench renders any context usage indicator.

## Impact

- **MEDIUM (Operator monitoring gap)**: Operators cannot tell whether a long-running subagent is healthy or nearing context saturation until quality degrades, auto-compaction alters its state, or a turn fails.
- **LOW (Post-run review friction)**: Reviewing finished or stopped subagents gives no indication of how close to the context limit the subagent finished.

## Current State

- Managed main chats show a context window indicator in the composer with exact token counts on hover or tap.
- Delegated subagents expose no context usage in the Operator API, the right-panel `Subagents` list cards, or the Subagent Detail header.

## Desired State

Whenever a delegated subagent's backend reports context window usage and capacity, Web Workbench displays a compact, read-only context fill indicator both inline in the Subagent Detail header metadata strip and right-aligned on the bottom timing row of each card in the `Subagents` list, updating live during work, persisting across reloads and daemon restarts, and cleanly omitting the indicator when telemetry is unavailable.

## Problem Boundary

- Covers delegated subagent sessions inspected in Web Workbench (Subagent Detail header and `Subagents` panel cards) across backends that report context usage (ACP, Codex, and Pi).
- Keeps subagent context inspection read-only (no manual compaction controls for subagents).
- Excludes synthetic client-side token estimation for backends without structured context telemetry (such as `tmux`), cumulative billing or cost tracking, and changes to managed main chat composer controls.

## Assumptions

- Operators want the same approximate, immediately scannable context headroom orientation for subagents as they already have for managed main chats, without billing-grade token accounting.
- Backends without structured context telemetry (for example `tmux`) and brand-new subagents before their first report are handled by omitting the indicator without placeholders.

## Open Questions

No open questions.
