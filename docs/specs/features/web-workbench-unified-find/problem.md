# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

- **In-view find**: Searching text within the currently active Workbench reading or editing surface (conversation, file, or diff) without leaving that surface.
- **Find bar**: The compact, non-modal search bar anchored inside a scrollable view for querying, seeing match counts, and stepping through matches.
- **Center inspection stage**: The inline center-stage panel in Web Workbench displaying opened files and Git diffs while keeping docked sidebars usable.
- **File viewer**: The Workbench surface for reading and editing an inspected file inside the center inspection stage or in a standalone `/files/:token` browser tab.
- **Diff viewer**: The Workbench surface inside the center inspection stage or a standalone diff browser tab for reviewing and editing working-tree Git changes alongside read-only comparisons.
- **Source view**: Virtualized line-numbered text presentation (`CodeMirror 6`, `RM64`) used for text/code files and for `Raw` mode of Markdown or HTML files.
- **Standard find shortcut**: Platform text-search shortcut (`Cmd+F` on macOS, `Ctrl+F` on Linux and Windows).

## Context

Operators in Subfleet's Web Workbench move continuously between conversations (managed chats and delegated subagent sessions), inspected/edited files (opened from conversation file links, the Files panel, or a standalone browser tab), and Git diffs (opened from the Changes panel or a standalone diff tab). Managed chats and subagent sessions already provide an in-view find button in their header and a floating find bar opened via the standard find shortcut (`RM49`). However, when an operator opens a file or a Git diff to verify configuration keys, code definitions, documentation sections, or changed lines, in-view find disappears altogether.

## Observed Problem

- **PRM.01**: Operators inspecting or editing files or Git diffs in Web Workbench cannot search inside the opened document via Workbench controls or the standard find shortcut, causing slow manual scanning, missed occurrences in virtualized off-viewport lines, and distracting browser-wide matches outside the document.
  - **PRB.01**: No in-view find in the file viewer (center inspection stage or standalone tab). An operator opens a text, code, configuration, or Markdown file (for example, `config.full.yaml` or a long specification document) from a chat link, the Files browser, or a standalone tab to locate a specific key, symbol, or phrase. The file viewer header provides no find button. Pressing `Cmd+F` or `Ctrl+F` falls through to the browser's page-wide find instead of searching the opened file, matching unrelated text across sidebars and covered panes.
  - **PRB.02**: Off-viewport matches are invisible to native browser find in large virtualized source files. Because the unified `CodeMirror 6` source surface (`RM64`) virtualizes the DOM to keep large files responsive up to 2 MiB, native browser page find inspects only currently mounted viewport lines and misses occurrences scrolled out of view.
  - **PRB.03**: No in-view find in the diff viewer (center inspection stage or standalone diff tab). An operator opens a modified file from the Changes panel to locate a symbol, hunk, or changed line across `Staged`, `Unstaged`/`Untracked`, `Committed`, or single-`Commit` diffs. The diff header offers no find button, and pressing `Cmd+F` or `Ctrl+F` invokes page-wide browser find instead of searching within the active diff (missing virtualized or collapsed lines).
- **PRM.02**: In-view find behavior across Web Workbench is inconsistent across reading surfaces and repeated shortcut use, breaking operator expectations and muscle memory.
  - **PRB.04**: Fragmented search experience across adjacent views. Conversations and subagent views expose a dedicated find button in the panel header and a floating find bar triggered by `Cmd+F` / `Ctrl+F`, whereas the file viewer and diff viewer—opened in the same center stage—offer neither the control nor the bar. Operators cannot rely on one predictable gesture to find text in whatever document is currently in front of them.
  - **PRB.05**: Competing find bars on repeated `Cmd+F` / `Ctrl+F`. Inside a conversation where the in-view find bar is already open, pressing `Cmd+F` or `Ctrl+F` again to start a new query (for example, after clicking into the content or scrolling away) does not refocus and select the Workbench find input; instead it triggers the browser's native find bar on top of the Workbench find bar, leaving two overlapping search bars with conflicting scopes and risking incomplete native-browser results in virtualized/paginated content.

## Affected Audience

- Operators reviewing, editing, and troubleshooting source code, configuration files, Markdown documentation, Git diffs, and long conversations in Subfleet's Web Workbench across desktop and narrow viewports.

## Evidence

