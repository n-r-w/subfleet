# Test scenarios for Unified Web Workbench Navigation History (ISS.60)

## SCN.01: Cross-file symbol jumps unify browser Back/Forward, in-view Back, and Close

Covers `FRQ.01`, `FRQ.02`, `FRQ.03`.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE the operator is on a base task route (`/tasks/:taskId`) or project route (`/projects/:projectKey`) and opens a supported source File A (for example `.ts` or `.go`) directly from Files or a transcript link (visible depth 1)

**Triggers:**
- WHEN the operator selects a References or Go to Definition result in File B, then another in File C, and traverses using browser Back, in-view `← Back`, browser Forward, and in-view `× Close`

**Shall:**
- THE Workbench SHALL push a distinct browser history visit for File A, File B, and File C.
- At File A, File B, and File C (every depth >= 1), THE header SHALL show both `← Back` and `× Close`.
- Browser `Back` from File C SHALL return to File B (not exit file viewing), and in-view `← Back` from File B SHALL return to File A via `POP -1` while preserving browser `Forward` to File B and File C.
- Clicking `× Close` from File C SHALL return directly to the verified main task or project visit (`POP -3`) while preserving browser `Forward` to File A, File B, and File C.

### How to test
- Open Task -> File A (`.ts`) -> jump via References to File B -> jump via Definition to File C.
- Trigger browser `Back` (expect File B), click in-view `← Back` (expect File A), trigger browser `Forward` twice (expect File B, then File C).
- Click `× Close` (expect base Task), trigger browser `Forward` (expect File A).

### Examples
- History timeline: `[Task, FileA, FileB, FileC*] -> Back -> [Task, FileA, FileB*, FileC] -> in-view Back -> [Task, FileA*, FileB, FileC] -> Forward x2 -> [Task, FileA, FileB, FileC*] -> Close -> [Task*, FileA, FileB, FileC]`.

## SCN.02: Unified history across Files previews, Hosted Review, Diff stepping, Open in Files, and mixed inspections

Covers `FRQ.01`, `FRQ.02`, `FRQ.03`, `FRQ.10`.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE the operator is on a Git-enabled task or project screen

**Triggers:**
- WHEN the operator opens Diff 1, steps to Diff 2 (`›` or `]` or Changes click), clicks `Open in Files` to inspect the file in File Viewer, follows nested Markdown links (`Files -> Markdown A -> granted Markdown B -> Markdown C`), and opens Hosted Review, then navigates with browser `Back`/`Forward`, in-view `← Back`, and `× Close`

**Shall:**
- THE Workbench SHALL push a browser history visit for each step.
- At every depth >= 1, `DiffView`, `FileViewer`, and `HostedReviewView` SHALL each show both `← Back` and `× Close`.
- Browser `Back` and in-view `← Back` SHALL walk backward one visit at a time, and browser `Forward` SHALL retrace forward through every visit including Files previews, granted Markdown chains, and Hosted Review (preserving Hosted Review drafts).
- `× Close` SHALL return directly to `Base` via verified `POP -d`.
- Reselecting the active diff in Changes or active browser file in Files SHALL return to `Base`; clicking a non-active file in Files while viewing a nested link SHALL push that file rather than closing the stack.

### How to test
- Execute both the mixed sequence (`Task -> Diff1 -> Diff2 -> Open in Files -> Hosted Review`) and the nested Markdown chain (`Files -> Markdown A -> granted Markdown B -> Markdown C`) in data-router tests, asserting URL, rendered inspection surface, `Back`/`Close` button presence, and `Forward` reachability at every step.

### Examples
- `Task -> Diff(a.ts) -> Diff(b.ts) -> Open in Files(b.ts) -> Hosted Review`: 4 Back steps return `Browser(b.ts) -> Diff(b.ts) -> Diff(a.ts) -> Task`; 4 Forward steps return to `Hosted Review`.

## SCN.03: Session navigation, Escape cascade, and verified session-parent reselection

Covers `FRQ.01`, `FRQ.02`, `FRQ.10`.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE the operator navigates either (a) `Task T -> Session 1 -> Session 2 -> File A -> Symbol Jump File B` or (b) `Project P -> (Global Search) -> Session 1 -> Session 2`

**Triggers:**
- WHEN the operator uses `Escape` repeatedly, clicks in-view `← Back`, or reselects active `Session 2` in Activity Inspector

