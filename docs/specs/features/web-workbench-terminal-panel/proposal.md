# RM13 Proposal: Web Workbench Embedded Bottom Terminal Panel

## Overview

Add a collapsible, resizable bottom terminal panel to Web Workbench with multi-tab shell sessions anchored to the active chat or subagent worktree directory.

## Planned Scope

- **Browser emulation:** Lazy-loaded terminal UI built on `@xterm/xterm` with fit and web-links addons.
- **Daemon PTY transport:** Daemon-managed PTY sessions (`creack/pty`) served over Origin-checked WebSockets, with ring-buffer replay across tab switches and page reloads.
- **Top Bar placement:** Place the `Terminal` layout toggle inside the right-aligned Top Bar layout control group (`Chats`, `Terminal`, `Activity` in left / bottom / right order).

## Open Questions

Full requirements (`problem.md`, `terms.md`, `prd.md`, `solution.md`) have not yet been authored.
