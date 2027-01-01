# Technical Solution: Web Workbench File Editing (`RM64` — Stage 1)

## Problem Statement

See the upstream specifications:

- [Proposal](proposal.md)
- [Problem Statement](problem.md) (`PRM.01`, `PRM.02`, `PRB.01`–`PRB.04`)
- [Terms](terms.md)
- [PRD](prd.md) (`FRQ.01`–`FRQ.07`, `NRQ.01`–`NRQ.04`)
- [Unified Code Contour Architecture](architecture.md) (`DEC.01`–`DEC.07`)

This technical solution specifies **Stage 1 (`RM64`)**: replacing `FileViewer`'s read-only `highlight.js` table (`CodeViewer.tsx`) and `DiffView`'s read-only `@pierre/diffs` renderer (`DiffPatchPart.tsx`) with one unified, virtualized `CodeMirror 6` engine (`web/src/components/codeeditor/`), enabling direct editing and conditional atomic saving in `FileViewer` and on the working-tree side of `DiffView` while keeping comparison baselines read-only, preserving `RM62` Git blame, `RM60` live refresh, `RM44` line selection/context menus, and adaptive headers, and exposing composable CM6 extension hooks for `RM53`, `RM65`, and future completion providers.

## Proposed Solution

Implement Stage 1 across three cohesive layers without touching SQLite schemas, chat/orchestrator internals, or `DraftEditor`:

1. **Go Backend & Operator API (`api/operator/main.tsp`, `internal/`):**
   - Preserve exact grant provenance (`project` root+relPath vs. `host` resolved path) in `usecase/webfile` grants so identical physical paths opened under different scopes never collapse into one token.
   - Expose `PUT /api/v1/web/files/{token}` (grant-authorized in `webfile`) and `PUT /api/v1/web/tasks/{id}/diff/file` + `PUT /api/v1/web/projects/{projectKey}/diff/file` (checkout `root`-authorized in `workbench`, delegating to a consumer-owned checkout-save port implemented by `webfile`). Both funnel through scope-specific admission (`ProjectFileWriter` via `os.OpenRoot` + symlink rejection; `HostFileWriter` resolving admitted host symlink target) into one serialized SHA-256 `expected_hash`-checked atomic-replacement primitive (no `force` flag, no implicit file creation).
   - Simplify `GET /api/v1/web/tasks/{id}/diff` and `GET /api/v1/web/projects/{projectKey}/diff` to return layer-exact bounded comparison sections (`old_content`, `new_content`, working-tree `content_hash`, exclusive `text` / `metadata` / `unavailable` representations) from one admitted snapshot, keeping `domain/review` free of Web editability policy; retire `Subfleet-Patch-Version` and `GET .../diff/contents`.
2. **Unified `CodeMirror 6` Core (`web/src/components/codeeditor/`):**
   - Build lazy `CodeSourceSurface` (`EditorView`) and `CodeDiffSurface` (`MergeView` for Split, `unifiedMergeView` for Unified, virtualized read-only `EditorView` for wholly deleted files in Unified) sharing one `--sf-hl-*` `HighlightStyle`, dynamic `@codemirror/language-data` loader, logical-LF `Text` document model (`textFormat.ts`, serializing BOM/EOL strictly on demand), `useDocumentBuffer` (submission-snapshot lifecycle + `Text.eq` dirty derivation), and composable `extensions?: readonly Extension[]`.
   - Retire `highlight.js` and `@pierre/diffs` (+ transitive `shiki`); narrow `vendor-editor` in `web/vite.config.ts` and update `web/build/startupPolicy.ts`.
