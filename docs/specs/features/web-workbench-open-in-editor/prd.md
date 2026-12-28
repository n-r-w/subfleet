# Idea: Open Chat, Project, and Files in External Editor

## Definitions
See [terms.md](terms.md), [`docs/terms.md`](../../../terms.md), and [Project Workspace terms](../web-workbench-project-workspace/terms.md).

## Context and Problem
See [problem.md](problem.md).

## Goal
Let operators open the active chat working directory (including its Git worktree), any registered project or checkout (including zero-chat projects in Project View), or any browsed/viewed folder or file (at the selected line) directly in an external desktop editor with one click, working automatically for both local and remote-SSH daemon connections without mandatory configuration.

## Affected Scenarios
- Opening the current chat's worktree or directory from the Chat Header or sidebar chat menu in VS Code (or another preset editor) on the workstation, both locally and over SSH.
- Opening a registered project or selected checkout from Project View (`Project Header` or `Checkouts`) or the sidebar project context menu, including projects with zero chats.
- Opening any folder or file from the Inspector `Files` (Project or File system) or `Changes` trees, or jumping directly from `File Viewer` (including a selected source line) or `Diff View` into the desktop editor.
- Switching between preset editors directly from the split-button dropdown or row submenu so the chosen editor opens immediately and becomes the new default for subsequent clicks in that browser.
- Overriding the automatically detected local/SSH target (for example, when accessing a remote daemon through an `ssh -L` loopback tunnel or non-standard SSH port/alias) without leaving the control or cluttering global Settings.
- Handling removed worktrees or missing-on-disk checkouts cleanly by disabling chat/checkout opening while keeping the project root openable when present.

## Scope and Non-Scope
**In scope:**
- Built-in preset list of external editors with verified local and Remote-SSH URI schemes: **VS Code** (initial default), **VS Code Insiders**, **Cursor**, **Windsurf**, **Antigravity**, **VSCodium**, and **Zed**.
- Browser-local persistence of the remembered default editor and optional per-browser connection override (`Auto`, `Local`, or custom `SSH host`).
- Automatic local vs. Remote-SSH link resolution using browser hostname and daemon OS username (`host_user`), with zero required configuration for direct local (`localhost`/`127.0.0.1`/`::1`) and direct LAN/VPN (`http://<host>:<port>`) access.
- Quiet-chrome split button (`[Editor | ▾]`) in `TaskHeader`, `ProjectWorkspace` header (integrated on top of [Project Workspace](../web-workbench-project-workspace/prd.md)), `FileViewerHeader` (drawer, inline in Project View, and standalone `/files/:token`), and `DiffView` header (`Changes.tsx`).
- Context-menu `Open in <Editor>` action with a nested preset submenu in sidebar project menus (`ProjectLifecycleMenu`, placed below the internal `Open changes/files/terminal` divider next to `Copy path`), sidebar chat menus (`TaskLifecycleMenu`), and shared file/folder row menus (`ReferenceActions` covering `Files` Project/Host trees, `Changes` tree, and highlighted `FileViewer` lines).
- Inline connection-target footer inside the split-button dropdown showing the effective mode (`Local` or `SSH` target with `auto` / `custom` indicator) and expanding on click to set or reset a custom SSH host or force local mode.

**Out of scope:**
- Server-side launching of desktop GUI applications or server-initiated reverse SSH connections.
- Detecting whether a given desktop editor or Remote-SSH extension is installed on the workstation.
- JetBrains Gateway / IDE-version-dependent URI schemes or arbitrary user-defined URI template editors in Settings.
- Storing workstation-specific editor or SSH alias preferences in daemon `config.yaml` or shared SQLite settings (these settings depend on the client workstation/browser, not the daemon).
- Adding new top-level tabs or sections in the Settings modal for editor configuration.

## Requirements

### Functional Requirements
- [ ] FRQ.01: Provide a fixed set of preset external editors with VS Code as the initial default: `VS Code`, `VS Code Insiders`, `Cursor`, `Windsurf`, `Antigravity`, `VSCodium`, and `Zed`. Selecting any preset from an editor dropdown or context submenu immediately launches the deep link for that preset and persists it in the current browser as the new default across all Workbench open-in-editor controls.
- [ ] FRQ.02: Automatically resolve the connection target for deep links without configuration:
  - when Web Workbench is accessed over a loopback host (`localhost`, `127.0.0.1`, `::1`, or `*.localhost`), generate a local filesystem deep link;
  - when Web Workbench is accessed over a non-loopback host, generate a Remote-SSH deep link targeting `<host_user>@<browser_hostname>` (or `<browser_hostname>` if `host_user` is unavailable), where `<host_user>` is the daemon's OS username.
