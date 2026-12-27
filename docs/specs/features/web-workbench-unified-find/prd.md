# Idea: Unified In-View Find Across Web Workbench

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

- **In-view find**: Searching text within the active Workbench reading surface (managed chat, subagent session, opened file, or Git diff) without leaving that surface.
- **Find bar**: The compact non-modal search control pinned inside a reading viewport for entering a query, reading match progress, and stepping between matches.
- **Inspection drawer**: The unified right-hand sliding panel displaying opened files (from conversation links or the Files panel) and Git diffs (from the Changes panel).
- **Source view**: Line-numbered textual file view (paginated in 2,000-line slices for large files) used for text/code files and for `Raw` mode of Markdown and HTML files.
- **Rendered preview**: Formatted visual presentation of a Markdown or HTML file in `Preview` mode.
- **Active match**: The currently selected match stepped to by navigation controls and scrolled into view.
- **Standard find shortcut**: Platform text-search keyboard shortcut (`Cmd+F` on macOS, `Ctrl+F` on Linux and Windows).

## Context and Problem

See [problem.md](problem.md) (`PRM.01`, `PRM.02`). Operators currently have in-view find only in managed chats and delegated subagent sessions, while opened files (in the right inspection drawer and standalone file tabs) and Git diffs expose no find button and let `Cmd+F` / `Ctrl+F` fall through to page-wide browser find—searching background panes behind the drawer and missing off-page occurrences in large paginated files. In addition, pressing `Cmd+F` / `Ctrl+F` a second time when the conversation find bar is already open opens a competing native browser find bar instead of refocusing the active Workbench find input.

## Goal

Provide one uniform, recognizable in-view find experience—sharing the same find bar UI, header trigger, layered keyboard shortcut arbitration, match highlighting, and viewport reveal behavior—across every searchable reading surface in Web Workbench: file viewer (drawer and standalone tab), diff viewer, managed chats, and delegated subagent sessions.

## Affected Scenarios

- Searching configuration, source, or documentation files opened from conversation links or the Files panel inside the right inspection drawer.
- Searching large source files exceeding 2,000 lines across sequential source pages without losing existing line selections.
- Searching rendered Markdown documents in `Preview` mode and switching between `Preview` and `Raw` modes (for both Markdown and HTML files).
- Searching a file opened in a standalone browser tab (`/files/:token`).
- Searching staged, unstaged, and untracked Git diffs inside the inspection drawer and stepping across files in Changes.
- Searching managed chats and delegated subagent sessions with consistent repeated-shortcut refocus behavior.

## Scope and Non-Scope

### In Scope

- One standardized floating find bar presentation, header trigger button, active visual state, and keyboard interaction model reused across:
  - File viewer inside the right inspection drawer (from transcript file links and from the Files browser) and in a standalone file viewer tab.
  - Diff viewer inside the right inspection drawer (staged, unstaged, and untracked textual diffs).
  - Managed chats and delegated subagent sessions (migrating their existing in-conversation find onto the shared find bar and shortcut layer).
- Layered `Cmd+F` / `Ctrl+F` routing across overlays, inspection drawer, standalone file tab, and conversation views, plus uniform repeated-shortcut refocusing and focus-safe `Escape` dismissal.
- Instant 1-character case-insensitive literal substring search in file viewer (full loaded source across all pages, plus rendered Markdown text) and diff viewer (across all displayed diff sections).
- Visual differentiation between all visible matches and the active match across dark and light themes, without disrupting syntax highlighting, links, or explicit line selection.
- Conceptual interactive UI mockup ([mockup.html](mockup.html)) showing current vs. proposed surfaces, states, themes, and viewports.

### Out of Scope

- Global cross-conversation history search (`Cmd+K` / `Ctrl+K`) and sidebar/panel metadata filters (chats, archive, subagents, files tree, changes list, workspace board).
- Case-sensitivity, whole-word, regular-expression, or find-and-replace toggles in the find bar.
- Searching inside non-textual file previews (images, binaries, PDFs, oversized unpreviewed files), non-textual diff placeholders, or opaque sandboxed HTML rendered frames (`Preview` mode).
- External standalone sessions launched outside Web Workbench.
- Backend API or storage changes (file content and diff patches are already loaded in the browser; conversation find continues using its existing backend history search endpoint).

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Uniform find bar and quiet-chrome header trigger):** Every searchable reading surface (managed chat, subagent session, file viewer in drawer or standalone tab, and diff viewer) exposes the same `26×26px` ghost icon find button in its panel header and opens the same compact non-modal floating find bar pinned at the top-right inside its scrollable reading viewport, as illustrated in [mockup.html](mockup.html).
  - The find bar displays: a leading search icon (switching to a delayed flicker-free loading spinner during asynchronous searches), a single query input, a tabular match status/counter (`N / M`, `0 / 0`, or minimum-length guidance when applicable), previous (`‹`) and next (`›`) match steppers (disabled when there are no matches), a close (`×`) button, and an inline error alert when a search request fails.
  - Header button placement follows [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md):
    - In the file viewer header, placed at the leading edge of the utility icon controls (immediately after `Preview | Raw` when present, before `Copy`, `Download`, and `Open in new tab`).
    - In the diff viewer header, placed inside the context tool group alongside previous/next file stepping and refresh (left of the divider before `Close`).
    - In managed chat and subagent headers, retaining its existing placement to the right of `Stop`.
  - While the find bar is open for a surface, its header find button displays a pressed/active visual state. Clicking the header button while closed opens the bar and focuses the input; clicking it while already open refocuses the input and selects the current query without resetting matches.