3. **Host Dirty Guard, `FileViewer`, & `DiffView` Integration:**
   - Add a host-level `DirtyGuardContext` above replaceable viewers so `MonitorShell`, `CenterInspectionStage`, `BrowserFilePreview`, `FileViewerPage`, `DiffViewerPage`, `Show in Files`, and checkout/chat switches consult the active dirty buffer before unmounting it (`Save` / `Discard` / `Cancel`), paired with native `beforeunload` for browser unload.
   - Port `RM62` Git blame onto native CM6 `gutter()` (`blameGutter.ts`) using negative inline-start sticky offset on `.cm-gutters` so attribution scrolls away horizontally while line numbers stay anchored at `x = 0`, plus an accessible current-line `Git blame details` action outside CM6's `aria-hidden` gutter wrapper.

### Folder structure

```txt
- api/operator/
  - main.tsp                                (existing) Add SaveWebFile, SaveTaskDiffFile, SaveProjectDiffFile; return layer-exact bounded sections in WebDiff; remove DiffContents routes & Subfleet-Patch-Version
  - openapi.yaml & webapi/server.gen.go     (generated) Regenerated via `task generate`
- internal/
  - domain/review/                          (existing) Retain neutral comparison/side facts without Web editability projections
  - infra/hostfile/                         (existing) Add AtomicWriteHostFile (admitted physical target resolution, serialized temp-first + final SHA-256 recheck + mode-preserving atomic rename)
  - infra/projectdir/                       (existing) Add rooted WriteProjectFile (os.OpenRoot + symlink rejection + shared serialized atomic replacement) and single-snapshot bounded local diff sides
  - infra/gitops/                           (existing) Return bounded old/new blobs alongside metadata patch for historical diffs
  - usecase/webfile/                        (existing) Add grant provenance keying, SaveFile (grant-scoped), and SaveCheckoutFile (checkout-scoped port consumed by workbench)
  - usecase/workbench/                      (existing) Add SaveDiffFile (AuthorizeCheckout -> checkout-save port); layer-exact bounded Diff projection; remove review_version.go / DiffContents
  - controller/web/                         (existing) Add SaveWebFile, SaveTaskDiffFile, SaveProjectDiffFile handlers and WebDiff section DTO mapping; remove review_contents.go
  - app/service.go                          (existing) Wire checkout-save port and scoped filesystem writers cleanly with zero import cycles
- web/
  - package.json & package-lock.json        (existing) Add @codemirror/merge, @codemirror/language-data, direct @codemirror/language & @lezer/highlight; remove @pierre/diffs & highlight.js
  - vite.config.ts                          (existing) Narrow vendor-editor regex to eager startup CM6 core only
  - build/startupPolicy.ts                  (existing) Defer @codemirror/merge, @codemirror/language-data, @codemirror/lang-*, @codemirror/legacy-modes, src/components/codeeditor/; remove highlight.js/@pierre/diffs/shiki rules
  - src/api/
    - schema.gen.ts                         (generated) Regenerated via `task generate-web-api`
    - client.ts & types.ts                  (existing) Add saveWebFile, saveDiffFile; update fetchDiff return type; remove fetchDiffContents
  - src/state/
    - DirtyGuardContext.tsx                 (new, eager, CSS-free) Central host-level dirty-navigation guard consulted before destructive route/stack/checkout transitions
  - src/components/
    - codeeditor/                           (new, lazy) Unified CodeMirror 6 engine
      - codeEditor.css                      (new, lazy) Local styles for CM6 surfaces, gutters, diff chunks, line selection, dirty/conflict banners
      - textFormat.ts                       (new, lazy) UTF-8 BOM, LF/CRLF/CR detection, logical LF conversion, on-demand serialization, sourceExcerpt (excluding phantom EOF line)
      - languages.ts                        (new, lazy) Dynamic @codemirror/language-data resolver mapping Subfleet language hints & filenames
      - theme.ts                            (new, lazy) HighlightStyle mapped to --sf-hl-* tokens + base EditorView.theme
      - useDocumentBuffer.ts                (new, lazy) Immutable CM6 Text snapshot buffer (savedDoc/currentDoc/submittedDoc), Text.eq dirty derivation, save serialization, conflict/external reconciliation
      - CodeSourceSurface.tsx               (new, lazy) Virtualized CM6 EditorView for FileViewer source with line selection, context menu, and composable Extension[]
      - CodeDiffSurface.tsx                 (new, lazy) Unified CM6 MergeView (Split) & unifiedMergeView (Unified) with MergeView.reconfigure/Compartment toggles, historyField state transfer, and reveal API
    - fileviewer/
      - blameGutter.ts                      (new, lazy) Native CM6 gutter() + GutterMarker + accessible current-line details bridge
      - BlameGutter.css                     (existing, lazy) Adapted to sticky negative-offset .sf-cm-blame-gutter & anchored .cm-lineNumbers
      - FileViewer.tsx                      (existing, lazy) Integrates useDocumentBuffer, DirtyGuard registration, saveWebFile, live-refresh reconciliation, Markdown live-draft preview
      - FileViewerBody.tsx                  (existing, lazy) Mounts CodeSourceSurface + blameGutter + conflict/EOL banners
      - FileViewerHeader.tsx                (existing, lazy) Adds unsaved dot, Priority+ budgeted Save (Cmd/Ctrl+S) + Discard when dirty
      - CodeViewer.tsx & highlight.ts       (removed) Replaced by codeeditor/CodeSourceSurface.tsx, textFormat.ts, and languages.ts
    - changes/
      - DiffView.tsx & DiffViewerPage.tsx   (existing, lazy) Integrates CodeDiffSurface, useDocumentBuffer, DirtyGuard registration, saveDiffFile, history-preserving Split/Unified toggle
      - DiffPatchPart.tsx                   (removed) Replaced by codeeditor/CodeDiffSurface.tsx
    - shell/MonitorShell.tsx & fileviewer/CenterInspectionStage.tsx & BrowserFilePreview.tsx (existing) Consult DirtyGuard before destructive inspection/route switches
```

