# Test scenarios for Web Workbench Unified Center Stage and Diff Review

References: [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), [mockup.html](mockup.html).

## FRQ.01: Unified center stage without right-side inspection drawers

All inspection surfaces (`Diff View`, `File Viewer` from `Files` or conversation links, `Hosted Review`, and `Subagent Detail`) open inline in the center stage across Chat View, External Sessions, and Project View without blocking right-side drawers.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an operator is viewing a managed chat, an external session, or a project workspace in Web Workbench.
- WHILE (in Chat View) the conversation is scrolled away from the bottom and contains an unsent draft message in the composer, OR (in External Sessions / Project View) the transcript or project overview is scrolled away from the top.

**Triggers:**
- WHEN the operator opens a changed file from `Changes`, opens a file from `Files`, follows a file link inside a conversation or subagent transcript, activates `Create PR` / `Create MR`, or selects a subagent in `Activity`.

**Shall:**
- Web Workbench SHALL render the opened surface inline inside the center stage without mounting a right-side sliding drawer or dimmed conversation backdrop.
- On desktop (`>= 920px`), Web Workbench SHALL keep both the left `Chats` sidebar and the right `Inspector` visible and interactive, allowing the operator to click another file directly in `Changes` or `Files` to replace the center inspection view in place.
- On narrow viewports (`< 920px`), when a file or diff is opened from a floating Inspector overlay, Web Workbench SHALL dismiss the floating overlay immediately so the opened view is unobstructed.
- When the operator returns to the underlying conversation or overview, Web Workbench SHALL preserve the prior scroll position (and unsent composer draft in managed chats).

### How to test
- Open a managed chat with scrolled message history and typed unsent composer text on desktop (`1440px`), open a diff from `Changes`, switch directly to another file in `Changes`, open a file from `Files`, open a link from the transcript, and open `Create PR`. Verify no drawer backdrop appears and returning to the chat preserves both scroll position and draft text.
- Repeat opening a diff, a browsed file, and `Create PR` in an External Session and in Project View.
- Resize viewport below `920px`, open the floating Inspector overlay, select a file in `Changes` or `Files`, and verify the overlay closes and the center inspection view takes the full viewport width.

### Examples
- Desktop (`1440px`), Chat View scrolled to line 40 with draft `"check retry loop"` -> click `Changes.tsx` in `Changes` -> `Diff View` renders in center, `Changes` remains interactive on the right; click `review.go` -> `Diff View` switches in place; click `←` Back -> Chat View returns at prior scroll offset with `"check retry loop"` still in composer.
- Narrow viewport (`760px`), floating `Inspector` open -> click `Changes.tsx` -> floating overlay closes immediately and `Diff View` fills the viewport.

## FRQ.02: Inspection persistence across right Inspector tab switches

Switching right Inspector tabs keeps the active center inspection view open until explicitly closed, replaced, or invalidated by navigation.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE a `Diff View`, `File Viewer`, `Hosted Review`, or `Subagent Detail` inspection view is open in the center stage.

**Triggers:**
- WHEN the operator switches between `Activity`, `Changes`, `Files`, and `Terminal` tabs in the right Inspector; OR
- WHEN the operator clicks another inspection target, toggles the already-active item off, activates `←` Back or `×` Close, presses `Escape`, switches to a different chat or project, or switches checkouts/worktrees in `Changes`.

**Shall:**
- Switching tabs in the right Inspector SHALL keep the active center inspection view mounted and interactive without resetting its state (for example, keeping `Diff View` or `File Viewer` open while switching to `Terminal`).
- Clicking a different target in `Changes`, `Files`, or `Activity` SHALL switch the center inspection view to that target; toggling the active item off, navigating back/closing, switching chats/projects, or switching checkouts/worktrees SHALL close or replace the center inspection view accordingly.

### How to test
- Open `Changes.tsx` diff in the center stage, expand a context block, then switch the right Inspector from `Changes` to `Terminal`, `Files`, `Activity`, and back to `Changes`. Verify the diff stays open with its expanded context intact.
- Switch to another chat or select another worktree in the `Changes` checkout selector and verify the previous checkout's diff closes cleanly.

