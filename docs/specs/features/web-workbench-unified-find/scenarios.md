# Test Scenarios for Unified In-View Find Across Web Workbench

See [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), and [mockup.html](mockup.html).

---

## FRQ.01: Uniform Find Bar and Quiet-Chrome Header Trigger

Every searchable Workbench reading surface exposes one consistent `26×26px` ghost icon find trigger in its panel header and opens one standardized non-modal floating find bar anchored at the top-right inside its reading viewport without shifting header layout.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an operator is viewing any searchable reading surface: a managed chat, a delegated subagent session, a textual/Markdown/HTML-Raw file inside the inspection drawer or standalone file viewer tab, or a textual Git diff inside the inspection drawer.

**Triggers:**
- WHEN the operator inspects the panel header, clicks the find button while closed, clicks the find button again while open, or dismisses the find bar via `×`.

**Shall:**
- THE header SHALL display the unified `26×26px` ghost icon find button in its prescribed slot: leading edge of utility icons (after `Preview | Raw` when present, before `Copy`, `Download`, and `Open in new tab`) in the file viewer; inside the context tool group (left of the divider before `Close`) in the diff viewer; and right of `Stop` in managed chat and subagent headers.
- WHEN clicked while closed, THE reading surface SHALL open the pinned floating find bar containing the leading search icon (or delayed loading spinner for asynchronous search), query input with focus, tabular match status/counter, disabled-when-empty `‹` / `›` steppers, and `×` close control, mark the header button pressed (`aria-pressed="true"`), and keep header height and button positions completely static.
- WHEN clicked while already open, THE reading surface SHALL keep the current query and match results intact, refocus the find input, and select its current text.
- WHEN `×` is clicked, THE reading surface SHALL close the find bar, clear the pressed header state, and restore keyboard focus to the invoking trigger.

### How to test
- Open each of the five searchable surfaces (file in drawer, standalone file tab, diff in drawer, managed chat, subagent session) and inspect header button icon, `26×26px` geometry, ordering, and divider placement.
- Open the find bar on each surface, enter a matching query, click elsewhere in the viewport, click the header find button again, and verify the query and match index remain intact while the input regains focus with text selected.
- Close via `×` and verify header button returns to resting state and receives focus without any header height change.

### Examples
- File viewer drawer (`config.full.yaml`): header right group renders `[Find] [Copy] [Download] [Open in new tab] | [×]`; opening Find shows `[icon] [input] [0 / 0] [‹ disabled] [› disabled] [×]` pinned top-right.
- Diff viewer drawer (`FileViewerDrawer.tsx`): header right group renders `[Find] [‹] [›] [↻] | [×]`.
- Standalone file tab (`/files/:token`): header right group renders `[Find] [Copy] [Download]` (no `×` Close) and opens the identical floating find bar.

---

## FRQ.02: Layered `Cmd+F` / `Ctrl+F` Arbitration, Repeat-Shortcut Refocus, and `Escape` Isolation

Keyboard find gestures route exclusively to the topmost active surface, refocus the active find input uniformly on repeat presses, and isolate `Escape` dismissal so closing find never prematurely closes the enclosing drawer.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE any combination of Web Workbench layers is open: base managed chat or subagent session, right inspection drawer (showing a searchable or non-searchable file or diff), standalone file viewer tab, or a modal/full-screen overlay (such as Global History Search, Workspace Board, or a project/lifecycle modal).

**Triggers:**
- WHEN the operator presses `Cmd+F` (macOS) or `Ctrl+F` (Linux/Windows), presses `Cmd+F` / `Ctrl+F` a second time while a find bar is open, or presses `Escape` while a find bar is open.

