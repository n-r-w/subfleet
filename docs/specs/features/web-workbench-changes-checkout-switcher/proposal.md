# RM67: Header checkout switcher for subagent worktrees in Changes

## Overview

In Web Workbench chat views, switching to a delegated subagent worktree governs the entire **Changes** panel (branch picker, checkout path, upstream tracking, Git operations, and file tree), yet the **Subagent checkouts** list is rendered at the bottom of the same scrollable container below the expanded `STAGED`, `CHANGES`, and `COMMITTED` file trees. When the active checkout has more than a handful of changed or committed files, subagent worktrees sit completely below the fold and remain invisible until the operator manually collapses file groups or scrolls past the entire list. Navigation is also asymmetric when multiple subagent checkouts exist: returning to the chat checkout sits at the top (`Back to <branch>`), while switching to sibling subagent checkouts remains buried under the file list.

This feature replaces the buried bottom **Subagent checkouts** list with a compact checkout switcher trigger and in-place popover in the **Changes** panel header, keeping active subagent worktrees immediately discoverable and switchable from any scroll position without jumping through the file tree.

[Interactive mockup](mockup.html)

## Planned Scope

### Header switcher trigger in `Changes`

- **Conditional visibility and quiet default:** When a chat has no active subagent worktrees (and is not currently viewing one), the **Changes** header remains unchanged. When one or more active subagent checkouts exist (or while viewing a subagent checkout), show a compact interactive switcher button in the header row beside **Refresh**, keeping header height unchanged.
- **Clear entity cue and spatial stability:** Render the pink `worktree` entity icon (`WorktreeLabel` / `EntityIcon kind="worktree"`), the active subagent checkout count, and a disclosure caret. Keep the trigger in the same header slot across switches between the chat checkout and subagent checkouts, highlighting its active state while a subagent checkout is selected.
- **Removed-only restraint:** When all subagent worktrees for the chat have already been removed from disk (zero active checkouts remain), omit the header trigger so deleted historical worktrees do not compete for attention; keep them in the quiet collapsed **Removed subagent checkouts** disclosure below the file list.

### In-place checkout switcher popover

- Clicking the header trigger opens a bounded popover anchored below the control (dismissible via outside click or `Escape`) without moving or resetting the scroll position of the file tree:
  - **Chat checkout:** The chat's own checkout (project folder icon for the main checkout or pink `worktree` icon when the chat itself runs in a linked worktree), branch/checkout label, abbreviated path, and active checkmark when selected.
  - **Subagent checkouts:** All deduplicated active linked worktrees used by subagents of the chat, each showing an active checkmark slot, pink `worktree` icon, branch name, `×N` session count when shared across multiple sessions, abbreviated path on a readable secondary line, and any inline checkout diagnostic (`Not a Git repository`, error message) when present.
  - **Scalable filtering:** When the checkout list grows (for example, 5 or more subagent checkouts), show a compact filter input inside the popover to narrow entries by branch or path while keeping the popover height bounded with internal scrolling.
  - **Removed subagent checkouts:** When both active and removed subagent checkouts exist, include a collapsed muted **Removed subagent checkouts** disclosure at the bottom of the popover.
- Selecting any checkout switches the **Changes** view directly to that checkout (closing the popover and resetting file-tree scroll to the top), enabling direct switching between sibling subagent worktrees without returning to the chat checkout first.

### Orientation, error recovery, and scope boundaries

- **Keep 1-click return and clearer worktree orientation:** While viewing a subagent checkout, keep the 1-click `← Back to <root>` link in the header, and render the pink `worktree` icon in the branch selector instead of the generic branch icon so active worktree context stays unmistakable even when Git operations are loaded.
- **Preserve error-state navigation:** Keep the header switcher rendered and interactive in `CheckoutIdentity` error fallbacks (such as `protected`, `not_repository`, or `missing_directory`) whenever the daemon returns other navigable `workspaces`, so operators can switch away from a broken checkout immediately without scrolling.
- **Scope unchanged:** Checkout switching remains scoped to the **Changes** panel (including opened diffs and Hosted Review). Project View (`workspaces: []`), **Files**, and **Terminal** behavior stay unchanged.

## Open Questions

Full requirements (`problem.md`, `terms.md`, `prd.md`, `scenarios.md`, `solution.md`) have not yet been authored. Key questions to settle during formal specification:

- **QST.01 (LOW):** Should the header trigger badge display the total count of active subagent checkouts (constant across root and worktree views) or the count of *other* active checkouts?
- **QST.02 (LOW):** When a chat has exactly one active subagent checkout and the chat checkout is currently open, should clicking the header trigger open the popover (consistent across 1 and N checkouts, showing branch and path before switching) or switch directly?
- **QST.03 (LOW):** When a chat has only removed subagent checkouts (zero active), should they stay solely in the collapsed bottom disclosure or also remain accessible from a subtle header trigger?
- **QST.04 (LOW):** Should switching a subagent checkout stay strictly inside **Changes** (matching current behavior) or eventually coordinate with **Files**?