### Examples
- Center shows `Changes.tsx` diff -> click `Terminal` tab -> `Terminal` renders on the right while `Changes.tsx` stays open in the center.
- Center shows `Changes.tsx` diff -> switch checkout selector from main checkout to a linked worktree -> previous diff closes cleanly.

## FRQ.03: Uniform header navigation, nested viewer stack, and layered `Escape` dismissal

Center-stage inspection views follow one consistent Back/Close header convention and layered `Escape` dismissal order.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an operator opens an inspection view at stack depth 1 (directly from chat, project overview, `Changes`, `Files`, or `Activity`) OR at nested depth > 1 (for example, `Subagent Detail -> Markdown file -> linked Go file`, or `Markdown file -> linked file`, including when the nested file is loading or returns a read error).

**Triggers:**
- WHEN the inspection header renders; OR
- WHEN the operator clicks `←` Back, clicks `×` Close, clicks the active item again in `Changes`/`Files`/`Activity`, or presses `Escape` with focus outside editable inputs and terminal viewports.

**Shall:**
- At stack depth 1, Web Workbench SHALL display a leading `←` Back button and omit a redundant trailing `×` Close button.
- At stack depth > 1 (including loading and error fallback headers), Web Workbench SHALL display both a leading `←` Back button (stepping back one level) and a trailing `×` Close button (dismissing the viewer stack to the parent conversation, subagent, or project overview).
- Clicking the already-active item in `Changes`, `Files`, or `Activity` SHALL close its center inspection view back to the underlying view.
- Pressing `Escape` (outside editable fields and terminal viewports) SHALL dismiss layers strictly from outermost to innermost: (1) any open header menu or popover, (2) center-stage full-width focus mode, (3) one step back in the inspection stack.

### How to test
- Open a single file from `Files`: verify `←` Back is visible and trailing `×` Close is absent; click the same file in `Files` again and verify the viewer closes.
- Open a subagent in `Activity`, follow a link to a Markdown file, then follow a link inside that Markdown file to a valid Go file and to a missing file (error state): verify both `←` Back and `×` Close appear on the depth > 1 headers, `←` steps back one file, and `×` returns to `Subagent Detail`.
- Open a diff in full-width focus mode with the path-copy menu open and press `Escape` three times: verify press 1 closes the menu, press 2 exits full-width focus mode, and press 3 returns to the chat.

### Examples
- Stack `[Subagent -> diff-review.md -> review.go]` -> click `←` -> returns to `diff-review.md`; from depth 3 click `×` -> returns to `Subagent`.
- Full-width `Diff View` + open path-copy menu -> `Escape` #1 closes menu -> `Escape` #2 restores three-pane layout -> `Escape` #3 closes `Diff View` back to chat.

## FRQ.04: Width-bounded Hosted Review form in the center stage

Hosted PR/MR creation renders centered with a readable maximum width inside the center stage across Chat View and Project View while keeping `Changes` live.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an operator is in Chat View or Project View with a Git checkout eligible for hosted review and opens `Create PR` / `Create MR` from `Changes`.

**Triggers:**
- WHEN the Hosted Review view opens on a wide desktop viewport, the operator types a draft title/description, closes or switches away, and reopens it.

**Shall:**
- Web Workbench SHALL render the Hosted Review form inside the center stage with a leading `←` Back button and its inputs centered inside a bounded readable width rather than stretching full width across ultra-wide viewports.
- Web Workbench SHALL keep the right `Changes` panel visible and interactive beside the form so committed files and branch status can be verified without leaving the form.
- Web Workbench SHALL preserve existing draft persistence across reopenings and checkout switches.

### How to test
- Open `Create PR` from `Changes` in Chat View and in Project View at `1600px` width: verify the form column stays centered and width-bounded while `Changes` remains visible on the right.
- Type a title and description, navigate back with `←`, reopen `Create PR`, and verify the draft text is preserved.

### Examples
- Wide viewport (`1600px`), Project View -> click `Create PR` -> centered bounded form opens in center stage beside live `Changes` tree; draft text survives Back and reopen.

## FRQ.05: Full-width focus mode for Diff View, File Viewer, and embedded `Terminal`

Center-stage `Diff View` and `File Viewer`, plus the embedded `Terminal` when a session exists, can temporarily expand to full workspace width beneath the Top Bar and restore cleanly.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an operator is on desktop (`>= 920px`) with `Diff View` or `File Viewer` open in the center stage (and at least one sidebar open) OR with at least one session open in the right `Terminal` tab.

