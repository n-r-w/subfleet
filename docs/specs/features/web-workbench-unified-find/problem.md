# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

- **In-view find**: Searching text within the currently active Workbench reading surface (conversation, file, or diff) without leaving that surface.
- **Find bar**: The compact, non-modal search bar anchored inside a scrollable view for querying, seeing match counts, and stepping through matches.
- **Inspection drawer**: The unified right-hand sliding panel in Web Workbench displaying opened files and Git diffs.
- **File viewer**: The Workbench surface for reading an inspected file inside the inspection drawer or in a standalone browser tab.
- **Diff viewer**: The Workbench surface inside the inspection drawer for reviewing a file's staged, unstaged, or untracked Git changes.
- **Source view**: Line-numbered text presentation of a file (split into sequential 2,000-line pages for large files), used for text files and for `Raw` mode of Markdown or HTML files.
- **Standard find shortcut**: Platform text-search shortcut (`Cmd+F` on macOS, `Ctrl+F` on Linux and Windows).

## Context

Operators in Subfleet's Web Workbench move continuously between conversations (managed chats and delegated subagent sessions), inspected files (opened from conversation file links, the Files panel, or a standalone browser tab), and Git diffs (opened from the Changes panel). Managed chats and subagent sessions already provide an in-view find button in their header and a floating find bar opened via the standard find shortcut (`RM49`). However, when an operator opens a file or a Git diff to verify configuration keys, code definitions, documentation sections, or changed lines, in-view find disappears altogether.

## Observed Problem

- **PRM.01**: Operators inspecting files or Git diffs in Web Workbench cannot search inside the opened document via Workbench controls or the standard find shortcut, causing slow manual scanning, missed occurrences in paginated files, and distracting browser-wide matches outside the document.
  - **PRB.01**: No in-view find in the file viewer (inspection drawer or standalone tab). An operator opens a text, code, configuration, or Markdown file (for example, `config.full.yaml` or a long specification document) from a chat link, the Files browser, or a standalone tab to locate a specific key, symbol, or phrase. The file viewer header provides only view-mode, copy, download, open-in-new-tab, and close actions, with no find button. Pressing `Cmd+F` or `Ctrl+F` falls through to the browser's page-wide find instead of searching the opened file, matching unrelated text across the sidebar and covered conversation behind the inspection drawer.
  - **PRB.02**: Off-page matches are invisible in large paginated source files. When an operator inspects a source file longer than 2,000 lines (which the file viewer splits into sequential pages) and resorts to native browser find, the browser searches only the currently rendered 2,000-line page and reports no matches for occurrences on other pages, forcing manual page-by-page navigation and repeated searches.
  - **PRB.03**: No in-view find in the diff viewer. An operator opens a modified file from the Changes panel inside the inspection drawer to locate a symbol, hunk, or changed line across staged, unstaged, or untracked patches. The diff header offers only previous/next file stepping, refresh, and close actions with no find button, and pressing `Cmd+F` or `Ctrl+F` again invokes page-wide browser find across the entire Workbench instead of searching within the active diff.
- **PRM.02**: In-view find behavior across Web Workbench is inconsistent across reading surfaces and repeated shortcut use, breaking operator expectations and muscle memory.
  - **PRB.04**: Fragmented search experience across adjacent reading views. Conversations and subagent views expose a dedicated find button in the panel header and a floating find bar triggered by `Cmd+F` / `Ctrl+F`, whereas the file viewer and diff viewer—opened side-by-side or over those same conversations—offer neither the control nor the bar. Operators cannot rely on one predictable gesture to find text in whatever document is currently in front of them.
  - **PRB.05**: Competing find bars on repeated `Cmd+F` / `Ctrl+F`. Inside a conversation where the in-view find bar is already open, pressing `Cmd+F` or `Ctrl+F` again to start a new query (for example, after clicking into the content or scrolling away) does not refocus and select the Workbench find input; instead it triggers the browser's native find bar on top of the Workbench find bar, leaving two overlapping search bars with conflicting scopes and risking incomplete native-browser results in paginated content.

## Affected Audience

- Operators reviewing source code, configuration files, Markdown documentation, Git diffs, and long conversations in Subfleet's Web Workbench across desktop and narrow viewports.

## Evidence

