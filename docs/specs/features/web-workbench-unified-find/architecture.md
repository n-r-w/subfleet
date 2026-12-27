# Architecture: Unified In-View Find Across Web Workbench

## Architectural Goals and Constraints

- Eliminate fragmented and missing in-view text search across Web Workbench reading surfaces ([problem.md](problem.md), [prd.md](prd.md), [scenarios.md](scenarios.md), [mockup.html](mockup.html)) through one shared frontend subsystem.
- Enforce **single-source ownership** for:
  - floating find bar UI, accessibility contract, and quiet-chrome header button presentation (`FRQ.01`, `NRQ.01`, `NRQ.03`);
  - layered keyboard shortcut arbitration (`Cmd+F` / `Ctrl+F` routing, repeat-shortcut refocus, `Escape` isolation, and foreground highlight ownership) across overlays, modals, inspection drawer, standalone tab, and conversations (`FRQ.02`);
  - non-destructive two-tier text highlighting and two-axis viewport reveal mechanics (`FRQ.05`).
- Keep **surface-specific search and projection logic isolated** inside thin surface adapters:
  - conversations: server-backed paginated durable history (`FRQ.06`);
  - source files: full-text line matching bound to `fileviewer`'s single normalization and page-slice owner (`FRQ.03`);
  - Markdown preview: visible-text projection over rendered blocks and embeds (`FRQ.03`);
  - Git diffs: ordered multi-section (`Staged` + `Unstaged` / `Untracked`, hunk + plain-text) search driven by renderer lifecycle callbacks (`FRQ.04`).
- **Constraints:**
  - Frontend-only change: zero backend API, schema, or storage modifications.
  - Zero new third-party dependencies: reuse existing browser standards (CSS Custom Highlight API, `Range`, `TreeWalker`, `MutationObserver`) and existing Workbench libraries (`React`, `Ant Design`, `@pierre/diffs`).
  - Cold-load startup transfer budget and on-demand loading (`NRQ.02`, `web/build/startupPolicy.ts`): `.sf-findbar` styles and the shared find bar/DOM-matching chunks stay out of the cold startup entry AND load only when a surface actually opens find, without delaying viewer data fetches or coupling viewer stability to find-chunk loading.
  - No global mutable singletons or hidden registries: compose shortcut and foreground ownership through React tree composition so runtime roots and parallel test trees stay cleanly scoped.

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

- **Reading identity**: The logical document or conversation being inspected (managed task or delegated session, inspected file path/mode, or reviewed checkout/file). Grant renewals, syntax passes, or transient drawer overlays do not change reading identity.
- **Eligibility vs. coverage**: Whether a surface can start find (`searchable`) is distinct from whether it blocks lower surfaces from receiving find/Escape commands (`covered` / active higher layer).
- **Foreground find owner**: The single resolved reading surface currently authorized to receive `Cmd+F` / `Ctrl+F`, handle `Escape` when open, and write into the document's shared `CSS.highlights` keys.
- **Result unit**: One matching durable entry in conversation history (`N / M` entries), or one literal text occurrence in a file or displayed diff patch (`N / M` occurrences). A painted DOM `Range` represents visible text and is kept distinct from result counting.
- **Two-tier highlighting**: Separating non-active visible matches (`sf-find-match`, subtle tint) from the single active match (`sf-find-active`, high-contrast emphasis) using non-mutating browser `Highlight` ranges.

## System Context

- **Scope boundary:** Web Workbench frontend (`web/src/`). No backend daemon, SQLite, or MCP components are modified.
- **Participating surfaces:**
  - **Application shell (`App`, `MonitorShell`, `FileViewerDrawer`)**: Owns top-level composition, non-modal overlay coverage (`boardOpen`, narrow sidebar `overlay`, `projectDialog`, pending `searchOpen`), inspection drawer lifecycle (`Escape` handling), and conversation stream hosting.
  - **Conversation surface (`useWorkbenchMemory`, `ConversationFindBar`, `TaskHeader`, `SessionHeader`, `FloatingScrollNav`)**: Owns server-backed durable history search (`GET /api/v1/web/memory/find`), conversation find lifetime, and stream landing/reveal.
  - **File Viewer surface (`FileViewer`, `FileViewerHeader`, `FileViewerBody`, `CodeViewer`, `highlight.ts`, `FileViewerPage`)**: Owns inspected file content (`text`, `markdown`, `html`, non-textual kinds), 2,000-line locator-centered source pagination, explicit line selection (`L<n>`), and `Preview | Raw` mode switching across drawer and standalone routes.
  - **Diff Viewer surface (`DiffView`, `Changes`, `@pierre/diffs` `PatchDiff`)**: Owns staged/unstaged/untracked Git diffs inside the inspection drawer, rendering both Shadow-DOM `PatchDiff` hunks and plain `<pre>` non-hunk patches.
- **External boundaries unchanged:** Operator HTTP endpoints remain untouched.

## Solution Overview

Introduce a compact, layered **`find` subsystem** (`web/src/components/find/`) with clear separation between eager arbitration/triggers, lazy presentation/highlighting, and surface-owned adapters:

1. **Tree-Scoped Shortcut, Escape & Foreground Paint Arbitrator (`FindShortcutProvider` + `useFindSurface`)** (eager, CSS-free):
   - Mounted once at application composition root (`App.tsx`) so both `MonitorShell` and standalone `FileViewerPage` share one arbitrator per React tree.
   - Relies on existing mutually exclusive active-surface ownership rather than a separate barrier role or mount-order tie-breaking: `MonitorShell` already deactivates the base conversation (`active: false`) whenever `streamCovered` (open `FileViewerDrawer`, `boardOpen`, narrow sidebar `overlay`), `projectDialog`, or pending `searchOpen` is true, and standalone `FileViewerPage` mounts exclusively. The single active registered surface (if any) yields to any unrelated visible `[aria-modal="true"]` modal positioned above it (such as `GlobalSearchOverlay`, `ProjectDialogs`, `LifecycleModal`, `Copy manually`, or an expanded Markdown diagram modal).
   - Resolves **one** foreground surface for all three concerns:
     - `Cmd+F` / `Ctrl+F`: opens or refocuses-and-selects the winning surface if `searchable: true`; stops without falling through to lower layers if `searchable: false`.
     - `Escape`: gives one physical `Escape` press a single dismissal owner. When the winning foreground surface has `open: true` (and no nested menu/popconfirm/modal already consumed `Escape`), the arbitrator calls `event.preventDefault()`, closes only that find bar, and restores focus safely. `FileViewerDrawer`'s `onClose(event)` ignores any `Escape` event with `event.defaultPrevented`, eliminating React/Portal double-dismissal races while keeping mask clicks, `×` clicks, and second-`Escape` drawer dismissal intact. `MonitorShell`'s `handleEscape` already respects `event.defaultPrevented`, preventing accidental subagent `Back` navigation.
     - Foreground highlight ownership: exposes `isForegroundOwner` so only one mounted surface paints or clears the document's `sf-find-match` / `sf-find-active` `CSS.highlights` entries at a time.
2. **Eager Trigger & On-Demand Lazy Find Bar (`FindTriggerButton`, `FindBarBoundary`, `FindBar.tsx` + `FindBar.css`)**:
   - `FindTriggerButton` (eager, CSS-free beyond shared `ViewHeader.css` pressed styling) renders the unified `26×26px` ghost icon (`FindInViewIcon`) with consistent `aria-pressed` state across `TaskHeader`, `SessionHeader`, `FileViewerHeader`, and `DiffView`.
   - `FindBarBoundary` mounts each lazy surface find bar (`ConversationFindBar`, `FileFindBar`, `DiffFindBar`) inside its own `ChunkErrorBoundary` **only when `open === true`**, so neither cold startup nor opening a file/diff without searching downloads find bar JS/CSS or `domFind`, and a find-chunk failure never breaks an open file or diff viewer.
   - `FindBar` owns the canonical `role="search"` layout, live `role="status"` counter/hint, delayed spinner slot, inline `role="alert"` error, `Enter`/`Shift+Enter` stepping (supporting adapter callbacks such as conversation debounce flush), and guarded focus-on-open (never stealing focus if another layer covered the surface while the chunk loaded).
3. **Shared Bounded Highlighting & Two-Axis Viewport Reveal (`domFind.ts`)** (lazy, loaded with find):
   - **Cross-node range mapping** within caller-provided block/line elements (supporting both light DOM and open Shadow roots) without mutating syntax highlighting, links, or selection.
   - **Owner-scoped two-tier `CSS.highlights` manager** (`sf-find-match` and `sf-find-active`): always registers ranges via iterative `highlight.add(range)` (never variadic `new Highlight(...ranges)` which throws `RangeError` at scale), excludes the active range from `sf-find-match` to prevent alpha stacking, and tags ownership so a covered surface's cleanup or stream update can never erase the active foreground surface's paint.
   - **Viewport-bounded paint materialization**: separates complete full-document counting/stepping from DOM `Range` creation. On dense pages (e.g., 1-character queries across 2,000 long lines), only visible viewport rows/blocks (plus a small scroll overscan) and the active match materialize `Range` objects; stepping within the same viewport swaps only the single active range without rebuilding surrounding ranges.
   - **Two-axis, multi-scrollport reveal (`revealRangeInScrollports`)**: adjusts both vertical and horizontal scroll offsets across an adapter-supplied inner-to-outer scrollport chain (for example, Markdown `<pre>`/`<table>` horizontal scrollport before `.sf-viewer-body`; `.sf-viewer-body` accounting for both top clearance below `.sf-findbar`/sticky pager and left clearance past the sticky `.sf-source th` line-number gutter), remeasuring after inner scrolls.