**Triggers:**
- WHEN the operator activates `Expand to full width`, activates `Restore width`, clicks Top Bar `Chats` or `Inspector`, presses `Escape`, switches chats/projects, or closes the last terminal session; OR
- WHEN the viewport is narrow (`< 920px`), the viewer is in a standalone tab, both sidebars are closed (for `Diff View`/`File Viewer`), or no terminal session is open (for `Terminal`).

**Shall:**
- Activating `Expand to full width` SHALL expand the active surface (`Diff View`, `File Viewer`, or `Terminal`) across the workspace beneath the Top Bar without mutating saved sidebar dock preferences, and Top Bar `Chats` and `Inspector` buttons SHALL display their outline (panel-hidden) icons.
- Expanding `Terminal` SHALL keep a single live terminal viewport mounted, refit terminal columns and rows to the expanded workspace width, and preserve whatever view (`Chat`, `Diff View`, `File Viewer`, `Hosted Review`, or `Subagent Detail`) is open in the center stage underneath.
- Activating `Restore width` SHALL restore the exact prior layout (including the open center view when returning from expanded `Terminal`). Activating Top Bar `Chats` or `Inspector` during focus mode SHALL exit focus mode and reveal that sidebar.
- Pressing `Escape` SHALL exit full-width focus mode for `Diff View` and `File Viewer`, whereas while focus is inside the terminal viewport `Escape` SHALL pass directly to the shell without exiting focus mode.
- Switching chats or projects, or closing the last terminal session, SHALL exit terminal full-width focus mode automatically.
- The focus toggle SHALL be omitted on narrow viewports (`< 920px`), in standalone browser tabs, on `Diff View`/`File Viewer` when neither sidebar is currently open (unless already expanded), and on `Terminal` when no session is open (unless already expanded).

### How to test
- On `1280px` laptop width with both sidebars open and `Diff View` open: click `Expand to full width` -> verify full-width rendering and outline Top Bar pane icons -> press `Escape` -> verify both sidebars restore unchanged.
- Re-enter full-width focus on `File Viewer` and click Top Bar `Inspector` -> verify focus mode exits and Inspector opens.
- Open `Diff View` in center and `Terminal` on the right with a running shell; click `Expand to full width` in the Terminal header -> verify only one terminal viewport exists, terminal width increases, Top Bar pane icons show outline, pressing `Escape` inside the terminal sends `\x1b` to the shell without exiting focus mode, and clicking `Restore width` restores `Diff View` in the center beside docked `Terminal`.
- While `Terminal` is expanded, close the last terminal tab (or switch to another chat) and verify focus mode exits cleanly.
- Verify the toggle is omitted when viewport `< 920px`, in standalone tabs, when both sidebars are closed (for Diff/File Viewer), and when Terminal has zero sessions.

### Examples
- Center `Changes.tsx` diff + Right `Terminal` (`zsh`) -> click `Expand to full width` in Terminal -> single wide `zsh` terminal fills workspace; press `Escape` inside `vim` -> `vim` receives `Escape`, stays expanded; click `Restore width` -> `Changes.tsx` diff + right `Terminal` return intact.

## FRQ.06: Split and unified diff switching with automatic narrow fallback

`Diff View` defaults to side-by-side `Split` on desktop, remembers user preference, and falls back to `Unified` automatically when the pane is too narrow without overwriting the saved choice.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an operator views a textual diff in center-stage `Diff View` or in a standalone diff tab.

**Triggers:**
- WHEN `Diff View` opens on a fresh browser profile; OR
- WHEN the operator switches between `Split` and `Unified` and reloads; OR
- WHEN the diff pane narrows below the readable split threshold (narrow viewport or laptop width with both sidebars docked) and later widens again (by collapsing `Chats`, widening the window, or activating full-width focus mode).

**Shall:**
- On a fresh desktop profile with sufficient pane width, `Diff View` SHALL default to `Split` mode and display the `Split | Unified` switcher.
- Switching between `Split` and `Unified` SHALL persist across page reloads for that browser.
- When the rendered diff pane is narrower than the readable split threshold, `Diff View` SHALL render `Unified` mode and omit the `Split | Unified` switcher without overwriting the saved preference.
- When the pane widens above the threshold again, `Diff View` SHALL automatically restore `Split` mode (if `Split` was the saved preference) and show the switcher.