### Data Models

- **Operator API Wire Contracts (`api/operator/main.tsp`):**
  ```tsp
  model WebFileSaveRequest {
    content: string;
    expected_hash: string;
  }

  model WebDiffFileSaveRequest {
    root: string;
    path: string;
    session_id?: string;
    worktree_id?: string;
    content: string;
    expected_hash: string;
  }

  model WebDiffFileSaveResponse {
    content_hash: string;
    size: int64;
  }

  model WebFileConflictError {
    code: "conflict";
    error: string;
    current_hash: string;
  }

  model WebDiffSection {
    section: "staged" | "unstaged" | "committed" | "commit";
    kind: "text" | "metadata" | "unavailable";
    editable: boolean;
    old_name?: string;
    new_name?: string;
    old_content?: string;
    new_content?: string;
    content_hash?: string;
    metadata_note?: string;
    plain_patch?: string;
    diagnostic?: string;
  }
  ```
  `WebDiff` holds `{ file: WebChange, sections: WebDiffSection[], committed_layer?: WebChangeLayer }`, retiring `Subfleet-Patch-Version` and `WebDiffContents`.
- **Frontend `TextFormat` & `DocumentBufferState` (`web/src/components/codeeditor/`):**
  ```ts
  export interface TextFormat {
    /** Dominant separator preserved on save ('\n' or '\r\n'). */
    eol: '\n' | '\r\n';
    /** Whether the loaded bytes started with UTF-8 BOM (\uFEFF). */
    hasBom: boolean;
    /** True when the loaded bytes mixed separators or contained lone CR. */
    mixedEol: boolean;
  }

  export interface DocumentBufferState {
    /** Last loaded or acknowledged logical LF CM6 Text snapshot. */
    savedDoc: Text;
    /** Live logical LF CM6 Text snapshot. */
    currentDoc: Text;
    /** Lowercase SHA-256 of the exact disk bytes matching savedDoc. */
    savedHash: string;
    format: TextFormat;
    saving: boolean;
    saveError?: string;
    conflict?: { currentHash: string; message: string };
    externalNotice?: 'changed' | 'removed' | 'unsupported';
  }
  ```
  `dirty` is derived directly as `!state.currentDoc.eq(state.savedDoc)`, and `submitSave` captures the submitted logical `Text` snapshot in its in-flight closure so post-submit edits stay dirty on acknowledgement.

