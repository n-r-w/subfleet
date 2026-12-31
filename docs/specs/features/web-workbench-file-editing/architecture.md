# Architecture: Unified Code Surface for FileViewer and DiffView (`RM64`, `RM53`, `RM65`)

## Architectural Goals and Constraints

- Establish **one unified, virtualized code-editing and diff engine** for Subfleet Web Workbench's `FileViewer` (source mode) and `DiffView` so file editing (`RM64`), unified in-view find (`RM53`), and LSP-backed code navigation (`RM65`) build once on a single foundation instead of duplicating search, highlighting, selection, and coordinate mapping across incompatible read-only renderers ([problem.md](problem.md), [prd.md](prd.md)).
- Preserve full behavioral parity with shipped inspection features:
  - `RM62` Git blame (188px desktop / 108px narrow left attribution column that scrolls horizontally while line numbers remain sticky, Commit Details popover with keyboard/AT access, snapshot hash compatibility, live `HEAD`/file refresh);
  - `RM60` live workspace monitoring (in-place clean refresh, self-save reconciliation, non-destructive external-change protection for dirty drafts);
  - `RM58` unified center inspection stage and standalone File/Diff tabs;
  - `RM44` line-range selection (`L<start>-<end>`) and right-click context menus preserving native copy on selected text;
  - `RM59` `Open in <Editor>` and `RM56` `Show in Files`;
  - adaptive Priority+ header budgeting (`ViewHeader` / `useElementWidth` / [`ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md)).
- **Operating constraints:**
  - Single-developer local/LAN daemon: no multi-tenant abstractions, no collaborative CRDT layer, no SQLite migrations or persisted draft tables, and existing session/chat SQLite data stays untouched.
  - Internal components, internal Operator HTTP contracts, and rebuildable caches do not require backward-compatibility shims or dual-mode adapters where a direct contract is simpler.
  - Cold-load startup transfer policy (`web/build/startupPolicy.ts`, `<= 140 KiB` entry / `<= 550 KiB` total Brotli) must remain intact: all source-viewer, diff, find, navigation, and language-grammar code loads lazily on demand.
  - Merge isolation: keep backend changes scoped to file-save and diff-read paths (no SQLite migrations, no driver/orchestrator/chat changes) and keep new frontend styles in feature-local CSS files.

## Key definitions and abbreviations

See [terms.md](terms.md), [`docs/terms.md`](../../../terms.md), and [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md).

- **Code contour**: Shared `FileViewer` source and `DiffView` subsystem spanning editing (`RM64`), in-view find (`RM53`), Git blame (`RM62`), and code navigation (`RM65`).
- **Code surface**: `CodeSourceSurface` (`CodeMirror 6` `EditorView`) for `FileViewer` source mode and `CodeDiffSurface` (`@codemirror/merge` `MergeView` / `unifiedMergeView`) for `DiffView`.
- **Logical document**: Normalized LF `CodeMirror 6` `Text` snapshot kept separate from original disk encoding (`eol`, `hasBom`, `mixedEol`) and exact disk `savedHash`.
- **Working-tree diff**: `unstaged` or untracked textual diff section whose modified side represents an existing regular file on disk in the active checkout.

## System Context

- **Participating frontend contours (`web/src/`):**
  - **Shared Code Engine (`web/src/components/codeeditor/`):** New lazy-loaded `CodeMirror 6` foundation providing shared extensions, `--sf-hl-*` theme/highlighting, on-demand language loading, logical-text vs. disk-encoding helpers, `useDocumentBuffer`, `CodeSourceSurface`, `CodeDiffSurface`, and composable `Extension[]` hooks.
  - **Host Navigation & Dirty Guard (`web/src/state/` + `MonitorShell` / `CenterInspectionStage` / `FileViewerPage` / `DiffViewerPage`):** Consults the active dirty document *before* any destructive route, stack, checkout, chat, or file switch unmounts the viewer.
  - **File Viewer (`web/src/components/fileviewer/`):** Hosts `CodeSourceSurface` for `text`, Markdown `Raw`, and HTML `Raw`; retains `MarkdownPreview`, `HtmlPreviewFrame`, image, PDF, binary, and oversized views unchanged. Hosts `Git blame` (`RM62`) via a native `CodeMirror 6` gutter paired with an accessible current-line details route.
  - **Diff View (`web/src/components/changes/`):** Hosts `CodeDiffSurface` for textual diff sections (`staged`, `unstaged`/untracked, `committed`, `commit`) in both `Split` and `Unified` layouts across center inspection stage and standalone `DiffViewerPage`; retains plain-text metadata fallback for non-content patches and non-textual cards unchanged.
  - **Unified Find (`web/src/components/find/`, `RM53`):** Shared `FindShortcutProvider`, `FindTriggerButton`, `FindBar`, and a single `CodeMirror 6` find adapter (`codeFind.ts`) shared by `FileViewer` source and `DiffView`, alongside `domFind.ts` for Markdown Preview, plain patches, and Conversations.
  - **Code Navigation (`web/src/components/codenav/`, `RM65`):** Single `CodeMirror 6` navigation extension (`navigationExtension.ts`) attaching via `codeeditor`'s composable extension support and Light DOM `contextmenu` across admitted current source and working-tree diff panes.
  - **Unchanged neighbor (`web/src/components/composer/DraftEditor.tsx`):** Continues using the already-bundled core `CodeMirror 6` runtime (`@codemirror/state`, `@codemirror/view`, `@codemirror/commands`, `@codemirror/autocomplete`) without behavioral or styling coupling to `codeeditor/`.
- **Participating Go backend contours (`api/operator/`, `internal/`):**
  - **File Inspection & Write (`internal/usecase/webfile/`, `internal/infra/hostfile/`, `internal/infra/projectdir/`):** Preserves grant provenance (project-relative vs. host) and owns one serialized, SHA-256 `expected_hash`-checked atomic replacement path across both grant-scoped (`FileViewer`) and checkout-scoped (`DiffView`) writes.
  - **Diff Transport (`internal/usecase/workbench/`, `internal/infra/projectdir/`, `internal/infra/gitops/`, `internal/domain/review/`):** Keeps neutral comparison facts in `domain/review`, owns layer-exact selection and Web editability projection in `usecase/workbench` / `controller/web`, and returns bounded `old_content` + `new_content` directly in `GET .../diff` (retiring `Subfleet-Patch-Version` and `GET .../diff/contents`).
  - **Live Workspace Monitoring (`internal/usecase/liveworkspace/`):** Unchanged invalidation-hint transport; frontend reconciles self-saves by snapshot/hash without ignoring metadata updates and protects dirty buffers against external ticks.
  - **LSP Code Navigation (`internal/usecase/codenav/`, `internal/infra/lsp/`, `RM65`):** Independent follow-up lazy per-`(checkoutRoot, languageServer)` stdio LSP manager; zero schema changes.

## Solution Overview

Standardize the entire `FileViewer` source and `DiffView` contour on **`CodeMirror 6`** (adding `@codemirror/merge` and `@codemirror/language-data`, promoting already-locked `@codemirror/language` and `@lezer/highlight` to direct dependencies) and retire both `highlight.js` and `@pierre/diffs` (+ transitive `shiki`) upon `RM64` completion:

1. **One engine for viewing, editing, diffing, blaming, finding, and navigating:**
   - `FileViewer` source mode (`text`, Markdown `Raw`, HTML `Raw`) mounts `CodeSourceSurface` directly editable (no read-vs-edit mode swap) with native viewport virtualization up to the 2 MiB inline cap, eliminating manual 2,000-line pagination and the 256 KiB / 10,000-line highlighting cliff.
   - `DiffView` mounts `CodeDiffSurface` per textual section using `@codemirror/merge`: `MergeView` for `Split` (`a` read-only baseline, `b` editable strictly on existing working-tree sections) and `unifiedMergeView` for `Unified` (deleted chunks as read-only block widgets, working-tree document editable in place; purely deleted files in `Unified` render as a single virtualized read-only `EditorView` with deleted-line styling).
   - Non-working-tree sections (`staged`, `committed`, `commit`) and deleted files use the exact same `CodeDiffSurface` with `editable: false` on both sides, giving identical syntax colors, gutters, wrapping, folding, find, and navigation across every diff type.
2. **Logical document separation & composable extension architecture:**
   - Both surfaces operate on a normalized logical LF `CodeMirror 6` `Text` document (`savedDoc` vs. `currentDoc`, checked via `Text.eq` without serializing strings on keystrokes), serializing original `eol` + `hasBom` strictly on demand (save, copy, preview).
   - Runtime settings (`editable`, `lineWrapping`, `language`, `blame`, `collapseUnchanged` via `MergeView.reconfigure` in Split or `Compartment` in Unified) update in place without remounting. Switching `Split <-> Unified` transfers the working document, selection, and `historyField` undo/redo state cleanly through the parent buffer owner.
   - Both surfaces accept standard composable `CodeMirror 6` `Extension[]` and expose live editor handles plus renderer-owned reveal/chunk APIs—allowing `RM53` find, `RM65` navigation, and future AI completion providers to attach without pre-invented provider protocols or host-viewer redesigns.
3. **Host-owned document lifecycle, authorization provenance, and safe concurrency (`RM64` + `RM60`):**
   - `webfile` records full grant provenance (project root + relative path vs. host path) so opening the same file via Project vs. Host never collapses to one ambiguous token. `workbench` resolves checkout selectors (`root`, `session_id`/`worktree_id`) and delegates working-tree writes to a consumer-owned save port implemented by `webfile`, which dispatches to rooted project admission (`os.OpenRoot` + symlink rejection) or admitted host resolution before a single serialized atomic-replacement step.
   - Every save checks `expected_hash` against the file's current SHA-256 on disk; there is no unconditional `force` switch and no implicit file creation. Confirmed overwrite simply retries with `expected_hash = conflict.current_hash`, catching any further intervening write.
4. **Recommended delivery order and prerequisites:**
   - **`RM64` (Prerequisite):** Unified CM6 engine, File/Diff editing, atomic checked save, native CM6 blame port, direct bounded diff contract, and legacy renderer retirement.
   - **`RM53` (Depends on `RM64`)** and **`RM65` (Depends on `RM64`)**: Independently unblocked once `RM64` lands; recommended sequence is `RM64 -> RM53 -> RM65`.

## Components

- **`web/src/components/codeeditor/` (new, lazy):** Shared `CodeMirror 6` core (`CodeSourceSurface`, `CodeDiffSurface`, `useDocumentBuffer`, `textFormat`, `languages`, `theme`, feature-local `codeEditor.css`). Consumes `@codemirror/*` and `@lezer/highlight`.
- **`web/src/components/fileviewer/` (existing, lazy):** Owns file inspection, grants, `Preview | Raw`, line selection (`L<n>`), `useFileBlame`, and `blameGutter.ts` (native CM6 `gutter()` + accessible current-line details route + `BlamePopover`). Retires `CodeViewer.tsx` and `highlight.ts`.
- **`web/src/components/changes/` (existing, lazy):** Owns checkout verification, `DiffView`, and standalone `DiffViewerPage`. Retires `DiffPatchPart.tsx` (`@pierre/diffs`).
- **`web/src/state/` + shell/page hosts (existing):** Owns the central dirty-navigation guard consulted before any destructive route, stack, checkout, chat, or file transition unmounts an active dirty viewer.
- **`web/src/components/find/` (`RM53`):** Owns `FindShortcutProvider`, `FindTriggerButton`, `FindBarBoundary`, `FindBar`, `domFind.ts`, and `codeFind.ts` (consuming `CodeSourceSurface` / `CodeDiffSurface` reveal/side APIs and `ViewPlugin` visible-range decorations).
- **`web/src/components/codenav/` (`RM65`):** Owns `navigationExtension.ts` (consuming `CodeSourceSurface` / `CodeDiffSurface` extension hooks and Light DOM `contextmenu`) plus definition/references picker UI.
- **Go `internal/usecase/webfile/` + `internal/infra/hostfile/` + `internal/infra/projectdir/`:** Owns grant provenance, scoped write admission (rooted project vs. admitted host), and one serialized SHA-256-checked atomic replacement primitive.
- **Go `internal/usecase/workbench/` + `internal/controller/web/` + `internal/domain/review/`:** Keeps neutral comparison facts in `domain/review`; owns layer-exact diff selection, editability projection, and direct bounded diff section assembly in `workbench`/`controller/web`, retiring `Subfleet-Patch-Version` and `GET .../diff/contents`.
- **Go `internal/usecase/codenav/` + `internal/infra/lsp/` (`RM65`):** Lazy per-`(checkoutRoot, languageServer)` stdio LSP manager using a maintained JSON-RPC 2.0 transport library.

## Component diagram

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    Guard["`**Host Navigation & Dirty Guard**
    MonitorShell, CenterInspectionStage,
    Standalone Pages`"]

    subgraph fe_hosts["Web Workbench Surfaces (Lazy)"]
        direction LR
        FV["`**FileViewer**
        Inspection, Preview/Raw,
        Blame & Save Lifecycle`"]
        DV["`**DiffView**
        Checkout Review, Split/Unified,
        Working-Tree Save Lifecycle`"]
    end

    subgraph fe_engine["Unified CodeMirror 6 Contour (Lazy)"]
        direction LR
        CE["`**CodeSourceSurface & CodeDiffSurface**
        Virtualized EditorView, MergeView,
        unifiedMergeView & Dynamic Languages`"]
        Ext["`**Composable CM6 Extensions**
        blame | find | navigation | completion`"]
    end

    subgraph be_api["Go Operator API & Usecases (Zero SQLite Migrations)"]
        direction LR
        FileUC["`**usecase/webfile**
        Grant Provenance &
        Serialized Atomic Save`"]
        DiffUC["`**usecase/workbench**
        Layer-Exact Bounded Diff &
        Checkout-Scoped Save`"]
        LSP["`**RM65 LSP Manager**
        Per-Checkout Stdio LSP`"]
    end

    Guard --> FV
    Guard --> DV
    FV --> CE
    DV --> CE
    CE --> Ext

    FV -->|GET/PUT /files/:token| FileUC
    DV -->|GET .../diff| DiffUC
    DV -->|PUT .../diff/file| DiffUC
    DiffUC -->|Checkout Save Port| FileUC
    Ext -->|RM65 HTTP JSON| LSP
```

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Unified `CodeMirror 6` replacing `highlight.js` and `@pierre/diffs`:* Reduces frontend text/syntax engines from three to **one**, eliminates manual 2,000-line pagination, removes two-phase `/diff/contents` + `compatibleContents` gap validation, and eliminates duplicate find/navigation implementations across read vs. edit surfaces.
  - *Logical LF `Text` snapshots + on-demand serialization:* Avoids per-keystroke full-file string flattening on 2 MiB files and guarantees undo-to-clean accuracy even on mixed-EOL or BOM files.
  - *Conditional `expected_hash` save without `force` or implicit creation:* Removes duplicate create/overwrite ambiguity and protects concurrent agent edits cleanly via confirmed retry against `conflict.current_hash`.
  - *Explicitly avoided complexity:* No speculative `InlineCompletionProvider` custom protocol before an AI provider exists (CM6 native `Extension[]` already guarantees clean extensibility), no `current_text` echo in `409 conflict` bodies, no CRDT/draft SQLite persistence, no `@codemirror/search` panel dependency, no dual read/edit engine mode, and no Web Worker tokenizer pool.
- **Overall assessment:** Net complexity decreases across the combined `RM64` + `RM53` + `RM65` roadmap while closing verified safety, accessibility, and state-transfer boundaries (`DEC.01`–`DEC.07`).
- **Specification boundary:**
  - *Fixed here:* Engine choice, dependency policy, authorization provenance, clean domain/usecase boundaries, logical-vs-disk document model, sticky/accessible blame strategy, dirty-navigation host ownership, and `RM64 -> RM53 / RM65` prerequisites.
  - *Deferred to owning technical solutions:* Concrete TypeSpec models, Go port signatures, React component props, CSS classes, and verification matrices live in [`web-workbench-file-editing/solution.md`](solution.md) (`RM64`), [`web-workbench-unified-find/solution.md`](../web-workbench-unified-find/solution.md) (`RM53`), and future `web-workbench-code-navigation/solution.md` (`RM65`).

## Folder structure

See [`solution.md`](solution.md) (`RM64`), [`web-workbench-unified-find/solution.md`](../web-workbench-unified-find/solution.md) (`RM53`), and [`web-workbench-code-navigation/architecture.md`](../web-workbench-code-navigation/architecture.md) (`RM65`) for authoritative per-feature folder inventories. Top-level boundaries introduced across the contour:

```txt
- web/src/components/codeeditor/            (new, lazy) Unified CodeMirror 6 core, dynamic languages, logical/disk text format, CodeSourceSurface, CodeDiffSurface, local CSS
- web/src/components/find/                  (RM53) Shared FindShortcutProvider, FindBar, domFind, and CM6 codeFind adapter
- web/src/components/codenav/               (RM65) Shared CM6 navigationExtension and definition/references picker
- internal/usecase/webfile/ & workbench/    (existing) Provenance-aware serialized atomic save and layer-exact bounded diff reads
- internal/usecase/codenav/ & infra/lsp/    (RM65) Lazy per-checkout stdio LSP manager
```

## Data Models

- **`DocumentBuffer` (ephemeral React state above layout changes):** Tracks `{ savedDoc: Text, currentDoc: Text, submittedDoc?: Text, savedHash: string, format: { eol, hasBom, mixedEol }, saving: boolean, saveError?, conflict?: { currentHash, message }, externalNotice?: 'changed' | 'removed' }`; `dirty` is derived as `!currentDoc.eq(savedDoc)`. Never stored in SQLite.
- **`GrantProvenance` (in-memory grant key in `internal/usecase/webfile/`):** Distinguishes project-scoped grants (`owner`, `checkoutID`, `root`, `relPath`) from host-scoped grants (`owner`, `resolvedPath`)—and reserves an explicit read-only capability bit if `RM65` later opens external library definitions read-only—so identical physical paths opened under different scopes never collapse into one token.
- **`ReviewComparison` (`internal/domain/review/`):** Neutral Git comparison facts (layer, old/new names, bounded old/new byte sides, absent vs. empty distinction, rename source, metadata/status patch, preview classification). Web editability (`editable`) and worktree save preconditions are derived in `usecase/workbench` and projected into wire DTOs in `controller/web`, never pushed into `domain/review`.

## Programming Interfaces

- **`CodeSourceSurface` & `CodeDiffSurface` (`web/src/components/codeeditor/`):** Provide unified CM6 rendering/editing, live editor handles, renderer-owned match reveal and side/chunk inspection for `RM53`, and composable `extensions?: readonly Extension[]` for `RM62`, `RM53`, `RM65`, and future completion providers.
- **`DirtyGuardContext` (`web/src/state/`):** Host-level navigation guard consulted by `MonitorShell`, `CenterInspectionStage`, `BrowserFilePreview`, `FileViewerPage`, and `DiffViewerPage` before any destructive transition.
- **Go consumer-owned write ports (`internal/usecase/workbench/`, `internal/usecase/webfile/`):** `workbench` consumes a checkout-save port implemented by `webfile` (acyclic: `webfile` imports `workbench` only for consumer assertions, or `app` wires both cleanly without cycle); `webfile` consumes distinct scoped filesystem write operations (`ProjectFileWriter` rooted via `os.OpenRoot` + symlink rejection, and `HostFileWriter` for admitted physical host targets), both sharing one serialized atomic-replacement helper inside the filesystem boundary.

## Contracts

Authoritative TypeSpec schemas, HTTP error codes, and build-policy patterns are owned in [`solution.md`](solution.md) (`RM64`). System-level invariants:

- **Conditional Save (`PUT /api/v1/web/files/{token}` and `PUT /api/v1/web/{tasks|projects}/.../diff/file`):**
  - Requires `expected_hash` matching current disk SHA-256; rejects stale writes with `409 conflict { code: "conflict", error, current_hash }` (no `current_text` echo); confirmed overwrite retries with `expected_hash = conflict.current_hash`.
  - Rejects missing files (`404 file_not_found`, no implicit file creation), non-regular files, symlink escapes, invalid UTF-8/NUL bytes, and payloads exceeding the text cap.
  - Serializes final hash verification and same-directory atomic replacement across Subfleet write routes; conflict detection against non-cooperating external processes is explicitly best-effort.
- **Layer-Exact Bounded Diff (`GET /api/v1/web/{tasks|projects}/.../diff`):**
  - Returns sections strictly matching the requested `layer` (`local` -> present `staged` then `unstaged`; explicit `staged` / `unstaged` / `committed` / `commit` -> strictly that layer or stale) from one admitted status/index snapshot, with bounded sides (1 MiB per side cap), exact worktree `content_hash` when editable, and exclusive `text` / `metadata` / `unavailable` representations (retaining companion metadata notes when text + mode both change). Retires `Subfleet-Patch-Version` and `GET .../diff/contents`.
- **Startup Transfer Policy (`web/vite.config.ts`, `web/build/startupPolicy.ts`):**
  - Narrows `vendor-editor` to startup CM6 core only and defers `@codemirror/merge`, `@codemirror/language-data`, `@codemirror/lang-*`, `@codemirror/legacy-modes`, and `src/components/codeeditor/` off the static startup graph.

## Key Behavior

- **Direct editing & logical document continuity (`RM64`):** Opening an existing source file in `FileViewer` or a working-tree section in `DiffView` mounts an editable `CodeMirror 6` surface immediately with clean quiet-chrome headers. Editing tracks logical LF `Text` snapshots; serializing BOM/EOL occurs only on save/copy/preview. Switching `Word wrap` or `Expand / Collapse` updates in place (`Compartment` / `MergeView.reconfigure`); switching `Split <-> Unified` transfers logical document, selection, and `historyField` undo/redo state without losing edits.
- **Save acknowledgement & live monitoring (`RM60`):** Submitting a save captures `submittedDoc`; if typing continues while in flight, `200` advances `savedDoc = submittedDoc` and `savedHash = newHash` while keeping later typing dirty. Incoming `fswatch` refreshes with `content_hash === savedHash` skip replacing editor text while still updating tokens, links, `HEAD`, blame availability, and diff baseline. External disk changes while dirty never overwrite the draft; they show a non-blocking banner (`Reload from disk` / `Keep my edits`, or `File was removed on disk` with copy/discard). Definitive read-access revocation suppresses server metadata/actions per `RM60`/`RM62`.
- **Git blame (`RM62`) in `CodeMirror 6`:** Native CM6 `gutter()` left of `lineNumbers()` aligns rows automatically across virtualization and wrapping. Because CM6 pins `.cm-gutters` sticky via inline style and marks it `aria-hidden="true"`, CSS keeps `.cm-gutters` sticky with a negative inline-start offset matching the attribution track (`-188px` desktop / `-108px` narrow `<= 640px`) so attribution scrolls off horizontally while `.cm-lineNumbers` stays pinned at `x = 0` (validated in isolated Chromium layout probing; verified against CM6 scroll margins during implementation). Alongside pointer clicks on gutter markers, an accessible current-line `Git blame details` action outside `aria-hidden` guarantees keyboard/AT access to `BlamePopover` with safe focus fallback if a virtualized row unmounts. Active blame pauses cleanly while dirty and refreshes automatically on Save, Discard, or undo-to-clean.
- **Host-owned dirty navigation & canonical `Escape` cascade:**
  - All destructive in-app transitions consult `DirtyGuardContext` first (`Save` / `Discard` / `Cancel`, aborting navigation on failed save); browser unload uses native `beforeunload`.
  - Foreground `Escape` order: `Open popup/menu/BlamePopover -> Active foreground FindBar -> Board / floating sidebar (which already covers any inactive FindBar beneath it) -> Center full-width focus -> Inspection Back (consulting DirtyGuard)`. Editor-focused `Escape` does not remain trapped: when no popup or FindBar is open, it blurs or cascades cleanly without affecting Composer (`DraftEditor`) or Terminal.
- **Adaptive narrow headers (`ViewHeader` Priority+):**
  - Clean headers keep existing Priority+ budgets (with `Find` added in `RM53`).
  - Dirty headers budget the unsaved dot + `Save` + `Discard` within the measured `useElementWidth` allocator: `Save` uses a compact accent control (`Save` -> `26×26px` icon-only at narrow widths, explicitly matching `Composer`'s compact primary submit exception), `Discard` overflows into `⋮` when constrained, and secondary chips/mode controls compact before the title loses legible width (verified at `430px` nested dirty Markdown and stepped diffs in Chromium).
- **Unified Find (`RM53`) & Code Navigation (`RM65`) plug-ins:**
  - `RM53` attaches a `ViewPlugin` (updating on `docChanged || viewportChanged || findStateChanged`, separate from `Word wrap` layout repaints) plus renderer-owned reveal/chunk APIs on `CodeSourceSurface` / `CodeDiffSurface`.
  - `RM65` attaches `navigationExtension.ts` via composable `Extension[]` + Light DOM `contextmenu` for admitted current source and working-tree diff panes, bound to document revision (`content_hash` or dirty logical text).

## Configuration

- **`RM64` and `RM53`:** No new operator configuration parameters required.
- **`RM65`:** Server discovery/override details deferred to `RM65`'s PRD and technical solution.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- **Startup & binary footprint:** Narrowing `vendor-editor` and deferring `@codemirror/merge`, `@codemirror/language-data`, `@codemirror/lang-*`, `@codemirror/legacy-modes`, and `codeeditor/` is designed to keep cold startup within the existing `140 KiB` entry / `550 KiB` total Brotli policy while retiring `@pierre/diffs` + `shiki` and `highlight.js` is expected to reduce embedded `dist/` size (both verified via `task build-web` during implementation rather than assumed upfront).
- **Large files & diffs:** Native CM6 virtualization renders only visible rows up to 2 MiB (`FileViewer`) and 1 MiB per side (`DiffView`); logical `Text.eq` avoids per-keystroke string flattening; bounded `@codemirror/merge` `diffConfig` (`scanLimit`, `timeout`) prevents tab freezes on pathological diffs.

### Security

- Single-owner local/LAN daemon trust model (`docs/operation.md`).
- Scope-faithful write admission prevents project-root symlink escapes (`os.OpenRoot` + component `Lstat`) while preserving policy-checked host symlink target replacement without destroying symlinks.
- Same-directory atomic replacement prevents partial writes and preserves permissions.
- `HtmlPreviewFrame` remains strictly sandboxed (`sandbox="allow-scripts"`, no `allow-same-origin`).

### Reliability and Observability

- Serialized SHA-256 `expected_hash` checks prevent concurrent Subfleet writes from silently overwriting each other and provide best-effort conflict detection against external writers.
- Failed saves retain the draft in memory and surface complete backend/OS diagnostics in context while logging raw Go error chains via `slog`.
- Lazy `codeeditor/` chunks remain isolated inside `ChunkErrorBoundary`.

## Evolution, Compatibility, and Transition

- Direct replacement of internal frontend components (`CodeViewer.tsx`, `highlight.ts`, `DiffPatchPart.tsx`) and co-deployed internal Operator diff endpoints (`GET .../diff`, retiring `GET .../diff/contents` and `Subfleet-Patch-Version`) with zero dual-mode shims.
- Zero SQLite schema migrations; existing session, chat, worktree, and settings data remain untouched.
- Direct prerequisites: `RM53` depends on `RM64`; `RM65` depends on `RM64`. Recommended execution order: `RM64 -> RM53 -> RM65`.

## Architectural Decisions

- **DEC.01 (Unified `CodeMirror 6` engine for `FileViewer` source and `DiffView`, retiring `highlight.js` and `@pierre/diffs`):**
  - *What:* Standardize `FileViewer` source mode and all `DiffView` textual sections on `CodeMirror 6` (`EditorView`, `@codemirror/merge`, `@codemirror/language-data`), retiring `highlight.js` and `@pierre/diffs`.
  - *Why:* Eliminates maintaining three text/syntax engines, removes 2,000-line manual pagination, gives native CM6 gutter alignment for `RM62` Git blame, exact UTF-16 `posAtCoords` for `RM65`, composable `Extension[]` + `@codemirror/autocomplete` for future completion providers, and proven Vitest/jsdom testability.
  - *Alternatives evaluated and rejected:*
    - **Unified `@pierre/diffs@1.7.3` (`CodeView` + `@pierre/diffs/edit`):** Audited in installed source and Chromium probes. Rejected due to no per-line left attribution column API for `RM62`, no exact `(line, character)` hit-testing or `contextmenu` hook for `RM65`, experimental allowlisted `beforeinput` editor with broken jsdom testability, and no popup completion support.
    - **Split Read/Edit (`highlight.js` + `@pierre/diffs` read, `CodeMirror 6` edit):** Rejected because it duplicates `RM53` find and `RM65` navigation across incompatible renderers, creates a jarring mode switch, and still requires adding `@codemirror/merge` and language packs for `RM64`.
- **DEC.02 (Always-editable source view and working-tree diff side, with clean-vs-dirty chrome separation):** Render eligible source views and working-tree diff sections directly editable without an `Edit` toggle; show `Save`/`Discard` and unsaved marker strictly when dirty.
- **DEC.03 (Direct layer-exact bounded `GET .../diff`, retiring two-phase `/diff/contents`):** Return bounded `old_content`/`new_content` (1 MiB/side cap) and exact working-tree `content_hash` directly in `GET .../diff` from one admitted snapshot, eliminating `Subfleet-Patch-Version`, `/diff/contents`, and client gap verification.
- **DEC.04 (Provenance-preserving conditional `expected_hash` save without `force` or implicit creation):** Keep distinct project-relative vs. host grant provenance, wire `workbench` checkout writes through `webfile`'s serialized atomic writer, reject stale writes with compact `409 conflict { code, error, current_hash }`, and retry confirmed overwrite against `conflict.current_hash`.
- **DEC.05 (Logical LF `Text` document model with on-demand serialization and `historyField` layout transfer):** Keep immutable CM6 `Text` snapshots for `dirty = !currentDoc.eq(savedDoc)`, serialize BOM/EOL only on save/copy/preview, and transfer logical doc + selection + `historyField` across `Split <-> Unified` switches.
- **DEC.06 (Sticky offset CM6 `gutter()` + accessible current-line details route for `RM62` Git blame):** Preserve native row alignment and horizontal scroll-away via negative inline-start offset on `.cm-gutters` while adding an accessible route outside CM6's `aria-hidden` gutter wrapper; pause blame while dirty and refresh on Save/Discard/undo-to-clean.
- **DEC.07 (Narrowed `vendor-editor` Vite chunking and deferred CM6 merge/language chunks):** Scope `vendor-editor` to startup CM6 core only so `@codemirror/merge` and `@codemirror/language-data` dynamic chunks stay strictly off the static startup graph.

## Architecture Risks

- **RSK.01 (Large/pathological diff latency in `@codemirror/merge`):**
  - *Impact:* MEDIUM — Client-side diffing on a 1 MiB heavily-rewritten file can pause the main thread if unbounded.
  - *Mitigation:* Configure bounded `diffConfig` (`scanLimit`, `timeout`), keep the 1 MiB per-side cap, and verify large diffs in Chromium during `RM64`.
- **RSK.02 (Sticky offset CM6 gutter scroll margins & virtualized popover anchor loss):**
  - *Impact:* MEDIUM — Negative inline-start offset on `.cm-gutters` must cooperate with CM6's horizontal `scrollIntoView` margins, and scrolling a virtualized row out of view unmounts its gutter button.
  - *Mitigation:* Verify horizontal reveal margins in Chromium at both desktop and narrow (`<= 640px`) widths; provide an accessible non-gutter details trigger and safe focus fallback when a marker unmounts.
- **RSK.03 (Mixed line endings in rare legacy files):**
  - *Impact:* LOW — Editing and saving a mixed-EOL file normalizes separators to its dominant EOL.
  - *Mitigation:* Separate logical LF `Text` from disk encoding so untouched views and undo-to-clean never mutate or stay dirty; show an explicit non-blocking notice before saving a mixed-EOL file.
- **RSK.04 (Residual external write race between final hash check and rename):**
  - *Impact:* LOW — Standard portable `os.Rename` cannot perform OS-wide CAS against non-cooperating external processes.
  - *Mitigation:* Prepare the temp file first, serialize Subfleet's final hash re-check and rename across routes, and document the residual external interval explicitly rather than introducing advisory locks external tools ignore.

## Trade-off/technical debt

- **Pros:** Single code engine across `DraftEditor`, `FileViewer`, and `DiffView`; zero rework across `RM64`, `RM53`, and `RM65`; native virtualization replacing 2,000-line paging; composable extension architecture for future AI completion; direct bounded diff transport.
- **Cons / Accepted limitations:**
  - Mixed line endings in an edited file normalize to the dominant separator on save (clean reading and undo-to-clean leave disk untouched).
  - Active Git blame pauses while a buffer is dirty and refreshes on Save/Discard/undo-to-clean rather than blaming every keystroke.
  - `GET .../diff` transfers bounded full sides (up to 1 MiB/side) upfront on open instead of small patches alone.
  - Tabs open across a daemon upgrade hold prior wire shapes until reloaded (co-deployed single-owner local daemon).

## Assumptions

- **ASM.01:** Adding `@codemirror/merge` (`^6.13.0`) and `@codemirror/language-data` (`^6.5.2`)—plus promoting already-locked `@codemirror/language` (`^6.13.1`) and `@lezer/highlight` (`^1.2.1`) to direct dependencies—is confirmed before Stage 1 (`RM64`) implementation begins.
- **ASM.02:** Cold-load startup transfer (`<= 140 KiB` entry, `<= 550 KiB` total Brotli) and per-language dynamic splitting under Vite 8 / Rolldown will be verified empirically via `task build-web` during Stage 1.

## Open Questions

### QST.01: Approve new `@codemirror/*` npm packages for Stage 1 (`RM64`)
- **Purpose:** Confirm adding `@codemirror/merge` (`^6.13.0`) and `@codemirror/language-data` (`^6.5.2`) and promoting `@codemirror/language` (`^6.13.1`) and `@lezer/highlight` (`^1.2.1`) to direct dependencies in `web/package.json` (and removing `@pierre/diffs` and `highlight.js` upon Stage 1 completion).
- **Impact:** HIGH — Dependency manifest modifications require explicit confirmation before Stage 1 (`RM64`) code changes can begin.
- **What answer should look like:** Confirmation to proceed with these packages on branch `feat/code-workbench` (or selection of an alternative option).
- **What has been done:** Audited `web/package.json`, `web/package-lock.json`, installed `@pierre/diffs@1.7.3` (including Chromium probes), Vite chunking/budgets, and npm metadata for `@codemirror/merge` and `@codemirror/language-data`.
- **How/when resolved:** Resolved immediately upon dependency confirmation, after which Stage 1 (`RM64`) implementation proceeds in `/tmp/subfleet-code-workbench`.

## Standards Deviations

- **Dirty-state compact `Save` in `FileViewerHeader` / `DiffView`:** [`ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) reserves framed/filled primary buttons for Zone B critical-path commitments while keeping Zone A headers quiet chrome. Showing a compact accent `Save` action *strictly while a buffer is dirty* (and compacting it to a `26×26px` icon-only accent button on narrow panes, matching `Composer`'s compact primary submit) makes unsaved file persistence unmistakable without adding any clutter to clean headers.

## References

- [RM64 Proposal](proposal.md), [Problem Statement](problem.md), [Terms](terms.md), [PRD](prd.md), [Technical Solution](solution.md)
- [RM53 Unified In-View Find Architecture](../web-workbench-unified-find/architecture.md)
- [RM65 Code Navigation Architecture](../web-workbench-code-navigation/architecture.md)
- [RM62 Git Blame PRD](../web-workbench-git-blame/prd.md)
- [RM60 Live Workspace Monitoring Architecture](../web-workbench-live-workspace-monitoring/architecture.md)
- [RM58 Unified Center Review Architecture](../web-workbench-unified-center-review/architecture.md)
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md)