### How to test
- Clear browser storage, open a diff at `1440px` desktop -> verify `Split` is active; switch to `Unified`, reload -> verify `Unified` persists; switch back to `Split`.
- Shrink the window to `1200px` with both sidebars open -> verify diff falls back to `Unified` and switcher is hidden.
- Click `Expand to full width` (or collapse `Chats`) -> verify diff automatically restores `Split` mode and switcher reappears.

### Examples
- Saved preference `Split` -> laptop `1200px` with both sidebars open -> renders `Unified`, switcher omitted -> click `Expand to full width` -> restores `Split` automatically.

## FRQ.07: Line wrapping default and paired horizontal scrolling in Split mode

`Diff View` wraps long lines by default and toggles cleanly to horizontal column scrolling without per-line clipping or row misalignment.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an operator views a textual diff containing long lines (for example, lines exceeding 140 characters) in `Split` or `Unified` mode.

**Triggers:**
- WHEN `Diff View` opens on a fresh browser profile, and WHEN the operator toggles the `Word wrap` header control and reloads.

**Shall:**
- `Diff View` SHALL start with `Word wrap` enabled by default and persist the toggle state per browser.
- With `Word wrap` off (`Scroll`), left and right split code panes SHALL scroll horizontally as columns with a clear scroll affordance when overflowing (never clipping individual lines independently) while keeping paired unchanged, modified, and filler rows vertically aligned across columns.

### How to test
- Open a diff containing long added, deleted, and unchanged lines in `Split` mode on a fresh profile -> verify lines wrap cleanly with no horizontal overflow.
- Toggle `Word wrap` off -> verify horizontal scrolling operates cleanly per column with aligned row numbers across left and right columns and a visible scroll affordance; reload and verify `Scroll` preference persists.

### Examples
- Long 180-character line modified in `Split` mode: `Wrap` ON shows full line wrapped with matching row height across left/right; `Wrap` OFF enables column horizontal scrolling with paired lines staying horizontally aligned.

## FRQ.08: Lazy on-demand expansion of unmodified context across scopes and failure paths

Textual diffs allow expanding hidden context above, between, and below hunks lazily on demand across all diff scopes while obeying access and size limits.

### Scenario

**Actor:** Web Workbench and Operator API

**Pre-conditions:**
- WHILE an operator inspects a diff in `Staged`, `Unstaged`, `Committed`, single `Commit`, or combined local diff scope for either a task checkout or a project checkout.

**Triggers:**
- WHEN the diff initially loads; OR
- WHEN the operator clicks an incremental expand control (above first hunk, between hunks, or below final hunk) or the header `Expand all unmodified lines` toggle; OR
- WHEN the file is a pure addition, pure deletion, binary/non-text preview, oversized revision, protected path, stale checkout, or the lazy content request fails.

**Shall:**
- Initial diff loading SHALL transfer only patch hunks and SHALL NOT pre-fetch full before/after file contents.
- On the first expansion action, Web Workbench SHALL fetch full before/after file contents lazily through the Operator API validated against the displayed patch version, reveal the requested unmodified lines (preserving contiguous line numbering), and keep hydrated file contents reusable across `Split | Unified`, `Word wrap`, and unchanged checkout refreshes without refetching.
- The header expand/collapse toggle SHALL expand all unmodified lines in the displayed file and, when toggled off, collapse all unmodified lines including prior incremental expansions without refetching.
- Modified renames SHALL resolve before/after contents from their prior and current paths to support context expansion; pure renames, pure additions, pure deletions, binary/non-text previews, and oversized revisions SHALL omit non-functional expansion controls.
- If the file changed on disk between initial patch load and expansion, if raw unstaged bytes disagree with a `.gitattributes`-filtered Git patch, or if the lazy content request fails (for example, version mismatch / stale checkout, protected path, size limit exceeded, or transient server error), Web Workbench SHALL reject mismatched rows prior to hydration, report the failure inline without losing the already-rendered hunks (while purging content immediately if checkout ownership or access was revoked), and recover cleanly when refreshed.