- Current Web Workbench UI: in the file viewer header (for example, viewing `config.full.yaml` in the right inspection drawer), the trailing tool group contains only copy, download, open-in-new-tab, and close buttons, with no find action; the same omission applies to the standalone file viewer tab and the diff viewer header.
- Current keyboard behavior: pressing `Cmd+F` or `Ctrl+F` while the inspection drawer is open (displaying either a file or a diff) or on a standalone file viewer tab does not open a Workbench find bar and instead invokes native browser page find.
- Current source pagination: large text files displayed in source view are paginated in 2,000-line slices, so native browser page find inspects only the active slice.
- Existing specification for conversation find ([session-memory-and-search/prd.md](../session-memory-and-search/prd.md)) scoped the floating find bar and `Cmd+F` / `Ctrl+F` handling exclusively to managed chats and subagent views, and left repeated `Cmd+F` / `Ctrl+F` while the bar is open to fall through to native browser find.
- Existing UI guidelines ([ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md)) govern header quiet-chrome layout and spatial stability across all view headers (chat, subagent, diff, and file viewer), establishing consistent cross-view ergonomics as a Workbench standard.

## Impact

- **HIGH (Review and troubleshooting speed)**: Locating a setting, symbol, error string, or changed line inside non-trivial configuration files, source files, specifications, or multi-hunk diffs requires manual scrolling or workarounds (such as opening files externally or fighting page-wide browser find across background panes).
- **HIGH (Correctness of lookup in large files)**: Operators relying on native browser find inside files exceeding 2,000 lines can falsely conclude that a symbol or value is absent because off-page slices are never searched.
- **MEDIUM (Interaction consistency and cognitive friction)**: Switching between a conversation, an opened file, and a Git diff changes whether `Cmd+F` / `Ctrl+F` works in Workbench or triggers competing browser find overlays, eroding trust in keyboard navigation.

## Current State

- Managed chats and delegated subagent sessions provide a find icon button in the header and a non-modal floating find bar triggered by `Cmd+F` / `Ctrl+F` when no overlay or drawer covers the stream; pressing `Cmd+F` / `Ctrl+F` a second time while that bar is open falls through to native browser find.
- The file viewer (both in the right inspection drawer and in a standalone browser tab) provides no find button, no find bar, and no `Cmd+F` / `Ctrl+F` handling for source views or rendered Markdown previews; source files above 2,000 lines are navigated only via Previous/Next page buttons.
- The diff viewer in the right inspection drawer provides no find button, no find bar, and no `Cmd+F` / `Ctrl+F` handling for staged, unstaged, or untracked patch views.
- Global history search (`Cmd+K` / `Ctrl+K`) and sidebar/panel metadata filters remain separate tools serving different scopes.

## Desired State

- Operators have one uniform, recognizable in-view find experience across all searchable Workbench reading surfaces: managed chats, subagent sessions, the file viewer (in both the inspection drawer and standalone tab, across source views and rendered Markdown previews), and the diff viewer.
- Every searchable reading surface exposes the find control consistently in its header and responds reliably to `Cmd+F` / `Ctrl+F` according to whichever surface is currently active—including refocusing and selecting the active find query on repeated shortcut presses rather than spawning a competing browser find bar.
- Searching inside a large paginated file or a multi-section diff finds occurrences across the entire loaded document, visibly distinguishes active and surrounding matches, and navigates directly to the active match without shifting header layout or prematurely closing the enclosing drawer.

## Problem Boundary

Covered:

- In-view text search across Web Workbench reading surfaces:
  - File viewer inside the inspection drawer (opened from conversation file links or the Files panel) and in a standalone browser tab, covering text/code files, Markdown files (`Preview` and `Raw` modes), and HTML files in `Raw` mode.
  - Diff viewer inside the inspection drawer (staged, unstaged, and untracked textual diffs).
  - Managed chats and delegated subagent sessions (aligning their existing find surface and repeated-shortcut behavior with the shared in-view find experience).

Excluded:

- Global cross-conversation history search (`Cmd+K` / `Ctrl+K`) and list-metadata filters (sidebar chats, subagents, files tree, changes list, workspace board).
- Non-textual file previews (images, binary files, PDFs, oversized unpreviewed files) and sandboxed rendered HTML previews (`Preview` mode), where readable document text is not directly searchable inside the viewer surface.
- External standalone sessions outside managed Web Workbench chats.
- Find-and-replace or file editing (all affected viewers are read-only).

## Assumptions

- No assumptions beyond verified current Workbench behavior and platform browser support already relied upon by Web Workbench.

## Open Questions

- No open questions remain for problem definition.