**Shall:**
- Each `Escape` (outside editable fields, popups, overlays, and center focus) and each `← Back` SHALL step back one browser history visit: `File B -> File A -> Session 2 -> Session 1 -> Task T` (or `Project P` in case b), keeping browser `Forward` available at every step.
- `SessionHeader` and every inspection opened inside a session SHALL always show both `← Back` and `× Close`.
- In case (a), clicking `× Close` on `File B` SHALL pop `-4` directly to `Task T`, and clicking `× Close` on `Session 2` (or reselecting active `Session 2` in Activity Inspector) SHALL pop `-2` directly to `Task T`, preserving browser `Forward` through the closed visits.
- In case (b), clicking `× Close` on `Session 2` or `File B` (or reselecting active `Session 2` in Activity Inspector) SHALL navigate directly to main `Task T` via `PUSH` (not `POP` to `Project P`), while `← Back` on `Session 1` returns to `Project P` via `POP -1`.
- Selecting `Session 2` or the active worktree while a file or hosted review is open SHALL navigate out of the inspection instead of no-oping.

### How to test
- Test both `[Task T, S1, S2]` and `[Project P, S1, S2]` timelines in a data router; verify `Escape`, `← Back`, `Forward`, and Activity Inspector reselection destinations.

### Examples
- `[Project P, S1, S2*]`: `← Back` -> `S1`; reselecting `S2` in Activity Inspector -> `/tasks/T` (`PUSH`).

## SCN.04: Direct URL open (cold entry), semantic replacement with Forward, reload at slot 0, and history boundary safety

Covers `FRQ.04`, `NRQ.01`.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE an inspection or session URL is opened directly with no preceding retained Workbench visit (including after an external site, in a single-entry duplicated tab, at the oldest entry after browser history eviction, or while project/checkout data is loading or errored), OR after `Task -> A -> B -> Close -> reload (F5)` at slot 0

**Triggers:**
- WHEN the operator clicks in-view `← Back`, `× Close`, presses `Escape`, traverses `cold A -> B -> Back A -> Back (replace Base) -> Forward B`, or presses Forward twice after reloading at `Task` (slot 0)

**Shall:**
- For cold `/tasks/t1?diff=a.ts&root=/r`, `/tasks/t1?browse=project&path=a.ts`, `/tasks/t1?grant=tok1`, `/tasks/t1?review=1`, or `/projects/p1?diff=a.ts&root=/r` (even while project/checkout metadata is loading or failed): `← Back`, `× Close`, and `Escape` SHALL replace in place to `/tasks/t1` or `/projects/p1` (preserving compatible `panel`/`worktree`/`checkout`/`tab`) without calling `navigate(-1)`.
- For cold `/tasks/t1/sessions/s1?diff=a.ts&root=/r`: `← Back` / `Escape` SHALL replace in place to `/tasks/t1/sessions/s1`, while `× Close` SHALL replace in place straight to `/tasks/t1`.
- For cold multi-file transcript `/tasks/t1?source=1&item=m1&file=a.md&file=b.md`: `← Back` SHALL replace to `?file=a.md`, and `× Close` SHALL replace to `/tasks/t1`.
- For `cold A -> B`: `B` SHALL show both `← Back` (`POP -1` to `A`) and `× Close` (navigating to main Task/Project without exiting Workbench).
- For `cold A -> B -> Back A -> Back (replace Base) -> Forward B`: upon returning forward to `B`, `← Back` and `× Close` SHALL both verify `Base` at `-1` and pop `-1` to `Base` (preserving Forward to `B`).
- For `Task -> A -> B -> Close -> F5 -> Forward x2`: reloading at slot 0 SHALL retain the forward trail so `A` and `B` keep verified ancestry (`B` shows `← Back` and `× Close` -> `POP -2` to `Task`).
- For cold `/sessions/s1` or `/tasks/t1/sessions/s1`: `← Back`, `× Close`, and `Escape` SHALL replace to `/tasks/t1` (or `/` before owner resolution) without exiting Workbench.
- At a copied single-entry tab or oldest evicted history boundary (rechecked live), `← Back` SHALL normalize to cold fallback instead of issuing a no-op `navigate(-1)`.

### How to test
- Exercise every cold URL, `cold A -> B` Close presence, semantic replace + Forward, `Task -> A -> B -> Close -> F5 -> Forward x2`, failed project summary + cold diff/hosted review, duplicated-tab normalization, and bounded-index eviction in unit/integration tests and Chromium browser verification.

### Examples
- `cold Diff(a.ts) -> Grant(b.ts)`: `Grant(b.ts)` shows both `← Back` (pops to `Diff(a.ts)`) and `× Close` (navigates to Task).

