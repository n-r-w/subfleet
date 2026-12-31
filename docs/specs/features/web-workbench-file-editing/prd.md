# Idea: Web Workbench File Editing and Unified Code Surface

## Definitions

See [terms.md](terms.md), [`docs/terms.md`](../../../terms.md), and [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md).

## Context and Problem

See [problem.md](problem.md) (`PRM.01`, `PRM.02`, `PRB.01`–`PRB.04`). Web Workbench currently provides read-only inspection in `FileViewer` (`highlight.js` paginated HTML tables) and `DiffView` (`@pierre/diffs` read-only Shadow DOM). Developers must leave Workbench for an external editor even for small edits during file or diff review, and building unified find (`RM53`) and code navigation (`RM65`) before unifying the code surface would require writing search and symbol-coordinate machinery twice.

## Goal

Enable developers to edit and save open UTF-8 text files directly in `FileViewer` and on the working-tree side of `DiffView` (keeping comparison baselines read-only) on one unified, virtualized code-editor architecture that preserves Git blame (`RM62`), live workspace monitoring (`RM60`), line selection and context menus (`RM44`), adaptive headers, and startup transfer budgets, while leaving the editor cleanly extensible for unified find (`RM53`), code navigation (`RM65`), and future completion providers.

## Affected Scenarios

- Opening a project, host, linked, or standalone text file (`text`, Markdown `Raw`, or HTML `Raw`) in `FileViewer`, editing lines directly, undoing/redoing, and saving with `Cmd/Ctrl+S` or the header `Save` control.
- Reviewing unstaged or untracked working-tree changes in `DiffView` (embedded or standalone, `Split` or `Unified`, with or without `Word wrap` or expanded unmodified context), editing the working-tree side directly while the comparison baseline stays read-only, and saving in place.
- Inspecting non-working-tree diffs (`Staged`, `Committed`, single `Commit`, deleted files, or non-textual diffs) where both sides remain strictly read-only.
- Editing a file while another process or agent modifies or removes the file on disk (live workspace monitoring and save conflict handling).
- Viewing and editing a tracked file with Git blame (`RM62`) enabled, selecting line ranges (`L<n>`), copying line references, and launching an external editor.
- Navigating away (`Back`, `Close`, `[`/`]` file stepping, switching files/checkouts/chats, `Show in Files`, or closing a browser tab) when unsaved edits exist versus when the buffer is clean.

## Scope and Non-Scope

### In Scope

- Direct in-place editing and saving of existing, authorized UTF-8 source-capable files (`text`, Markdown `Raw`, HTML `Raw`, up to the 2 MiB inline text cap) in `FileViewer` (center inspection stage and standalone `/files/:token` tab).
- Direct in-place editing and saving of the current working-tree side in `DiffView` (`unstaged` and untracked textual diffs with an existing working-tree file, in both `Split` and `Unified` layouts, across center inspection stage and standalone diff tabs), while keeping comparison baselines and non-working-tree diffs strictly read-only.
- Checked atomic backend file save endpoints with explicit concurrent-modification conflict detection and resolution (`Reload from disk` or `Overwrite with my changes` verified against the latest observed hash), preserving permissions, uniform line endings (`LF`/`CRLF`), trailing newlines, and UTF-8 BOM without SQLite migrations.
- Unified virtualized code rendering and incremental syntax highlighting for both `FileViewer` source mode and `DiffView` (eliminating manual 2,000-line pagination in `FileViewer` and unifying `DiffView` context expansion/wrapping while preserving active drafts and undo/redo history across toggles and layout switches).
- Full preservation of existing `FileViewer` and `DiffView` capabilities: Git blame (`RM62`), live workspace monitoring (`RM60`), line-range selection and right-click context menus (`RM44`), `Open in <Editor>` (`RM59`), `Show in Files` (`RM56`), `PathCopyMenu`, `Preview | Raw` switching, and adaptive Priority+ headers.
- Composable editor extension support so future completion providers (such as AI models), unified in-view find (`RM53`), and code navigation (`RM65`) attach without redesigning editing or save lifecycles.