**Shall:**
- WHEN a modal dialog or full-screen overlay is open, THE system SHALL NOT intercept `Cmd+F` / `Ctrl+F` to open find on an obscured conversation or drawer underneath.
- WHEN the inspection drawer is open over a managed chat and shows a searchable file or diff, THE drawer SHALL capture `Cmd+F` / `Ctrl+F`, open or refocus its own find bar, and preserve the background chat's find state (pausing its highlight paint while covered and restoring it cleanly without re-jumping when the drawer closes, across transcript-link, Files-panel, and Git-diff drawer paths).
- WHEN the inspection drawer is open over a managed chat and shows non-searchable content (image, binary, PDF, oversized file, HTML `Preview`, non-textual diff, loading, or error state), THE system SHALL NOT activate find on the covered conversation underneath.
- WHEN a surface's find bar is already open (across conversations, file viewer, and diff viewer), pressing `Cmd+F` / `Ctrl+F` again SHALL prevent the browser's native find overlay, refocus the active Workbench find input, and select its current text.
- WHEN `Escape` is pressed while a find bar is open inside the inspection drawer (whether focus is inside the find input or elsewhere in the drawer), THE system SHALL close only the find bar and restore focus without closing the inspection drawer; a subsequent `Escape` with the find bar closed SHALL dismiss the inspection drawer normally.

### How to test
- Open a managed chat, open `config.full.yaml` in the inspection drawer, press `Ctrl+F` (or `Cmd+F`), type `host`, click a code line inside the drawer, press `Ctrl+F` again, and confirm the find input regains focus with `host` selected and no native find opens while the background chat has no find bar.
- Press `Escape` once and verify the find bar closes while the file drawer remains open; press `Escape` a second time and verify the drawer closes.
- Open an image or HTML `Preview` in the inspection drawer over an active managed chat, press `Ctrl+F`, and confirm the covered chat does not open its find bar.
- Open Global History Search (`Ctrl+K`) over a managed chat, press `Ctrl+F`, and confirm the chat does not open a find bar behind the modal; over an open inspection drawer, open an in-drawer modal (such as `Copy manually` or an expanded Markdown diagram modal), press `Ctrl+F`, and confirm the drawer does not hijack focus behind that modal.
- Open find in a managed chat with a query, open a transcript file link, a Files preview, and a Git diff in turn, search inside the drawer, close the drawer, and verify the conversation's find bar retains its query and active index with highlights restored cleanly (no empty input alongside a stale jump).
- Open find in a managed chat, click a transcript paragraph, press `Ctrl+F` again, and verify the conversation find input regains focus with its query selected.

### Examples
- Drawer open (`config.full.yaml`) over active chat: `Ctrl+F` -> opens file find bar; click line 12 -> `Ctrl+F` -> refocuses & selects file find input; `Escape` -> closes file find bar only; `Escape` -> closes drawer.
- Drawer open (PNG image) over active chat: `Ctrl+F` -> background chat find bar stays closed.

---

## FRQ.03: File Viewer Search Across Source Pages, Markdown Preview, Mode Transitions, and Formats

In-view find in the file viewer searches full text immediately from 1 character across paginated source views and rendered Markdown previews while handling mode switches, file navigation, and non-searchable formats cleanly.

### Scenario

**Actor:** File Viewer

**Pre-conditions:**
- WHILE an operator views an inspected file in the right inspection drawer or standalone file viewer tab (text/code file, paginated > 2,000-line source file, Markdown file in `Preview` or `Raw`, HTML file in `Preview` or `Raw`, or non-textual/error/loading file state).

**Triggers:**
- WHEN the operator types a query of 1 or more characters, steps matches via `Enter` / `Shift+Enter` or `‹` / `›`, toggles `Preview | Raw`, or navigates to another file (nested Markdown link, Files panel click, or `Back`).

**Shall:**
- THE file viewer SHALL evaluate case-insensitive literal substring matches immediately from 1 character, starting at match `1 / M` in top-to-bottom order and wrapping cleanly at the first and last match.
- WHILE in source view (text/code, Markdown `Raw`, HTML `Raw`), THE file viewer SHALL search the complete loaded file text excluding gutter line numbers; in files exceeding 2,000 lines, THE count SHALL include matches across all pages, stepping onto an off-page match SHALL automatically switch to the page containing that match and scroll the match into view, and stepping SHALL NOT alter or clear any active line selection (`L<n>` chip).
- WHILE in Markdown `Preview` mode, THE file viewer SHALL match only visible rendered text (ignoring raw Markdown punctuation such as `#`, `**`, or hidden link URLs); toggling a Markdown file between `Preview` and `Raw` SHALL keep an open find bar open and immediately recompute matches for the newly active mode.
- WHILE viewing an HTML file in `Preview` mode, THE header SHALL keep the find button rendered in a disabled state with tooltip `Switch to Raw to find in source` (preventing horizontal shift of adjacent controls); switching to `Raw` SHALL enable find, and switching from `Raw` back to `Preview` SHALL close any open find bar and clear highlights.
- WHILE viewing an image, binary, PDF, oversized placeholder, loading, or error state, THE header SHALL omit the find button and prevent opening a find bar.
- WHEN navigating to another file (nested link, Files tree selection, or `Back`), THE file viewer SHALL reset the find bar state so previous queries, counts, or highlights never leak into the new document.

