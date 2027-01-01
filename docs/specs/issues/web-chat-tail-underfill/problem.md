# Problem Statement

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Main Chat**: The primary conversation timeline for a chat in Web Workbench.
- **Subagent Detail**: The dedicated transcript view opened for an individual delegated subagent session.
- **Folded step group**: A single compact summary row collapsing consecutive intermediate tool calls and thinking entries.
- **Underfilled viewport**: A conversation view whose rendered rows occupy only a small top portion of the viewport, leaving most of the vertical pane blank even though earlier history exists.

## Context

Operators switch frequently between active chats and delegated subagent sessions in Web Workbench to monitor progress and review output. When opening an ongoing or recently updated conversation, operators expect the viewport to be filled with the latest conversation context immediately without needing to reopen the view or manually scroll up to force earlier messages to appear.

## Observed Problem

- PRM.01: Opening a chat or subagent session in Web Workbench intermittently renders only a few compact rows at the top of the viewport with blank empty space filling the rest of the screen, making the conversation appear almost empty until the operator leaves and opens it a second time.
  - PRB.01: An operator revisits an active chat or delegated subagent session that accumulated substantial new activity since it was last viewed. Only a small cluster of rows appears at the top of the viewport (for example, 5 compact rows at the very top of a full-height pane, with the history scrollbar thumb stretched across almost the full height at the bottom and no floating jump buttons), while the remainder of the viewport is empty. Leaving the view and opening the same conversation a second time immediately displays the full expected context.
  - PRB.02: An operator opens a busy subagent session or dense chat whose recent activity consists of a long unbroken stretch of foldable tool calls and thoughts. Even on a fresh visit, the view can stop loading earlier history while most of the viewport is still blank, showing only a few folded summary rows at the top until the operator leaves and reopens the view (or scrolls upward manually).

## Affected Audience

Web Workbench operators who monitor and inspect active chats and delegated subagent sessions, especially sessions with heavy tool and reasoning activity.

## Evidence

- Observed during interactive Web Workbench use across chats and delegated subagent views: opening a conversation intermittently displays only a few lines at the top with the rest of the pane blank, and reopening the same conversation a second time restores the full screen of content.
- Incident screenshot of an active delegated `coder` subagent session (~7 minutes into execution): only 5 rows appear at the top of the viewport (three collapsed step groups and two individual tool rows representing 56 visible steps, ending with the currently running step), leaving roughly 85% of the viewport blank below them; the custom history scrollbar is visible with its thumb pinned to the bottom at near-full track height, confirming earlier history exists without having been loaded into the viewport.

## Impact

MEDIUM. Conversations appear broken or missing their history on first open, interrupting monitoring and forcing operators to bounce out and re-enter the same chat to see its content. No durable history is lost.

## Current State

Opening a previously visited conversation after a burst of new activity, or opening a conversation with a long consecutive run of compact folded steps, can leave the viewport mostly blank with only a handful of rows at the top while earlier history remains unloaded. Navigating away and opening the same conversation again triggers further loading and fills the viewport.

## Desired State

Opening or revisiting any chat or subagent session that has earlier history fills the viewport automatically on the first open without leaving an underfilled blank pane or requiring a second visit.

## Problem Boundary

Covers initial and repeat viewing of Main Chat and Subagent Detail timelines when earlier history exists and the rendered tail does not fill the viewport. Truly short conversations with no earlier history, intentional manual upward reading, and jump-to-top or search landings are outside this problem.

## Assumptions

- Active coding chats and delegated subagent turns routinely accumulate hundreds of consecutive tool calls, thoughts, and streamed updates while the operator is inspecting another view.

## Open Questions

No open questions at the problem level; code-level root causes, options, and verification checks are tracked in [analysis.md](analysis.md).
