# Idea: Unified In-View Find Across Web Workbench

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [File Editing glossary](../web-workbench-file-editing/terms.md).

## Context and Problem

See [problem.md](problem.md) (`PRM.01`, `PRM.02`). Operators currently have in-view find only in managed chats and delegated subagent sessions, while `FileViewer` (center inspection stage and standalone `/files/:token` tab) and `DiffView` (center inspection stage and standalone diff tab) expose no find button and let `Cmd+F` / `Ctrl+F` fall through to page-wide browser find—searching unrelated panes and missing virtualized off-viewport or collapsed lines. In addition, pressing `Cmd+F` / `Ctrl+F` a second time when the conversation find bar is already open opens a competing native browser find bar instead of refocusing the active Workbench find input.

This specification builds on the unified `CodeMirror 6` code surface established by `RM64` ([`web-workbench-file-editing/architecture.md`](../web-workbench-file-editing/architecture.md)) so source and diff search share one engine across clean and dirty buffers without duplicate DOM or Shadow DOM adapters.

## Goal

Provide one uniform, recognizable in-view find experience—sharing the same find bar UI, header trigger, layered keyboard shortcut arbitration, match highlighting, and viewport reveal behavior—across every searchable surface in Web Workbench: `FileViewer` (center inspection stage and standalone tab), `DiffView` (center inspection stage and standalone diff tab), managed chats, and delegated subagent sessions.

## Affected Scenarios

- Searching configuration, source, or documentation files (clean or with unsaved edits) opened from conversation links, the Files panel, or standalone `/files/:token` tabs, including large virtualized files up to 2 MiB without losing existing line selections (`L<n>`).
- Searching rendered Markdown documents in `Preview` mode and switching between `Preview` and `Raw` modes (for both Markdown and HTML files).
- Searching `Staged`, `Unstaged`/`Untracked`, `Committed`, and single-`Commit` Git diffs in `Split` or `Unified` layouts across the center inspection stage and standalone diff tabs, stepping across sections and auto-uncollapsing hidden diff context when landing on a collapsed match.
- Searching managed chats and delegated subagent sessions with consistent repeated-shortcut refocus behavior and preserved state across center-stage inspection.

## Scope and Non-Scope

### In Scope

- One standardized floating find bar presentation, header trigger button, active visual state, and keyboard interaction model reused across:
  - `FileViewer` inside the center inspection stage and in standalone `/files/:token` tabs.
  - `DiffView` inside the center inspection stage and in standalone diff tabs (`Split` and `Unified`, all textual diff layers).
  - Managed chats and delegated subagent sessions (migrating their existing in-conversation find onto the shared find bar and shortcut layer).