- [X] **FRQ.02 (Layered `Cmd+F` / `Ctrl+F` arbitration, repeat-shortcut refocus, and `Escape` isolation):** Keyboard find gestures are arbitrated uniformly by the topmost active reading surface rather than competing independent listeners.
  - When a modal dialog or full-screen overlay (such as Global History Search, Workspace Board, or a project/lifecycle modal) is open, `Cmd+F` / `Ctrl+F` does not intercept the gesture for an obscured view behind it.
  - When the inspection drawer is open, the drawer takes priority over the covered conversation: if the opened file or diff is searchable, `Cmd+F` / `Ctrl+F` opens (or refocuses) the drawer's find bar; if the opened drawer content is not searchable (for example, an image, binary, PDF, oversized placeholder, HTML `Preview`, or error state), `Cmd+F` / `Ctrl+F` never activates find on the covered conversation underneath.
  - On a standalone file viewer tab, `Cmd+F` / `Ctrl+F` targets the file viewer when searchable.
  - When no modal or inspection drawer covers an open managed chat or subagent session, `Cmd+F` / `Ctrl+F` targets that conversation.
  - Across **all** reading surfaces (including conversations, file viewer, and diff viewer), pressing `Cmd+F` / `Ctrl+F` again while that surface's find bar is already open focuses the find input and selects its current query rather than falling through to native browser find. (This explicitly updates the earlier conversation-only fallback rule from [session-memory-and-search/prd.md](../session-memory-and-search/prd.md) `FRQ.08` so shortcut behavior is consistent across Workbench.)
  - Pressing `Escape` while a find bar is open closes **only** the find bar and restores keyboard focus to the invoking trigger (or owning view) without closing the enclosing inspection drawer or navigating back. Once the find bar is closed, a subsequent `Escape` performs normal drawer or overlay dismissal.
- [X] **FRQ.03 (File viewer search across source pages, Markdown preview, mode switches, and file formats):**
  - Searchable file views perform immediate, case-insensitive literal substring matching starting from **1 character**, stepping top-to-bottom from match `1 / M` with wrap-around via `Enter` / `›` (next) and `Shift+Enter` / `‹` (previous).
  - **Source view (plain/code text files, Markdown `Raw`, HTML `Raw`):** Searches the complete loaded file text rather than only the currently rendered DOM slice, excluding line-number gutters. In paginated files exceeding 2,000 lines, match counts reflect the full file, and stepping to an off-page match automatically switches to the page containing that match and scrolls the active match into view. Stepping through find matches does not alter or clear the operator's explicit line selection (`L<n>` chip).
  - **Rendered Markdown (`Preview` mode):** Searches the visible rendered text of the Markdown preview (excluding hidden Markdown syntax characters) so match counts and highlights correspond directly to what the operator reads on screen.
  - **Mode and file transitions:** Switching a Markdown file between `Preview` and `Raw` preserves an open find bar and re-evaluates its current query against the newly active mode. Switching an HTML file from `Raw` to `Preview` closes any open find bar and clears highlights. Navigating to a different file (nested file link, Files panel selection, or `Back`) resets the find bar state so stale queries, counts, or highlights never leak across files.
  - **Format availability:** Non-textual or unpreviewed files (images, binaries, PDFs, oversized placeholders, loading, and error states) omit the find button and cannot open a find bar. For HTML files in `Preview` mode (sandboxed frame), the find button remains rendered in a disabled state with an explanatory tooltip (`Switch to Raw to find in source`) so toggling `Preview | Raw` does not shift adjacent header buttons, while `Raw` mode enables full source search.