## SCN.05: Standalone File Viewer and Standalone Diff Viewer unify symbol, link, diff stepping, and header controls

Covers `FRQ.05`, `NRQ.03`.

### Scenario

**Actor:** Standalone File Viewer / Standalone Diff Viewer

**Pre-conditions:**
- WHILE the operator opens `/files/:tokA`, `/tasks/:taskId/diff?root=/r&diff=a.ts&layer=local`, or a cold standalone grant `/tasks/:taskId/diff?root=/r&diff=a.ts&layer=local&grant=tokC` directly

**Triggers:**
- WHEN the operator performs symbol jumps (same-file and cross-file, including `diff A -> step diff B -> same-file jump within B -> cross-file jump C -> jump D`, and `cold grant C -> jump D -> Back`), follows Markdown links, collapses and reopens the Changes drawer, or views headers at `320px`/`390px`/narrow desktop split (`360px`) widths

**Shall:**
- At an initial cold `/files/:tokA` or non-grant standalone diff, THE header SHALL omit `← Back` and `× Close`.
- At a cold standalone diff grant (`...&grant=tokC`), `← Back` SHALL strip `grant` in place to reveal the underlying diff; after drilling to `tokD`, `← Back` SHALL pop `-1` to `tokC`.
- On `diff A -> step diff B -> same-file jump within B -> cross-file jump C -> jump D`: each stop pushes a visit; same-file jump within `B` shows `← Back` (`POP -1` to undrilled `B`), `C` and `D` show `← Back` and `× Close`, and `× Close` returns directly to undrilled `Diff B` (`POP` to the comparison origin, preserving `Forward`).
- The standalone Changes drawer toggle SHALL stay visible and functional alongside `× Close` at drill depth >= 2, and selecting `Diff B` from the Changes drawer while viewing `C` or `D` SHALL navigate back to `Diff B`.
- Narrow container widths (`360px` split pane, `320px`/`390px` mobile) SHALL wrap/overflow non-pinned header controls cleanly via container queries without clipping pinned `← Back`, `× Close`, `changesToggle`, or collapsing the title.

### How to test
- Exercise `FileViewerPage` and `DiffViewerPage` in data-router tests covering all sequences above and inspect rendered narrow headers in Chromium.

### Examples
- Standalone `Diff A -> Diff B -> same-file B@200 -> Grant C -> Grant D`: `← Back` walks `Grant C -> B@200 -> undrilled Diff B`; `× Close` from `Grant D` pops `-3` straight to undrilled `Diff B`.

## SCN.06: Exact position, mode, filter-independent diff, partial diff expansion, Hosted Review, stream recall, and reload restoration

Covers `FRQ.06`, `NRQ.01`.

### Scenario

**Actor:** File Viewer / Diff View / Hosted Review / Conversation Stream

**Pre-conditions:**
- WHILE the operator has (a) scrolled and positioned the cursor in a `.ts` source file, (b) switched a Markdown file between `Preview` and `Raw` at distinct offsets, (c) scrolled a Diff View vertically and horizontally with unchanged context collapsed and one unchanged block manually reopened (including multi-section staged + working diff and plain read-only diff), (d) changed the target branch and entered a draft in Hosted Review, or (e) landed on a Global Search hit in a conversation and scrolled away to a newer position

**Triggers:**
- WHEN the operator navigates away (symbol jump on `.ts`, cross-file Markdown link, diff stepping, changing Changes filter to `Uncommitted` or a historical commit, or switching tasks) and returns via browser `Back`, in-view `← Back`, browser `Forward`, or after an in-tab reload (`pagehide` + reload)

**Shall:**
- File Viewer SHALL restore the visit's `Preview | Raw` mode, vertical/horizontal scroll (`scrollTop`, `scrollLeft`), and clamped selection (or originating symbol range on symbol jump), keeping repeat visits to the same file independent.
- Diff View SHALL restore `.sf-diff-sections` `scrollTop`, working-editor `scrollLeft`, working-editor selection, global `expanded` state, and individually reopened unchanged blocks per section without jumping back to the first change in any section (including plain read-only sections).
- Navigating `Committed diff -> Back -> select Uncommitted in Changes -> Forward` AND `Local diff -> Back -> select recent commit X in Changes -> Forward` SHALL both render the routed diff and matching Changes tree/controls cleanly using the unified effective scope, without overwriting remembered sidebar scope on return to base.
- Navigating `Hosted Review (change target branch + type draft) -> Back -> Forward` SHALL restore the chosen target branch and draft; cold `?review=1` on non-Git or failed checkouts SHALL show a navigable unavailable/error state with retry and working `← Back`.
- Navigating `Global Search hit -> scroll far away -> switch task -> Back` SHALL restore the scrolled reading position rather than re-seeking to the old search hit.
- Reloading the tab (`pagehide` flush + hydration) SHALL preserve both the current visit's position and prior visits' saved positions.