- Current Web Workbench UI: neither `FileViewerHeader` nor `DiffView` exposes an in-view find button, and pressing `Cmd+F` / `Ctrl+F` in the center inspection stage or standalone viewer/diff tabs falls through to native browser page find.
- Unified virtualized code engine (`RM64`): `CodeSourceSurface` and `CodeDiffSurface` virtualize DOM rows and collapse unchanged diff context by default, so native browser find cannot see off-viewport or collapsed lines.
- Existing specification for conversation find ([session-memory-and-search/prd.md](../session-memory-and-search/prd.md)) scoped the floating find bar and `Cmd+F` / `Ctrl+F` handling exclusively to managed chats and subagent views, and left repeated `Cmd+F` / `Ctrl+F` while the bar is open to fall through to native browser find.
- Existing UI guidelines ([ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md)) govern header quiet-chrome layout, Priority+ adaptive overflow, `Escape` ordering, and spatial stability across all view headers.

## Impact

- **HIGH (Review and troubleshooting speed)**: Locating a setting, symbol, error string, or changed line inside non-trivial configuration files, source files, specifications, or multi-section diffs requires manual scrolling or fighting page-wide browser find across background panes.
- **HIGH (Correctness of lookup in large/virtualized files and collapsed diffs)**: Operators relying on native browser find can falsely conclude that a symbol or value is absent because off-viewport or collapsed lines are never searched.
- **MEDIUM (Interaction consistency and cognitive friction)**: Switching between a conversation, an opened file, and a Git diff changes whether `Cmd+F` / `Ctrl+F` works in Workbench or triggers competing browser find overlays, eroding trust in keyboard navigation.

## Current State

- Managed chats and delegated subagent sessions provide a find icon button in the header and a non-modal floating find bar triggered by `Cmd+F` / `Ctrl+F` when no overlay or center inspection covers the stream; pressing `Cmd+F` / `Ctrl+F` a second time while that bar is open falls through to native browser find.
- `FileViewer` (center inspection stage and standalone `/files/:token` tab) and `DiffView` (center inspection stage and standalone diff tab) provide no unified find button, no find bar, and no `Cmd+F` / `Ctrl+F` handling.
- Global history search (`Cmd+K` / `Ctrl+K`) and sidebar/panel metadata filters remain separate tools serving different scopes.

## Desired State

- Operators have one uniform, recognizable in-view find experience across all searchable Workbench surfaces: managed chats, subagent sessions, `FileViewer` (center inspection stage and standalone tab, across virtualized source views—clean or dirty—and rendered Markdown previews), and `DiffView` (center inspection stage and standalone diff tab, across all textual diff sections).
- Every searchable surface exposes the find control consistently in its adaptive header and responds reliably to `Cmd+F` / `Ctrl+F` according to whichever surface is currently active—including refocusing and selecting the active find query on repeated shortcut presses rather than spawning a competing browser find bar.
- Searching inside a large virtualized file or a multi-section diff finds occurrences across the entire document (including off-viewport and collapsed lines, auto-expanding collapsed diff regions on step), visibly distinguishes active and surrounding matches, updates live as edits are typed (`RM64`), and navigates cleanly without shifting header layout or prematurely dismissing the inspection surface.

## Problem Boundary

Covered:

- In-view text search across Web Workbench surfaces:
  - `FileViewer` inside the center inspection stage and in a standalone `/files/:token` browser tab, covering text/code files (clean or dirty), Markdown files (`Preview` and `Raw` modes), and HTML files in `Raw` mode.
  - `DiffView` inside the center inspection stage and in standalone diff browser tabs (`Staged`, `Unstaged`/`Untracked`, `Committed`, and single-`Commit` textual comparisons, in both `Split` and `Unified` layouts).
  - Managed chats and delegated subagent sessions (aligning their existing find surface and repeated-shortcut behavior with the shared in-view find experience).

Excluded:

- Global cross-conversation history search (`Cmd+K` / `Ctrl+K`) and list-metadata filters (sidebar chats, subagents, files tree, changes list, workspace board).
- Non-textual file previews (images, binary files, PDFs, oversized unpreviewed files) and sandboxed rendered HTML previews (`Preview` mode), where readable document text is not directly searchable inside the viewer surface.
- External standalone sessions outside managed Web Workbench chats.
- Find-and-replace UI (in-view find operates cleanly on editable buffers from `RM64`, while replace controls remain out of scope for `RM53`).

## Assumptions

- `RM64` ([`web-workbench-file-editing/architecture.md`](../web-workbench-file-editing/architecture.md)) establishes the unified `CodeMirror 6` `CodeSourceSurface` and `CodeDiffSurface` before `RM53` is implemented.

## Open Questions

- No open questions remain for problem definition.