### How to test
- Open a 4,200-line source file, select line `14` (`L14` chip visible), open find, type a token occurring once on page 1 and twice on page 2, verify counter shows `1 / 3`, press `Enter` to advance to `2 / 3`, and verify the viewer automatically switches to lines `2001–4000`, highlights the match on page 2, and preserves the `L14` chip.
- Search for a line number such as `2410` that does not appear in code text and confirm `0 / 0` (gutter numbers excluded).
- Open a Markdown file containing `**shortcut**` and `[guide](./other.md)`, search `**` in `Preview` (`0 / 0`) and `shortcut` (`1 / N`), switch to `Raw`, and verify find stays open and now matches `**` and raw link targets.
- Open an HTML file in `Preview`, verify Find button is visible and disabled with tooltip `Switch to Raw to find in source` and adjacent `Copy`/`Download`/`Open` positions do not shift when switching to `Raw`; open find in `Raw`, search a tag/word, then switch back to `Preview` and verify the find bar closes and highlights clear.
- Open a nested link from Markdown preview (or select another file in Files) while find is open, and confirm the newly opened file starts with clean find state.

### Examples
- 4,200-line Go file with `ScanConversation` on line 16 (page 1) and lines 2410, 2414, 2415 (page 2): typing `ScanConversation` shows `1 / 4` on page 1; pressing `Enter` jumps to page 2 showing `2 / 4`; pressing `Shift+Enter` jumps back to page 1 showing `1 / 4`.
- HTML file: `Preview` -> Find button `disabled`, `Copy` x-coordinate = `X`; switch to `Raw` -> Find button enabled, `Copy` x-coordinate remains `X`.

---

## FRQ.04: Diff Viewer Search Across Staged, Unstaged, and Untracked Patches

In-view find in the diff viewer searches across all displayed textual diff sections as one unified document and resets or refreshes cleanly as the diff changes.

### Scenario

**Actor:** Diff Viewer

**Pre-conditions:**
- WHILE an operator inspects a file diff inside the right inspection drawer (either a textual diff with one section, both Staged and Unstaged sections, an Untracked file patch, a plain non-hunk textual patch, or a non-textual diff placeholder/error state).

**Triggers:**
- WHEN the operator opens find via the header button or `Cmd+F` / `Ctrl+F`, enters a 1+ character query, steps matches via `Enter` / `Shift+Enter` or `‹` / `›`, refreshes the diff (`↻`), or steps to an adjacent changed file (`‹` / `›` file steppers).

**Shall:**
- WHILE displaying textual patch content (hunk-rendered or plain-text patch), THE diff viewer SHALL search case-insensitively from 1 character across all rendered patch sections (excluding gutter line numbers and non-content chrome), report one combined `N / M` count in top-to-bottom order, and step smoothly across section boundaries (`Staged` -> `Unstaged` -> wrap to `1 / M`).
- WHILE displaying a non-textual diff placeholder (binary, oversized, conflict, submodule, inaccessible) or loading/error state, THE diff viewer SHALL omit the find button and prevent opening a find bar.
- WHEN the operator steps to a previous or next changed file, THE diff viewer SHALL reset find state so stale queries and highlights do not carry over.
- WHEN the operator refreshes the current diff, THE diff viewer SHALL recompute matches and highlights against the refreshed patch content.

### How to test
- Open a changed file that has both Staged and Unstaged hunks containing a shared identifier (e.g., `surface`), open find via `Ctrl+F`, enter `surface`, confirm combined total spans both sections, step from the last Staged match into the first Unstaged match and wrap back to `1 / M`, and confirm line numbers in the diff gutter are not counted.
- Open a plain non-hunk textual diff (e.g., mode/rename metadata text) and verify search matches within it.
- Click `↻` Refresh after the file changes on disk and verify match count updates accurately.
- Click `›` Next file in the diff header and verify the find bar resets cleanly for the next file.
- Open a binary changed file and verify the find button is omitted and `Ctrl+F` does not open find on the background chat.

