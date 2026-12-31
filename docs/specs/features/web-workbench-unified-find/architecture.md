# Architecture: Unified In-View Find Across Web Workbench (`RM53`)

## Architectural Goals and Constraints

- Deliver one shared in-view text search subsystem across every searchable Web Workbench surface—`FileViewer` (center inspection stage and standalone `/files/:token`), `DiffView` (center inspection stage and standalone diff tab), managed chats, and delegated subagent sessions ([problem.md](problem.md), [prd.md](prd.md), [scenarios.md](scenarios.md)).
- Build directly on the unified **`CodeMirror 6`** code surface established by `RM64` ([`web-workbench-file-editing/architecture.md`](../web-workbench-file-editing/architecture.md)) so `FileViewer` source mode and `DiffView` (`Split` and `Unified`) share **one** `codeFind.ts` adapter instead of maintaining separate paginated-table and Shadow-DOM search engines.
- Enforce **single-source ownership** for:
  - floating `FindBar` UI, accessibility contract, and quiet-chrome `FindTriggerButton` (`FRQ.01`, `NRQ.01`, `NRQ.03`);
  - tree-scoped `Cmd+F` / `Ctrl+F` routing (including when a `CodeMirror 6` editor has focus), repeat-shortcut refocus, single-dismissal `Escape` isolation coordinated with the shell/standalone owners, and foreground highlight ownership (`FRQ.02`);
  - two-tier match highlighting and two-axis viewport reveal (`FRQ.05`).
