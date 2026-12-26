# ISS.48: Unread chat indicator triggers on internal subagent and workflow activity during active work

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Unread indicator**: The static green dot (`Updated`) or red dot (`Failed`) paired with a semibold chat title on a navigation card in the left `Chats` pane, also surfaced as an unread marker on collapsed project headers and as the closed-only count badge on the top-bar `Chats` toggle.
- **Active work indicator**: The pulsing blue corner dot on the chat icon (together with the purple active subagent counter pill `N`) indicating that the chat or any of its delegated subagents is currently running.
- **Managed chat**: A conversation launched and operated directly inside Web Workbench.
- **External session**: A read-only task observed from an external client connected over MCP, where Web Workbench observes delegated subagents and workflow events rather than the external client's own conversation turns.

## Context

Operators supervise multiple managed chats and external sessions concurrently in Web Workbench. While working in one chat, they rely on the left `Chats` sidebar (and its closed-panel count badge) to spot background chats that need attention while ignoring chats that are still silently working. A chat remains in progress whenever any of its components (the root chat itself or any delegated subagent) is active.

## Observed Problem

- PRM.01: The unread indicator on chat cards fires during ongoing background work even when the root agent has neither finished its turn nor sent a visible message to the operator, making the green and red dots noisy and misleading.
  - PRB.01: While a managed chat is actively orchestrating or waiting on delegated subagents (showing the active blue dot and active subagent count), the green `Updated` dot and bold title appear as soon as any delegated subagent (including nested subagents) finishes a turn or exits its own workflow. Opening the chat reveals no new reply or operator-facing update, only ongoing internal work. Example: a running managed chat with 4 active subagents lights up the green unread dot solely because an earlier subagent settled a turn.
  - PRB.02: When a delegated subagent fails while a managed chat is still running and handling the failure autonomously, the parent chat card displays the red `Failed` unread dot even though the managed chat itself has not failed.
  - PRB.03: When a managed chat exits a workflow mid-turn before replying or settling, the green unread dot triggers immediately despite no new reply or completed turn for the operator.
  - PRB.04: On external sessions, every intermediate delegated subagent completion triggers the green unread dot on the parent task card, generating repeated low-signal markers while the external workflow is still running normally.
  - PRB.05: The same task-outcome cursor drives both the unread indicator in `Chats` and automatic worktree diff refreshes in `Changes`, coupling operator-attention notifications to background file-change freshness.

## Affected Audience

Web Workbench operators supervising concurrent managed chats and external sessions that delegate work to subagents or run workflows.

## Evidence

- [internal/repository/inspection/task_activity.go](../../../../internal/repository/inspection/task_activity.go#L37-L57): `ListOutcomeRows` computes `max(cursor)` and `failure_cursor` per root `task_id` across three unioned sources: all `session_events` settlements (`turn_finished`, `steering_failed`, `submission_failed`) for any session in the task lineage, all `workflow_events` with `kind = 'exit'` (including subagent workflows), and all `managed_events` with `outcome IS NOT NULL`.
- [internal/repository/activity/write.go](../../../../internal/repository/activity/write.go#L14-L84): `Execution` and `Workflow` resolve `task_id` recursively to the root orchestrator, so every subagent turn settlement and subagent workflow exit advances the root task's outcome cursor.
- [web/src/state/useOutcomes.ts](../../../../web/src/state/useOutcomes.ts#L54-L66): compares each task's `cursor` and `failure_cursor` against the browser's last-viewed cursor (`localStorage`) to assign `Updated` (green dot) or `Failed` (red dot) without distinguishing operator-facing updates from internal subagent or workflow activity.
- [web/src/components/chats/Chats.tsx](../../../../web/src/components/chats/Chats.tsx#L58-L66), [web/src/components/chats/Chats.tsx](../../../../web/src/components/chats/Chats.tsx#L102-L120), [web/src/components/chats/Chats.tsx](../../../../web/src/components/chats/Chats.tsx#L285-L291), and [web/src/components/shell/TopBar.tsx](../../../../web/src/components/shell/TopBar.tsx#L276-L280): render the green/red unread dot, bold card title, collapsed project unread marker, and closed `Chats` badge directly from `useOutcomes`.
- [web/src/components/changes/Changes.tsx](../../../../web/src/components/changes/Changes.tsx#L62-L88): `useCheckout` watches the same `outcomeCursor` to refresh Git status and diffs when work settles in the task subtree.
- [docs/specs/features/web-workbench/prd.md](../../features/web-workbench/prd.md#L59): `FRQ.14.1` requires surfacing background failures and completions without stealing focus, without distinguishing operator-facing chat updates from internal subagent settlements.

## Impact

MEDIUM. False unread dots repeatedly pull operators into still-running chats that require no action, eroding trust in the unread indicator and forcing manual inspection to tell whether an agent actually needs attention.

## Current State

- A chat card shows the pulsing blue active dot whenever the root chat or any of its delegated subagents is running.
- Any subagent turn settlement, subagent or root workflow exit, or managed turn settlement advances the task's single outcome cursor, lighting up the green (`Updated`) or red (`Failed`) unread dot, bolding the card title, incrementing the closed `Chats` count badge, and triggering `Changes` refreshes.
- Mid-turn visible assistant text messages in a managed chat do not advance the outcome cursor on their own.

## Desired State

- The active blue dot continues to indicate that work is still in progress whenever the root chat or any of its delegated subagents is running.
- On managed chats, the unread indicator calls the operator only when the root chat itself has something new for the operator (a completed/failed turn or an operator-facing intermediate message during active work), never on internal subagent completions, tool calls, thinking, or workflow exits.
- On external sessions, the unread indicator surfaces only high-level notable outcomes (root workflow exit or subagent failure) rather than routine intermediate subagent completions.
- Automatic `Changes` diff refresh remains decoupled from unread notification rules so worktree diffs still refresh after subagent completions.

## Problem Boundary

Unread notification semantics (`Updated` / `Failed` dots, bold card titles, collapsed project unread markers, and closed `Chats` unread count) for managed chats and external sessions in Web Workbench, plus preserving independent `Changes` refresh behavior. Excludes changing the active blue working indicator on chat cards (which stays active while the chat or any of its subagents is running) and excludes altering timeline or transcript history projection.

## Assumptions

No assumptions. All current cursor queries, UI unread calculations, and `Changes` refresh triggers were verified directly in the repository.

## Decision

[FRQ.01](prd.md#functional-requirements) resolves the following question.

## Original Question

- QST.01: For managed chats that are still mid-turn, which intermediate assistant text updates should trigger the green unread dot? Most backends (ACP, Pi, Claude) emit both substantive mid-turn progress updates and brief pre-tool preambles as ordinary visible assistant text without a protocol-level phase distinction (only Codex separates `commentary` from `final_answer`).
  - Purpose: Determine whether any non-empty visible assistant text from the root chat should trigger the green dot (accepting brief pre-tool preambles as unread messages) or whether stricter filtering or turn-settlement-only triggering should apply.
  - Impact if unanswered: Managed-chat unread trigger rules remain underspecified between false positives on brief pre-tool preambles and missed mid-turn status messages.