### Examples
- File with 2 occurrences of `surface` in Staged and 2 in Unstaged: typing `surface` shows `1 / 4`; pressing `Enter` twice moves active highlight from Staged (`2 / 4`) into Unstaged (`3 / 4`); pressing `Enter` twice more wraps from `4 / 4` back to `1 / 4`.

---

## FRQ.05: Two-Tier Match Highlighting, Non-Destructive Rendering, and Viewport Clearance

Visible matches use readable two-tier highlighting without altering document DOM semantics, clear immediately when inactive, and remain unobstructed by the pinned find bar or sticky chrome.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE a find bar is open on any searchable reading surface (source view, Markdown preview, diff viewer, or conversation).

**Triggers:**
- WHEN matches are rendered, stepped through, scrolled, cleared, narrowed to zero matches (`0 / 0`), or dismissed.

**Shall:**
- THE surface SHALL highlight all visible occurrences of the query with a subtle non-active tint and distinguish the active match with a higher-contrast emphasis color readable in both dark and light themes over code, Markdown prose, and diff addition/deletion backgrounds.
- THE highlighting SHALL NOT break syntax coloring, clickable links in Markdown/source, native text selection/copy, right-click selected-line context menus, or active line selection.
- WHEN the query is cleared, yields `0 / 0`, or the find bar is closed, THE surface SHALL remove all match highlights immediately.
- WHILE open, THE find bar SHALL remain pinned at the top-right of the reading viewport during scrolling, reserve top clearance so line 1 and any sticky source pagination controls remain accessible, and scroll each active match into view clear of the find bar (and sticky pagination bar, when present).

### How to test
- Inspect active and non-active match contrast in both dark and light themes across source code, Markdown preview, and diff addition (`+`) / deletion (`-`) lines.
- With matches highlighted in source view, verify syntax coloring stays intact, select lines via gutter click or mouse drag, right-click to open line actions, and copy text normally.
- In a Markdown file with a clickable file link containing the search term, verify clicking the link still navigates while highlighted.
- Scroll down a long file with find open and confirm the find bar stays pinned at top-right; step to a match on line 1 and confirm it is visible below the find bar (and below the sticky pagination bar in > 2,000-line files).
- Change the query to `nonexistent_xyz` (`0 / 0`), then clear the input, then close the bar, confirming zero residual highlights at each step.

### Examples
- Match on line 1 of `config.full.yaml`: scrolling to match `1 / N` keeps line 1 cleanly visible below the pinned find bar's bottom edge.
- Query changed from `host` (`1 / 4`) to `hostzzz` (`0 / 0`): all 4 highlights vanish immediately and `‹` / `›` buttons become disabled.

---

## FRQ.06: Conversation and Subagent Find Continuity

Managed chats and delegated subagent sessions operate through the unified find bar and shortcut arbitration layer without regressing server-backed full-history search capabilities.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an operator is viewing an active or archived managed chat or delegated subagent session (including conversations with unloaded earlier history pages, pre-compaction turns, bounded tool outputs, or excluded projects / `memory.enabled: false`).

**Triggers:**
- WHEN the operator opens find via header button or `Cmd+F` / `Ctrl+F`, enters 1–2 characters, enters 3+ characters, steps across paginated history matches, triggers a search failure, or presses `Cmd+F` / `Ctrl+F` again while open.

**Shall:**
- THE find bar SHALL display `min 3` guidance for 1–2 character queries without firing premature requests, show a delayed flicker-free loading spinner in the leading icon slot when server search takes noticeable time, and display an inline alert if the search request fails.
- THE find bar SHALL locate matches across the full recorded history (including unloaded pages and pre-compaction turns) using server-authoritative entry counts (`N / M` matching entries), jump to and land on unloaded pages automatically, tint eligible visible matches in other currently mounted rows subtly while emphasizing matches inside the landed active entry, reveal matches inside bounded tool outputs, and keep floating `↑` / `↓` scroll controls clear of the bar.
- WHEN `Cmd+F` / `Ctrl+F` is pressed again while the conversation find bar is open, THE bar SHALL refocus and select its query input per `FRQ.02`.