- **Constraints:**
  - Frontend-only change: zero backend API, schema, or storage modifications.
  - Zero new third-party dependencies (reuses `RM64`'s `CodeMirror 6` APIs plus standard browser `CSS.highlights` / `Range` / `TreeWalker` for Markdown Preview, plain metadata patches, and Conversations).
  - Cold-load startup transfer budget (`NRQ.02`, `web/build/startupPolicy.ts`): `.sf-findbar` styles, `FindBar.tsx`, `codeFind.ts`, and `domFind.ts` stay strictly off the static startup bundle and load only when a surface opens find.

## Key definitions and abbreviations

See [terms.md](terms.md), [`docs/terms.md`](../../../terms.md), and [`web-workbench-file-editing/terms.md`](../web-workbench-file-editing/terms.md).

- **Foreground find owner**: The single uncovered active reading/editing surface currently authorized to handle `Cmd+F` / `Ctrl+F`, handle `Escape` when open, and own active highlight painting.
- **Result unit**: One matching durable entry in conversation history (`N / M` entries), or one literal text occurrence in a file or displayed diff (`N / M` occurrences).
- **Two-tier highlighting**: Separating non-active visible matches (`--sf-find-match-bg`) from the single active match (`--sf-find-active-bg` / `--sf-find-active-fg`), painted via a `CodeMirror 6` `ViewPlugin` on code surfaces and via owner-scoped `CSS.highlights` on Markdown Preview, plain patches, and Conversations.

## System Context

- **Upstream dependency:** `RM64` ([`web-workbench-file-editing/architecture.md`](../web-workbench-file-editing/architecture.md)) supplies `CodeSourceSurface`, `CodeDiffSurface`, composable CM6 extension support, and renderer-owned reveal/chunk APIs.
- **Participating surfaces (`web/src/`):**
  - **Application shell (`App`, `MonitorShell`, `CenterInspectionStage`, `FileViewerPage`, `DiffViewerPage`):** Owns top-level composition, modal/overlay coverage (`boardOpen`, narrow sidebars, `GlobalSearchOverlay`, `ProjectDialogs`, dirty-leave prompts, standalone Changes overlay), and explicit `Escape` dispatch ordering.
  - **Conversation surface (`useWorkbenchMemory`, `ConversationFindBar`, `TaskHeader`, `SessionHeader`, `FloatingScrollNav`):** Owns server-backed durable history search (`GET /api/v1/web/memory/find`), per-conversation find lifetime, and mounted-row highlighting via `domFind.ts`.
  - **File Viewer surface (`FileViewer`, `FileViewerHeader`, `CodeSourceSurface`, `MarkdownPreview`):** Routes source search (`text`, Markdown `Raw`, HTML `Raw` — clean or dirty) through `codeFind.ts`, and routes Markdown `Preview` through `domFind.ts`.
  - **Diff Viewer surface (`DiffView`, `CodeDiffSurface`, `DiffViewerPage`):** Routes all textual diff sections (`Staged`, `Unstaged`/`Untracked`, `Committed`, `Commit` in `Split` or `Unified` layout — clean or dirty) through `codeFind.ts`, and plain-text `<pre>` metadata patches through `domFind.ts`.

## Solution Overview

Introduce a compact, layered **`find` subsystem** (`web/src/components/find/`) split across the cold-load boundary:

1. **Tree-Scoped Shortcut, Escape & Foreground Paint Arbitrator (`FindShortcutProvider` + `useFindSurface`, eager, CSS-free):**
   - Mounted once at `App.tsx` around `<BrowserRouter>` so `MonitorShell`, `CenterInspectionStage`, `FileViewerPage`, and `DiffViewerPage` share one arbitrator per React tree.
   - Tracks mutually exclusive active foreground surfaces: any visible Board, floating sidebar, or standalone Changes drawer deactivates underlying surfaces (`active: false`) so pressing `Escape` while an overlay covers an open `FindBar` dismisses the visible overlay first, never the hidden find bar.
   - Yields to any visible unrelated `[aria-modal="true"]` modal above the active surface and yields `Escape` to visible popups/menus (`hasVisibleOverlayPopup()` covering `BlamePopover`, context menus, dropdowns, and popconfirms).
   - Captures `Cmd/Ctrl+F` even when keyboard focus is inside a `CodeMirror 6` editor, opening or refocusing-and-selecting the active find bar (or stopping without falling through when the foreground surface is non-searchable).
   - Dispatches `Escape` explicitly through the shell/standalone owner chain (rather than relying on listener mount order): `Popup/Menu/BlamePopover -> Active Foreground FindBar -> Board / Floating Sidebar -> Center Focus -> Inspection Back`.
2. **Eager Trigger & On-Demand Lazy Find Bar (`FindTriggerButton`, `FindBarBoundary`, `FindBar.tsx` + `FindBar.css`):**
   - `FindTriggerButton` renders the unified `26×26px` ghost icon (`FindInViewIcon`) with consistent `aria-pressed` state across `TaskHeader`, `SessionHeader`, `FileViewerHeader`, and `DiffView` (within `ViewHeader` Priority+ budgeting).
   - `FindBarBoundary` mounts each lazy surface bar (`ConversationFindBar`, `FileFindBar`, `DiffFindBar`) inside its own `ChunkErrorBoundary` strictly when `open === true`.
3. **Two Clean, Non-Overlapping Match Engines (lazy, loaded strictly on first `open === true`):**
   - **`codeFind.ts` (Unified `CodeMirror 6` Find Adapter — shared by `FileViewer` source and `DiffView`):**
     - Scans `EditorState.doc` via a shared escaped-literal `RegExp` (`compileLiteralPattern`) with zero DOM walking and zero 2,000-line pagination math.
     - Uses a **`ViewPlugin`** (updating on `docChanged || viewportChanged || findStateChanged`) rather than a transaction-only `StateField` so visible-range `Decoration.mark` ranges repaint reliably as the user scrolls virtualized documents or toggles `Word wrap` (separating layout repaints from full match rescanning!).
     - Delegates revealing a match—including `MergeView` sibling scroll alignment, revealing collapsed unchanged context (expanding unchanged context when exact fold starts are unavailable rather than touching private fold internals), and revealing matches inside deleted chunks (including large elided deleted blocks in `Unified` mode)—to the renderer-owned reveal API on `CodeSourceSurface` / `CodeDiffSurface`.
     - Re-paints mounted `.cm-deletedChunk` widget ranges after reveal/scroll recycling via owner-scoped `CSS.highlights`.
   - **`domFind.ts` (DOM Highlight & Reveal Engine — shared by Markdown Preview, plain `<pre>` metadata patches, and Conversations):**
     - Query-independent `ProjectedBlock` / `TextRun` mapping, owner-scoped iterative `CSS.highlights` (`sf-find-match` / `sf-find-active`), viewport-bounded `Range` materialization, and inner-to-outer two-axis `revealRangeInScrollports`.

## Components

- **`FindShortcutContext.tsx` (new, eager):** Arbitrates `Cmd/Ctrl+F`, foreground `Escape`, and highlight ownership across all Workbench surfaces.
- **`FindTrigger.tsx` (new, eager):** Renders `FindTriggerButton`, `FindBarBoundary`, and `useFindFocus`.
- **`FindBar.tsx` + `FindBar.css` (new, lazy):** Canonical floating `role="search"` bar UI, match counter/guidance, delayed spinner, and inline error alert.
- **`codeFind.ts` (new, lazy):** Shared CM6 `ViewPlugin` visible-range decorator + document/diff scanner consuming `CodeSourceSurface` / `CodeDiffSurface` reveal/side APIs.
- **`domFind.ts` (new, lazy):** Shared `CSS.highlights` + `ProjectedBlock` + two-axis reveal utilities powering Markdown Preview, plain `<pre>` patches, and Conversations.
- **`FileFindBar.tsx`, `DiffFindBar.tsx`, `ConversationFindBar.tsx` (lazy, mounted only when `open === true`):** Thin surface adapters.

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
    App["`**App Composition**
    Mounts FindShortcutProvider
    across Workbench & Standalone Routes`"]

    subgraph eager["Eager Startup Layer (Zero Find CSS)"]
        direction LR
        Shortcut["`**FindShortcutProvider**
        Cmd+F, Foreground Escape,
        Paint Ownership`"]
        Trigger["`**FindTriggerButton**
        26x26 Quiet Chrome +
        FindBarBoundary`"]
    end

    subgraph lazyfind["On-Demand Find Chunk (Loaded on First Find)"]
        direction LR
        FindBar["`**FindBar + CSS**
        Canonical Floating Bar UI`"]
        CodeFind["`**codeFind**
        CM6 ViewPlugin Marks,
        Renderer Reveal, Live Edit Sync`"]
        DomFind["`**domFind**
        Bounded CSS.highlights,
        TextRun Projection & 2D Reveal`"]
    end

    subgraph surfaces["Reading & Editing Surfaces"]
        direction LR
        Code["`**FileViewer Source & DiffView**
        RM64 Unified CM6 Surfaces`"]
        MD["`**Markdown Preview & Plain Patches**
        Light DOM Blocks`"]
        Conv["`**Conversations & Subagents**
        Server-Backed History`"]
    end

    App --> Shortcut
    Shortcut --> Trigger
    Trigger -->|lazy when open| FindBar

    Code --> CodeFind
    MD --> DomFind
    Conv --> DomFind
    CodeFind --> FindBar
    DomFind --> FindBar
```

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *`ViewPlugin` visible-range painting + renderer-owned reveal contract (instead of transaction-only `StateField` + reaching into private `@codemirror/merge` fold internals):* Directly prevents scroll-induced highlight loss, Split sibling desync, and brittle private-DOM coupling.
  - *Separating match invalidation from layout repaint:* Ensures `Word wrap` repaints visible decorations and reveal geometry without re-scanning full documents or shifting the active match.
  - *Retired pre-`RM64` complexity:* Eliminates `CodeViewer` 2,000-line slice math, `@pierre/diffs` `onPostRender` / `unsafeCSS` Shadow DOM traversal, and retired `FileViewerDrawer` Portal Escape workarounds.
- **Overall assessment:** Reusing `RM64`'s unified CM6 engine cuts find-adapter complexity roughly in half while delivering live-edit search and collapsed-diff reveal cleanly (`DEC.01`–`DEC.06`).
- **Specification boundary:** Concrete file inventories, TypeScript contracts, and verification matrices live in [solution.md](solution.md).

## Folder structure

See [solution.md](solution.md) for the authoritative file layout. Top-level boundary: `web/src/components/find/` plus thin lazy adapters inside `fileviewer/`, `changes/`, and `memory/`.

## Data Models

Authoritative TypeScript structures live in [solution.md](solution.md):
- **Find surface registration (`FindShortcutContext.tsx`):** Ephemeral foreground ownership registration.
- **Code match coordinates (`codeFind.ts`):** Compact visual-order coordinates across `FileViewer` and `DiffView` sections (avoiding heavy per-occurrence allocations on dense 1-character queries).
- **Projected DOM blocks (`domFind.ts`):** Query-independent `ProjectedBlock` / `TextRun` mapping for Markdown Preview, plain `<pre>` metadata patches, and Conversations.
- **Conversation find state (`useWorkbenchMemory.ts`):** Unified per-conversation lifetime (`task:<id>` / `session:<id>`).

## Programming Interfaces

- **`FindShortcutProvider` / `useFindSurface` (`FindShortcutContext.tsx`):** Provided by `App.tsx`; consumed by `useWorkbenchMemory`, `FileViewer`, and `DiffView`.
- **`FindTriggerButton` / `FindBarBoundary` / `useFindFocus` (`FindTrigger.tsx`):** Consumed by `MonitorShell`, `FileViewerHeader`, `FileViewer`, and `DiffView`.
- **`FindBar` (`FindBar.tsx`):** Consumed by `ConversationFindBar`, `FileFindBar`, and `DiffFindBar`.
- **`codeFind.ts` & `domFind.ts`:** Consumed strictly inside lazy `*FindBar.tsx` adapters; `codeFind.ts` consumes the renderer-owned side/chunk/reveal handle from `RM64`'s `CodeSourceSurface` / `CodeDiffSurface`.

## Contracts

- **Shared Theme Tokens (`web/src/styles.css`):** `--sf-find-match-bg`, `--sf-find-active-bg`, `--sf-find-active-fg` shared across CM6 `.sf-cm-find-*` decorations and `::highlight(sf-find-*)` DOM highlights.
- **Foreground `Escape` Policy:** Dispatched explicitly via shell/standalone owners so open popups (`BlamePopover`, context menus) dismiss first, active foreground `FindBar` second, visible covering overlays (Board/sidebar/Changes drawer) before any inactive covered `FindBar`, then center focus, then inspection `Back`.
- **Startup Bundle Contract (`web/build/startupPolicy.ts`):** `.sf-findbar`, `FindBar.tsx`, `codeFind.ts`, `domFind.ts`, `FileFindBar.tsx`, and `DiffFindBar.tsx` remain strictly deferred.

## Key Behavior

- **Live-edit sync vs. layout repaint:** `codeFind.ts` rescans on query change, `docChanged`, or diff chunk/section change; `Word wrap` repaints visible decorations and reveal geometry without rescanning or resetting the active index.
- **Collapsed & deleted diff reveal:** Stepping onto a match inside collapsed unchanged context or an elided large deleted block delegates to `CodeDiffSurface.revealMatch` (expanding context via supported CM6/MergeView APIs rather than private DOM clicks, syncing both Split panes, and repainting visible `.cm-deletedChunk` highlights after reveal).
- **Conversation persistence:** Opening/closing `CenterInspectionStage` pauses background conversation highlight painting and restores it without re-jumping on return.

## Configuration

No new operator configuration parameters are required.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- `codeFind.ts` uses compact match offsets and a viewport-driven `ViewPlugin` creating `Decoration.mark` ranges strictly inside `view.visibleRanges` plus the active match, keeping 1-character queries on 2 MiB files responsive.
- `domFind.ts` keeps viewport-bounded `Range` materialization and iterative `Highlight.add`.
- Eager startup footprint is minimal and CSS-free (verified empirically against the `140 KiB` / `550 KiB` Brotli limits via `task build-web`).

### Security

No new trust boundaries, API endpoints, or persistent writes. `HtmlPreviewFrame` remains sandboxed (`sandbox="allow-scripts"`).

### Reliability and Observability

- Owner-scoped highlight cleanup prevents ghost highlights across surface transitions and unmounts.
- `FindBarBoundary` isolates chunk load errors inside a local `ChunkErrorBoundary` without disturbing open editors or unsaved drafts.

## Evolution, Compatibility, and Transition

- Depends on `RM64` ([`web-workbench-file-editing/architecture.md`](../web-workbench-file-editing/architecture.md)) landing `CodeSourceSurface`, `CodeDiffSurface`, and renderer-owned reveal APIs.
- Retires `web/src/components/memory/conversation-find.css` and renames `FindInConversationIcon` to `FindInViewIcon`.

## Architectural Decisions

- **DEC.01 (Tree-scoped React Context for `Cmd/Ctrl+F`, foreground `Escape`, and highlight ownership):** Mount `FindShortcutProvider` in `App.tsx`, integrating with `MonitorShell`, `CenterInspectionStage`, `FileViewerPage`, and `DiffViewerPage` so `Cmd/Ctrl+F` works even when a `CodeMirror 6` editor has focus and covered find bars never steal `Escape` from visible overlays.
- **DEC.02 (Explicit shell/standalone `Escape` dispatch over `CenterInspectionStage` and `BlamePopover`):** Coordinate popup/menu precedence (`hasVisibleOverlayPopup()`), active foreground `FindBar`, overlays, center focus, and inspection `Back` explicitly rather than relying on window listener mount order.
- **DEC.03 (On-demand `FindBarBoundary` mounted strictly on `open === true`):** Keeps `FindBar`, `FindBar.css`, `codeFind.ts`, and `domFind.ts` off both cold startup and non-searching viewer loads.
- **DEC.04 (Unified `codeFind.ts` CM6 `ViewPlugin` + renderer-owned reveal API for `FileViewer` source and `DiffView`):** Replaces pre-`RM64` paginated-table and `@pierre/diffs` Shadow-DOM adapters with one CM6 `ViewPlugin` that repaints cleanly on viewport scroll, separates wrap repaints from rescans, and delegates collapsed/deleted/Split reveal to `CodeSourceSurface` / `CodeDiffSurface`.
- **DEC.05 (Owner-scoped `domFind.ts` for Markdown Preview, plain `<pre>` metadata patches, and Conversations):** Preserves query-independent `ProjectedBlock` / `TextRun` projection, viewport-bounded `Range` materialization, and iterative `CSS.highlights`.
- **DEC.06 (Unified conversation find lifetime keyed by conversation identity):** Preserves conversation `open`, `query`, `selected`, and `request` coherently across `CenterInspectionStage` open/close and resets atomically on conversation change or global search jump.

## Architecture Risks

- **RSK.01 (Large elided deleted chunks in `unifiedMergeView`):**
  - *Impact:* LOW — `@codemirror/merge` can elide the middle of very large (> 2,000-line) partial deleted blocks inside a single deleted widget.
  - *Mitigation:* Delegate reveal to `CodeDiffSurface.revealMatch` (using supported expansion/original-side reveal or switching/revealing read-only original text cleanly without synthetic clicks on private widget DOM), verified in Chromium.
- **RSK.02 (Cold startup entry headroom near 140 KiB Brotli):**
  - *Impact:* MEDIUM — Careless eager imports in `FindShortcutContext` or `FindTrigger` could erode startup headroom.
  - *Mitigation:* Keep eager files minimal and CSS-free, verified via `task build-web`.

## Trade-off/technical debt

- **Accepted limitations:** Markdown rendered diagram SVGs/PNGs are not text-searched (fallback source blocks remain searchable); HTML `Preview` stays sandboxed (operators switch to `Raw`); case/whole-word/regex/replace controls stay out of `RM53` scope to keep the floating bar compact.

## Assumptions

- **ASM.01:** `RM64` lands first, providing `CodeSourceSurface`, `CodeDiffSurface`, and renderer-owned side/chunk/reveal APIs.
- **ASM.02:** Target browsers support CSS Custom Highlight API (already used by `ConversationFindBar`) for Markdown Preview, plain patches, Conversations, and deleted-chunk widgets.

## Open Questions

No open architectural questions remain.

## Standards Deviations

None.

## References

- [Problem Statement](problem.md)
- [Terms and Definitions](terms.md)
- [Product Requirements Document](prd.md)
- [Critical Scenarios](scenarios.md)
- [Technical Solution](solution.md)
- [RM64 Unified Code Contour Architecture](../web-workbench-file-editing/architecture.md)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [Session Memory and Search PRD](../session-memory-and-search/prd.md)