- [ ] FRQ.03: Allow per-browser override of the connection target directly from the footer of the split-button dropdown without requiring a separate Settings form: display the effective resolved target and whether it is `auto` or `custom`, and on click allow switching between `Auto`, `Local`, or a custom SSH host (alias, `user@host`, or `user@host:port`) with one-click `Reset to auto`. Persist the override in the current browser only.
- [ ] FRQ.04: Format deep links accurately for directories, files, and line numbers across all supported presets:
  - percent-encode individual path segments containing special characters (such as spaces, `#`, `?`, or `%`) while preserving `/` separators;
  - append a trailing `/` for directory targets so VS Code-family editors never misinterpret dot-containing folder names as files, and append `?windowId=_blank` for VS Code-family directory opens so existing editor windows are not overwritten;
  - omit trailing `/` for file targets and append `:<line>` when a source line or line range is selected (using the range's start line).
- [ ] FRQ.05: Render a quiet-chrome split button (`[<Editor> | ▾]`) in the context-tools group (left of the header divider) of:
  - `TaskHeader` (opens the chat's verified physical working directory, i.e., its linked worktree or checkout directory);
  - `ProjectWorkspace` Project Header (opens the currently selected checkout in Project View, `main` or linked/external worktree);
  - `FileViewerHeader` across drawer, inline Project View, and standalone `/files/:token` presentations (compact icon+caret form; opens the inspected file and jumps to the active line when selected);
  - `DiffView` header (compact icon+caret form; opens the inspected diff file).
  On narrow headers (`TaskHeader` and `ProjectWorkspace` header), collapse the split button automatically to its compact icon+caret form so titles retain truncation priority.
- [ ] FRQ.06: Add an `Open in <Default Editor>` action with a nested submenu of all presets to:
  - sidebar project `⋮` / right-click menus (`ProjectLifecycleMenu`), positioned below the Project Workspace `Open changes / files / terminal` divider alongside `Copy path` (opens the project's canonical root directory);
  - sidebar chat `⋮` / right-click menus (`TaskLifecycleMenu`), alongside `Copy path` (opens the chat's physical working directory);
  - shared file/folder row menus (`Files` Project tree including root row, `Files` File system browser, `Changes` tree, and `FileViewer` highlighted-line right-click menu), opening the targeted folder, file, or selected line.
- [ ] FRQ.07: Handle unavailable or missing paths cleanly:
  - when a chat's linked worktree is marked removed or a selected Project View checkout is missing on disk, keep the header split button disabled with an explanatory tooltip (and omit the open action from that chat's row menu), while keeping the project's root directory openable from the sidebar project menu if available;
  - when a chat, project, or viewer has no resolved host path, omit the open-in-editor control rather than rendering a dead button.
- [ ] FRQ.08: Trigger editor deep links without navigating away from Web Workbench, altering browser history, or interrupting active SSE streams or terminal WebSockets.

### Non-Functional Requirements
- [ ] NRQ.01: Expose `host_user?: string` via TypeSpec (`api/operator/main.tsp`) and regenerated Go/TypeScript contracts (`task generate`) on existing bootstrap/detail responses that already carry `home_path`, without adding dedicated network round-trips.
- [ ] NRQ.02: Conform to [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) and [`docs/guidelines/ui-time-and-metadata.md`](../../../guidelines/ui-time-and-metadata.md): `26px` quiet-chrome header height, zero layout shift on hover or editor switch, accessible labels/tooltips, keyboard navigation, and consistent dark and light theme styling at desktop (`>= 920px`) and narrow (`< 920px`) viewports.
- [ ] NRQ.03: Preserve Subfleet's startup bundle policy (`task build-web`) and pass `task fmt`, `task lint`, and `task check` (unit, UI, and E2E tests) without regressing `task check` wall time.

## Justification of Requirements
- `FRQ.01` and `FRQ.05`–`FRQ.06` eliminate `PRM.01` (`PRB.01`–`PRB.03`) with zero Settings bloat by combining one-click opening in the remembered default editor with inline preset switching across Chat View, Project View, sidebar menus, Files/Changes, and File/Diff Viewers.
- `FRQ.02`–`FRQ.03` and `NRQ.01` eliminate manual SSH launcher commands for remote LAN/VPN hosts (`<user>@<host>`) while still covering loopback tunnels (`ssh -L`), custom ports, and `~/.ssh/config` aliases per workstation browser.
- `FRQ.04`, `FRQ.07`, and `FRQ.08` prevent broken editor URIs (dot-folder ambiguity, unescaped spaces/hashes, hijacked windows, removed worktrees, and dropped SSE connections).
- `NRQ.02`–`NRQ.03` preserve Web Workbench visual discipline, accessibility, bundle budgets, and contract hygiene.

## Critical Scenarios
- **SCN.01 (Remote auto-SSH open from Chat Header & editor switching; verifies `FRQ.01`, `FRQ.02`, `FRQ.04`, `FRQ.05`, `FRQ.08`, `NRQ.01`):** Operator accesses Web Workbench at `http://10.222.2.21:7777` against a daemon running as `rvnikulenk`, viewing a chat in linked worktree `/home/rvnikulenk/.subfleet/worktrees/subfleet-go/feat-open-editor`. Clicking `VS Code` emits `vscode://vscode-remote/ssh-remote+rvnikulenk@10.222.2.21/home/rvnikulenk/.subfleet/worktrees/subfleet-go/feat-open-editor/?windowId=_blank` without dropping the live SSE stream. Opening the caret menu and selecting `Cursor` emits the `cursor://...` URI and updates the default label/icon to `Cursor` across `TaskHeader`, sidebar menus, Files, and File Viewer (persisted across reload).
- **SCN.02 (Local loopback auto-detection & SSH tunnel override; verifies `FRQ.02`, `FRQ.03`, `FRQ.04`):** Operator accesses Web Workbench at `http://127.0.0.1:7777`. By default the dropdown footer shows `Local machine · auto` and generates `vscode://file/.../?windowId=_blank`. Operator clicks the footer row, enters SSH alias `devbox` (for an `ssh -L` tunnel), and applies it; the footer updates to `devbox · custom` and subsequent opens emit `vscode://vscode-remote/ssh-remote+devbox/.../?windowId=_blank`. Clicking `Reset to auto` restores local auto-detection.
- **SCN.03 (Project View header, checkout switching, and Project context menu; verifies `FRQ.05`, `FRQ.06`, `FRQ.07`):** Operator opens a zero-chat Git project in Project View (`/projects/:projectKey`). Clicking the Project Header split button opens `main`; selecting a linked worktree row in `Checkouts` updates the Project Header button target to that worktree; selecting a missing-on-disk worktree disables the Project Header button with an explanatory tooltip. Opening the sidebar project `⋮` menu shows `Open changes / files / terminal` above the divider and `Open in <Editor> ▸` below the divider next to `Copy path`.
- **SCN.04 (Files/Changes rows, File Viewer line jump, and Diff View; verifies `FRQ.04`, `FRQ.05`, `FRQ.06`, `FRQ.08`):** Operator opens a file in `File Viewer` (drawer, inline in Project View, or standalone `/files/:token`), selects line `22` (or range `22–30`), and clicks the compact header split button; the emitted URI targets `...service.go:22` without a trailing slash. Right-clicking a folder or file in `Files` or `Changes` offers `Open in <Editor> ▸` above path copy actions; paths with spaces or `#` are percent-encoded per segment.
- **SCN.05 (Zed URI formatting & removed worktree handling; verifies `FRQ.01`, `FRQ.04`, `FRQ.07`):** Selecting `Zed` generates `zed://ssh/rvnikulenk@10.222.2.21/<path>/` remotely and `zed://file/<path>/` locally (and `...file.go:22` for a file with line selection). On a chat whose linked worktree is marked removed, `TaskHeader` disables the split button, `TaskLifecycleMenu` omits the open action, and the sidebar project menu still opens the main project root.
- **SCN.06 (Narrow viewport and dark/light themes; verifies `FRQ.05`, `NRQ.02`):** At `< 920px` width (and narrow headers), `TaskHeader` and `ProjectWorkspace` header split buttons collapse to compact icon+caret width so titles stay readable, and all controls and menus remain legible in both dark and light themes.
- `NRQ.03`: verified automatically via `task generate`, `task build-web`, `task fmt`, `task lint`, and `task check`.

## Open Questions
### QST.01: Live workstation verification of literal `@` in VS Code Remote-SSH browser links
- Purpose: Verify on the target workstation browser + VS Code build whether `vscode://vscode-remote/ssh-remote+<user>@<host>/<path>/` works with literal `@` or requires `%40` encoding in that OS/VS Code version.
- Impact: LOW–MEDIUM (one-line encoding adjustment in the shared URI builder before implementation completes).
- Expected answer: Confirmation from testing a generated link directly in the workstation browser during or before implementation.
- What has been done: Checked VS Code Remote-SSH documentation and issue history (literal `user@host` is standard for `ssh-remote+`, while `@` inside a username uses `%40`).

## Technical Supplement
None. See [solution.md](solution.md) for architecture, API contracts, URI formatting rules, and sequencing with Project Workspace.

## References
- [problem.md](problem.md)
- [terms.md](terms.md)
- [solution.md](solution.md)
- [mockup.html](mockup.html)
- [Project Workspace PRD](../web-workbench-project-workspace/prd.md)
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md)
- [`docs/guidelines/ui-time-and-metadata.md`](../../../guidelines/ui-time-and-metadata.md)