### How to test
- Automated data-router tests covering `.ts` symbol jump position restore, Markdown `Preview`/`Raw` repeat-visit restore, Diff vertical+horizontal+partial-block+multi-section+plain restore, both filter-independent diff Forward directions, Hosted Review pair+draft round-trip and error states, search-hit scroll + Back recall, and `pagehide` + re-mount hydration.

### Examples
- Visit 1 (`doc.md`, `Raw`, `scrollTop=420`, caret 880) -> Visit 2 (`doc.md`, `Preview`, `scrollTop=150`): Back restores `Raw`/420/880, Forward restores `Preview`/150.

## SCN.07: Same-document jumps, shared Markdown fragment handling, live undo preservation, and lookup cancellation

Covers `FRQ.07`.

### Scenario

**Actor:** File Viewer / Diff View / Transcript Markdown / Dirty Guard / Code Navigation

**Pre-conditions:**
- WHILE the operator has unsaved edits (and undo history) in an open source file, Markdown file, or working-tree Diff View, OR views a chat/session answer containing a local `#overview` Markdown link

**Triggers:**
- WHEN the operator performs (a) a same-file Go to Definition / References jump, (b) a local `[line](#L12)` fragment click or resolved-path self-referencing `[self](README.md#L12)` click in Markdown Preview, (c) an ordinary `[heading](#overview)` anchor click in Markdown Preview or a chat answer (followed by opening and editing a file and pressing browser Back), or (d) browser `Back`/`Forward` across same-document visits (including `Preview -> Raw(edit) -> Back(Preview) -> Forward(Raw) -> Undo`) and while a symbol lookup request is in flight