### How to test
- Inspect network traffic when opening a modified multi-hunk file diff in `Staged`, `Unstaged`, `Committed`, and single `Commit` scopes (both task and project targets): verify no full-file contents request runs until an expand control is clicked.
- Click expand upward above hunk 1, expand between hunks, expand trailing lines below the last hunk, and toggle `Expand all` / `Collapse all`: verify accurate contiguous lines and unchanged contents across `Split`/`Unified` and `Wrap`/`Scroll` toggles.
- Open a modified rename, a pure rename, an untracked/added file, a deleted file, a binary file, and a file exceeding the preview size limit: verify modified renames expand cleanly while the others omit expansion controls.
- Simulate a failed lazy content load (stale checkout or HTTP error): verify inline diagnostic appears, rendered hunks remain readable, and refreshing recovers.

### Examples
- Modified 400-line file with hunks at lines 20 and 250 -> initial load fetches patch only -> click `Expand` above hunk 1 -> single lazy contents request succeeds -> lines 1-19 appear -> switch `Split` to `Unified` -> no second contents request.
- Lazy contents request returns HTTP 409 (stale checkout) -> inline error banner appears above/beside diff, existing hunks stay visible, clicking `Refresh` reloads cleanly.

## FRQ.09: File position counter, `[` / `]` stepping, and uncluttered Diff header

`Diff View` shows `<current>/<total>` file position, supports `[` and `]` stepping, avoids duplicate Git staging buttons, and places the branch pill in the diff metadata bar.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE `Diff View` is open for a checkout with multiple changed files (optionally filtered via the `Changes` path filter or scoped to a single commit).

**Triggers:**
- WHEN the operator views the header, clicks `‹` / `›`, presses `[` or `]`, types `[` or `]` inside an input/textarea/terminal, or stages/unstages the open file in the right `Changes` panel.

**Shall:**
- `Diff View` SHALL display `<current>/<total>` between `‹` and `›` reflecting the active scope and path filter, disabling `‹` at index 1 and `›` at `<total>`; when the active path filter excludes the currently displayed file, `Diff View` SHALL keep the diff open, omit `<current>/<total>`, and disable `‹`/`›` and `[`/`]` stepping without switching files.
- Pressing `[` and `]` while focus is outside text inputs, editable fields, and terminal viewports SHALL step to the previous and next files respectively; typing `[` or `]` inside any input, textarea, composer, or terminal SHALL NOT navigate the diff.
- `Diff View` SHALL NOT duplicate `Stage` / `Unstage` buttons in its header and SHALL place the checkout branch pill on the diff metadata bar rather than the top header row.

### How to test
- Open file 2 of 5 in `Changes`: verify header shows `2/5`, branch pill appears on the metadata bar rather than the top header row, and no `Stage`/`Unstage` button appears in the diff header.
- Press `]` and `[` to step through files; apply a path filter reducing the list to 2 files and verify counter updates to `1/2` or `2/2`.
- Focus the `Changes` filter input (or `Terminal`) and type `[` and `]`: verify characters enter the field/terminal and the open diff file does not change.

### Examples
- 5 changed files, file 3 open -> header shows `‹ 3/5 ›`; press `]` -> advances to file 4 (`4/5`); filter narrows list to 2 files -> updates to `1/2`.

## FRQ.10: Standalone diff tab lifecycle and direct-URL recovery

`Open in new tab` launches a dedicated standalone diff browser tab with a collapsible right-side `Changes` list and safe reload/error handling.

### Scenario

**Actor:** Web Workbench and Operator API

**Pre-conditions:**
- WHILE an operator views a diff in center-stage `Diff View` for either a task checkout or a project checkout, OR navigates directly to / reloads a standalone diff URL.

**Triggers:**
- WHEN the operator clicks `Open in new tab` (`↗`); OR
- WHEN the operator filters/selects files or toggles the right-side `Changes` panel inside the standalone tab; OR
- WHEN the operator reloads a standalone diff URL whose task, project, checkout, or file is still valid versus missing/deleted/unauthorized/stale.