- [X] **FRQ.04 (Diff viewer search across staged, unstaged, and untracked patches):**
  - Available whenever the diff viewer displays textual patch content (including when both staged and unstaged sections appear together for one file, as well as plain non-hunk textual patches); omitted for non-textual diff previews (binary, oversized, conflict, submodule, inaccessible) and loading or error states.
  - Performs immediate, case-insensitive literal substring matching starting from **1 character** across all displayed diff sections in top-to-bottom reading order (excluding line-number gutters and non-content chrome), reporting one combined `N / M` count across the opened diff and wrapping cleanly on `Enter` / `›` and `Shift+Enter` / `‹`.
  - Switching to another changed file (`‹` / `›` file steppers) resets the find state for the new diff; refreshing the current diff re-evaluates matches against the refreshed patch content.
- [X] **FRQ.05 (Two-tier match highlighting, non-destructive rendering, and viewport clearance):**
  - All visible occurrences of the active query are highlighted using a subtle match tint, while the **active match** uses a higher-emphasis highlight color that remains clearly legible in both dark and light themes across code backgrounds, Markdown prose, and Git diff addition/deletion lines.
  - Highlighting does not corrupt or reset syntax coloring, clickable file links, copy/context-menu selection, or active line selection.
  - Clearing the query, producing zero matches (`0 / 0`), or closing the find bar removes all match highlights immediately.
  - The find bar stays pinned at the top-right of the reading viewport during scrolling, never shifts header height or button positions, and reserves top viewport clearance when open so first lines, sticky pagination controls, and floating stream navigation (`↑` / `↓`) remain accessible; navigating to any match scrolls it into view with clearance below the find bar (and below any sticky pagination bar).
- [X] **FRQ.06 (Conversation and subagent find continuity):**
  - Managed chats and delegated subagent sessions render through the same unified find bar presentation and shortcut arbitration layer while preserving server-backed full-history search (complete recorded history including unloaded pages and pre-compaction turns, entry-based `N / M` counting, 3-character minimum threshold with `min 3` guidance, debounced querying, delayed flicker-free loading spinner, automatic page jumping, and bounded payload reveal).
  - Visible matches across currently mounted conversation rows receive the subtle non-active tint while matches inside the active landed entry receive the active emphasis highlight (without replacing server-authoritative entry counts with DOM occurrence counts).
  - Open conversation find state (query and active index) is preserved coherently per conversation identity across opening and closing an inspection drawer (file link, Files preview, or Git diff)—pausing highlight paint while covered and restoring it without re-jumping on return—and resets cleanly on switching conversations or taking a global search jump. Pressing `Cmd+F` / `Ctrl+F` while open refocuses and selects the query input per `FRQ.02`.

### Non-Functional Requirements

- [X] **NRQ.01 (Visual consistency, themes, responsive layout, and accessibility):** All find triggers, floating bars, and match highlights comply with [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) and [mockup.html](mockup.html) in both dark and light themes across desktop (`>= 920px`) and narrow (`< 920px`) viewports. Controls provide accessible labels, shortcut hints, live match status announcements, visible focus outlines, and `26×26px` icon button targets without layout shift.
- [X] **NRQ.02 (Startup transfer budget and interactive performance):** The shared find bar UI and styles stay out of the initial cold-load startup path (loaded on demand when a reading surface opens find), preserving existing startup transfer budgets. Typing and stepping through matches in files up to the viewer preview limit and multi-section diffs remain responsive without perceptible UI stalls.
- [X] **NRQ.03 (Systemic reuse across surfaces):** One canonical find bar presentation, one shared shortcut arbitration mechanism, and shared match-highlighting and viewport-reveal behavior serve all covered reading surfaces; surface-specific modules supply only their search source and navigation adapter.

## Justification of Requirements

- `FRQ.01`, `FRQ.03`, and `FRQ.05` directly eliminate `PRM.01` (`PRB.01`, `PRB.02`) by adding consistent header triggers, pinned in-viewport find bars, full-file paginated search, Markdown preview search, and legible two-tier highlighting across both drawer and standalone file viewer surfaces.
- `FRQ.01`, `FRQ.04`, and `FRQ.05` directly eliminate `PRM.01` (`PRB.03`) by bringing the exact same in-view find experience to Git diffs inside the inspection drawer across staged, unstaged, and untracked patches.
- `FRQ.01`, `FRQ.02`, `FRQ.06`, and `NRQ.03` directly eliminate `PRM.02` (`PRB.04`, `PRB.05`) by unifying presentation, shortcut ownership, `Escape` isolation, and repeated-shortcut refocusing across conversations, files, and diffs.
- `NRQ.01` and `NRQ.02` preserve Web Workbench visual standards, accessibility, responsive layout, and cold-load transfer limits.
- **Explicit change to prior specification:** `FRQ.02` and `FRQ.06` supersede the repeated-`Ctrl+F` browser-find fallback clause in [session-memory-and-search/prd.md](../session-memory-and-search/prd.md) (`FRQ.08`) so repeated `Cmd+F` / `Ctrl+F` behaves consistently as refocus-and-select everywhere (preventing competing overlapping find bars and incomplete native browser search on paginated files and streams).
- **Deliberately omitted items:** Case-sensitivity (`Aa`), whole-word, and regex toggles are omitted to keep the unified find bar compact across narrow inspection drawers; HTML `Preview` search is omitted because rendered HTML runs in an opaque sandboxed frame (operators switch to `Raw` to search HTML source).