- Layered `Cmd+F` / `Ctrl+F` routing across modals, center inspection stage, standalone tabs, and conversation views (including when a `CodeMirror 6` editor has focus), plus uniform repeated-shortcut refocusing and single-layer `Escape` dismissal aligned with [`ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md).
- Instant 1-character case-insensitive literal substring search in `FileViewer` (full virtualized `CodeMirror 6` source—clean or dirty—plus rendered Markdown text) and `DiffView` (across all displayed textual diff sections, including deleted lines and collapsed context).
- Visual differentiation between all visible matches and the active match across dark and light themes without disrupting syntax highlighting, Git blame gutters, links, editing, or explicit line selection.

### Out of Scope

- Global cross-conversation history search (`Cmd+K` / `Ctrl+K`) and list-metadata filters (sidebar chats, archive, subagents, files tree, changes list, workspace board).
- Case-sensitivity, whole-word, regular-expression, or find-and-replace controls in the find bar.
- Searching inside non-textual file previews (images, binaries, PDFs, oversized unpreviewed files), non-textual diff placeholders, or opaque sandboxed HTML rendered frames (`Preview` mode).
- External standalone sessions launched outside Web Workbench.
- Backend API or storage changes (file content and bounded diff sides are already loaded in the browser via `RM64`; conversation find continues using its existing backend history search endpoint).

## Requirements

### Functional Requirements

- [ ] **FRQ.01** *(Decided under delegated authority)* **(Uniform find bar and quiet-chrome header trigger):** Every searchable surface (managed chat, subagent session, `FileViewer` in center stage or standalone tab, and `DiffView` in center stage or standalone tab) exposes the same `26×26px` ghost icon find button in its panel header and opens the same compact non-modal floating find bar pinned at the top-right inside its scrollable viewport.
  - The find bar displays: a leading search icon (switching to a delayed flicker-free loading spinner during asynchronous searches), a single query input, a tabular match status/counter (`N / M`, `0 / 0`, or minimum-length guidance when applicable), previous (`‹`) and next (`›`) match steppers (disabled when there are no matches), a close (`×`) button, and an inline error alert when a search request fails.
  - Header button placement and adaptive Priority+ budgeting follow [`ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md):
    - In `FileViewerHeader`, placed at the leading edge of utility icons (pinned alongside `Preview | Raw` when present, before `Open in <Editor>`, `Git blame`, `Copy`, `Download`, and `Open in new tab`).
    - In `DiffView`, placed in the context tool group (pinned or highest-priority before `Open in <Editor>`, `Word wrap`, `Expand/Collapse`, `Refresh`, `Show in Files`, and steppers).
    - In managed chat and subagent headers, retaining its existing placement to the right of `Stop`.
  - While the find bar is open for a surface, its header find button displays a pressed/active visual state (`aria-pressed="true"`). Clicking while closed opens the bar and focuses the input; clicking while open refocuses and selects the current query without resetting matches.
- [ ] **FRQ.02** *(Decided under delegated authority)* **(Layered `Cmd+F` / `Ctrl+F` arbitration, repeat-shortcut refocus, and `Escape` isolation):** Keyboard find gestures are arbitrated uniformly by the topmost active surface rather than competing independent listeners.
  - When a modal dialog or full-screen overlay (such as Global History Search, Workspace Board, or a project/lifecycle/dirty-leave modal) is open, `Cmd+F` / `Ctrl+F` does not intercept the gesture for an obscured view behind it.
  - When the center inspection stage is active over a conversation: if the inspected file or diff is searchable, `Cmd+F` / `Ctrl+F` opens (or refocuses) the inspection surface's find bar—even when keyboard focus is inside a `CodeMirror 6` editor; if the inspected content is not searchable (image, binary, PDF, oversized, HTML `Preview`, Hosted Review, or error state), `Cmd+F` / `Ctrl+F` never activates find on the covered conversation underneath.
  - On standalone `/files/:token` and standalone diff tabs, `Cmd+F` / `Ctrl+F` targets the active viewer when searchable (yielding while a narrow standalone Changes overlay covers the diff).
  - When no modal or center inspection covers an open managed chat or subagent session, `Cmd+F` / `Ctrl+F` targets that conversation.
  - Across **all** surfaces (conversations, `FileViewer`, and `DiffView`), pressing `Cmd+F` / `Ctrl+F` again while that surface's find bar is already open focuses the find input and selects its current query rather than falling through to native browser find (superseding the earlier conversation-only fallback clause in [`session-memory-and-search/prd.md`](../session-memory-and-search/prd.md) `FRQ.08`).
  - `Escape` follows the canonical Workbench foreground cascade (`ui-controls-and-navigation.md` §3): open menu/popover (including `BlamePopover` and context menus) first -> open **active foreground** find bar second (closing only the find bar and restoring focus safely without closing the center inspection stage, exiting full-width focus, or navigating back; if a Board or floating sidebar covers a view whose find bar is open underneath, the visible Board/sidebar dismisses first because the covered find bar is inactive) -> center full-width focus -> one inspection level (consulting the dirty-buffer guard when applicable).