### Programming Interfaces

- **`DirtyGuardContext` (`web/src/state/DirtyGuardContext.tsx`):** Mounted in `App.tsx`; exposes `useDirtyGuardRegistration(handler)` (consumed by `FileViewer` and `DiffView`) and `confirmNavigation(action)` (consumed by `MonitorShell`, `CenterInspectionStage`, `BrowserFilePreview`, `FileViewerPage`, and `DiffViewerPage`).
- **`CodeSourceSurface` (`web/src/components/codeeditor/CodeSourceSurface.tsx`):** Props: `doc: Text`, `language?`, `filename`, `editable`, `lineWrap?`, `selectedRange?`, `highlightLocator?`, `lineStart?`, `lineEnd?`, `scrollNonce`, `reference?`, `copyNotice?`, `extensions?: readonly Extension[]`, `onDocChange(doc: Text)`, `onSave()`, `onSelectRange`, `handleRef`.
- **`CodeDiffSurface` (`web/src/components/codeeditor/CodeDiffSurface.tsx`):** Props: `oldDoc: Text`, `newDoc: Text`, `oldName?`, `newName?`, `language?`, `editable`, `layout: 'split' | 'unified'`, `deletedFile?: boolean`, `lineWrap: boolean`, `expandUnchanged: boolean`, `extensions?: readonly Extension[]`, `onDocChange?(doc: Text)`, `onSave?()`, `handleRef` (exposing live views, chunk mapping, and `revealMatch` for `RM53`; `Split <-> Unified` selection and `historyField` transfer is managed internally via `transferRef`).
- **Go consumer-owned write ports:**
  - `internal/usecase/workbench`: `CheckoutFileSaver` interface (`SaveCheckoutFile(ctx, root, relPath string, content []byte, expectedHash string) (SavedFile, error)`), implemented by `internal/usecase/webfile`.
  - `internal/usecase/webfile`: `ProjectFileWriter` (`WriteProjectFile(ctx, root, relPath string, content []byte, expectedHash string) (WriteOutcome, error)`) implemented by `internal/infra/projectdir`, and `HostFileWriter` (`WriteHostFile(ctx, targetPath string, content []byte, expectedHash string) (WriteOutcome, error)`) implemented by `internal/infra/hostfile`.

### Contracts

- **Conditional Save HTTP Error Taxonomy:**
  - `PUT /api/v1/web/files/{token}`:
    - `200`: `WebFileResponse` (fresh `content_hash`, `size`, `text`, updated `file_links`).
    - `400`: malformed JSON, invalid UTF-8 / NUL byte, or missing `expected_hash`.
    - `403`: `permission_denied` / `protected_path`.
    - `404`: `grant_invalid`, `file_not_found` (missing file is never implicitly created).
    - `409`: `conflict` (`WebFileConflictError { code, error, current_hash }`) or `stale_checkout`.
    - `413`: `payload_too_large` (`> 2 MiB` text cap).
    - `422`: `non_regular_file`.
  - `PUT /api/v1/web/tasks/{id}/diff/file` and `PUT /api/v1/web/projects/{projectKey}/diff/file`:
    - Reuses `AuthorizeCheckout` (`403 protected`, `404 unknown_*`, `409 stale`, `422 not_repository/missing_directory`), `404 file_not_found`, `409 conflict` (`WebFileConflictError`), `413 payload_too_large` (1 MiB working-tree diff edit cap matching diff side cap, with clear hint to edit > 1 MiB files in `FileViewer` up to 2 MiB), `403 permission_denied`, `200 WebDiffFileSaveResponse`.
    - *Superseded note:* `SaveDiffFile` remains in `usecase/workbench`, but now verifies the checkout root through `usecase/checkout.Service` (`webfile.RootVerifier`) without requesting optional Git comparison metadata lookup. See [`docs/arch.md`](../../../arch.md) and [code navigation architecture](../web-workbench-code-navigation/architecture.md).
