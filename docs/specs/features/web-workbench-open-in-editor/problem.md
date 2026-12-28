# Problem Statement

## Key definitions and abbreviations
- **External editor**: A desktop code editor installed on the operator's workstation (such as Visual Studio Code, Cursor, Windsurf, Antigravity, VSCodium, or Zed) that handles OS custom URI schemes for opening local and remote SSH directories or files.
- **Workstation**: The computer where the operator runs the web browser accessing Subfleet Web Workbench and where the desktop code editor is installed; it may be the same host as the Subfleet daemon or a separate machine over LAN/VPN.
- **Checkout directory**: The verified physical directory on the daemon host representing a project's main checkout or a linked Git worktree (the working directory of a chat or the selected checkout in Project View).
- **Editor deep link**: A custom-scheme URI (for example, `vscode://file/...` or `vscode://vscode-remote/ssh-remote+<host>/...`) triggered from the browser to open a target folder, file, or file line in a desktop editor.

## Context
Subfleet Web Workbench runs in a browser against a `subfleet serve` daemon that may execute locally on the operator's workstation or remotely on a development server accessed over the network. Operators browse projects, linked Git worktrees, chats, directory trees, diffs, and source files inside Web Workbench, and routinely switch to a desktop code editor (especially VS Code via Remote-SSH) for deeper code navigation, refactoring, or debugging.

## Observed Problem
- **PRM.01**: Operators cannot open a chat's working directory, a project or worktree folder, or an inspected file directly in an external code editor from Web Workbench, forcing manual path copying, manual SSH connection setup, or custom shell workarounds to launch the editor on their workstation.
  - **PRB.01**: Opening a remote chat worktree or project folder over SSH. The operator works in Web Workbench on a laptop while the Subfleet daemon and repositories reside on a separate development host (for example, `10.222.2.21`). Today, Web Workbench only offers `Copy path` in sidebar menus and path-copy buttons in viewers. To open that directory in local VS Code over Remote-SSH, the operator must copy the path, switch to VS Code or a terminal, manually assemble a Remote-SSH connection or run a reverse-SSH launcher command from the remote shell back to the workstation, and navigate to the directory.
  - **PRB.02**: Opening a specific inspected file or source line from Files, Changes, or File Viewer. While reviewing agent edits in Diff View, browsing the Files pane, or inspecting a specific line in File Viewer, the operator wants to edit that exact file and line in their desktop editor. Because no direct open action exists on file rows or viewer headers, the operator must manually reopen the folder in the editor and re-locate the file and line.
  - **PRB.03**: Opening a project checkout with zero chats. Together with Project View (`docs/specs/features/web-workbench-project-workspace/`), operators inspect registered projects and worktrees without creating a chat, but still lack a one-click path from the Project Header or project context menu to open the selected checkout in an external editor.

## Affected Audience
- Solo developers using Subfleet Web Workbench locally or against a remote development host who pair agent workflows with a desktop code editor (VS Code and compatible editors).

## Evidence
- `web/src/components/task/TaskHeader.tsx` provides no external-editor action alongside chat lifecycle and workflow controls.
- `web/src/components/chats/TaskLifecycleMenu.tsx` exposes only `Copy path` on sidebar project headers (`ProjectLifecycleMenu`) and chat cards (`TaskLifecycleMenu`).
- `web/src/components/files/ReferenceActions.tsx`, `web/src/components/fileviewer/FileViewerHeader.tsx`, and `web/src/components/changes/Changes.tsx` expose only relative/absolute path copying (`Copy relative path`, `Copy absolute path`, `PathCopyButtons`) and in-browser viewing/downloading.
- Project View (`RM55`, `docs/specs/features/web-workbench-project-workspace/prd.md`) lets operators inspect registered projects (`/projects/:projectKey`) and checkouts directly, while `ProjectLifecycleMenu` stays focused on project management actions and `Copy path`, leaving external-editor launching unaddressed.
- `internal/controller/web/service.go` sets a Content-Security-Policy that does not restrict custom URI navigation (`vscode://`, `cursor://`, `zed://`, etc.), and `api/operator/main.tsp` currently exposes `home_path` without the daemon's OS username needed for zero-config remote SSH URIs.

## Impact
- **MEDIUM–HIGH** on daily ergonomics: every transition from reviewing agent work in Web Workbench to manual editing in an external IDE requires multi-step manual path transfer or custom SSH wrapper scripts, especially painful when switching frequently across isolated Git worktrees on a remote development machine.

## Current State
Web Workbench supports copying absolute and relative host paths and viewing files read-only in the browser, but provides no built-in way to launch an external code editor for a chat worktree, project checkout, folder, or file (locally or over SSH).

## Desired State
From any active chat, Project View checkout, sidebar project/chat menu, Files/Changes row, or File/Diff Viewer, the operator can open the target directory or file (at the selected line when applicable) in their preferred desktop editor in one click, working out of the box both locally and over Remote-SSH with automatic host/user resolution, instant editor switching with remembered default, and an optional SSH host override for tunneled or custom SSH setups.

## Problem Boundary
Covers launching an external desktop code editor from Web Workbench via browser-handled custom URI schemes for registered projects, checkouts/worktrees, chats, Files/Changes rows, and File/Diff Viewers across local and remote-SSH daemon connections. Excludes launching GUI processes on the daemon host, editing files inside Web Workbench, installing or configuring desktop editors or SSH keys on the workstation, and MCP agent tools.

## Assumptions
- The operator's workstation has the chosen desktop editor installed with its OS custom URL protocol registered (and the corresponding Remote-SSH extension or built-in SSH handler plus working SSH authentication when opening remote daemon paths).

## Open Questions
None.