**Shall:**
- Same-file symbol jumps, `#L...` fragments, and resolved-path self-referencing Markdown links (including project-scoped files reusing the document's grant token; symlink aliases remain distinct grants) SHALL push same-document visits without remounting the editor, without triggering the `Unsaved changes` dialog on `PUSH` or `POP`, and while preserving unsaved edits and CodeMirror undo/redo history even across `Raw <-> Preview` swaps.
- Navigating past the document to a different file, diff, or base route SHALL trigger the `Unsaved changes` dialog.
- Ordinary `#heading` links in BOTH File Viewer Markdown and chat/session answers SHALL scroll matching document-local headings without creating unindexed native browser history entries, so a subsequent dirty file Back ALWAYS triggers the dirty guard.
- Any in-flight symbol lookup SHALL abort immediately when `POP` changes the active visit so a late response from the departed stop cannot fire on the restored stop.

### How to test
- Edit `.ts` / `.md` / working diff -> perform same-file symbol jump, `#L12`, self-link (`README.md#L12` on project-scoped file + Go unit test in `internal/usecase/webfile`), `#heading` in preview and in chat answer -> edit file -> browser Back, `Preview <-> Raw` + Undo, and `POP` during an in-flight definition request.

### Examples
- Chat answer `[Overview](#overview)` -> open `app.ts` -> edit `app.ts` -> browser `Back`: dirty modal prompts cleanly (no unindexed fragment entry bypassed `useBlocker`).

## SCN.08: Transactional single-gate dirty guard, combined multi-draft leave decision, and blocker supersession

Covers `FRQ.08`.

### Scenario

**Actor:** Dirty Guard / Workbench Shell / Changes Panel / Project Settings

**Pre-conditions:**
- WHILE the operator has unsaved edits in (a) an open file or working diff alone, (b) `routeOnly` Project Settings alone, or (c) BOTH an open project file/diff AND `routeOnly` Project Settings simultaneously

**Triggers:**
- WHEN the operator initiates a destructive departure — browser `Back`/`Forward`, `← Back`, `× Close`, `Escape`, changing Changes scope/base ref, sidebar chat/project switch, Board card click, Global Search hit, task Rename/Restore activation, newly launched chat admission, or a second browser traversal while a confirmation modal is open — and chooses `Cancel`, `Discard`, or `Save` (including a failing Project Settings save)

**Shall:**
- When multiple drafts are endangered, THE guard SHALL present one combined leave confirmation covering all endangered drafts so choosing `Cancel` discards zero drafts and choosing `Discard all` discards all endangered drafts only when confirmed for the live blocker.
- If `Save all` succeeds for one draft and fails for another (e.g. Project Settings validation/API error), acknowledged writes stay saved, navigation aborts, and Project Settings SHALL NOT trigger a competing `setParams` tab replace while blocked.
- On `Cancel`, THE Workbench SHALL remain on the current visit with zero mutations to Changes scope, `localStorage` base-ref preference, Board visibility, Global Search visibility, narrow drawers, task activation state, or launch recovery notices.
- Filtering Changes while an unrelated file (not a diff) is dirty SHALL update Changes immediately without prompting to discard the file.
- If a second browser traversal supersedes an open confirmation modal, the obsolete modal SHALL retire immediately and never execute stale discard/proceed calls.
- Exactly one confirmation prompt SHALL appear per blocked transition.

### How to test
- Exercise dual-dirty (project file + Project Settings) with Cancel, Discard all, and partial Save failure; dirty diff + Changes scope switch Cancel; dirty file + Changes scope switch (no prompt); dirty Project Settings + Board/Global Search/Rename/Launch Cancel; and two successive POPs while confirmation is open.

### Examples
- Project `p1` has dirty Project Settings and dirty `app.ts` -> click Task `t2` -> combined modal lists both -> click `Cancel` -> neither `app.ts` nor Project Settings is discarded, URL remains `/projects/p1?...`.

## SCN.09: Transient controls, preference replacement, one-shot commands, exposure reconciliation, and grant invalidation

Covers `FRQ.09`, `FRQ.10`, `FRQ.11`.

### Scenario

**Actor:** Web Workbench / Standalone Diff Viewer

**Pre-conditions:**
- WHILE the operator has navigated `Project -> Diff A -> Symbol Jump File B` (both before and after `File B` finishes loading/revealing), OR triggered `Open in Files` / Rename / Launch, OR has a covering overlay (Board, Global Search, narrow Activity drawer, or expanded Terminal) active

**Triggers:**
- WHEN the operator switches Inspector tabs (`panel`), switches Project settings tabs (`tab`), clicks an equal-URL Board card, cancels a dirty cross-file jump then leaves via another route, triggers browser `Back`/`Forward` across `Open in Files` after manually closing the Files dock or while a covering overlay is open, or receives a grant-invalidation / linked-checkout-removal SSE event

**Shall:**
- Switching `panel` or `tab` BEFORE an async reveal completes SHALL preserve the unconsumed reveal until `File B` acknowledges it; switching `panel` or `tab` AFTER the reveal completed and the user scrolled away SHALL keep the same `visitId` and scrolled position without replaying the reveal.
- Cancelling a dirty cross-file symbol jump and then leaving via another route SHALL capture the actual departure selection rather than the cancelled jump's stale origin.
- Clicking an equal-URL Board card SHALL close Board without pushing or corrupting history state.
- One-shot push commands (`Open in Files` desktop dock open, Rename/Focus activation, launch receipt acknowledgment) SHALL NOT replay on `POP` (`Back`/`Forward`) or F5 reload (a manually closed desktop Files dock stays closed on `Forward`, and revisiting launch A never clears a newer launch B receipt).
- On committed `POP` to an inspection, Board, Global Search, covering Terminal focus, and narrow floating drawers SHALL reconcile so the restored inspection is visible, interactive, and enabled for reads without changing desktop sidebar preferences.
- Grant revocation or linked-checkout removal while viewing an inspection in either Workbench or standalone Diff Viewer SHALL immediately enforce the denial gate while keeping `← Back` / `× Close` usable.

### How to test
- Delay `File B` load -> switch `panel` before load (expect reveal runs on load) -> scroll away -> switch `panel` again (expect no replay).
- Cancel dirty jump -> move caret -> navigate away -> Back (expect moved caret restored).
- `Open in Files` -> close desktop Files dock -> Back -> Forward (expect dock remains closed).
- Trigger `POP` while Board, Global Search, narrow Activity drawer, and expanded Terminal are open; emit `onGrantInvalid` / `onMonitorRemoved` on embedded and standalone diff granted files.

### Examples
- Jump to `File B` line 50 -> scroll to line 300 -> switch Inspector to `Terminal` -> viewport remains at line 300, `← Back` pops to `Diff A`, `× Close` pops to `Project`.