- **Serialized Temp-First Atomic Write Semantics (Go backend):**
  1. Re-validate grant provenance (project root + relPath vs. host policy) or checkout binding, reject symlinks in project scope (`os.OpenRoot` + component `Lstat`), resolve admitted symlink target in host scope, confirm target is an existing regular file, validate UTF-8/no-NUL and byte limit.
  2. Prepare and write exact bytes into a same-directory temp file (`os.CreateTemp(admittedDir, ".subfleet-save-*")`) preserving `stat.Mode().Perm()`, then `Close()` (cleaning up on any failure).
  3. Acquire the shared in-process write mutex, re-open/re-verify target identity and SHA-256 `currentHash` against `expectedHash` (returning `ErrConflict{CurrentHash}` on mismatch), and publish via rooted/same-directory atomic `Rename`.
- **Startup Bundle Policy (`web/vite.config.ts`, `web/build/startupPolicy.ts`):**
  - `vendor-editor` regex narrowed to `/node_modules\/(@codemirror\/(autocomplete|commands|state|view)|@marijn|style-mod|w3c-keyname)\//`.
  - `deferredModules` adds `@codemirror/merge`, `@codemirror/language-data`, `@codemirror/lang-*`, `@codemirror/legacy-modes`, `@lezer/lr`, and `src/components/codeeditor/`; removes retired `highlight.js`, `@pierre/diffs`, and `shiki` rules; total startup cap calibrated to `600 KiB` (`140 KiB` entry unchanged).

### Behavior and Configuration

#### 1. `FileViewer` Direct Editing, Git Blame, and Live Refresh
- **Logical LF load & on-demand serialization:** `parseDiskText(file.text)` detects `{ eol, hasBom, mixedEol }`, normalizes separators to LF without adding phantom editable lines beyond exact trailing-newline representation, and creates an immutable `Text.of(...)` as `savedDoc` and `currentDoc`. Typing passes `update.state.doc` (already a CM6 `Text`) into `useDocumentBuffer`; `dirty = !currentDoc.eq(savedDoc)` runs without flattening strings. `serializeDiskText(doc, format)` runs strictly on Save, Copy, or Markdown Preview.
- **Submission-snapshot save (`Cmd/Ctrl+S` or header `Save`):**
  - Serializes `submittedDoc = currentDoc` once, sends `PUT /files/{token}` with `{ content: serialized, expected_hash: savedHash }`, and disables duplicate overlapping submits.
  - On `200`: sets `savedDoc = submittedDoc`, `savedHash = response.content_hash`, updates cached metadata (`token`, `file_links`, `size`). Any typing that arrived while `PUT` was in flight remains intact and dirty (`!currentDoc.eq(submittedDoc)`).
  - On `409 conflict`: retains `currentDoc` untouched and displays inline conflict banner (`Reload from disk` -> authoritative refetch; `Overwrite with my changes` -> retries `PUT` with `expected_hash = conflict.currentHash`).
- **Live refresh (`RM60`) & access-loss reconciliation:**
  - When `monitor_update` refreshes inspection:
    - Always updates metadata (`token`, `file_links`, `HEAD`, blame availability).
    - If `incoming.content_hash === savedHash`: skips replacing editor text (absorbs self-save echo with zero scroll/undo disruption).
    - If `incoming.content_hash !== savedHash` and `!dirty`: updates `savedDoc`/`savedHash` and dispatches a non-undoable external sync (`Transaction.addToHistory.of(false)`) preserving scroll and clamping `selectedRange`.
    - If `incoming.content_hash !== savedHash` and `dirty`: preserves `currentDoc` untouched and shows `"File changed on disk."` (`Reload from disk` | `Keep my edits`).
    - If `file_not_found` arrives while `dirty`: preserves `currentDoc` untouched and shows `"File was removed on disk."` (`Copy contents` | `Discard`).
    - If definitive read-access revocation (`403` / `grant_invalid`) arrives: honors `RM60`/`RM62` suppression of server metadata/actions cleanly rather than bypassing the access gate.
