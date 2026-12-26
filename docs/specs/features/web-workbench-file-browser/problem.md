# Problem Statement

## Key definitions and abbreviations

- **Web Workbench**: Subfleet's browser-based operator interface for running and inspecting managed chats, external sessions, Git changes, and transcripts.
- **Chat working directory**: The active chat's canonical physical working directory (`physical_cwd`, falling back to `cwd`), including its bound Git worktree when applicable.
- **File reference**: A path string copied to the clipboard or inserted into a chat draft, optionally suffixed with an inclusive 1-based line or line-range locator (`#L12` or `#L31-L45`) for plain text, source code, or raw Markdown/HTML files.
- **RM10 viewer**: The existing Web Monitor file viewer serving syntax-highlighted text, Markdown/HTML Preview and Raw views, images, PDF open-in-tab, binary/oversized fallbacks, copy contents, download, and separate browser tab routes (`/files/:token`).

## Context

Developers using Subfleet's Web Workbench frequently need to point a coding agent at exact files, directories, or line ranges while composing a prompt. Today, Workbench lets developers inspect changed Git files in `Changes`, follow transcript-emitted file links in the `RM10` drawer or standalone tab, pick a host folder when launching a chat or adding a project, and insert workspace paths with `@` ranked search.

## Observed Problem

- PRM.01: Developers cannot visually browse project or host files, inspect exact source lines alongside their unfinished chat draft, or insert structured file and line references from Web Workbench; they must switch to an external editor or terminal to look up paths and line numbers, then manually type or paste them back into the composer.
  - PRB.01: Inspecting an unchanged file in the active project or selected worktree before prompting. `Changes` lists only modified or untracked Git files, and the `RM10` viewer opens only files already referenced in a transcript. Example: a developer writing "Compare … with the release notes" cannot open `internal/retry.go` from the active checkout in Workbench to verify lines 31–36.
  - PRB.02: Keeping the unfinished draft and file preview usable together. Opening a file via the `RM10` right drawer covers the right inspector, provides no interactive line or range selection, and offers no action to insert a path or `#L31-L36` reference at the saved draft caret.
  - PRB.03: Referencing files outside the active checkout on the Subfleet host. When relevant specifications, release notes, or sibling repositories live elsewhere on the host (such as `~/notes/release.md`), neither the project workspace nor the directory-only launch folder picker allows browsing files, previewing them, or inserting their paths without leaving Workbench.
  - PRB.04: Navigating familiar directory paths directly from the composer with `@`. Typing `@internal/`, `@../`, `@~/`, or `@/` performs a workspace-only ranked string search rather than directory-by-directory navigation, and selecting a directory ends completion immediately instead of offering a way to continue into it.
  - PRB.05: Round-tripping references whose paths contain spaces or literal `#`. Bare plain-text references split on whitespace and cut on the first `#`, so copied or inserted references to files such as `docs/My Notes.md#L12` or `docs/c#guide.md#L12` fail to reopen cleanly as clickable links in chat transcripts.

## Affected Audience

Developers operating Subfleet through Web Workbench on local loopback or LAN browsers, on desktop and narrow viewports.

## Evidence

- `docs/roadmap.md` (`RM14`, `RM14.1`, `RM14.2`) and `docs/specs/features/web-workbench-file-browser/mockup.html` document the missing project tree, reusable center preview, line-range reference insertion, host file system browser, and `@` direct path navigation workflows.
- Current right panel (`web/src/components/shell/MonitorShell.tsx`) exposes only `Activity` and `Changes`.
- Current file endpoints (`api/operator/main.tsp`) require transcript-issued grants (`GET /api/v1/web/files/{token}`), `/api/v1/web/directories` returns directories only, and `/api/v1/web/tasks/{id}/mentions` searches only inside the chat's physical working directory without host traversal or folder drill-down.
- Current plain-text reference parsing (`internal/pkg/fileref/reference.go` and `web/src/utils/fileTokens.ts`) splits tokens on whitespace and cuts `#` at the first occurrence.

## Impact

HIGH: Developers lose context switching out of Web Workbench for routine code-reading and prompt-grounding tasks, increasing friction and transcription errors in file paths and line numbers.

## Current State

- Right inspector provides `Activity` and `Changes` tabs only.
- File viewing exists only for transcript-emitted grants in a right overlay drawer (`FileViewerDrawer`) or standalone browser tab (`/files/:token`), with static highlight of incoming `#L...` fragments and no interactive line selection or draft insertion.
- Host folder browsing exists only as a directory-only modal picker for project/chat creation.
- Composer `@` completion performs ranked search strictly within the chat's working directory and ends completion on directory selection.

## Desired State

Developers can browse the active chat's project/worktree tree or the Subfleet host's file system in a read-only `Files` tab alongside `Activity` and `Changes`, preview files in a single reusable center tab beside `Chat` while keeping the tree and message composer live, select lines or ranges in text/source and raw Markdown/HTML views, copy or insert relative or absolute references at the draft caret without sending, and navigate paths directly with `@` in the composer.

## Problem Boundary

Covers read-only project tree browsing, read-only Subfleet host folder browsing, reusable file preview and reference creation, `@` path completion, and reference round-trip parsing in Web Workbench. Excludes file editing, creation, renaming, deletion, multiple simultaneous preview tabs, changing agent filesystem permissions, and automatically attaching or sending file contents.

## Assumptions

No assumptions. All baseline gaps are verified directly against repository source and roadmap documents.

## Open Questions

No open questions. Scope (`RM14`, `RM14.1`, `RM14.2`) and host browsing access policy (available in both local and LAN Web modes without an extra config toggle) are settled in the task.
