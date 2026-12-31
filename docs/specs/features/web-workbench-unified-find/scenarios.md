# Test Scenarios for Unified In-View Find Across Web Workbench

See [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), [architecture.md](architecture.md), and [`web-workbench-file-editing/architecture.md`](../web-workbench-file-editing/architecture.md).

---

## FRQ.01: Uniform Find Bar and Quiet-Chrome Header Trigger

Every searchable Workbench surface exposes one consistent `26×26px` ghost icon find trigger in its panel header and opens one standardized non-modal floating find bar anchored at the top-right inside its viewport without shifting header layout.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an operator is viewing or editing any searchable surface: a managed chat, a delegated subagent session, a textual/Markdown/HTML-Raw file in `CenterInspectionStage` or `/files/:token`, or a textual Git diff in `CenterInspectionStage` or a standalone diff tab.

**Triggers:**
- WHEN the operator inspects the panel header, clicks the find button while closed, clicks the find button again while open, or dismisses the find bar via `×`.

**Shall:**
- THE header SHALL display the unified `26×26px` ghost icon find button in its prescribed Priority+ slot across desktop and narrow panes without clipping controls.
- WHEN clicked while closed, THE surface SHALL open the pinned floating find bar containing the leading search icon (or delayed loading spinner for asynchronous search), query input with focus, tabular match status/counter, disabled-when-empty `‹` / `›` steppers, and `×` close control, mark the header button pressed (`aria-pressed="true"`), and keep header height and button positions static.
- WHEN clicked while already open, THE surface SHALL keep the current query and match results intact, refocus the find input, and select its current text.
- WHEN `×` is clicked, THE surface SHALL close the find bar, clear the pressed header state, and restore keyboard focus safely.

### How to test
- Open each searchable surface (embedded `FileViewer`, standalone `/files/:token`, embedded `DiffView`, standalone diff tab, managed chat, subagent session) and inspect trigger placement, `26×26px` geometry, and Priority+ narrow-width behavior.
- Open the find bar on each surface, enter a matching query, click elsewhere in the viewport, click the header find button again, and verify the query and match index remain intact while the input regains focus with text selected.
- Close via `×` and verify the header button returns to resting state and receives focus without header height shift.

---

## FRQ.02: Layered `Cmd+F` / `Ctrl+F` Arbitration, Repeat-Shortcut Refocus, and `Escape` Isolation

Keyboard find gestures route exclusively to the topmost active surface (including while a `CodeMirror 6` editor has focus), refocus the active find input uniformly on repeat presses, and follow the canonical Workbench `Escape` cascade.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE any combination of Web Workbench layers is open: base managed chat or subagent session, center inspection stage (searchable or non-searchable file, diff, or Hosted Review), standalone file or diff tab (with or without narrow Changes overlay), or a modal/full-screen overlay (Global History Search, Workspace Board, dirty-leave confirmation, project/lifecycle modal, `BlamePopover`).

**Triggers:**
- WHEN the operator presses `Cmd+F` / `Ctrl+F`, presses `Cmd+F` / `Ctrl+F` a second time while a find bar is open, or presses `Escape`.

**Shall:**
- WHEN a modal dialog or full-screen overlay is open, THE system SHALL NOT intercept `Cmd+F` / `Ctrl+F` to open find on an obscured view underneath.
- WHEN `CenterInspectionStage` is active over a managed chat and shows a searchable file or diff (even with focus inside `CodeMirror 6`), `Cmd+F` / `Ctrl+F` SHALL open or refocus that inspection surface's find bar and preserve the background chat's find state cleanly.
- WHEN `CenterInspectionStage` shows non-searchable content (image, binary, PDF, oversized file, HTML `Preview`, Hosted Review, non-textual diff, loading, or error state), `Cmd+F` / `Ctrl+F` SHALL NOT activate find on the covered conversation underneath.
- WHEN a surface's find bar is already open (across conversations, `FileViewer`, and `DiffView`), pressing `Cmd+F` / `Ctrl+F` again SHALL prevent the browser's native find overlay, refocus the active Workbench find input, and select its current text.
- WHEN `Escape` is pressed, THE system SHALL follow `Menu/Popover (incl. BlamePopover) -> Active foreground Find bar (with visible covering Board/floating sidebar dismissing before any covered inactive Find bar underneath) -> Center full-width focus -> Inspection Back`, closing at most one layer per keypress and restoring focus safely.