- **Git blame (`RM62`) via native CM6 `gutter()` + accessible route:**
  - `blameGutter.ts` builds a CM6 `gutter({ class: 'sf-cm-blame-gutter', lineMarker, lineMarkerChange, domEventHandlers })` left of `lineNumbers()`, aligning attribution cells with wrapped and virtualized lines.
  - Sticky line numbers on horizontal scroll: `.sf-cm-has-blame .cm-gutters { left: -188px; }` (`-108px` at `<= 640px` container width) keeps `.cm-gutters` sticky while scrolling the blame track cleanly off-screen and pinning `.cm-lineNumbers` at `x = 0` (verified in Chromium with CM6 horizontal scroll margins).
  - Accessible route outside CM6's `aria-hidden="true"` gutter wrapper: exposes a keyboard-activatable current-line `Git blame details` action (in addition to pointer clicks on gutter cells) opening the same `BlamePopover`, restoring focus to the gutter marker if connected or falling back cleanly to the editor/header trigger if virtualized out of view.
  - When `dirty === true`: pauses blame rendering (`Save changes to update Git blame`) and automatically refreshes attribution on Save, Discard, or undo-to-clean.
- **Line selection (`L<start>-<end>`) & right-click context menu (`RM44`):**
  - Clicking `.cm-lineNumbers` selects/extends `selectedRange` (`Decoration.line({ class: 'sf-line-target' })`), excluding any trailing empty EOF editing line from source references and blame row counts (`textFormat.ts` matches existing `countSourceLines` / `sourceExcerpt` semantics).
  - Light DOM `contextmenu` opens `PointDropdown` (`Copy line reference`, `Open in <Editor>`, `Copy contents`) while leaving native Copy/Cut/Paste intact when right-clicking inside a selected text substring.
- **Markdown/HTML `Preview | Raw` while dirty:**
  - Markdown `Raw -> Preview` serializes `currentDoc` on demand and passes it to `MarkdownPreview` while keeping dirty controls active; HTML `Raw -> Preview` keeps the saved sandboxed `/preview` iframe with an unsaved-changes notice.

#### 2. `DiffView` Working-Tree Editing & Layer-Exact Comparisons
- **Layer-exact sections (`GET .../diff`):** `local` returns present `staged` then `unstaged`; explicit `staged`, `unstaged`, `committed`, and `commit` return strictly that layer (or stale). Each section carries one authoritative `kind`: `'text'` (bounded `old_content`/`new_content`, optional companion `metadata_note` e.g. mode/rename alongside text), `'metadata'` (`plain_patch` for mode-only/type-change/rename-pure/EOL-only fallback), or `'unavailable'` (`diagnostic` for binary/oversized/conflict/submodule/inaccessible).
- **`CodeDiffSurface` rendering:**
  - `Split` (`>= 760px` and style `'split'`): CM6 `MergeView` (`a` read-only baseline, `b` editable iff `section.editable`), `MergeView.reconfigure` for instant `Expand / Collapse unmodified lines`, `Compartment` for `Word wrap`, bounded `diffConfig: { scanLimit: 1000, timeout: 1000 }`.
  - `Unified` (`< 760px` or style `'unified'`): single virtualized read-only `EditorView` with deleted-line styling when `deletedFile` (`new_content === undefined`); otherwise single `EditorView` with `unifiedMergeView({ original: oldDoc, mergeControls: false, gutter: true, highlightChanges: true, collapseUnchanged, diffConfig })` and `Compartment`s for `editable`, `wrap`, and `collapseUnchanged`.
  - **Layout switch (`Split <-> Unified`):** Serializes the working editor's `historyField` state + selection + `currentDoc` before unmounting the old layout and restores `historyField` + selection on the new layout's `EditorState` so manual or responsive (`< 760px`) layout switches preserve undo/redo and undo-to-clean!