## Critical Scenarios

See [scenarios.md](scenarios.md) for the full EARS critical scenarios verifying `FRQ.01`–`FRQ.06` and `NRQ.01`–`NRQ.03`.

Summary of key scenarios:
- **SCN.01 (Open and step through matches in a drawer file via header button and `Cmd+F` / `Ctrl+F`):** Operator opens `config.full.yaml` in the right inspection drawer over an active managed chat, clicks the header find button or presses `Cmd+F` / `Ctrl+F`, types `host`, sees `1 / N` with all visible occurrences subtly tinted and the first match strongly highlighted, steps forward/backward with `Enter` / `Shift+Enter` and `‹` / `›`, and confirms the covered chat behind the drawer is unaffected.
- **SCN.02 (Cross-page search in a large > 2,000-line source file without losing line selection):** Operator opens a 4,000+ line source file, selects `L14`, opens find, types a symbol appearing on both page 1 and page 2, sees the full-file total count, presses `Enter` / `›` to step onto page 2 (which switches source pages automatically and reveals the match below the sticky pagination bar and find bar), and verifies `L14` selection remains intact and gutter line numbers are not matched.
- **SCN.03 (Markdown `Preview` vs. `Raw` mode switching and HTML `Preview` disabled state):** Operator searches rendered text in Markdown `Preview` (ignoring raw Markdown syntax), toggles to `Raw` (find stays open and updates matches for raw source), then opens an HTML file where `Preview` shows the find button disabled with tooltip `Switch to Raw to find in source` (without shifting Copy/Download/Open), switches to `Raw`, and searches the HTML source; switching back to `Preview` closes find and clears highlights.
- **SCN.04 (Standalone `/files/:token` tab search):** Operator opens a file in a new browser tab, invokes find via `Cmd+F` / `Ctrl+F` or header button, steps through matches, and closes find with `Escape` with focus returned cleanly.
- **SCN.05 (Multi-section Git diff search and file stepping):** Operator opens a modified file with both Staged and Unstaged hunks in the right inspection drawer, opens find via `Cmd+F` / `Ctrl+F` or the diff header button, sees one combined count across both sections, steps across staged and unstaged matches with legible active vs. non-active highlights over addition/deletion rows, and confirms stepping to the next changed file resets find state.
- **SCN.06 (Repeated `Cmd+F` / `Ctrl+F` refocus and `Escape` isolation):** Across conversation, file viewer, and diff viewer, operator clicks into document content while the find bar is open, presses `Cmd+F` / `Ctrl+F` again (input regains focus with text selected; no competing native browser find bar appears), then presses `Escape` once (closes only the find bar and leaves the inspection drawer open), and presses `Escape` a second time (closes the drawer normally).
- **SCN.07 (Non-searchable drawer content and modal priority):** When a modal (such as Global History Search) is open, `Cmd+F` / `Ctrl+F` does not open in-view find underneath; when the inspection drawer displays a non-searchable file (image, binary, PDF, oversized, HTML `Preview`) or non-searchable diff, no enabled find button opens a bar and `Cmd+F` / `Ctrl+F` does not activate find on the obscured conversation behind the drawer.
- **SCN.08 (Conversation find continuity):** Operator opens find in a managed chat or subagent session via `Cmd+F` / `Ctrl+F` or the header button, sees `min 3` for 1–2 characters, enters a 3+ character query, sees delayed spinner during async lookup and `N / M` across unloaded history pages, jumps to an unloaded turn, and verifies floating `↑` / `↓` controls stay clear of the find bar.
- **SCN.09 (Theme, narrow viewport, and zero-match cleanup):** Across dark and light themes at desktop and narrow (`< 920px`) viewports, find bar fits within the viewport without horizontal overflow or header shift, and clearing the query or entering a non-matching term displays `0 / 0` with all highlights cleared and `‹` / `›` disabled.

## Open Questions

- No blocking open questions remain for requirements drafting. (HTML `Preview` disabled-button treatment for spatial stability and Diff Viewer header placement are demonstrated in [mockup.html](mockup.html) for review and approval during finalization.)

## Technical Supplement

None.

## References

- [Problem Statement](problem.md)
- [Terms and Definitions](terms.md)
- [Conceptual UI Mockup](mockup.html)
- [UI Buttons, Header Navigation, and Stream Scroll Controls Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [Session Memory and Search PRD](../session-memory-and-search/prd.md)