### How to test
- Open a tracked file in `CenterInspectionStage` over a managed chat, enable `Git blame`, open a `BlamePopover`, and open Find: verify `Escape` #1 closes `BlamePopover`, `Escape` #2 closes Find (leaving `FileViewer` open and center focus intact), `Escape` #3 exits center focus (when expanded), and `Escape` #4 steps back from `FileViewer`.
- Click inside the `CodeMirror 6` editor while Find is open, press `Cmd/Ctrl+F`, and confirm the Workbench find input regains focus with text selected and no native browser find appears.
- Open an image, HTML `Preview`, or Hosted Review over a managed chat, press `Cmd/Ctrl+F`, and confirm the covered chat does not open find.

---

## FRQ.03: File Viewer Search Across Virtualized Source, Live Edits, Markdown Preview, Mode Transitions, and Formats

In-view find in `FileViewer` searches full text immediately from 1 character across virtualized `CodeMirror 6` source (clean or dirty) and rendered Markdown previews while handling mode switches and non-searchable formats cleanly.

### Scenario

**Actor:** File Viewer

**Pre-conditions:**
- WHILE an operator views or edits a file in `CenterInspectionStage` or `/files/:token` (plain/code text up to 2 MiB, Markdown in `Preview` or `Raw`, HTML in `Preview` or `Raw`, or non-textual/error/loading state).

**Triggers:**
- WHEN the operator types a 1+ character query, steps matches via `Enter` / `Shift+Enter` or `‹` / `›`, edits text while find is open, toggles `Preview | Raw`, or navigates to another file.

**Shall:**
- THE file viewer SHALL evaluate case-insensitive literal substring matches immediately from 1 character in top-to-bottom order with wrap-around.
- WHILE in source view (`CodeSourceSurface`), THE file viewer SHALL search the complete virtualized document (including off-viewport lines and unsaved edits, excluding line-number and Git blame gutters), update counts and highlights live as the buffer changes, scroll off-viewport matches into view cleanly on step, and preserve any active line selection (`L<n>` chip).
- WHILE in Markdown `Preview` mode, THE file viewer SHALL match only visible rendered text (including live draft text when dirty, ignoring raw Markdown punctuation); toggling Markdown between `Preview` and `Raw` SHALL keep find open and recompute matches for the active mode.
- WHILE viewing HTML in `Preview` mode, THE header SHALL render Find as a focusable disabled control with tooltip `Switch to Raw to find in source`; switching to `Raw` SHALL enable find, and switching `Raw -> Preview` SHALL close find and clear highlights without stealing focus from `Preview | Raw`.
- WHILE viewing non-textual or error/loading states, THE header SHALL omit Find; navigating to another file SHALL reset find state cleanly.

### How to test
- Open a 5,000-line source file, select line `14` (`L14` chip), open Find, search a symbol occurring near line 16 and line 4,200, step directly across virtualized lines without pagination, type an additional occurrence of the term in the editor and confirm total count increments live, and verify `L14` stays intact and gutter/blame text is never matched.
- Open Markdown, test `Preview <-> Raw` transition with find open (both clean and dirty).
- Open HTML, verify disabled Find button + tooltip in `Preview`, enabled Find in `Raw`, and focus-safe close on `Raw -> Preview`.

---

## FRQ.04: Diff Viewer Search Across Split, Unified, Multi-Section, and Working-Tree Diffs

In-view find in `DiffView` searches across all displayed textual diff sections (including deleted lines, collapsed unchanged context, and live working-tree edits) in both `Split` and `Unified` layouts across embedded and standalone diff views.

### Scenario

**Actor:** Diff Viewer

**Pre-conditions:**
- WHILE an operator inspects or edits a file diff in `CenterInspectionStage` or a standalone diff tab (`Staged`, `Unstaged`/`Untracked`, combined `Staged` + `Unstaged`, `Committed`, single `Commit`, plain metadata patch, or non-textual placeholder).

**Triggers:**
- WHEN the operator opens find via header button or `Cmd/Ctrl+F`, types a query, steps matches, switches `Split <-> Unified` or `Word wrap`, edits the working-tree side, refreshes (`↻`), or steps to an adjacent file (`‹` / `›`).

