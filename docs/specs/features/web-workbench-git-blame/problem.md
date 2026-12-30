# Problem Statement

## Key definitions and abbreviations
- **File Viewer**: The Web Workbench read-only file inspection surface (`FileViewer`), rendered either inline in the center inspection stage (opened from `Files`, chat/subagent file links, or nested Markdown links) or in a standalone browser tab (`/files/:token`).
- **Git blame (line attribution)**: Per-line authorship and commit history produced by Git for a tracked text file, identifying the commit (or uncommitted local modification) responsible for each line of the currently displayed file.
- **Uncommitted line**: A source line modified or added locally in the working tree or Git index that has not yet been committed to `HEAD`.
- **Source-capable file**: A regular UTF-8 text file within the File Viewer preview byte limit (`text`, `markdown`, or `html` preview kinds) that can be displayed in the source line table.

## Context
Developers using Subfleet Web Workbench inspect source files directly in the File Viewer while reviewing agent output, investigating bugs, or browsing repository files across main checkouts, linked worktrees, and standalone viewer tabs. The File Viewer already supports syntax highlighting, line selection, path/line reference copying, Markdown/HTML switching between `Preview` and `Raw`, external editor deep links, and live file updates, while Git history and diffs are available separately in the `Changes` and `Diff` views.

## Observed Problem
- **PRM.01**: While reading a source file in the File Viewer, the developer cannot see who last changed a specific line, when it was changed, or whether the line comes from a commit or uncommitted local edits, forcing a context switch out of the viewer to a terminal or external IDE.
  - **PRB.01**: Tracing authorship of unfamiliar or suspicious lines during code inspection. A developer opens a file from `Files` or a chat file link to understand why a branch or helper exists. The File Viewer shows line numbers and syntax-highlighted code with no per-line Git attribution; the developer must copy the file path, switch to a terminal or desktop IDE, and run `git blame` manually to identify the commit, author, date, and commit message.
  - **PRB.02**: Distinguishing local uncommitted edits from historical commits inside a file. While an agent or the developer has local staged or unstaged edits in a tracked file, viewing the file gives no inline indication of which lines are uncommitted versus previously committed, risking misattributing local changes to an earlier author if checked against `HEAD` only.
  - **PRB.03**: Understanding why attribution is unavailable for a given open file. Because the File Viewer opens arbitrary authorized files (including untracked files, files outside a Git repository, repositories with no commits yet, and rendered Markdown/HTML previews), a developer without clear unavailable-state feedback cannot tell whether blame is missing, broken, or simply inapplicable to the current file or view mode.

## Affected Audience
- Solo developers inspecting code, configuration, and documentation files in Subfleet Web Workbench across local or remote development hosts.

## Evidence
- `docs/specs/features/web-workbench-git-blame/proposal.md` records the feature need: showing per-line Git attribution in the File Viewer while distinguishing uncommitted changes from committed lines.
- `web/src/components/fileviewer/FileViewerHeader.tsx` and `web/src/components/fileviewer/CodeViewer.tsx` render only line numbers, source text, and path/editor/download controls, with no Git blame toggle, gutter, or commit details surface.
- `api/operator/main.tsp` defines file inspection (`GET /api/v1/web/files/{token}`, `POST /api/v1/web/files/open`) and checkout-level changes/diff/commit endpoints, but exposes no per-line Git blame endpoint or blame availability metadata for opened files.

## Impact
- **MEDIUM** on daily code-review and debugging ergonomics: every authorship question during file inspection interrupts reading flow and requires leaving Web Workbench for manual CLI or IDE lookup.

## Current State
The File Viewer displays source lines, syntax highlighting, line selection, and live file refreshes, but provides no per-line Git authorship, commit metadata, uncommitted-line distinction, or blame availability feedback.

## Desired State
From any open source-capable file in the File Viewer (both embedded in Web Workbench and in standalone `/files/:token` tabs), the developer can toggle an on-demand Git blame gutter that accurately attributes every line of the displayed file snapshot to its originating commit or marks it as uncommitted local changes, inspect full commit details (subject, author, timestamp, SHA with copy, and prior path on rename) on click, and immediately understand via a disabled control with reason whenever blame is unavailable for the current file or preview mode.

## Problem Boundary
Covers on-demand, read-only per-line Git blame inside the Web Workbench File Viewer (embedded and standalone tabs) for authorized source-capable files. Excludes blaming non-text or oversized files, interactive blame history traversal ("blame prior commit" / parent-commit navigation), opening a commit diff view from blame, file editing, and MCP agent tools.

## Assumptions
- The daemon host has the `git` CLI installed when viewing files inside Git repositories (when `git` is absent, blame degrades cleanly to an unavailable state without affecting file reading).

## Open Questions
None.