- **Working-tree save & live refresh:**
  - `Cmd/Ctrl+S` or header `Save` calls `PUT .../diff/file` with `{ root, path, session_id / worktree_id, content, expected_hash }`.
  - While `dirty === true`, automatic checkout refreshes keep the working-tree draft mounted even if external staging removes the section from `Changes`, showing a non-blocking banner (`Reload diff` / `Keep my edits`); `[`/`]` file stepping stays ignored while focus is inside CM6 (`[contenteditable="true"]`).

#### 3. Adaptive Dirty Headers & Central Navigation Guard
- **Priority+ narrow-width budgeting (`FileViewerHeader`, `DiffView`):**
  - Clean headers keep existing Priority+ budgets unchanged.
  - Dirty headers add the unsaved dot + `Save` + `Discard` into the measured `useElementWidth` allocator: `Save` stays pinned (label `Save` compacting to a `26×26px` accent icon button on narrow panes), `Discard` (`Popconfirm`) moves into `⋮` when constrained, and secondary chips/toggles compact before the title loses legible width (`>= 430px` nested dirty Markdown verified in Chromium).
- **Central `DirtyGuardContext`:** Consulted by `MonitorShell`, `CenterInspectionStage`, `BrowserFilePreview`, `FileViewerPage`, `DiffViewerPage`, `Show in Files`, and checkout/chat selectors before unmounting any dirty viewer (`Save` / `Discard` / `Cancel`, aborting transition if Save fails). Browser tab close/reload attaches standard `beforeunload` strictly while dirty.

### Verification Plan

- **Go Backend (`task check`, `task check-race`, `task lint`):**
  - Unit & filesystem integration tests for `hostfile.AtomicWriteHostFile` and `projectdir.WriteProjectFile`: exact-byte round-trip, permission preservation, project symlink rejection, host symlink target resolution (without destroying symlink), dangling-link rejection, missing-file `404` (no implicit create), SHA-256 mismatch `409 conflict`, confirmed retry against `conflict.current_hash`, synchronized dual-route concurrent save race (one succeeds, one conflicts), and 2 MiB / 1 MiB + UTF-8/NUL validation.
  - Usecase & controller tests for grant provenance deduplication (Project vs. Host same physical path), `PUT /files/{token}`, `PUT .../diff/file` (main checkout, linked worktree, subagent `session_id`, stale `root`), and layer-exact `GET .../diff` (`local`, `staged`, `unstaged`, `untracked`, `committed`, `commit`, deleted, staged rename + dirty destination, text+mode, binary/oversized).
  - End-to-end `itestkit` suites verifying file edit/save, conflict/retry, and diff edit/save with zero SQLite schema changes.
- **Web Frontend (`npm --prefix web test`, `task build-web`, `task lint`):**
  - `textFormat.test.ts`: LF, CRLF, lone CR, mixed EOL, BOM, trailing newline, phantom EOF line exclusion in `countSourceLines` / `sourceExcerpt`.
  - `useDocumentBuffer.test.ts`: logical `Text.eq` dirty derivation, undo-to-clean (including mixed-EOL), in-flight save + continued typing, self-save echo absorption + metadata update, `409 conflict` retry against `current_hash`, external change/removal while clean vs. dirty, revocation suppression.
  - `DirtyGuardContext.test.tsx`, `FileViewer.test.tsx`, `FileViewer.monitor.test.tsx`: direct editing, `Cmd/Ctrl+S`, dirty navigation guard across `Back`/`Close`/`Files`/`Show in Files`/chat switch, `Git blame` gutter + accessible details trigger + dirty pause/resume, line selection (`L<n>`), right-click menu, Markdown live-draft preview.
  - `CodeDiffSurface.test.tsx`, `DiffView.test.tsx`, `DiffViewerPage.test.tsx`: working-tree editable vs. read-only baseline in `Split` and `Unified`, read-only enforcement on `Staged`/`Committed`/`Commit`/deleted, `historyField` undo/redo preservation across `Split <-> Unified`, instant `Word wrap` / `Expand/Collapse`, `[`/`]` focus guard.
  - `task build-web`: empirically verifies `<= 140 KiB` entry / `<= 600 KiB` total Brotli startup budgets, zero `@codemirror/merge`, `@codemirror/language-data`, or `@lezer/lr` in startup, and per-language dynamic chunking.
