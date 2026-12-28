# Idea: Web Workbench Embedded Terminal Tab (RM13)

## Definitions
See [terms.md](terms.md) for domain and feature terminology.

## Context and Problem
See [problem.md](problem.md). Developers in Web Workbench need interactive shell access inside the active chat or subagent worktree without crushing the chat stream under a tall composer, adding extra Top Bar clutter, or losing running shells across tab switches and page reloads.

## Goal
Provide fast, low-friction, multi-tab interactive shell sessions inside Web Workbench's right Inspector panel (`Terminal` tab) with a wider shared resize range and reliable daemon-backed PTY replay.

## Affected Scenarios
- Opening the `Terminal` tab from an active chat or a viewed subagent detail view.
- Running interactive commands, resizing the right Inspector panel, creating additional terminal tabs, and closing tabs.
- Switching between chats, subagents, and Inspector tabs or reloading the browser while shell sessions stay alive on the daemon.
- Handling exited shell processes, unavailable/removed/protected working directories, and chat or daemon shutdown cleanup.

## Scope and Non-Scope

> [!NOTE]
> [Project Workspace](../web-workbench-project-workspace/prd.md#functional-requirements) partially supersedes this specification: `FRQ.02` adds `Open terminal` to active registered project menus (exception to `FRQ.03` for project rows while chat row menus remain unchanged), and `FRQ.10`–`FRQ.11` supersede `(task_id, cwd)` scoping and chat-deletion retention (`FRQ.04`, `FRQ.11`, and `SCN.07`, where cleanup now runs on last-owner deletion rather than single-chat deletion).

**In scope:**
- `Terminal` as the fourth tab inside the right Inspector (`Activity | Changes | Files | Terminal`) without adding a separate Top Bar button.
- Removing the fixed `560 px` width cap on the right Inspector panel for all tabs while keeping one shared panel width, the `360 px` center minimum width guard, and double-click reset to `320 px`.
- Multi-tab daemon-managed PTY sessions scoped to `(task_id, verified cwd)` with automatic first-tab creation on initial open, ring-buffer replay, WebSocket I/O and resize, exit-status display, and explicit tab close.
- Origin-checked WebSocket upgrades in both local and LAN Web Workbench modes and cleanup on permanent chat deletion and daemon shutdown.
- Lazy-loaded browser terminal UI isolated from the cold startup bundle.

**Out of scope:**
- Bottom docked terminal panel, extra Top Bar toggle button, `Maximize` button inside the tab, global keyboard shortcuts, and row context-menu `Open in terminal` items.
- Persisting live PTY processes across daemon restarts.
- Standalone browser-tab pop-out terminal views or custom shell profile configuration UI.

## Requirements

### Functional Requirements
- [X] FRQ.01: Web Workbench displays `Terminal` as the fourth tab in the right Inspector header (`Activity`, `Changes`, `Files`, `Terminal`) whenever a chat is selected, without adding a separate Terminal button to the Top Bar (the existing Inspector toggle tooltip and accessible label reflect `Activity, Changes, Files, and Terminal`).
- [X] FRQ.02: The right Inspector panel uses one shared width across all four tabs without automatically resizing when switching tabs, and allows dragging further left than `560 px` up to the available workspace width minus the left sidebar width and the `360 px` minimum center chat width, while preserving double-click reset to `320 px`.
- [X] FRQ.03: Opening the `Terminal` tab is triggered solely by selecting the `Terminal` tab (no global keyboard shortcut and no row context-menu launcher). Selecting `Terminal` while viewing a subagent detail route preserves the subagent detail view instead of closing it back to the main chat, and switching to another chat from the Chats list while `Terminal` is active preserves the `Terminal` tab selection in the new chat (without carrying over prior session, diff, file, or worktree parameters).
- [X] FRQ.04: Terminal tabs are scoped to the active chat and verified working directory (`(task_id, cwd)`). Switching to another chat displays that chat's terminal tabs while keeping background PTY sessions of other chats alive on the daemon; viewing a subagent sharing the chat's directory displays the same tabs, whereas viewing a subagent with its own worktree scopes tabs to that subagent's directory.
- [X] FRQ.05: The terminal tab header provides session tabs (showing title, running/exited status, and per-tab `×` close action) and a `+` action to open an additional shell tab, with no `Maximize` button or duplicate panel-close button; a compact single-line path strip displays the abbreviated working directory with the full path in its tooltip.
- [ ] FRQ.06 (Decided under delegated authority): When the user opens the `Terminal` tab for a valid scope that currently has no sessions, Web Workbench automatically starts one shell session and attaches to it. If the user explicitly closes the last session tab, Web Workbench displays a quiet empty state with a `New terminal` action rather than immediately respawning a shell.
- [ ] FRQ.07 (Decided under delegated authority): Each live terminal tab streams interactive input and ANSI output over a daemon-managed PTY, resizes the PTY automatically as the right Inspector panel or viewport changes size, supports clickable web links, and adapts its color palette to both dark and light Web Workbench themes.
- [ ] FRQ.08 (Decided under delegated authority): Re-attaching to an existing session after switching Inspector tabs, switching chats and returning, or reloading the page replays the daemon's recent output ring buffer cleanly without dropping subsequent live output.
- [ ] FRQ.09 (Decided under delegated authority): When a shell process exits on its own (for example, `exit` or a command crash), the tab remains readable with its exit code and offers `New tab` and `Close` actions; closing a tab terminates its PTY process group on the daemon and removes the session.
- [ ] FRQ.10 (Decided under delegated authority): If a chat or subagent has no working directory, its worktree was removed, or its directory is protected (including Antigravity authentication paths), new session creation is rejected with the error message shown inline without spawning a shell. Any previously created sessions still alive or retained in that chat's scope remain listable and explicitly closable while new creation is unavailable.
- [ ] FRQ.11 (Decided under delegated authority): Permanently deleting a chat (or project) and shutting down the daemon both stop new terminal launches for the affected scope and terminate all associated owned shell process groups cleanly (with best-effort hangup to background jobs).

### Non-Functional Requirements
- [ ] NRQ.01 (Decided under delegated authority): Browser terminal dependencies (`@xterm/xterm`, `@xterm/addon-fit`, `@xterm/addon-web-links`) and terminal CSS are lazy-loaded only when the `Terminal` tab is opened, preserving cold-start transfer budgets and showing inline chunk-failure recovery on load failure.
- [ ] NRQ.02 (Decided under delegated authority): Terminal REST endpoints and the WebSocket attachment endpoint are specified in `api/operator/main.tsp`; WebSocket upgrades enforce same-authority (`host:port`) browser `Origin` validation against `Host` on direct HTTP listeners (allowing non-browser callers without an `Origin` header) and reject mismatched browser `Origin` headers with HTTP `403` in both local and LAN modes.
- [ ] NRQ.03 (Decided under delegated authority): In-memory daemon PTY sessions enforce bounded per-session ring-buffer memory, single-active interactive attachment per session (with clean replacement on reconnect), and bounded maximum concurrent session counts so runaway output or forgotten tabs cannot exhaust daemon memory or file descriptors.
- [ ] NRQ.04 (Decided under delegated authority): Interactive terminal input preserves standard terminal keystrokes (`Ctrl+C`, `Ctrl+D`, `Ctrl+R`, `Escape`, `Tab`) for the shell — preventing global Workbench `Escape` handlers from leaving Subagent Detail while the terminal is focused — while allowing clipboard copy/paste (`Ctrl+Shift+C`/`V` and `Cmd+C`/`V`) without leaking control characters into the PTY.

## Justification of Requirements
- `FRQ.01`–`FRQ.05` directly implement the settled placement, width, invocation, control restraint, and scoping decisions, closing `PRM.01` (`PRB.01`–`PRB.03`) without compressing the chat stream under a tall composer.
- `FRQ.06`–`FRQ.09` deliver practical day-to-day usability (zero-ceremony first shell, responsive resize, scrollback continuity across reloads, readable exit status).
- `FRQ.10`–`FRQ.11` and `NRQ.01`–`NRQ.04` enforce Subfleet's directory protection rules, LAN/local WebSocket origin boundary, cold-load bundle budget, and clean process teardown.
- Omitted from the earlier draft proposal (`proposal.md` prior to revision): bottom-docked panel layout, Top Bar `Terminal` layout toggle button, global hotkey, context-menu launcher, and `Maximize` button, replaced by the cleaner right-Inspector tab model.

## Critical Scenarios
- SCN.01 (Auto-start & interactive I/O, verifies `FRQ.01`, `FRQ.03`, `FRQ.05`, `FRQ.06`, `FRQ.07`): Open a chat in a verified worktree, click the `Terminal` tab in the right Inspector, observe the first shell start automatically in that worktree, run `pwd` and `echo hello`, and verify the output appears with the expected directory.
- SCN.02 (Wider shared Inspector resize, verifies `FRQ.02`, `FRQ.07`): On a wide viewport (`>= 1400 px`), drag the right Inspector's left splitter beyond `560 px` (for example to `800 px`), verify the terminal reflows (`cols` increases via resize), switch to `Files` and back to `Terminal`, confirm width stays stable without jumping, and double-click the splitter to reset to `320 px`.
- SCN.03 (Multi-tab & explicit empty state, verifies `FRQ.05`, `FRQ.06`, `FRQ.09`): Click `+` to open a second shell tab, switch between tabs verifying independent output, close one tab with `×`, then close the last remaining tab and verify the empty state (`New terminal`) appears without auto-respawning.
- SCN.04 (Chat switching, subagent worktree scoping & replay, verifies `FRQ.03`, `FRQ.04`, `FRQ.08`): Run a command in Chat A's terminal, switch to Chat B (different worktree) and verify Chat B gets its own tabs, return to Chat A (or reload the page) and verify Chat A's running tab and prior output replay cleanly; drill into a subagent with its own linked worktree, click `Terminal`, verify the Subagent Detail view stays open and the terminal starts in the subagent's worktree.
- SCN.05 (Natural process exit, verifies `FRQ.09`): Type `exit 7` inside a terminal tab, verify the output remains visible, the tab displays an exited state with exit code `7`, and the user can close it or start a new tab.
- SCN.06 (Protected/removed directory rejection, verifies `FRQ.10`): Open a chat whose worktree was removed on disk or points to a protected path, open the `Terminal` tab, and verify session creation fails with a clear inline error and spawns no process.
- SCN.07 (Cleanup & origin boundary, verifies `FRQ.11`, `NRQ.02`): Permanently delete a chat with a running terminal tab and verify the daemon terminates its PTY process; attempt a WebSocket upgrade to `/api/v1/web/terminals/{id}/ws` with a cross-origin `Origin: http://evil.example` header in LAN mode and verify HTTP `403`.
- `NRQ.01`: verified by `task build-web` startup bundle policy check and chunk isolation tests rather than a separate runtime user scenario.
- `NRQ.03`, `NRQ.04`: verified by unit and component tests covering bounded ring buffers, session caps, and clipboard key handling.

## Open Questions
None.

## References
- [problem.md](problem.md)
- [terms.md](terms.md)
- [solution.md](solution.md)
- [mockup.html](mockup.html)
- [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md)
