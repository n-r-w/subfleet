# RM13 Proposal: Web Workbench Embedded Terminal Tab

## Overview

Add an embedded multi-tab PTY terminal as a fourth tab (`Terminal`) inside Web Workbench's right Inspector panel (`Activity | Changes | Files | Terminal`), anchored to the active chat or viewed subagent worktree directory, and allow dragging the right Inspector panel wider to the left across all tabs.

## Agreed Scope

- **Inspector tab placement:** Mount `Terminal` as the fourth tab inside the right Inspector panel with no extra Top Bar button and no global keyboard shortcut or row context-menu additions.
- **Shared wider Inspector resize:** Keep one shared panel width across `Activity`, `Changes`, `Files`, and `Terminal` without auto-resizing on tab switch; remove the fixed `560 px` ceiling so the panel can be dragged further left up to the existing center-pane minimum width budget (`360 px`), retaining double-click reset to `320 px`.
- **Minimal terminal controls:** Session tab strip with `+` (new tab) and per-tab `×` (close session) plus an abbreviated working-directory line; no `Maximize` button or duplicate panel-close control.
- **Per-worktree/chat scoping:** Terminal tabs belong to the active `(task, working directory)` scope (sharing tabs between a chat and same-directory subagents while separating dedicated subagent worktrees); sessions of other chats keep running in the daemon background and reappear when returning.
- **Browser emulation:** Lazy-loaded terminal UI built on `@xterm/xterm`, `@xterm/addon-fit`, and `@xterm/addon-web-links`, isolated from the cold startup bundle behind `ChunkErrorBoundary`.
- **Daemon PTY transport:** Daemon-managed PTY sessions (`github.com/creack/pty`) served over Origin-checked WebSockets (`github.com/coder/websocket`), with ring-buffer replay across tab switches and page reloads.

## Specification Documents

- [problem.md](problem.md)
- [terms.md](terms.md)
- [prd.md](prd.md)
- [solution.md](solution.md)
- [mockup.html](mockup.html)