**Shall:**
- Clicking `Open in new tab` SHALL open a standalone diff browser tab without the Workbench Top Bar or `Chats` sidebar, preserving the active target (task or project), checkout root, file path, scope/layer, and commit parameters.
- The standalone tab SHALL provide the full diff viewer (`Split | Unified`, `Word wrap`, lazy context expansion, `<current>/<total>` paging + `[`/`]`, refresh, path-copy menu) alongside a collapsible **right-side** `Changes` file list with path filtering and direct file selection.
- Direct loads and reloads SHALL re-verify checkout authorization against the Operator API and render clear inline diagnostics when the task, project, checkout, or file is unavailable or stale.

### How to test
- Open a task diff and a project diff in center stage, click `Open in new tab` -> verify the new tab omits Top Bar and `Chats`, renders the same file in `Split` mode with the collapsible `Changes` list on the right, filters and switches files cleanly, and collapses/reopens the right `Changes` list.
- Reload the standalone diff URL -> verify it restores the diff cleanly.
- Open a standalone diff URL with an unknown task/project ID, deleted file, or stale checkout root -> verify clear inline error diagnostics render without an unhandled crash.

### Examples
- Task diff on `Changes.tsx` (`unstaged`) -> click `↗` -> opens standalone tab showing `Changes.tsx` + right-side `Changes` list; click `review.go` -> switches file in place and updates URL.
- Deleted task ID in standalone URL -> displays inline unavailable diagnostic rather than blank screen.

## FRQ.11: Explicit path-copy menu across Diff View and File Viewer

A single compact path-copy menu button replaces `./` and `/` in both `Diff View` and `File Viewer` headers across center stage and standalone tabs.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE `Diff View` or `File Viewer` is open (center stage or standalone tab) for a file inside the checkout/project base OR outside the base (via transcript link), with or without selected source lines in `File Viewer`.

**Triggers:**
- WHEN the operator inspects the header, opens the path-copy menu button (`[copy + caret]`), hovers menu items, and selects an option (with clipboard write succeeding or blocked).

**Shall:**
- Web Workbench SHALL render one compact path-copy menu button (copy icon plus downward caret, distinct tooltip `Copy file path` / `Copy line reference`) immediately after the file path, omitting the retired bare `./` and `/` controls.
- Opening the menu SHALL list only eligible items: `Copy relative path` (omitted when the file is outside the checkout/project base) and `Copy absolute path`, each showing an explicit label and a middle-truncated preview preserving the distinguishing filename (with the full value in hover tooltip).
- When source lines are selected in `File Viewer`, the menu items SHALL switch automatically to `Copy relative line reference` and `Copy absolute line reference` (preserving the line range in the preview), and revert to path labels when the line selection is cleared.
- Selecting an item SHALL copy the exact value to the clipboard (falling back to the existing manual-copy dialog if clipboard access is denied), close the menu, and show non-obstructing confirmation feedback.

### How to test
- Open `Diff View`, `File Viewer` (inside project base), `File Viewer` with `L18-26` selected, and `File Viewer` on an external path outside the project base (both center stage and standalone tabs): verify `./` and `/` are absent, the menu shows exact eligible labels and middle-truncated previews preserving filename/line range, clearing `L18-26` reverts labels, and selecting an item copies the expected string.
- Simulate clipboard API denial and verify the manual-copy fallback opens with the exact target string.

### Examples
- `File Viewer` on `internal/controller/web/review.go` with `L18-26` selected -> menu shows `Copy relative line reference` (`internal/controller/w…/review.go#L18-L26`) and `Copy absolute line reference` (`~/dev/nrw/subfleet-go…/review.go#L18-L26`).
- `File Viewer` on `/tmp/external-notes.txt` outside project base -> menu shows only `Copy absolute path`.

## NRQ.01: Visual guidelines, dual-theme legibility, and header headroom

All updated surfaces follow Web Workbench UI guidelines across Dark and Light themes and preserve header space for planned peer controls.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE Web Workbench renders `Diff View`, `File Viewer`, `Hosted Review`, `Subagent Detail`, `Terminal` (docked and full-width), and `Standalone Diff Tab` across Desktop (`1440px`), Laptop (`1280px`), and Narrow (`760px`) viewports in both Dark and Light themes.

**Triggers:**
- WHEN the operator toggles between Dark and Light themes or resizes viewports (including while the path-copy menu is open).

