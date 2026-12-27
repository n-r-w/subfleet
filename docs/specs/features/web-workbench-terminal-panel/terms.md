# Terms: Web Workbench Embedded Terminal Tab

- **Terminal tab**: The fourth tab (`Terminal`) inside Web Workbench's right Inspector panel alongside `Activity`, `Changes`, and `Files`.
- **Terminal scope**: The pair of active chat identifier (`task_id`) and verified canonical working directory (`cwd`) that groups terminal tabs so separate chats stay isolated while a chat and its same-directory subagents share tabs and a dedicated-worktree subagent gets its own tabs.
- **PTY session**: A daemon-managed interactive shell process attached to a pseudo-terminal (`creack/pty`) with a bounded in-memory output ring buffer and lifecycle status (`running` or `exited`).
- **Ring-buffer replay**: The bounded tail of raw PTY output bytes stored in daemon memory for a PTY session and replayed to a browser client upon WebSocket attachment after tab switches or page reloads.
- **Inspector resize budget**: The dynamic maximum width of the right Inspector panel derived from the workspace container width minus the left `Chats` sidebar width and the `360 px` minimum width reserved for the center chat pane.