4. **Surface Adapters**:
   - **Conversation adapter (`useWorkbenchMemory` + `ConversationFindBar`)**: Unifies conversation find open state, query, selected index, and accepted landing into one coherent lifetime keyed to conversation identity (`taskId` / `sessionId`) rather than `location.key`, preventing the pre-existing split-brain bug where returning from a linked file/diff showed an empty query alongside an active old landing (`FND.02`). Preserves server-backed `/memory/find` entry search (`min 3`, 180 ms debounce, 200-entry pages, newest-first initial selection, Enter flush, delayed spinner, bounded payload reveal).
   - **File Viewer adapter (`FileViewer` + `CodeViewer` + `MarkdownPreview` + `FileViewerHeader`)**:
     - *Source mode* (`text`, Markdown `Raw`, HTML `Raw`): Reuses `fileviewer/highlight.ts`'s single `normalizeSource` rule to build a compact ordered full-file match list `(line, startCol, endCol)` independent of `CodeViewer`'s page geometry. Passes matches and a versioned navigation intent (`{ line, startCol, endCol, nonce }`) to `CodeViewer`; `CodeViewer` owns both forward and inverse locator-centered slice geometry (`origin` + signed `page`), auto-switching pages strictly on fresh `nonce` changes without disturbing `selectedRange` (`L<n>`), manual `Previous`/`Next` paging, or line-chip jumps.
     - *Markdown Preview mode*: Projects readable visible text per block (preserving literal whitespace inside `<pre>`, collapsing prose soft-breaks to single spaces with exact node/offset back-mapping, scanning visual `.katex-html` instead of duplicate `.katex-mathml` accessibility text, and skipping diagram action chrome), re-scanning when embeds finish rendering while retaining the active match index.
     - *Header & mode transitions*: Allows `.sf-viewer-name` to truncate cleanly on narrow viewports so adding the Find button never pushes `L<n>` chips into `Preview | Raw`; keeps Find disabled with tooltip on HTML `Preview` (closing without stealing focus if switching from `Raw` to `Preview`); resets find state on reading-identity change (new file/path), while grant renewal alone does not wipe an active search.
   - **Diff Viewer adapter (`DiffView.tsx` + `Changes.tsx`)**:
     - Extracts `DiffView` + `Patch` into `web/src/components/changes/DiffView.tsx` for file-size cohesion (`Changes.tsx` > 500 lines), keeping shared checkout/label helpers owned by `Changes.tsx` without delaying `fetchDiff` behind an unnecessary outer lazy boundary, because `FindBarBoundary` + lazy `DiffFindBar` already keep `.sf-findbar` and find logic deferred until first find!
     - Passes a tiny `options.unsafeCSS` rule to `<PatchDiff>` styling `::highlight(sf-find-match)` and `::highlight(sf-find-active)` via inherited `--sf-find-*` CSS custom properties, and subscribes to `<PatchDiff>`'s `options.onPostRender` callback to track per-section readiness (`index` and `worktree`, both `<PatchDiff>` Shadow DOM `[data-line][data-line-type]` rows and plain `<pre class="sf-plain-text">` sections) in explicit top-to-bottom order. Holds premature `0 / 0` / initial reveal while a textual hunk section is still hydrating, avoids re-scrolling on theme-only re-renders, resets on file step (`‹` / `›`), and recomputes on diff refresh (`↻`).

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
    around Workbench and standalone routes`"]

    subgraph eager["Eager Startup Layer (Zero Find Bar CSS)"]
        direction LR
        Shortcut["`**FindShortcutProvider**
        Arbitrates Cmd+F, Escape,
        and foreground paint ownership`"]
        Drawer["`**FileViewerDrawer**
        defaultPrevented Escape guard
        for single-layer dismissal`"]
        Trigger["`**FindTriggerButton**
        Unified 26x26 ghost icon
        and FindBarBoundary`"]
    end

    subgraph lazyfind["On-Demand Find Chunk (Loaded on First Find)"]
        direction LR
        FindBar["`**FindBar + CSS**
        Canonical floating bar UI,
        status, steppers, and alerts`"]
        DomFind["`**domFind**
        Bounded cross-node Ranges,
        owner-scoped CSS.highlights, 2D reveal`"]
    end

    subgraph surfaces["Reading Surface Adapters"]
        direction LR
        Conv["`**Conversation Adapter**
        useWorkbenchMemory lifetime +
        lazy ConversationFindBar`"]
        File["`**FileViewer Adapter**
        Lazy FileViewer, CodeViewer paging,
        and Markdown visible-text projection`"]
        Diff["`**DiffView Adapter**
        DiffView, onPostRender readiness,
        and Shadow/plain section ordering`"]
    end

    App --> Shortcut
    App --> Drawer
    App --> Conv

    Conv -->|when uncovered| Shortcut
    File -->|when mounted| Shortcut
    Diff -->|when mounted| Shortcut

    Conv --> Trigger
    File --> Trigger
    Diff --> Trigger

    Trigger -->|lazy when open| FindBar
    Conv -->|lazy when open| DomFind
    File -->|lazy when open| DomFind
    Diff -->|lazy when open| DomFind
```

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *`FindShortcutProvider` React context (instead of ad-hoc `window` listeners or global singletons):* Directly prevents competing listeners, non-searchable drawer fallthrough, double Escape dismissal, and cross-surface `CSS.highlights` clobbering (`FND.01`, `FND.03`, `FND.04`). Compact React state/context with zero third-party dependencies.
  - *`FindBarBoundary` + open-only lazy surface bars loaded strictly on first `open === true` (instead of static import inside viewers or an outer lazy `DiffView` boundary):* Literally fulfills `NRQ.02` (zero find JS/CSS downloaded until the user invokes find), isolates find-chunk load errors from open documents, and avoids delaying `fetchDiff` (`FND.11`).
  - *Viewport-bounded `Range` materialization + iterative `Highlight.add` (instead of constructing ranges for all 300k matches via `new Highlight(...ranges)`):* Required by real Chrome probe evidence (`FND.06`: 2 MiB dense file threw `RangeError` and blocked for ~90 ms on `'e'`). Still reports 100% exact full-document counts with zero arbitrary caps and zero Web Worker complexity.
  - *Explicit Markdown prose whitespace projection and KaTeX `.katex-html` scoping:* Necessary because raw DOM text joins miss soft-wrapped phrases (`mode\nbefore`) and triple-match hidden `.katex-mathml` LaTeX (`FND.09`). Contained entirely inside the Markdown adapter, keeping `domFind` generic.
  - *No speculative abstractions:* No plugin bus, no case/regex/replace options, no Web Worker indexing, no second diff parser, no mutation-based highlight fallback for non-Highlight-API browsers, and no separate drawer-barrier registration or multi-tier ranking stack (relying on `MonitorShell`'s existing `streamCovered` deactivation).
- **Overall assessment:** Every retained mechanism addresses a verified defect or runtime probe finding; simpler alternatives were chosen wherever an extra boundary or role duplicated existing ownership (dropping outer lazy `DiffView` in favor of `FindBarBoundary`, and dropping `drawer-barrier` in favor of existing `streamCovered`).
- **Specification boundary:**
  - *Deferred to technical solution (`solution.md`):* Exact TypeScript interfaces and prop contracts, exact CSS variables and sticky pager / narrow header rules, exact viewport-window row range heuristic, exact `RevealIntent` nonce mechanics, `startupPolicy.ts` entries, and concrete Vitest + Playwright verification matrix.
  - *Left to the implementer:* Internal helper decomposition inside `domFind.ts` and minor visual spacing refinements consistent with `mockup.html`.

## Folder structure

```txt
- web/src/components/
  - find/                                   (new) Unified in-view find subsystem
    - FindShortcutContext.tsx               (new, eager) Tree-scoped Cmd+F / Escape / foreground paint arbitration
    - FindTrigger.tsx                       (new, eager) Unified header FindTriggerButton + FindBarBoundary
    - FindBar.tsx                           (new, lazy) Canonical floating find bar presentation
    - FindBar.css                           (new, lazy) Deferred .sf-findbar, viewport clearance, and ::highlight styles
    - domFind.ts                            (new, lazy) Bounded cross-node Range builder, owner-scoped CSS.highlights, 2D reveal
  - changes/
    - Changes.tsx                           (existing, eager) Retains ChangeList, useCheckout, and shared diff helpers
    - DiffView.tsx                          (new, extracted) DiffView + Patch with onPostRender readiness and unified Find
  - fileviewer/
    - FileViewer.tsx                        (existing, lazy) Coordinates unified Find across source and Markdown preview
    - FileViewerHeader.tsx                  (existing, lazy) Adds FindTriggerButton; disables with tooltip on HTML Preview
    - FileViewerHeader.css                  (existing, lazy) Narrow-viewport title truncation preventing chip/toggle overlap
    - CodeViewer.tsx                        (existing, lazy) Owns forward/inverse page math, find-intent paging, viewport range painting
    - highlight.ts                          (existing, lazy) Single source of truth for source line normalization and compact line search
    - FileViewerDrawer.tsx                  (existing, eager) Imports DiffView and applies defaultPrevented Escape guard
  - memory/
    - ConversationFindBar.tsx               (existing, lazy) Thin server-backed adapter over FindBar & domFind
  - shell/
    - useWorkbenchMemory.ts                 (existing, eager) Unified conversation find lifetime (per conversation identity) + base layer registration
    - MonitorShell.tsx                      (existing, eager) Wires FindTriggerButton and shell coverage state
  - ui/
    - SearchIcons.tsx                       (existing, eager) Exposes neutral FindInViewIcon
    - ViewHeader.css                        (existing, eager) Shared active visual state for .sf-icon-btn[aria-pressed="true"]
- web/src/
  - App.tsx                                 (existing, eager) Mounts FindShortcutProvider around router
  - styles.css                              (existing, eager) Adds --sf-find-match-bg, --sf-find-active-bg, --sf-find-active-fg tokens and fixes .sf-viewer-name truncation
- web/build/
  - startupPolicy.ts                        (existing) Enforces deferred loading of FindBar.tsx and .sf-findbar CSS
```

## Data Models

- **Find Surface Registration** (ephemeral React state inside `FindShortcutProvider`):
  - `{ id, active, searchable, open, container, onOpenOrFocus, onClose }`.
  - Because `MonitorShell` sets `base`'s `active` to `false` whenever `streamCovered` (including any open drawer), `projectDialog`, or `searchOpen` is active, and standalone `FileViewerPage` renders exclusively, at most one active surface is eligible at any instant; its `id` is the deterministic `foregroundId` used for `Cmd+F`, `Escape`, and `CSS.highlights` paint ownership (and when no surface is active, e.g. during drawer loading/error or non-searchable drawer gaps, no command or paint owner exists).
- **Conversation Find State** (owned in `useWorkbenchMemory`, keyed by conversation identity `taskId`/`sessionId`):
  - Single coherent state holding `{ open, query, selectedIndex, landingRequest, invoker }` so query text, match index, and accepted landing share one lifetime across drawer coverage and reset together on conversation change or global search jump.
- **Source Match Index & Navigation Intent** (ephemeral memoized state in `FileViewer`):
  - Compact ordered list of `{ line: number; startCol: number; endCol: number }` computed via `fileviewer/highlight.ts`'s `normalizeSource`, paired with an explicit `FindNavigationIntent { line, startCol, endCol, nonce }` that increments only on query change or explicit step (`Enter`/`Shift+Enter`/`‹`/`›`).
- **Projected DOM Block & Match Coordinates** (ephemeral inside Markdown / Diff adapters):
  - Ordered visible text blocks with exact `(node, startOffset, endOffset)` segment maps, enabling both prose whitespace collapsing (Markdown) and Shadow/plain section ordering (Diff) while constructing DOM `Range` objects only for visible blocks and the active match.

## Programming Interfaces

- **`FindShortcutProvider` / `useFindSurface` / `useIsForegroundFindOwner`**: Declared in `web/src/components/find/FindShortcutContext.tsx`; provided by `App.tsx`; consumed by `useWorkbenchMemory`, `FileViewerDrawer`, `FileViewer`, and `DiffView`.
- **`FindTriggerButton` / `FindBarBoundary`**: Declared in `web/src/components/find/FindTrigger.tsx`; consumed by `MonitorShell`, `FileViewerHeader`/`FileViewer`, and `DiffView`.
- **`FindBarProps`**: Declared in `web/src/components/find/FindBar.tsx`; consumed by `ConversationFindBar`, `FileViewer`, and `DiffView`.
- **Owner-scoped highlight & reveal utilities (`setFindHighlights`, `clearOwnedHighlights`, `buildBlockRanges`, `revealRangeInScrollports`)**: Declared in `web/src/components/find/domFind.ts`; consumed by `ConversationFindBar`, `CodeViewer`, `MarkdownPreview`, and `DiffView`.
- **File source search (`searchNormalizedSource`)**: Declared in `web/src/components/fileviewer/highlight.ts` alongside `normalizeSource`; consumed by `FileViewer` and `CodeViewer`.

## Contracts

- **CSS Custom Highlight Contract**:
  - Two document-wide highlight names: `sf-find-match` (all visible non-active matches) and `sf-find-active` (the active match, excluded from `sf-find-match`).
  - Only the resolved foreground owner (`activeOwnerId`) writes or clears these highlight names; `clearOwnedHighlights(ownerId)` is a no-op if another surface has already taken ownership.
  - Three semantic CSS custom properties defined in `web/src/styles.css` for dark and light themes (`--sf-find-match-bg`, `--sf-find-active-bg`, `--sf-find-active-fg`), inherited across light DOM and `@pierre/diffs` open Shadow DOM via `PatchDiff` `options.unsafeCSS`.
- **Single-Dismissal `Escape` Contract**:
  - Nested controls (context menus, popconfirms, composer popups) consume `Escape` locally via `event.preventDefault()`.
  - `FindShortcutProvider` inspects `Escape` only if `!event.defaultPrevented`, `!event.isComposing`, no unrelated blocking `[aria-modal="true"]` sits above the foreground surface, and the foreground surface has `open: true`; when matched, it calls `event.preventDefault()` and invokes `onClose()`.
  - `FileViewerDrawer`'s `onClose(event)` ignores any `KeyboardEvent` where `event.key === 'Escape' && event.defaultPrevented`, ensuring one physical `Escape` closes at most one layer.
  - `MonitorShell`'s `handleEscape` already ignores `event.defaultPrevented`, preventing accidental subagent `Back` navigation.
- **Startup Bundle Contract (`web/build/startupPolicy.ts`)**:
  - `.sf-findbar` remains in `deferredCssSelectors`; `FindBar.tsx` and `domFind.ts` remain deferred until first find invocation.
- **No external wire/API contracts changed.**

## Key Behavior

- **Shortcut Arbitration & Modal Precedence:**
  1. Ignore `defaultPrevented`, IME `isComposing`, or unexpected modifiers (`altKey`/`shiftKey` on `Cmd/Ctrl+F`).
  2. Resolve the active foreground surface among registrations with `active: true` (where `MonitorShell` sets `base` `active: !streamCovered && !memory.searchOpen && !projectDialog`, already covering `FileViewerDrawer`, `WorkspaceBoardOverlay`, narrow sidebars, pending lazy `GlobalSearchOverlay`, and `projectDialog`; if no active surface is mounted—such as while a drawer chunk is loading or errored—no command executes and lower surfaces remain blocked).
  3. If any visible `[aria-modal="true"]` element exists that is *not* an ancestor of the winning surface's container (for example, `Copy manually` or an expanded Markdown diagram modal opened over the drawer, or `GlobalSearchOverlay` / `ProjectDialogs` over a chat), yield without intercepting.
  4. For `Cmd/Ctrl+F`: if the winning surface is `searchable: true`, call `event.preventDefault()` and invoke `onOpenOrFocus(activeElement)` (opening if closed, or refocusing and selecting the query if already open). If `searchable: false`, stop without falling through to any lower layer.
  5. For `Escape`: if the winning surface has `open: true`, call `event.preventDefault()` and invoke `onClose()`.
- **Safe Focus Lifecycle:**
  - Capture the invoking element only on `closed -> open` transitions (never overwrite it on repeated `Cmd+F` or header re-click).
  - On `FindBar` lazy mount, focus the input only if this surface is still the active foreground owner (preventing focus theft if a modal/overlay opened during chunk load).
  - On close (`Escape` or `×`), restore focus to the captured invoker only if `invoker.isConnected` and inside the still-active surface container; otherwise fall back to the surface's header Find trigger button (or surface root). On HTML `Raw -> Preview` mode switch, close find without stealing focus from the `Preview | Raw` segmented control.
- **Source Paging & Selection Coexistence (`CodeViewer`):**
  - `CodeViewer` retains sole ownership of locator-centered `origin` and signed `page`.
  - When `findIntent.nonce` changes and `findIntent.line` lies outside the active `[start + 1, end]` slice, `CodeViewer` jumps to `Math.floor((findIntent.line - 1 - origin) / MAX_VISIBLE_LINES)` and reveals the active match after commit, superseding the default page-top/locator scroll for that transition without modifying `selectedRange` (`L<n>`).
  - Manual `Previous`/`Next` clicks and `L<n>` chip jumps are never overridden by an unchanged `findIntent.nonce`.
- **Two-Axis Viewport Clearance & Sticky Controls:**
  - The reading viewport pins `FindBar` top-right outside the scrolling element and reserves top clearance when open so line 1 and floating `↑`/`↓` controls stay readable; when a source pagination bar is present, it sits clear of `FindBar` so `Previous`/`Next` remain clickable.
  - `revealRangeInScrollports` scrolls inner horizontal scrollers (Markdown `<pre>`/`<table>`) before the outer viewport, adjusting both vertical clearance (below `FindBar` + sticky pagination bar) and horizontal clearance (right of sticky line-number gutter `th`).
- **Async Diff Readiness (`DiffView`):**
  - `Patch` tracks readiness across displayed sections (`index` before `worktree`): plain `<pre>` sections are ready on commit; `<PatchDiff>` sections report readiness via `options.onPostRender`.
  - While any displayed textual `<PatchDiff>` section is still initializing, `FindBar` suppresses a misleading final `0 / 0` (showing the delayed searching state if slow) and retains pending initial reveal until rendered rows exist.
  - Re-coloring (e.g., theme toggle) refreshes highlights without re-scrolling; file stepping resets find; diff refresh recomputes matches for the updated patch.
- **Conversation Find Lifetime & Highlighting:**
  - Server-backed `total_entries` is the authoritative `N / M` unit across full paginated history (`min 3`, 180 ms debounce, 200-entry pages, newest-first initial selection, Enter flush, delayed spinner, bounded payload reveal).
  - Visible highlighting in conversations paints all eligible visible matches across currently mounted stream rows with `sf-find-match` and emphasizes matches inside the active landed entry with `sf-find-active` (without ever substituting DOM occurrence counts for the server entry denominator).
  - Conversation find state (`open`, `query`, `selectedIndex`, `landingRequest`, `invoker`) is preserved cleanly per conversation identity (`taskId` / `sessionId`) across opening and closing any inspection drawer (transcript link, Files browser, or Git diff): paint and stream observation pause while covered and re-paint without re-scrolling when returning to the same conversation; switching conversation or taking a global search jump resets the state cleanly.

## Configuration

No new operator configuration parameters are required. In-view find remains available regardless of `memory.enabled` or per-project memory exclusion.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- **Large/dense source files:** Full-document counting uses a lightweight case-insensitive scan storing compact `(line, startCol, endCol)` tuples without allocating DOM nodes. `Range` creation and `Highlight.add` filter by visible viewport rows/blocks (plus overscan) and the active match, avoiding the measured `RangeError` and multi-page range bloat seen with naive full-page range construction on a 2 MiB dense file (`FND.06`) while noting that concentrated matches inside a single unwrapped line remain bounded only by that mounted row. Stepping within a viewport swaps only the single active range.
- **Diffs & Markdown:** Scans run only on query change, explicit `onPostRender` (diffs), or observed embed completion (Markdown), never during idle typing in unrelated panes, and pause while a surface is covered (`FND.03`).
- **Cold-load & on-demand transfer:** Production baseline measures 136.3 KiB entry / 519.0 KiB total Brotli (limits 140 / 550 KiB). Because `FindShortcutContext` + `FindTrigger` carry zero CSS and minimal code while `FindBar` + `FindBar.css` + `domFind` load strictly on first `open === true`, cold startup growth stays minimal and post-change measurements will be verified via `task build-web`.

### Security

No new trust boundaries or outbound requests are introduced. HTML `Preview` remains strictly sandboxed (`sandbox="allow-scripts"` without `allow-same-origin`); find never accesses cross-origin iframe DOM.

### Reliability and Observability

- Owner-scoped `CSS.highlights` cleanup guarantees no ghost highlights on close, clear, zero matches, unmount, or drawer handoff.
- `FindBarBoundary` isolates chunk load errors inside its own local `ChunkErrorBoundary` with a dismiss button, so a failed find-chunk fetch never disrupts an already-open file or diff viewer.
- Conversation search error alerts remain displayed intact inside `FindBar`.

## Evolution, Compatibility, and Transition

- No backwards-compatibility shims or migrations needed (`AGENTS.md` decision #1).
- `FindInConversationIcon` is renamed to `FindInViewIcon` across all call sites; legacy `conversation-find.css` is retired in favor of shared `FindBar.css` (retaining stream-specific `.sf-payload-fade` suppression and `.sf-stream-has-find` floating-nav offset rules cleanly in stream CSS).
- Existing conversation find tests (`ConversationFindBar.test.tsx`, `workbenchMemory.test.tsx`) are updated for unified repeat-`Cmd+F` refocus (`FRQ.02`) and unified lifetime (`FND.02`).

## Architectural Decisions

- **DEC.01 (Tree-scoped React Context leveraging existing coverage exclusivity for shortcut, Escape, and paint ownership):**
  - *What:* Mount `FindShortcutProvider` in `App.tsx` with explicit `active` coverage flags (reusing `MonitorShell`'s `streamCovered` deactivation of the conversation surface whenever the drawer, board, narrow sidebar, or dialog is open) and foreground `CSS.highlights` paint ownership, without a redundant `'drawer-barrier'` role or 3-tier rank table.
  - *Why:* Eliminates global mutable singletons, mount-order tie-breaking, non-modal overlay leaks (`FND.04`), cross-surface `CSS.highlights` clobbering (`FND.03`), and redundant barrier registration (`MonitorShell`'s `drawerOpen` already covers every drawer state including loading, errors, and non-textual previews).
  - *Alternatives rejected:* Module-level singleton stack; independent `window` listeners per surface; redundant `'drawer-barrier'` role duplicating `streamCovered`.

- **DEC.02 (Single-dismissal `Escape` via `event.defaultPrevented` guard in `FileViewerDrawer`):**
  - *What:* `FindShortcutProvider` is the sole `Escape` handler for an open foreground find bar (calling `event.preventDefault()`), and `FileViewerDrawer.handleClose(event)` ignores any `Escape` event with `event.defaultPrevented` while keeping AntD `<Drawer keyboard={true}>`.
  - *Why:* Chrome probes with React 19 + AntD 6.7.4 + `@rc-component/portal 2.2.1` proved that toggling `<Drawer keyboard={!drawerFindOpen}>` still double-dismissed on one physical `Escape` because React committed `keyboard=true` before Portal's `window` listener ran (`FND.01`). Checking `event.defaultPrevented` in `handleClose` fixes both find-bar Escape and nested context-menu/popconfirm Escape inside the drawer with zero capture hacks or timers.
  - *Alternatives rejected:* `<Drawer keyboard={!drawerFindOpen}>` (failed live browser probe); capture-phase `stopImmediatePropagation()` hacks.

- **DEC.03 (On-demand `FindBarBoundary` + open-only lazy surface bars loaded strictly on first `open === true`, keeping `DiffView` split for cohesion without an outer lazy boundary):**
  - *What:* Load `FindBar` + `FindBar.css` + `domFind` via open-only lazy surface bars (`ConversationFindBar`, `FileFindBar`, `DiffFindBar`) inside `FindBarBoundary` (with its own `ChunkErrorBoundary`) only when a reading surface actually opens find; extract `DiffView.tsx` from `Changes.tsx` for file-size cohesion while keeping `fetchDiff` eager when opening a diff.
  - *Why:* Literally meets `NRQ.02` (zero find download on cold start OR when opening files/diffs without searching), isolates find-chunk failures from open viewers, and avoids adding serial lazy latency before `fetchDiff` (`FND.11`).
  - *Alternatives rejected:* Static import of `FindBar` inside lazy `FileViewer`/`DiffView` (downloads find code even when never searching and couples viewer stability to find chunk); wrapping all of `DiffView` in an outer `lazy()` (delays `fetchDiff` unnecessarily).

- **DEC.04 (Unified `onPostRender`-driven Shadow/plain traversal + `unsafeCSS` for `DiffView`):**
  - *What:* Scan ordered `index` and `worktree` sections (Shadow DOM `[data-line][data-line-type]` rows inside `<diffs-container>` + plain `<pre class="sf-plain-text">`) using `domFind`, driven by `<PatchDiff>`'s `options.onPostRender` callback and styled via `options.unsafeCSS` referencing inherited `--sf-find-*` CSS custom properties.
  - *Why:* Combines Staged + Unstaged + plain patches into one unified `N / M` search inside `FindBar` (`FRQ.04`), avoids blind full-subtree MutationObservers and premature `0 / 0` counts (`FND.08`), and verified visibly in Chrome with `@pierre/diffs 1.7.3`.
  - *Alternatives rejected:* `@pierre/diffs`'s per-instance search panel (cannot unify Staged + Unstaged + plain sections); blind root `MutationObserver` without renderer readiness signals.

- **DEC.05 (File-owned source normalization & slice geometry + viewport-bounded highlight materialization):**
  - *What:* Keep `normalizeSource`, full-file compact coordinate search, and locator-centered forward/inverse page math inside `web/src/components/fileviewer/`; paint DOM `Range` objects only for visible viewport rows (plus overscan) and the active match using iterative `Highlight.add`.
  - *Why:* Prevents split page-ownership bugs with displaced locators (`#L2410`, negative pages, manual paging — `FND.07`) and eliminates `RangeError` and main-thread stalls on dense 1-character searches (`FND.06`).
  - *Alternatives rejected:* Putting `pageForSourceLine` in `components/find/` with fixed `floor((line-1)/2000)` (wrong for displaced origins); eager `new Highlight(...ranges)` for all page matches (throws `RangeError` at 310k hits).

- **DEC.06 (Unified conversation find lifetime keyed by conversation identity):**
  - *What:* Own conversation find open state, query, selected index, and landing request together per `(taskId, sessionId)` in `useWorkbenchMemory`, preserving them cleanly across inspection drawer open/close (pausing paint/observers while covered and re-painting without re-jumping on return) and resetting them together on conversation change or global search jump.
  - *Why:* Fixes the verified split-brain state bug (`FND.02`) where returning from a linked file or diff left an empty input (`0 / 0`) while re-applying the old `findQuery` landing, and gives transcript links, Files previews, and Git diffs one uniform return experience.
  - *Alternatives rejected:* Keeping `location.key` remounting (preserves the verified split-brain bug); discarding conversation find on every drawer open (loses operator search context when briefly peeking at a referenced file).

## Architecture Risks

- **RSK.01 (`@pierre/diffs` Shadow DOM attribute or `onPostRender` changes on future upgrades):**
  - *Impact:* MEDIUM — Diff Viewer search could miss lines or readiness updates if a future `@pierre/diffs` release alters `[data-line][data-line-type]` or `onPostRender`.
  - *Mitigation:* Encapsulate Shadow-DOM extraction in `DiffView.tsx`, verify against real rendered `<PatchDiff>` in automated tests, and pin version in `package-lock.json`.
- **RSK.02 (Cold startup entry headroom near the 140 KiB Brotli limit):**
  - *Impact:* MEDIUM — Production baseline is 136.3 KiB / 140 KiB (3.7 KiB headroom); careless eager imports in `FindShortcutContext` or `FindTrigger` could breach the budget.
  - *Mitigation:* Keep eager find files minimal (~1 KiB, zero CSS, zero AntD/icon duplication beyond existing `IconButton`/`SearchIcons`) and verify with `task build-web` without relaxing budget limits.
- **RSK.03 (Narrow header crowding on `< 430px` phone widths with `Back`, `L120-180` chip, `Preview | Raw`, and `Find`):**
  - *Impact:* LOW — Fixed-width non-shrinking filename previously caused overlap at 430 px (`FND.10`).
  - *Mitigation:* Make `.sf-viewer-name` shrinkable (`flex: 0 1 auto; min-width: 0`) so filename truncates first; verify real rendered header at 720, 430, and 390 px in both themes.

## Trade-off/technical debt

- **Accepted limitations:**
  - *Native Custom Highlight API dependency:* Without browser `CSS.highlights` support, match counts, paging, and scrolling still function cleanly, while visual match painting is omitted. A DOM-mutating `<mark>` fallback is explicitly rejected as disproportionate for a local single-owner developer tool targeting modern browsers.
  - *Displayed diff scope:* Diff search inspects displayed diff hunks and displayed plain-text patches (excluding gutter numbers and hidden unchanged file context not included in the Git patch).
  - *Markdown diagram images:* Rendered diagram images (SVG/PNG) are not OCR'd or text-searched; fallback code blocks shown when a diagram fails to render remain searchable.
- **Rejected assessment proposals:**
  - None of the valid findings were rejected outright; instead, `FND.11`'s outer lazy `DiffView` option was simplified to `FindBarBoundary` + open-only lazy surface bars (achieving stricter first-find loading without delaying `fetchDiff`), `DEC.01` was further simplified to drop the redundant `drawer-barrier` role in favor of `MonitorShell`'s existing `streamCovered`, and `FND.12`, `FND.02`, and `QST.04` were confirmed with the owner and reflected directly in `prd.md`, `scenarios.md`, `mockup.html`, and this architecture.

## Assumptions

- **ASM.01:** Target browsers support CSS Custom Highlight API (`CSS.highlights`, `Highlight`), already required by `ConversationFindBar` (`RM49`).
- **ASM.02:** `@pierre/diffs` continues using open Shadow DOM (`shadowRoot !== null`), `[data-line][data-line-type]` content rows, `options.unsafeCSS`, and `options.onPostRender` (verified in installed `@pierre/diffs 1.7.3`).

## Open Questions

No open architectural questions remain.

## Standards Deviations

None. All decisions align with `AGENTS.md` (Clean Architecture, single-source ownership, lazy CSS/startup budgets, file-size limits) and `docs/guidelines/ui-controls-and-navigation.md`.

## References

- [Problem Statement](problem.md)
- [Terms and Definitions](terms.md)
- [Product Requirements Document](prd.md)
- [Critical Scenarios](scenarios.md)
- [Conceptual UI Mockup](mockup.html)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [Session Memory and Search PRD](../session-memory-and-search/prd.md)