**Shall:**
- All updated surfaces SHALL maintain crisp contrast, clear control grouping and dividers, and zero clipping or overlap in both Dark and Light themes across target viewports, matching the updated `docs/guidelines/ui-controls-and-navigation.md` and `docs/guidelines/ui-time-and-metadata.md`.
- Diff and File Viewer headers SHALL preserve horizontal headroom on Desktop and Laptop viewports so planned peer controls (`Open in editor`, `Show in Files`, and in-view find) fit without crowding out the filename or path-copy menu.

### How to test
- Inspect all updated screens in Dark and Light themes at `1440px`, `1280px`, and `760px` viewports; toggle theme while the path-copy menu is open and verify visual continuity and zero console errors.

### Examples
- Desktop `1440px` Dark & Light `Diff View` -> full `web/src/components/changes/Changes.tsx` path remains visible without truncation while branch pill renders cleanly in the metadata bar.

## NRQ.02: Bounded initial transfers and lazy-loaded viewer recovery

Diff context expansion keeps initial network payloads bounded, and deferred views preserve startup bundle budgets with inline load-failure recovery.

### Scenario

**Actor:** Web Workbench and Operator API

**Pre-conditions:**
- WHILE an operator loads Web Workbench over a constrained link or triggers a deferred view (`Diff View`, `Standalone Diff Tab`, `File Viewer`, `Hosted Review`, `Terminal`).

**Triggers:**
- WHEN Web Workbench boots, opens a diff, or fails to fetch a lazy-loaded view chunk.

**Shall:**
- Web Workbench startup bundle checks SHALL keep diff rendering, standalone diff tab, file viewer, hosted review, and terminal out of the initial entry bundle.
- Opening a diff SHALL NOT transfer full before/after file bodies until context expansion is requested, and on-demand file fetches SHALL enforce the existing preview file-size ceiling.
- If a lazy-loaded chunk fails to download, Web Workbench SHALL show an inline recovery state rather than a blank crash screen.

### How to test
- Run the Web Workbench build and bundle-budget check (`task build-web`) and verify deferred modules stay outside startup entry chunks.
- Verify initial diff API responses carry only patches and on-demand content loads reject files above the size bound.
- Simulate a network error on a lazy viewer chunk and verify inline load-failure recovery renders with a retry path.

### Examples
- `task build-web` passes startup chunk policy with the new standalone diff tab route registered as a lazy chunk behind an inline chunk error boundary.

## NRQ.03: Typed Operator API contract and unified checkout authorization

New and modified Operator API endpoints for on-demand diff contents are defined in the typed API specification and reuse shared task/project checkout policy checks.

### Scenario

**Actor:** Operator API

**Pre-conditions:**
- WHILE a client calls the task-scoped or project-scoped diff contents endpoint for any supported parent comparison (`local`, `staged`, `unstaged`, `committed`, `commit`) and concrete section (`staged`, `unstaged`, `committed`, `commit`) with its `Subfleet-Patch-Version` header.

**Triggers:**
- WHEN a valid request is made for an authorized checkout path; OR
- WHEN a request targets an unauthorized checkout root, a symlink escaping the checkout, a protected path (such as `.git` or secret files blocked by policy), a stale checkout root, a binary file, or an oversized blob.

**Shall:**
- All new or modified Operator API endpoints SHALL be declared in the typed API contract with generated server and client bindings.
- Both task-scoped and project-scoped endpoints SHALL enforce identical checkout authorization, path containment, protected-path filtering, stale-checkout detection, binary/UTF-8 validation, and blob-size limits through shared backend logic.

### How to test
- Execute end-to-end API tests against both task and project diff-contents endpoints covering valid `staged`, `unstaged`, `committed`, and `commit` reads as well as unauthorized root, symlink escape, protected path, stale root, binary file, and oversized file rejections.

### Examples
- Valid `GET` diff-contents request for modified `review.go` (`layer=unstaged`, `section=unstaged`, matching `Subfleet-Patch-Version`) -> returns HTTP 200 with exact before/after UTF-8 contents.
- Request for `.git/config`, protected path, symlink escaping checkout root, binary, or oversized file -> returns no unauthorized or unpreviewable bytes, using identical status/preview classification across both task and project endpoints (`400`/`403`/`409` or `200` non-text preview with omitted content sides).