**Shall:**
- WHILE displaying textual diff content, THE diff viewer SHALL search case-insensitively from 1 character across all sections in visual top-to-bottom order (covering unchanged, added, and deleted lines without double-counting unchanged context in `Split` mode and excluding gutter numbers), report one combined `N / M` count, wrap cleanly, and automatically uncollapse any collapsed unchanged region when stepping onto a match inside it.
- LIVE edits on the working-tree side (`RM64`) SHALL keep match counts and highlights synchronized; switching `Split <-> Unified` or `Word wrap` SHALL retain the open find query and recompute highlights cleanly.
- NON-TEXTUAL diff placeholders and loading/error states SHALL omit Find; stepping to another changed file (`‹` / `›`) SHALL reset find state; refreshing (`↻`) SHALL recompute matches against refreshed content.

### How to test
- Open a file with both `Staged` and `Unstaged` sections containing a shared identifier plus an occurrence inside collapsed unchanged lines; open Find in `Split` mode, verify combined `N / M` without duplicate unchanged counts, step across `Staged -> Unstaged` and onto the collapsed match (confirming auto-uncollapse and reveal), switch to `Unified` mode and verify deleted-chunk matches are still counted and revealed, type a new match on the working-tree side and verify count updates live, then step to next file and confirm reset.

---

## FRQ.05: Two-Tier Match Highlighting, Non-Destructive Rendering, and Viewport Clearance

Visible matches use readable two-tier highlighting across dark and light themes without corrupting syntax highlighting, blame gutters, editing, links, or selection, clear immediately when inactive, and stay unobstructed by the pinned find bar.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE a find bar is open on any searchable surface (`FileViewer` source, Markdown preview, `DiffView`, or conversation).

**Triggers:**
- WHEN matches are rendered, stepped through, scrolled horizontally/vertically, narrowed to `0 / 0`, cleared, or dismissed.

**Shall:**
- ALL visible occurrences SHALL use `--sf-find-match-bg` while the active match SHALL use `--sf-find-active-bg` / `--sf-find-active-fg`, remaining legible over syntax colors, Markdown prose, and diff add/delete backgrounds in both themes.
- HIGHLIGHTING SHALL NOT break syntax coloring, Git blame gutters, editing/caret visibility, clickable links, native text selection/copy, right-click menus, or line selection.
- CLEARING the query, reaching `0 / 0`, or closing Find SHALL remove all highlights immediately.
- WHILE open, THE find bar SHALL stay pinned top-right, reserve top viewport clearance so line 1 and floating stream `↑` / `↓` controls stay accessible, and scroll active matches into view on both axes clear of the find bar and sticky gutters.

### How to test
- Inspect match contrast in dark and light themes across code, Markdown preview, and diff add/delete lines; verify line 1 and long horizontal lines scroll into view clear of `.sf-findbar` and sticky line numbers; confirm `0 / 0`, clear, and close leave zero residual highlights.

---

## FRQ.06: Conversation and Subagent Find Continuity

Managed chats and delegated subagent sessions operate through the unified find bar and shortcut arbitration layer while preserving server-backed full-history search (`min 3`, delayed spinner, inline error alert, server entry counts `N / M`, mounted-row subtle tint + landed-entry active highlight, bounded payload reveal, and state retention per conversation identity across center inspection stage open/close).

### How to test
- Open a multi-page managed chat and a subagent session, verify `min 3`, delayed spinner, error alert, unloaded page landing, mounted-row tint + landed highlight, preserved find state across opening/closing a file or diff in `CenterInspectionStage`, and repeat `Cmd/Ctrl+F` refocus.

---

## NRQ.01: Visual Consistency, Themes, Responsive Layout, and Accessibility

All triggers, floating bars, and highlights comply with [`ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) in dark and light themes across desktop (`>= 920px`) and narrow (`< 920px`) viewports, exposing `role="search"`, live `role="status"`, focus-visible outlines, and `26×26px` buttons without overflow or header shift.

---

## NRQ.02: Startup Transfer Budget and Interactive Responsiveness

`FindBar`, `FindBar.css`, `domFind`, and `codeFind` stay out of the cold startup entry path (`<= 140 KiB` entry, `<= 600 KiB` total Brotli) and load strictly on first find open; typing and stepping in 2 MiB virtualized files and multi-section diffs remain smooth without perceptible stalls.

---

## NRQ.03: Systemic Reuse Across Surfaces

No standalone end-to-end runtime scenario. Verified during architectural and code review: one shared `FindBar`, one `FindShortcutProvider`, one `CodeMirror 6` `codeFind` adapter shared across `FileViewer` source and `DiffView`, and one `domFind` engine shared across Markdown Preview and Conversations.