- [ ] **FRQ.03** *(Decided under delegated authority)* **(File viewer search across virtualized source, live edits, Markdown preview, mode switches, and formats):**
  - Searchable file views perform immediate, case-insensitive literal substring matching starting from **1 character**, stepping top-to-bottom from match `1 / M` with wrap-around via `Enter` / `›` (next) and `Shift+Enter` / `‹` (previous).
  - **Source view (`CodeSourceSurface` — plain/code text files, Markdown `Raw`, HTML `Raw`):** Searches the complete `CodeMirror 6` document (including off-viewport virtualized lines up to 2 MiB and live unsaved edits from `RM64`), excluding line-number and Git blame gutters. Match counts and highlights stay synchronized as the user types or reloads; stepping to an off-viewport match scrolls it into view without altering or clearing the operator's explicit line selection (`L<n>` chip).
  - **Rendered Markdown (`Preview` mode):** Searches the visible rendered text of the Markdown preview (excluding hidden Markdown syntax characters) so match counts and highlights correspond directly to what the operator reads on screen (including live draft preview when dirty).
  - **Mode and file transitions:** Switching a Markdown file between `Preview` and `Raw` preserves an open find bar and re-evaluates its current query against the newly active mode. Switching an HTML file from `Raw` to `Preview` closes any open find bar and clears highlights without stealing focus from `Preview | Raw`. Navigating to a different file resets find state cleanly.
  - **Format availability:** Non-textual or unpreviewed files (images, binaries, PDFs, oversized placeholders, loading, and error states) omit the find button and cannot open a find bar. For HTML files in `Preview` mode (sandboxed frame), the find button stays rendered in a focusable disabled state with tooltip `Switch to Raw to find in source` so toggling `Preview | Raw` does not shift adjacent header buttons, while `Raw` mode enables full source search.
- [ ] **FRQ.04** *(Decided under delegated authority)* **(Diff viewer search across Split, Unified, multi-section, and working-tree diffs):**
  - Available whenever `DiffView` (center stage or standalone diff tab) displays textual diff content (`Staged`, `Unstaged`/`Untracked`, `Committed`, or single-`Commit`, including combined `Staged` + `Unstaged` sections and plain-text metadata patches); omitted for non-textual diff placeholders (binary, oversized, conflict, submodule, inaccessible) and loading or error states.
  - Performs immediate, case-insensitive literal substring matching starting from **1 character** across all displayed diff sections in top-to-bottom visual order (covering unchanged, added, and deleted lines across both `Split` and `Unified` layouts while excluding gutter line numbers and avoiding duplicate counting of unchanged context in `Split` mode), reporting one combined `N / M` count and wrapping cleanly on `Enter` / `›` and `Shift+Enter` / `‹`.
  - When stepping lands on a match inside a collapsed unchanged region, `CodeDiffSurface` automatically expands that collapsed region and reveals the match.
  - Match counts and highlights update live while editing the working-tree side (`RM64`), survive `Split <-> Unified` switches and `Word wrap` layout repaints cleanly, reset cleanly when stepping to another changed file (`‹` / `›`), and recompute on diff refresh (`↻`).
- [ ] **FRQ.05** *(Decided under delegated authority)* **(Two-tier match highlighting, non-destructive rendering, and viewport clearance):**
  - All visible occurrences of the active query receive a subtle match tint (`--sf-find-match-bg`), while the **active match** receives a higher-contrast highlight (`--sf-find-active-bg` / `--sf-find-active-fg`) clearly legible in both dark and light themes across code backgrounds, Markdown prose, and Git diff addition/deletion lines.
  - Highlighting never corrupts syntax coloring, Git blame gutters, clickable links, editing/caret visibility, copy/context-menu selection, or active line selection.
  - Clearing the query, producing zero matches (`0 / 0`), or closing the find bar removes all match highlights immediately.
  - The find bar stays pinned at the top-right of the viewport during scrolling, never shifts header height or button positions, and reserves top viewport clearance when open so line 1 and floating stream navigation (`↑` / `↓`) remain accessible; navigating to any match scrolls it into view on both vertical and horizontal axes with clearance below the find bar and past sticky gutters.