### Out of Scope

- Shipping autocomplete, inline AI ghost text, or model integrations in this milestone.
- Creating new files, recreating deleted files from the editor, renaming files, or deleting files from the editor.
- Editing binary, image, PDF, oversized (`> 2 MiB` in `FileViewer`, `> 1 MiB` per side in `DiffView`), or non-regular files, or WYSIWYG editing in Markdown/HTML `Preview` mode.
- Persisting unsaved editor drafts in SQLite or across daemon restarts.
- In-view find UI (`RM53`) and LSP Go-to-Definition / Find-References (`RM65`), which follow independently on top of the unified code surface.

## Requirements

### Functional Requirements

- [ ] **FRQ.01** *(Decided under delegated authority)*: **Direct source editing in `FileViewer`.** Any authorized, non-stale existing source-capable file (`text`, Markdown `Raw`, or HTML `Raw`) opened in `FileViewer` (embedded center stage or standalone `/files/:token` tab) is directly editable in place with standard editor navigation, selection, clipboard, indentation, and undo/redo history—without requiring a separate read-to-edit mode switch or manual 2,000-line pagination.
- [ ] **FRQ.02** *(Decided under delegated authority)*: **Working-tree editing in `DiffView` with read-only comparison baseline.** In `DiffView` (embedded center stage and standalone diff tab), when a displayed textual diff section represents the current working-tree file (`unstaged` modified or untracked non-deleted file), the working-tree side is directly editable in both `Split` and `Unified` layouts while the comparison baseline (`index` or deleted lines) remains strictly read-only. All non-working-tree sections (`Staged`, `Committed`, single `Commit`), deleted files, and non-textual or metadata-only diffs remain strictly read-only. Toggling `Word wrap` or `Expand / Collapse unmodified lines` updates in place without remounting; switching `Split <-> Unified` (manual or responsive `< 760px`) preserves the active logical draft, selection, and undo/redo history.
- [ ] **FRQ.03** *(Decided under delegated authority)*: **Dirty-state indication, save, revert, and navigation protection.**
  - Dirty state is derived directly from logical document equality against the last loaded or saved snapshot (undoing back to the saved logical document clears dirty state automatically, including on mixed-EOL files).
  - When clean, headers remain uncluttered with no save/revert controls.
  - When dirty, the header displays a subtle unsaved marker next to the filename, a pinned compact `Save` action (`Cmd/Ctrl+S`, reserving spinner width via `sf-stable-loading` while saving, compacting to icon-only on narrow panes so the title remains legible), and a `Discard changes` (`Revert`) action (inline when space permits or in `⋮` when constrained) conforming to [`ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md).
  - Attempting any destructive in-app navigation away from a dirty buffer (`Back`, `Close`, opening another file/diff, `[`/`]` diff stepping, `Show in Files`, switching checkout/chat, or cross-file navigation) prompts with `Save`, `Discard`, and `Cancel` (canceling navigation if Save fails). Browser tab close or page reload uses the browser's native best-effort `beforeunload` warning. While clean, navigation remains immediate with zero prompts.
  - For Markdown files, switching `Raw -> Preview` while dirty renders the live draft text in Preview while retaining the dirty state and `Save`/`Discard` actions; for HTML files, `Preview` stays on the saved server-rendered preview and indicates that unsaved changes require saving to update preview.
- [ ] **FRQ.04** *(Decided under delegated authority)*: **Checked atomic save, authorization, encoding fidelity, and conflict handling.**
  - Saving re-verifies the exact opening scope and authorization (grant provenance—distinguishing project-relative vs. host opens—checkout binding, symlink rules, and host deny policy for `FileViewer`; verified checkout `root` + relative path admission for `DiffView`), rejects missing or non-regular files and symlink escapes, enforces the UTF-8/no-NUL and byte limits, and replaces the target atomically in its resolved directory while preserving existing file permissions.
  - Saving preserves uniform line endings (`LF` or `CRLF`), exact trailing newline presence/absence, and UTF-8 BOM without mutating untouched files. If a file originally contained mixed line endings or lone `\r`, clean viewing and undo-to-clean never mutate it; when edited and saved, line endings normalize to the detected dominant separator (`LF`/`CRLF`) with a clear non-blocking notice.
  - Every save requires `expected_hash` matching the file's current SHA-256 on disk. If the file changed externally before saving, the daemon rejects the write with `409 conflict` carrying `{ code: "conflict", error, current_hash }` without overwriting disk; the UI offers `Reload from disk` (authoritative refetch) or `Overwrite with my changes` (retrying with `expected_hash = conflict.current_hash`, catching any further intervening write). Conflict detection is serialized across Subfleet save routes and best-effort against non-cooperating external writers.
  - Recoverable write failures (permission denied, disk error, or conflict) preserve the user's unsaved buffer and show complete actionable diagnostics in context. Definitive read-access revocation (`grant_invalid`, policy denial) suppresses server metadata and actions per `RM60`/`RM62` rather than bypassing the access gate.
- [ ] **FRQ.05** *(Decided under delegated authority)*: **Live workspace monitoring (`RM60`) coexistence with editing.**
  - Saving captures the submitted document snapshot; if the user continues typing while a save is in flight, acknowledgement advances the saved baseline only to the submitted snapshot while keeping newer edits dirty.
  - Incoming `fswatch` invalidations whose refreshed `content_hash` matches the saved hash skip replacing editor text (preserving scroll, selection, and undo history) while still updating metadata (renewed tokens, Markdown links, `HEAD`, blame availability, and diff baseline).
  - External disk changes while clean refresh the editor in place, preserving scroll position and clamping selections cleanly.
  - External disk changes or deletions while dirty never silently overwrite or discard unsaved edits; instead, the viewer displays a compact non-blocking banner (`File changed on disk` with `Reload from disk` / `Keep my edits`, or `File was removed on disk` keeping the draft available to copy or `Discard`).
- [ ] **FRQ.06** *(Decided under delegated authority)*: **Preservation of Git blame (`RM62`), line selection (`RM44`), external editor (`RM59`), and `DiffView` controls.**
  - `FileViewer` retains `RM62` Git blame parity on clean source views: default-off header toggle with exact disabled reasons/tooltips, 188px desktop / 108px narrow left attribution gutter whose attribution scrolls out horizontally while line numbers stay anchored at the leading edge, contiguous block grouping, recency stripe, `Uncommitted` styling, hover group highlight, Commit Details popover with `Copy SHA` and `Previously <path>`, keyboard/assistive-technology access to current-line details with safe focus restoration, and live `HEAD`/file refresh. While a file has unsaved edits (`dirty`), active blame pauses cleanly (`Save changes to update Git blame`) and refreshes automatically upon Save or Discard/undo-to-clean.
  - `FileViewer` retains line-number click / `Shift+click` line-range selection (`L<start>-<end>` chip, excluding phantom EOF rows from references), `PathCopyMenu`, `Open in <Editor>` at selected line, and right-click context menu (`Copy line reference`, `Open in <Editor>`, `Copy contents`) while leaving native browser Copy/Cut/Paste intact on selected text.
  - `DiffView` retains `Split | Unified` (with automatic narrow `< 760px` Unified fallback), `Word wrap`, `Expand / Collapse unmodified lines`, `Show in Files`, `Open in <Editor>`, `Refresh`, `[`/`]` file stepping (disabled while focus is inside the editor), `Open in new tab`, and checkout/branch metadata.
- [ ] **FRQ.07** *(Decided under delegated authority)*: **Composable extension capability for future completion providers, unified find (`RM53`), and code navigation (`RM65`).**
  - Both `CodeSourceSurface` and `CodeDiffSurface` accept composable `CodeMirror 6` extensions and expose live editor handles so future inline or popup completion providers (such as AI models), unified in-view find (`RM53`), and symbol navigation (`RM65`) attach cleanly without modifying editing, save, or host-viewer lifecycles.

### Non-Functional Requirements

- [ ] **NRQ.01** *(Decided under delegated authority)*: **Cold-load startup budget and lazy language loading.** Editing, diffing, and syntax-language packs stay strictly off the static cold startup bundle (`<= 140 KiB` entry, `<= 550 KiB` total Brotli) and load lazily on demand; syntax grammars load dynamically per opened file language. Retiring legacy read-only code/diff renderers avoids shipping duplicate syntax libraries.
- [ ] **NRQ.02** *(Decided under delegated authority)*: **Interactive responsiveness up to inline limits.** Opening, scrolling, typing, undoing, toggling wrap/context, and saving files up to 2 MiB (`FileViewer`) and 1 MiB per side (`DiffView`) remain smooth via native viewport virtualization, on-demand serialization (never flattening the full document string on every keystroke), and incremental parsing without manual 2,000-line pagination.
- [ ] **NRQ.03** *(Decided under delegated authority)*: **Theme, responsive header, accessibility, and keyboard hygiene.** All editor chrome, diff highlights, blame gutters, dirty controls, and conflict banners support dark and light themes, obey `ViewHeader` Priority+ responsive collapse without clipping interactive controls (even on narrow `430px` dirty headers), and respect the canonical `Escape` cascade.
- [ ] **NRQ.04** *(Decided under delegated authority)*: **Merge isolation and zero database migrations.** Implementation introduces zero SQLite schema changes or migrations, keeps existing session/chat data untouched, and isolates new editor/diff styles in feature-local CSS files.

## Justification of Requirements

- `FRQ.01`–`FRQ.04` directly resolve `PRM.01` (`PRB.01`, `PRB.02`) by delivering safe, direct editing and saving of existing open files in both `FileViewer` and working-tree `DiffView` while keeping comparison versions read-only.
- `FRQ.05`–`FRQ.06` preserve shipped inspection workflows (`RM44`, `RM56`, `RM58`, `RM59`, `RM60`, `RM62`) and adaptive header ergonomics.
- `FRQ.07`, `NRQ.01`, and `NRQ.02` resolve `PRM.02` (`PRB.03`, `PRB.04`) by establishing one unified virtualized code engine so `RM53` and `RM65` never duplicate search or navigation across separate renderers and future completion providers attach cleanly.
- `NRQ.03` and `NRQ.04` protect Workbench UX standards, cold-load budgets, and clean parallel-branch mergeability.

## Critical Scenarios

- **SCN.01 (`FRQ.01`, `FRQ.03`, `FRQ.04`):** Developer opens an existing tracked Go file in `FileViewer` (embedded or `/files/:token`), types edits directly, sees the unsaved dot and compact `Save` / `Discard` controls appear, presses `Cmd/Ctrl+S`, confirms atomic disk write and updated `content_hash`, keeps typing during an in-flight save without losing post-submit edits, and confirms undo back to the saved logical document clears dirty state automatically.
- **SCN.02 (`FRQ.02`, `FRQ.03`):** Developer opens a file with both `Staged` and `Unstaged` changes in `DiffView`. Attempting to type in `Staged` or on the comparison/deleted side of `Unstaged` has no effect; typing on the working-tree side of `Unstaged` updates diff chunks live, preserves the draft, selection, and undo/redo stack across `Split <-> Unified`, `Word wrap`, and `Expand/Collapse unmodified lines` toggles, and saves the working-tree file cleanly. Opening `Committed`, single `Commit`, or deleted-file diffs keeps all panes strictly read-only.
- **SCN.03 (`FRQ.04`, `FRQ.05`):** Developer leaves a dirty buffer while an external tool modifies or deletes the file on disk. Live monitoring raises the external-change banner without overwriting the draft. Clicking `Save` receives `409 conflict` carrying `current_hash`; `Reload from disk` refetches authoritatively, while `Overwrite with my changes` retries using `current_hash` (catching any subsequent concurrent change). When saving normally, the subsequent `fswatch` tick with matching `content_hash` absorbs cleanly without scroll jump or undo reset.
- **SCN.04 (`FRQ.03`):** Developer has unsaved edits in `FileViewer` or `DiffView` and triggers `Back`, `Close`, opening another file, `Show in Files`, switching checkout/chat, or `[`/`]` stepping. Workbench prompts `Save` / `Discard` / `Cancel` before leaving (aborting navigation if Save fails); when clean, navigation is immediate with no prompt.
- **SCN.05 (`FRQ.06`):** On a tracked source file with `Git blame` active, the blame gutter scrolls off horizontally while line numbers remain anchored at `x = 0`, and Commit Details remain accessible via both pointer click and keyboard/assistive technology (`Escape` closes popover and restores focus safely even if virtualized rows scrolled). Typing pauses blame until Save/Discard/undo-to-clean, then automatically refreshes attribution. Line selection (`L14-20`), right-click context menu, and `Open in <Editor>` continue working.
- **SCN.06 (`FRQ.04`, `NRQ.02`):** Opening a 5,000-line CRLF or BOM file renders continuously without 2,000-line pagination, preserves uniform CRLF/BOM/trailing-newline byte-for-byte on save, undoes edits on mixed-EOL files cleanly back to unmodified state without writing, and passes `task build-web` startup budgets (`NRQ.01`).
- **SCN.07 (`FRQ.07`, `NRQ.04`):** Both `CodeSourceSurface` and `CodeDiffSurface` accept shared `CodeMirror 6` extensions without changing save/host lifecycles, ship zero AI/model runtime code, introduce zero SQLite migrations, and keep new styles in feature-local CSS files.

## Open Questions

### QST.01: Dependency confirmation for unified CodeMirror 6 packages
- **Purpose:** Confirm adding `@codemirror/merge` (`^6.13.0`) and `@codemirror/language-data` (`^6.5.2`)—plus promoting already-locked `@codemirror/language` (`^6.13.1`) and `@lezer/highlight` (`^1.2.1`) to direct dependencies in `web/package.json`—and removing `@pierre/diffs` and `highlight.js` upon Stage 1 completion.
- **Impact:** HIGH — Blocks Stage 1 (`RM64`) implementation until explicitly approved per dependency safety policy.
- **Expected answer:** Explicit approval to update `web/package.json` / `web/package-lock.json` with the listed `@codemirror/*` packages (or direction to take an alternative option from [architecture.md](architecture.md)).
- **What has been done:** Audited `web/package.json`, `web/package-lock.json`, installed `@pierre/diffs@1.7.3` (including Chromium probes), Vite chunking/budgets, and npm metadata for `@codemirror/merge` and `@codemirror/language-data`; documented full trade-offs in [architecture.md](architecture.md).

## Technical Supplement

None.

## References

- [proposal.md](proposal.md) — initial feature proposal
- [problem.md](problem.md) — problem statement and boundary
- [terms.md](terms.md) — feature terminology
- [architecture.md](architecture.md) — unified `FileViewer` and `DiffView` code architecture (`RM64`, `RM53`, `RM65`)
- [solution.md](solution.md) — Stage 1 (`RM64`) technical solution
- [`docs/specs/features/web-workbench-unified-find/architecture.md`](../web-workbench-unified-find/architecture.md) — `RM53` unified in-view find architecture
- [`docs/specs/features/web-workbench-code-navigation/architecture.md`](../web-workbench-code-navigation/architecture.md) — `RM65` code navigation architecture
- [`docs/specs/features/web-workbench-git-blame/prd.md`](../web-workbench-git-blame/prd.md) — `RM62` Git blame contract
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) — canonical quiet-chrome, adaptive header, and `Escape` conventions