### How to test
- Open a multi-page managed chat (and a delegated subagent session), press `Ctrl+F`, enter `ab` (verify `min 3` status and no search request), enter `abc`, verify `N / M` count across unloaded pages, step to an earlier unloaded page match, verify automatic page load + highlight + bounded output reveal + unobstructed `↑` / `↓` buttons.
- Simulate a delayed search response and a failed search response to verify delayed spinner and inline error alert in the unified bar.
- Click into the transcript while the conversation find bar is open, press `Ctrl+F`, and confirm focus returns to the find input with `abc` selected.

### Examples
- Query `ab` in a managed chat -> counter reads `min 3`, steppers disabled.
- Query `index` matching turn #4 (unloaded) and turn #42 (visible, containing two occurrences of `index`, alongside another visible turn #43 mentioning `index`): counter displays entry count (`2 / 2` or `3 / 3` matching entries, never DOM occurrence count), visible occurrences in turn #43 receive subtle tint, and matches inside landed turn #42 receive active emphasis.

---

## NRQ.01: Visual Consistency, Themes, Responsive Layout, and Accessibility

All find triggers, floating bars, and highlights meet Web Workbench visual guidelines and keyboard accessibility standards in dark and light themes across desktop and narrow viewports.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE Web Workbench is rendered in dark theme or light theme at desktop (`>= 920px`) or narrow (`< 920px`) viewport widths.

**Triggers:**
- WHEN an operator opens, navigates, and dismisses the find bar using mouse, touch, or keyboard-only navigation across all covered surfaces.

**Shall:**
- THE find bar SHALL fit within the reading viewport without horizontal overflow or clipping at both desktop and narrow widths, preserve static header height, expose `role="search"`, announce match counts/status via `role="status"`, show clear focus-visible outlines, and keep all header and bar icon buttons at `26×26px` with accessible labels and shortcut hints.

### How to test
- Inspect every covered surface (file drawer, large paged file, Markdown, HTML, standalone tab, diff drawer, conversation) in both dark and light themes at desktop (`>= 920px`) and narrow (`< 920px`) viewports.
- Traverse header find button -> find input -> `‹` -> `›` -> `×` via `Tab` / `Shift+Tab`, `Enter` / `Shift+Enter`, and `Escape`, verifying focus outlines and screen-reader roles/labels.

### Examples
- Narrow viewport (`720px`) with file drawer open: header controls and pinned find bar remain inside the drawer bounds with zero horizontal clipping.

---

## NRQ.02: Startup Transfer Budget and Interactive Responsiveness

Unifying in-view find preserves cold-load startup transfer budgets and remains responsive on large documents.

### Scenario

**Actor:** Web Workbench Build & Runtime

**Pre-conditions:**
- WHILE building production web assets and while interacting with large text files (up to the viewer preview size limit) or multi-section diffs.

**Triggers:**
- WHEN the production web bundle is built and verified, and WHEN an operator types or steps continuously in a large file or diff.

**Shall:**
- THE production build SHALL keep find bar code and styles out of the cold startup entry path and pass all startup bundle budget and lazy-CSS isolation checks.
- TYPING a query and stepping across matches in a multi-thousand-line file or multi-hunk diff SHALL remain interactive without perceptible UI stalls.

### How to test
- Run the Web Workbench production build and verify the startup bundle budget and deferred CSS isolation checks pass without relaxing existing limits.
- Open a large multi-thousand-line text file (e.g., 5,000+ lines) and type/step common substrings (e.g., `e`, `err`, `return`), confirming smooth input updates and page transitions.

### Examples
- Cold page load of Workbench main screen does not download find bar CSS or deferred viewer/find chunks until a user opens a viewer or invokes find.

---

## NRQ.03: Systemic Reuse Across Reading Surfaces

No end-to-end runtime scenario. `NRQ.03` is a structural reuse constraint verified during architectural assessment and implementation code review (confirming one shared find bar component, one layered shortcut arbitration owner, and shared highlight/viewport-reveal helpers without per-surface duplication); its observable cross-surface behavioral parity is already verified by `FRQ.01`–`FRQ.06`.