- [X] **FRQ.06 (Conversation and subagent find continuity):**
  - Managed chats and delegated subagent sessions render through the same unified find bar presentation and shortcut arbitration layer while preserving server-backed full-history search (complete recorded history including unloaded pages and pre-compaction turns, entry-based `N / M` counting, 3-character minimum threshold with `min 3` guidance, debounced querying, delayed flicker-free loading spinner, automatic page jumping, and bounded payload reveal).
  - Visible matches across currently mounted conversation rows receive the subtle non-active tint while matches inside the active landed entry receive the active emphasis highlight (without replacing server-authoritative entry counts with DOM occurrence counts).
  - Open conversation find state (query and active index) is preserved coherently per conversation identity across opening and closing center-stage inspections (file link, Files preview, or Git diff)—pausing highlight paint while covered and restoring it without re-jumping on return—and resets cleanly on switching conversations or taking a global search jump. Pressing `Cmd+F` / `Ctrl+F` while open refocuses and selects the query input per `FRQ.02`.

### Non-Functional Requirements

- [ ] **NRQ.01** *(Decided under delegated authority)* **(Visual consistency, themes, responsive layout, and accessibility):** All find triggers, floating bars, and match highlights comply with [`ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) in both dark and light themes across desktop (`>= 920px`) and narrow (`< 920px`) viewports. Controls provide accessible labels, shortcut hints, live match status announcements, visible focus outlines, and `26×26px` icon button targets without layout shift.
- [X] **NRQ.02 (Startup transfer budget and interactive performance):** The shared find bar UI, `domFind`, `codeFind`, and find styles stay out of the initial cold-load startup path (loaded on demand when a surface opens find), preserving existing startup transfer budgets (`<= 140 KiB` entry, `<= 550 KiB` total Brotli). Typing and stepping through matches in files up to 2 MiB and multi-section diffs remain responsive without perceptible UI stalls.
- [X] **NRQ.03 (Systemic reuse across surfaces):** One canonical find bar presentation, one shared shortcut arbitration mechanism, one `CodeMirror 6` find adapter shared by `FileViewer` source and `DiffView`, and one `domFind` helper shared by Markdown Preview and Conversations serve all covered surfaces without per-surface duplication.

## Justification of Requirements

- `FRQ.01`, `FRQ.03`, and `FRQ.05` directly eliminate `PRM.01` (`PRB.01`, `PRB.02`) across center-stage and standalone `FileViewer` views on the virtualized `RM64` engine.
- `FRQ.01`, `FRQ.04`, and `FRQ.05` directly eliminate `PRM.01` (`PRB.03`) across center-stage and standalone `DiffView` views (`Split` and `Unified`, all diff layers, live working-tree edits, and collapsed context).
- `FRQ.01`, `FRQ.02`, `FRQ.06`, and `NRQ.03` eliminate `PRM.02` (`PRB.04`, `PRB.05`) through one shared shortcut/Escape/highlight layer across conversations, files, and diffs.
- `NRQ.01` and `NRQ.02` preserve Web Workbench visual guidelines, accessibility, adaptive headers, and cold-load budgets.

## Critical Scenarios

See [scenarios.md](scenarios.md) for the full EARS critical scenarios verifying `FRQ.01`–`FRQ.06` and `NRQ.01`–`NRQ.03`.

## Open Questions

None. (`RM53` depends on `RM64` landing the unified `CodeMirror 6` `CodeSourceSurface` and `CodeDiffSurface` first.)

## Technical Supplement

None.

## References

- [Problem Statement](problem.md)
- [Terms and Definitions](terms.md)
- [Critical Scenarios](scenarios.md)
- [Architecture](architecture.md)
- [Technical Solution](solution.md)
- [Conceptual UI Mockup](mockup.html) (historical pre-center-stage visual reference for floating `FindBar` styling and highlight tokens)
- [RM64 Unified Code Contour Architecture](../web-workbench-file-editing/architecture.md)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [Session Memory and Search PRD](../session-memory-and-search/prd.md)