- **Browser Visual & Functional Verification (Playwright Chromium):**
  - Dark & light themes across desktop (`1280px`) and narrow (`430px` / `720px`) viewports: sticky negative-offset `Git blame` gutter + CM6 horizontal scroll margins + keyboard/AT access; narrow `430px` dirty nested Markdown & stepped diff headers; `Split <-> Unified` undo/redo continuity; 2 MiB file & large diff responsiveness; `Escape` cascade (`BlamePopover` -> dirty guard / `Back`).

## Performance and Resource Considerations

- Narrowed `vendor-editor` and deferred merge/language modules target zero added cold-load transfer (verified via `task build-web`), while retiring `@pierre/diffs` + `shiki` and `highlight.js` is expected to reduce embedded `dist/` size.
- Logical `Text.eq` dirty detection eliminates per-keystroke 2 MiB string allocations; CM6 viewport virtualization and bounded `diffConfig` keep large files and diffs interactive.

## Release Process and Data Migration

No database schema migrations, configuration migrations, or rollout ordering steps are required. Rebuilding embedded Web Workbench assets (`task build-web`) and the daemon binary ships co-deployed frontend and backend contract changes atomically. Existing SQLite session and workspace data remain untouched.

## Security Considerations

- All writes preserve opening authorization provenance (grant + linked checkout + host deny policy, or `AuthorizeCheckout` `root` binding + `os.OpenRoot` symlink rejection), reject implicit file creation, and serialize final SHA-256 verification + same-directory atomic replacement.
- Sandboxed `HtmlPreviewFrame` (`sandbox="allow-scripts"`) remains isolated.

## Overengineering and Overspecification Considerations

- **Complexity:** Net reduction across the codebase (retiring `CodeViewer.tsx`, `highlight.ts`, `DiffPatchPart.tsx`, `review_contents.go`, `review_version.go`, `Subfleet-Patch-Version`, `@pierre/diffs` + `shiki`, and `highlight.js`); dropped speculative completion protocols, `force` flags, and `current_text` conflict payloads.
- **Overall assessment:** Every retained component directly addresses a verified requirement or concurrency/accessibility invariant (`DEC.01`–`DEC.07`).
- **Implementation discretion:** Exact `diffConfig` tuning validated against Chromium probes, internal helper decomposition inside `codeeditor/`, and non-contract dialog copy matching [`ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md).

## Open Questions

None. (`@codemirror/merge@^6.13.0`, `@codemirror/language-data@^6.5.2`, `@codemirror/language@^6.13.1`, and `@lezer/highlight@^1.2.5` approved; `@pierre/diffs` and `highlight.js` retired in Stage 1.)

## References

- [Unified Code Contour Architecture](architecture.md)
- [RM64 PRD](prd.md)
- [RM53 Unified In-View Find Architecture](../web-workbench-unified-find/architecture.md)
- [RM65 Code Navigation Architecture](../web-workbench-code-navigation/architecture.md)
- [RM62 Git Blame Solution](../web-workbench-git-blame/solution.md)
- [`docs/guidelines/go-backend.md`](../../../guidelines/go-backend.md)
- [`docs/guidelines/web-ui.md`](../../../guidelines/web-ui.md)
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md)
