# Technical Solution: Unified In-View Find Across Web Workbench

## Problem Statement

See the approved upstream documents:

- [Problem Statement](problem.md) (`PRM.01`, `PRM.02`, `PRB.01`–`PRB.05`)
- [Terms and Definitions](terms.md)
- [Product Requirements Document](prd.md) (`FRQ.01`–`FRQ.06`, `NRQ.01`–`NRQ.03`)
- [Critical Scenarios](scenarios.md)
- [Conceptual UI Mockup](mockup.html)
- [Architecture](architecture.md) (`DEC.01`–`DEC.06`)

Web Workbench currently implements in-view find only inside managed conversations and delegated subagents (`ConversationFindBar` + `useWorkbenchMemory`), leaving the file viewer (both right inspection drawer and standalone `/files/:token` tab) and the Git diff viewer without find controls or `Cmd+F` / `Ctrl+F` support, while allowing repeated `Cmd+F` / `Ctrl+F` in conversations to spawn a competing native browser find bar. This solution implements the approved architecture (`DEC.01`–`DEC.06`) entirely within the Web Workbench frontend (`web/src/`), with zero backend changes and zero new dependencies.

## Proposed Solution

Implement one shared in-view find subsystem (`web/src/components/find/`) split cleanly across the cold-load boundary:

1. **Eager arbitration & triggers** (`FindShortcutContext.tsx`, `FindTrigger.tsx`): mounted once at `App.tsx`, owning layered `Cmd+F` / `Ctrl+F` routing, single-dismissal `Escape` handling, foreground `CSS.highlights` ownership, the uniform `26×26px` quiet-chrome `FindTriggerButton`, and the on-demand `FindBarBoundary` mount boundary (loading surface find bars strictly on first `open === true`).
2. **Lazy shared presentation & DOM highlight/reveal engine** (`FindBar.tsx`, `FindBar.css`, `domFind.ts`): one canonical floating find bar component (deriving counter formatting, guidance, step availability, and delayed spinner centrally), escaped-literal matching, owner-scoped two-tier `CSS.highlights` (`sf-find-match` and `sf-find-active`) using iterative `Highlight.add` and viewport-bounded `Range` materialization, query-independent block projection, and two-axis multi-scrollport reveal.
3. **Thin surface adapters** for File Viewer (`FileViewer`, `FileFindBar`, `FileViewerHeader`, `CodeViewer`, `highlight.ts`), Diff Viewer (`DiffView`, `DiffFindBar`), and Conversations (`useWorkbenchMemory`, `ConversationFindBar`, `MonitorShell`), plus `FileViewerDrawer`'s single-dismissal `Escape` guard.

### Folder structure

```txt
- web/src/
  - App.tsx                                 (existing) Wrap router inside <FindShortcutProvider>
  - styles.css                              (existing) Add --sf-find-match-bg, --sf-find-active-bg, --sf-find-active-fg tokens (dark/light); fix .sf-viewer-name flex shrinking
  - components/
    - find/                                 (new) Shared unified in-view find subsystem
      - FindShortcutContext.tsx             (new, eager) Tree-scoped Cmd+F / Escape / foreground paint arbitration and shared visibility helper
      - FindTrigger.tsx                     (new, eager) FindTriggerButton, FindBarBoundary, and safe focus restoration hook
      - FindBar.tsx                         (new, lazy) Canonical floating find bar presentation (derives status, guidance, disabled steppers, and delayed spinner)
      - FindBar.css                         (new, lazy) Deferred .sf-findbar, .sf-find-viewport clearance, and ::highlight rules
      - domFind.ts                          (new, lazy) Escaped-literal matcher, query-independent block projection, owner-scoped CSS.highlights, viewport-bounded paint, 2D multi-scrollport reveal
    - changes/
      - Changes.tsx                         (existing, eager) Retains useCheckout, ChangeList, and shared helpers (Layers, Problem, previews, checkoutReference, Props); removes DiffView/Patch
      - DiffView.tsx                        (new, eager) Extracted DiffView + Patch with onPostRender readiness, unsafeCSS highlights, FindTriggerButton, and lazy DiffFindBar mount
      - DiffFindBar.tsx                     (new, lazy) Loaded strictly on open === true; imports FindBar + domFind for multi-section Shadow/plain diff search
    - fileviewer/
      - highlight.ts                        (existing, lazy) Export normalizeSource; add cached line splitting and escaped-literal source search
      - FileViewer.tsx                      (existing, lazy) Owns file find open/focus state, eligibility, mode coordination, FindTriggerButton, surface registration, and lazy FileFindBar mount
      - FileFindBar.tsx                     (new, lazy) Loaded strictly on open === true; owns query/step state, imports FindBar + domFind for source and Markdown preview search/highlighting
      - FileViewerHeader.tsx                (existing, lazy) Adds FindTriggerButton (disabled + tooltip on HTML Preview)
      - FileViewerHeader.css                (existing, lazy) Narrow-viewport header truncation safety
      - FileViewerBody.tsx                  (existing, lazy) Wires CodeViewer commit callback and MarkdownPreview root ref to FileViewer / FileFindBar
      - CodeViewer.tsx                      (existing, lazy) Consumes SourceFindIntent for forward/inverse page switching and invokes a single layout callback on page/intent commit
      - FileViewerDrawer.tsx                (existing, eager) Imports DiffView from ../changes/DiffView; guards onClose against defaultPrevented Escape
    - memory/
      - ConversationFindBar.tsx             (existing, lazy) Thin server-backed adapter over shared FindBar and domFind two-tier mounted-row + landed-entry highlighting
      - conversation-find.css               (removed) Retired; .sf-findbar moved to FindBar.css and [data-find-match] .sf-payload-fade moved to BoundedPayloadBlock.css
    - shell/
      - useWorkbenchMemory.ts               (existing, eager) Unifies conversation find state by conversation identity; registers base layer via useFindSurface; keeps Ctrl+K
      - MonitorShell.tsx                    (existing, eager) Uses FindTriggerButton; reuses shared element visibility helper; passes conversation find state and stream container ref
    - transcript/
      - History.tsx                         (existing, eager) Add data-find-row attribute on rendered activity wrappers so mounted-row tinting works identically to TranscriptView
      - TranscriptView.tsx                  (existing, eager) Add matching data-find-row attribute on rendered entry wrappers
    - ui/
      - SearchIcons.tsx                     (existing, eager) Rename FindInConversationIcon -> FindInViewIcon
      - ViewHeader.css                      (existing, eager) Add shared active state for .sf-icon-btn[aria-pressed="true"]
      - BoundedPayloadBlock.css             (existing, eager) Host [data-find-match] .sf-payload-fade { display: none; } retired from conversation-find.css
- web/build/
  - startupPolicy.ts                        (existing) Add FindBar.tsx, domFind.ts, FileFindBar.tsx, and DiffFindBar.tsx to deferredModules; keep .sf-findbar in deferredCssSelectors
```

### Data Models

- **Find surface registration (`FindSurfaceConfig`, `FindShortcutContext.tsx`):**
  ```ts
  export interface FindSurfaceConfig {
    /** Whether this surface is currently uncovered and eligible to own find commands and highlight paint. */
    active: boolean;
    /** Whether the current document/view supports opening in-view find. */
    searchable: boolean;
    /** Whether this surface's find bar is currently open. */
    open: boolean;
    /** Root DOM element of this surface (distinguishes modals above it from its own drawer dialog). */
    containerRef?: RefObject<HTMLElement | null>;
    /** Opens the bar (capturing invoker) or refocuses and selects the active query input. */
    onOpenOrFocus: (invoker: HTMLElement | null) => void;
    /** Closes the bar and restores keyboard focus safely. */
    onClose: () => void;
  }
  ```
  Because `MonitorShell` sets the conversation surface's `active` to `false` whenever `streamCovered` (open `FileViewerDrawer`, `boardOpen`, narrow sidebar `overlay`), `projectDialog`, or pending `searchOpen` is true—and standalone `FileViewerPage` mounts exclusively—at most one registration is `active: true` at any instant, becoming the deterministic `foregroundId` (and when none is active, e.g. during drawer loading/error gaps, no surface receives find commands or paints highlights).

- **Source file match & navigation intent (`fileviewer/highlight.ts`):**
  ```ts
  export interface SourceMatch {
    /** 1-based normalized source line number. */
    line: number;
    /** 0-based inclusive UTF-16 code-unit start offset within the original normalized line. */
    startCol: number;
    /** 0-based exclusive UTF-16 code-unit end offset within the original normalized line. */
    endCol: number;
  }

  export interface SourceFindIntent {
    /** Active match coordinates to jump to and reveal. */
    match: SourceMatch;
    /** Monotonic nonce bumped only on query change or explicit step (Enter/Shift+Enter/‹/›). */
    nonce: number;
  }
  ```

- **Query-independent projected DOM block (`find/domFind.ts`):**
  ```ts
  /** Contiguous unchanged span of a Text node, or one contracted whitespace point spanning original boundaries. */
  export type TextRun =
    | { kind: 'literal'; node: Text; startOffset: number; endOffset: number; projectedStart: number }
    | {
        kind: 'space';
        startNode: Text;
        startOffset: number;
        endNode: Text;
        endOffset: number;
        projectedStart: number;
      };

  export interface ProjectedBlock {
    /** Owning DOM block/row element (light DOM or Shadow DOM). */
    element: Element;
    /** Searchable string for this block (literal or whitespace-collapsed prose). */
    text: string;
    /** Compact runs mapping any [start, end) slice of `text` back to exact DOM Text boundaries. */
    runs: TextRun[];
  }

  export interface BlockMatch {
    /** Index into the owning ProjectedBlock array. */
    blockIndex: number;
    /** Inclusive start index in block.text. */
    start: number;
    /** Exclusive end index in block.text. */
    end: number;
  }
  ```
  Ordinary uncollapsed blocks (code `<pre>`, diff rows, conversation rows) and ordinary prose without collapsed runs create one lightweight `literal` run per `Text` node with zero per-character arrays; a `space` run is emitted only where whitespace actually contracts (recording both original start and end node/offset boundaries, including across inline `<span>`/`<strong>`/`<a>` nodes).

- **Unified conversation find state (`useWorkbenchMemory.ts`):**
  ```ts
  interface ConversationFindState {
    /** Active conversation identity (`task:<id>` or `session:<id>`). */
    conversationKey: string;
    /** Whether the conversation find bar is open. */
    open: boolean;
    /** Current query text retained across drawer coverage. */
    query: string;
    /** Selected entry index (`undefined` defaults to newest match `total - 1`). */
    selected?: number;
    /** Active durable-history jump request emitted by ConversationFindBar. */
    request?: MemoryJump;
  }
  ```

- **Reported diff hunk container (`DiffView.tsx`):**
  ```ts
  type DiffSectionKey = 'index' | 'worktree';

  interface ReportedHunkSection {
    /** Patch text for which PatchDiff reported its latest render. */
    patch: string;
    /** Mounted <diffs-container> element passed directly by onPostRender. */
    container: HTMLElement;
  }
  ```
  Each section's renderer kind (`patch.includes('\n@@ ')`) is derived directly from the active render branch (no mirrored `kind`/`ready`/`epoch` table). A hunk section is ready whenever `reported[key]?.patch === diff[key]`; plain `<pre>` sections are ready immediately upon React commit.

### Programming Interfaces

- **`FindShortcutProvider`, `useFindSurface(config)`, & `isVisibleElement(el)`** (`web/src/components/find/FindShortcutContext.tsx`):
  - Provider mounted in `App.tsx` around `<BrowserRouter>`.
  - `useFindSurface(config)` requires `<FindShortcutProvider>` (no providerless fallback path or test-only Escape mode) and returns `{ isForegroundOwner: boolean }`. Surface tests that mount a registered view wrap with `<FindShortcutProvider>`.
  - `isVisibleElement(el)` is exported and shared with `MonitorShell.tsx` so modal/menu visibility checks stay single-source.

- **`FindTriggerButton`, `FindBarBoundary`, & `useFindFocus`** (`web/src/components/find/FindTrigger.tsx`):
  - `FindTriggerButton`: renders `<IconButton>` with `<FindInViewIcon />`, `aria-pressed={open && !disabled}`, `disabled`, `label`, `title`, and `ref={triggerRef}`.
  - `FindBarBoundary`: wraps any lazy surface find bar (`ConversationFindBar`, `FileFindBar`, `DiffFindBar`) inside `<ChunkErrorBoundary errorTitle="Find could not be loaded." navigation={<IconButton label="Close" icon="×" onClick={onClose} />}><Suspense fallback={null}>{children}</Suspense></ChunkErrorBoundary>`, rendered strictly when `open === true`.
  - `useFindFocus(containerRef, triggerRef)`: provides `captureInvoker(el)` (records only on closed -> open), `focusInput(inputRef)` (focus + select when already open), and `restoreFocus(options?: { restore?: boolean })` (restores to invoker if `isConnected && containerRef.current?.contains(invoker)`, otherwise `triggerRef.current`, otherwise `containerRef.current`).

- **`FindBar`** (`web/src/components/find/FindBar.tsx`):
  ```ts
  export interface FindBarProps {
    /** Input element ref for focus-and-select on repeat Cmd+F or header re-click. */
    inputRef: RefObject<HTMLInputElement | null>;
    /** Current query string. */
    query: string;
    /** Updates query text. */
    onQueryChange: (value: string) => void;
    /** 0-based active result index when total > 0. */
    activeIndex: number;
    /** Total result count, or undefined when results are pending/unavailable (withholds premature 0 / 0). */
    total?: number;
    /** Optional minimum trimmed character threshold (e.g. 3 for conversation server search; default 1). */
    minChars?: number;
    /** True while an asynchronous query or diff section render is in flight (delayed spinner owned here). */
    pending?: boolean;
    /** Optional inline alert message for failed asynchronous queries. */
    error?: string;
    /** Input placeholder and accessible labels. */
    placeholder: string;
    ariaLabel: string;
    inputLabel: string;
    /** Whether this surface is currently foreground (guards initial auto-focus after lazy load). */
    autoFocus: boolean;
    /** Steps matches via button click (-1 or +1). */
    onStep: (delta: -1 | 1) => void;
    /** Optional Enter (+1) / Shift+Enter (-1) handler (defaults to onStep; conversation uses it to flush debounce). */
    onSubmit?: (delta: -1 | 1) => void;
    /** Dismisses the find bar (Close button). */
    onClose: () => void;
  }
  ```
  `FindBar` centrally derives `tooShort` (`minChars > 1 && trimmedLen > 0 && trimmedLen < minChars`), `showSearching` (via `useDelayedValue`), live counter display (`min 3`, `N / M`, `0 / 0`, or blank while initial `total === undefined`), accessible `role="status"` label/title, and `disabled={!total}` on `‹` / `›`. It is purely presentational and directly unit-testable via props with no local `Escape` listener.

- **Shared literal matching, block projection, highlighting & reveal (`web/src/components/find/domFind.ts`):**
  - `compileLiteralPattern(query: string): RegExp | undefined` (escapes regex metacharacters and compiles `new RegExp(escaped, 'giu')` once per query; shared by source search, Markdown, diffs, and conversations so matching rules never diverge).
  - `collectReadableBlocks(elements: Iterable<Element>, options?: { skipSelector?: string; collapseWhitespace?: boolean }): ProjectedBlock[]` (query-independent projection refreshed only when DOM/renders change).
  - `findBlockMatches(blocks: readonly ProjectedBlock[], pattern: RegExp): BlockMatch[]` (iterates `pattern` matches over original `block.text` without retaining regex match arrays).
  - `createRangesForLineElement(cell: Element, matches: ReadonlyArray<{ startCol: number; endCol: number }>): Range[]` (one linear `TreeWalker` pass mapping precomputed UTF-16 offsets onto `<td>` text nodes).
  - `createRangeForBlockMatch(block: ProjectedBlock, match: BlockMatch): Range | undefined`
  - `setFindHighlights(ownerId: string, nonActiveRanges: Range[], activeRanges: Range[]): void`
  - `clearOwnedHighlights(ownerId: string): void`
  - `revealRangeInScrollports(range: Range, ports: Array<{ scroller: HTMLElement; topClearance?: number; leftClearance?: number }>): boolean`

- **File source search (`web/src/components/fileviewer/highlight.ts`):**
  - `normalizeSource(text: string): string` (exported from existing helper).
  - `splitNormalizedSourceLines(text: string): string[]` (memoized per `file.text`, not re-run per keystroke).
  - `searchSourceLines(lines: readonly string[], pattern: RegExp): SourceMatch[]` (iterates compiled escaped-literal `RegExp` on original UTF-16 lines — exact offsets even on multi-code-unit case folds such as `İ`, zero offset clamping).

### Contracts

- **CSS Custom Highlight & Theme Token Contract (`web/src/styles.css`, `FindBar.css`, `DiffView.tsx`):**
  - Eager tokens in `web/src/styles.css`:
    - Dark theme (`:root`): `--sf-find-match-bg: rgba(210, 153, 34, 0.28);`, `--sf-find-active-bg: #d29922;`, `--sf-find-active-fg: #0d1117;`
    - Light theme (`:root[data-theme="light"]`): `--sf-find-match-bg: rgba(212, 167, 44, 0.32);`, `--sf-find-active-bg: #b4690e;`, `--sf-find-active-fg: #ffffff;`
  - Deferred highlight rules in `web/src/components/find/FindBar.css`:
    ```css
    ::highlight(sf-find-match) {
      background: var(--sf-find-match-bg);
    }
    ::highlight(sf-find-active) {
      background: var(--sf-find-active-bg);
      color: var(--sf-find-active-fg);
    }
    ```
  - Identical two rules passed to `<PatchDiff>` via `options.unsafeCSS` (inheriting `--sf-find-*` across the open Shadow DOM boundary).
  - `setFindHighlights` adds ranges iteratively via `for (const range of ranges) highlight.add(range)` (never variadic `new Highlight(...ranges)`), keeps the active match exclusively in `sf-find-active`, and no-ops gracefully when `CSS.highlights` or `Highlight` is unavailable.

- **Pinned Viewport Clearance Contract (`FindBar.css`):**
  - Document viewers (`FileViewer`, `DiffView`) wrap their scroll container inside `<div className={open ? 'sf-find-viewport sf-has-find' : 'sf-find-viewport'}>`.
  - `.sf-find-viewport` is `position: relative; flex: 1 1 auto; min-height: 0; display: flex; flex-direction: column; overflow: hidden;`.
  - `.sf-find-viewport.sf-has-find` sets `padding-top: 42px;` (with `background: var(--sf-code-bg)` in source view, else `var(--sf-bg)`), and `.sf-findbar` is pinned at `position: absolute; top: 5px; right: 16px; z-index: 6;`.
  - Because padding lives on the non-scrolling wrapper (mirroring `.sf-stream-has-find .sf-stream-body`), `.sf-findbar` stays permanently pinned while scrolling and never overlaps line 1 or sticky `.sf-source-pages` (`position: sticky; top: 0` inside `.sf-viewer-body`) at any scroll offset.
  - Conversations retain `.sf-stream-has-find .sf-stream-body { padding-top: 40px; }` and `.sf-stream-has-find .sf-float-top { top: 50px; }` in stream CSS.

- **Startup Transfer Policy Contract (`web/build/startupPolicy.ts`):**
  - `deferredCssSelectors` retains `'.sf-findbar'`.
  - `deferredModules` adds `/(^|\/)src\/components\/(find\/(FindBar\.tsx|domFind\.ts)|fileviewer\/FileFindBar\.tsx|changes\/DiffFindBar\.tsx)(\?|$)/` alongside existing deferred entries.
  - Cold startup limits (`140 KiB` entry / `550 KiB` total Brotli) remain unchanged.

### Behavior and Configuration

#### 1. Shortcut Arbitration, Modal Precedence, and Single-Dismissal `Escape` (`DEC.01`, `DEC.02`)

- **Foreground resolution:** `FindShortcutProvider` resolves `winner` as the currently `active` registration (if any). Because `MonitorShell` sets `active: false` on the conversation surface whenever `streamCovered` (any open drawer state including loading, error, or non-textual preview, plus board or narrow sidebar overlay), `projectDialog`, or `searchOpen` is true, no `drawer-barrier` registration or role-ranking table is needed (`DEC.01`).
- **Blocking modal detection (`hasBlockingModalAbove`):** Using shared `isVisibleElement(el)`, returns `true` if any visible `[aria-modal="true"]` element does *not* contain `winner.containerRef?.current` (blocking for `GlobalSearchOverlay`, `ProjectDialogs`, `LifecycleModal`, `Copy manually`, and expanded Markdown diagram modals, while permitting `FileViewerDrawer`'s own enclosing AntD Drawer dialog). Non-modal shell overlays (`boardOpen`, narrow sidebar `overlay`, pending lazy `memory.searchOpen`, `projectDialog`) deactivate `base` via `active: false`.
- **Single-dismissal `Escape` flow:**
  1. Nested controls inside the surface (AntD Popconfirm via `usePopconfirmEscape`, `CodeViewer` line-actions menu via `dismissWithEscape`, AntD Dropdown menus, and stream context menus on `document`) run before or take priority over Find dismissal.
  2. `FindShortcutProvider`'s `window` `keydown` listener checks `!event.defaultPrevented && !event.isComposing`, verifies no visible `[role="menu"]` exists (using shared `isVisibleElement`), verifies `winner?.open === true` and `!hasBlockingModalAbove(winner.containerRef?.current)`, then calls `event.preventDefault()` and `winner.onClose()`.
  3. AntD `<Drawer>`'s Portal `window` listener runs with `<Drawer keyboard={true}>` and calls `FileViewerDrawer.handleClose(event)` (typed as `React.MouseEvent | React.KeyboardEvent | KeyboardEvent`). `handleClose` checks:
     ```ts
     if (event && 'key' in event && event.key === 'Escape' && event.defaultPrevented) return;
     ```
     First `Escape` closes only the find bar (or an open menu inside the drawer); second `Escape` sees `event.defaultPrevented === false` and closes the drawer cleanly. Mask clicks and header `×` clicks always close immediately.
  4. `MonitorShell.tsx`'s `handleEscape` (`MonitorShell.tsx:447`) already checks `event.defaultPrevented`, so closing a subagent conversation find bar via `Escape` never triggers `route.close()`.
- **Repeat `Cmd+F` / `Ctrl+F`:** `FindShortcutProvider` invokes `winner.onOpenOrFocus(source)` whether `winner.open` is `false` or `true`, calling `event.preventDefault()` and refocusing + selecting `inputRef.current` uniformly across all surfaces.

#### 2. File Viewer Adapter (`FileViewer`, `FileFindBar`, `CodeViewer`, `FileViewerHeader`)

- **Document lifetime & mode transitions (using existing viewer ownership):**
  - Keyed navigation (`FileViewerDrawer` and `FileViewerPage` already key `FileViewer` by link origin/stack, browser `requestId`, or standalone route) naturally unmounts `FileViewer` and `FileFindBar`, resetting local query/step state with zero extra sentinel IDs.
  - Inside `FileViewer`'s existing inspection reconciliation (`FileViewer.tsx:175`, which already distinguishes same-path grant renewal from an in-place `previous?.path !== inspected.path` replacement), close find (`setFindOpen(false)`) when `inspected?.path` changes or inspection errors, preserving an open search across token renewal of the same file.
  - Switching Markdown `Preview` <-> `Raw` keeps `findOpen === true` and `FileFindBar` mounted (retaining `query`, resetting `index = 0`, bumping `navNonce` to highlight and reveal match `1 / M` in the newly active mode).
  - Switching HTML `Raw` -> `Preview` closes find via `closeFind({ restore: false })` (keeping focus on the `Preview | Raw` segmented control) and clears owned highlights.
  - Header trigger (`FileViewerHeader`): rendered only when `copyable` (`text`, `markdown`, `html`), immediately after `Preview | Raw` (when switchable) and before `Copy`, `Download`, `Open in new tab`; disabled with tooltip `'Switch to Raw to find in source'` when `html && mode === 'preview'`; omitted for `image`, `binary`, `pdf`, `oversized`, loading, and error states.
  - Narrow header layout: in `web/src/styles.css`, change `.sf-viewer-name` from `flex: none` to `flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis;` (keeping `.sf-file-type-icon { flex: none; }` separate) so the filename yields before `L<n>` chip collides with `Preview | Raw` and `Find` at 390–430 px.
- **Source view (`CodeViewer.tsx` + lazy `FileFindBar.tsx`, `DEC.05`):**
  - `FileFindBar` memoizes `normalizedLines = useMemo(() => splitNormalizedSourceLines(text), [text])` once per file text, compiles `pattern = compileLiteralPattern(query)` once per query, computes `sourceMatches = searchSourceLines(normalizedLines, pattern)`, and passes `SourceFindIntent` (`{ match: sourceMatches[clampedIndex], nonce }`) up to `CodeViewer` via `FileViewer`. `CodeViewer` never imports `domFind.ts`.
  - Inside `CodeViewer`:
    - Retains sole ownership of locator-centered `origin` and signed `page`.
    - Tracks `handledNonce` and `pendingRevealNonce` refs. When `findIntent && findIntent.nonce !== handledNonce`: records `handledNonce = pendingRevealNonce = findIntent.nonce`, and if `findIntent.match.line` falls outside `[start + 1, end]`, sets `page = Math.floor((findIntent.match.line - 1 - origin) / MAX_VISIBLE_LINES)`.
    - In `useLayoutEffect`: whenever `pendingRevealNonce === findIntent?.nonce` and `findIntent.match.line` is within `[start + 1, end]`, suppresses the default `lineStart`/`scrollTop = 0` scroll and invokes a single `onSourceCommit(table, viewerBody, { match: findIntent.match, pagerHeight, gutterWidth })` callback (clearing `pendingRevealNonce = 0`). On ordinary page commits (manual `Previous`/`Next` or `L<n>` chip jump), invokes `onSourceCommit(table, viewerBody, undefined)` so `FileFindBar` repaints visible highlights on the newly committed page without revealing or overriding reading position!
  - **Viewport-bounded paint (`FileFindBar`):** On `onSourceCommit`, scroll (coalesced via `requestAnimationFrame`), or resize (`ResizeObserver`), reads mounted `tr[data-line]` rows directly from `table.tBodies[0].rows` to find the visible row window (+ overscan), binary-searches `sourceMatches` for hits in that visible line range plus the active match row, materializes ranges via `createRangesForLineElement`, updates `setFindHighlights(ownerId, ...)` while `isForegroundOwner`, and if `revealTarget` was supplied, calls `revealRangeInScrollports(activeRange, [{ scroller: viewerBody, topClearance: pagerHeight, leftClearance: gutterWidth }])`.
- **Markdown Preview (`FileFindBar.tsx` scanning `.sf-file-markdown`):**
  - Collects query-independent readable leaf blocks via `collectReadableBlocks` (`h1, h2, h3, h4, h5, h6, p, li, blockquote, pre, td, th`, excluding ancestor blocks that contain matched child blocks, and skipping `.katex-mathml, button, script, style` while entering `.katex-html` for visual math glyphs).
  - Preserves literal text inside `<pre>`; collapses whitespace runs in prose blocks via `TextRun` back-mapping so phrases across soft line breaks (`mode\nbefore`) and inline `<strong>`/`<code>`/`<a>` highlight exact original text boundaries.
  - Observes `.sf-file-markdown` via `MutationObserver` ONLY while `open && isForegroundOwner` to refresh projected blocks when async KaTeX/diagram embeds replace fallback content (without re-projecting on keystrokes or re-scrolling unexpectedly).
  - Materializes `Range`s only for blocks intersecting the viewport (+ overscan) plus the active match block, and reveals the active match via `revealRangeInScrollports(activeRange, innerPreOrTable ? [{ scroller: innerPreOrTable }, { scroller: viewerBody }] : [{ scroller: viewerBody }])`.

#### 3. Diff Viewer Adapter (`DiffView.tsx` + `DiffFindBar.tsx`, `DEC.03`, `DEC.04`)

- **Extraction:** Keep `Layers`, `Problem`, `previews`, `checkoutReference`, `FileChange`, and `Props` in `Changes.tsx` (now ~370 lines, exporting only names consumed by `DiffView.tsx`), and move `Patch` and `DiffView` into `web/src/components/changes/DiffView.tsx` (~220 lines). `FileViewerDrawer.tsx` imports `DiffView` directly (no outer lazy boundary delaying `fetchDiff`). All `FindBar` and `domFind` imports stay inside lazy `web/src/components/changes/DiffFindBar.tsx`, mounted inside `FindBarBoundary` strictly when `open === true`.
- **Searchability & Header:**
  - `hasTextualDiff = !!query.data && query.data.file.preview === 'text' && (!!query.data.index || !!query.data.worktree)`.
  - `FindTriggerButton` renders at the leading edge of `ViewHeader` `tools` (`[Find] [‹] [›] [↻] | [×]`) only when `hasTextualDiff` (omitted for binary, oversized, conflict, submodule, inaccessible, loading, and error states).
  - `DiffView` is already keyed by `${review.worktree ?? ''}:${review.path ?? ''}` in `FileViewerDrawer`, so stepping to another changed file (`‹` / `›`) automatically resets find state cleanly.
- **Per-section readiness & Shadow DOM traversal:**
  - `Patch` derives each displayed section's renderer kind from `patch.includes('\n@@ ')`, keeps a ref to each plain `<pre class="sf-plain-text">` section, and passes stable memoized `PatchDiff` options containing:
    - `unsafeCSS`: the two `::highlight(sf-find-match)` and `::highlight(sf-find-active)` rules referencing inherited `--sf-find-*` variables;
    - `onPostRender(fileContainer, _instance, phase)`: on `'unmount'`, clears the reported entry for that section if it matches `fileContainer`; on `'mount'` / `'update'`, stores `{ patch, container: fileContainer }` and bumps a single `diffRenderVersion` counter only while `open === true` (avoiding React updates while Find is closed; on opening Find, `DiffFindBar` immediately reads already-reported containers!).
  - `allSectionsReady` is true when every currently displayed hunk section (`index` and/or `worktree`) has `reported[key]?.patch === diff[key]`.
  - While `open && query && !allSectionsReady`: `DiffFindBar` passes `pending={true}` and `total={undefined}` to `FindBar` (suppressing premature `0 / 0` and showing the delayed spinner if slow) and retains pending initial reveal until ready.
  - Once ready (and on `diffRenderVersion` updates while `open && isForegroundOwner`):
    - Collects query-independent blocks in fixed section order (`index`, then `worktree`):
      - Hunk section: `reported[key].container.shadowRoot?.querySelectorAll('[data-line][data-line-type]')` (content lines only, excluding `[data-gutter]`).
      - Plain section: lines/nodes of `pre.sf-plain-text`.
    - Computes `matches = findBlockMatches(blocks, pattern)`, clamps `activeIndex`, paints viewport-bounded `Range`s + active match via `setFindHighlights(ownerId, ...)`, and reveals active match via `revealRangeInScrollports(activeRange, [{ scroller: diffBody }])` (since both `PatchDiff` (`overflow: 'wrap'`) and `.sf-plain-text` wrap lines inside `.sf-diff-body`) strictly on fresh `navNonce` changes (never re-scrolling on theme toggle!).

#### 4. Conversation & Subagent Adapter (`useWorkbenchMemory.ts`, `ConversationFindBar.tsx`, `MonitorShell.tsx`, `DEC.06`)

- **Unified conversation lifetime (`Q9-O1`):**
  - `useWorkbenchMemory` accepts `conversationKey?: string` (`sessionId ? 'session:' + sessionId : taskId ? 'task:' + taskId : undefined`), replacing `findRoute === location.key`.
  - Keeps one `findState` (`{ conversationKey, open, query, selected, request }`); when `conversationKey` changes or `location.state?.memoryJump` arrives (global search jump), resets `findState` atomically.
  - Opening/closing a transcript file link, Files preview, or Diff drawer does not change `conversationKey`, so `open`, `query`, `selected`, and `request` stay preserved and consistent.
  - Registers `useFindSurface({ active: view.managed && !view.covered && !search, searchable: view.managed, open: findOpen, containerRef: view.streamContainerRef, onOpenOrFocus, onClose })`, passing `isForegroundOwner` into `ConversationFindBar`.
  - Keeps `Ctrl+K` / `Cmd+K` handling inside `useWorkbenchMemory` unchanged; removes `Ctrl+F` / `Cmd+F` from `useWorkbenchMemory`'s `window` listener.
- **Two-tier mounted-row + landed-entry highlighting (`Q8-O1`):**
  - Both `History.tsx` and `TranscriptView.tsx` mark rendered entry wrappers with `data-find-row` so mounted-row highlighting works identically across main chats and subagent transcripts (fixing the `[data-member]` absence in `History.tsx`).
  - `ConversationFindBar` receives controlled `query`, `selected`, `onQueryChange`, `onSelectedChange`, `isForegroundOwner`, `field`, `landing`, `taskId`, `sessionId`, `onMatch`, `onClose`, and renders `<FindBar minChars={3} activeIndex={index} total={activeQuery ? total : 0} pending={fetching} error={error?.message} onSubmit={...} ... />`.
  - While `isForegroundOwner` is `false` (covered by drawer/board/modal): disconnects its stream `MutationObserver` and calls `clearOwnedHighlights(ownerId)` (leaving query/landing state intact).
  - While `isForegroundOwner` is `true` and `activeQuery` is valid (`>= 3` chars):
    - Uses shared `compileLiteralPattern(activeQuery)` and `domFind` to collect subtle `sf-find-match` ranges across mounted `[data-find-row]:not(.sf-memory-landed)` rows (skipping `time, summary, [aria-hidden="true"]`) and `sf-find-active` ranges inside `.sf-memory-landed` (when `landing?.findQuery === activeQuery`);
    - Calls `setFindHighlights(ownerId, nonActiveRanges, activeRanges)` (iterative `Highlight.add`);
    - Runs bounded payload reveal (`revealRangeInScrollports` over `[payloadScroll, transcriptScroller]`) at most once per `landing.token` after `historyPlacementAttribute === String(token)` (never re-scrolling on regaining foreground ownership after closing a drawer).
- **CSS cleanup:** Retire `web/src/components/memory/conversation-find.css`; move `[data-find-match] .sf-payload-fade { display: none; }` into `web/src/components/ui/BoundedPayloadBlock.css`.

### Verification Plan

- **Unit & Integration Tests (Vitest, jsdom):**
  - `FindShortcutContext.test.tsx`: active/coverage exclusivity, drawer loading/error/non-textual gaps keeping `base` blocked via `streamCovered`, non-modal shell coverage (`active: false`), blocking modal above drawer (`Copy manually` / diagram modal) vs drawer's own `aria-modal="true"`, visible `[role="menu"]` Escape priority, repeat `Cmd+F` refocus, single-dismissal `Escape` + `defaultPrevented`, and `isForegroundOwner` handoff.
  - `FindBar.test.tsx`: centralized status rendering (`min 3`, `pending` delayed spinner, `total === undefined`, `0 / 0`, `N / M`, error alert, `Enter`/`Shift+Enter` `onSubmit`, `×` `onClose`).
  - `domFind.test.ts`: shared `compileLiteralPattern`, cross-node inline `<span>` ranges, query-independent projection with collapsed-whitespace `TextRun` start/end boundary accuracy, iterative `Highlight.add` with > 100k ranges (no `RangeError`), owner-scoped highlight cleanup, and 2D inner-to-outer `revealRangeInScrollports`.
  - `highlight.test.ts`: `searchSourceLines` with exact UTF-16 offsets (including multi-code-unit case folds like `İhost`), regex metacharacters, CRLF/CR/trailing newline, and empty/1-char queries.
  - `CodeViewer.test.tsx`: cross-page find with displaced locator (`#L2410` -> negative page -> page 0 -> page 2), `L14` selection preservation, manual `Previous`/`Next` and chip jump not bouncing back on unchanged `nonce`, repaint after manual page turn at `scrollTop === 0`, and gutter number exclusion.
  - `FileViewer.test.tsx` & `FileViewerDrawer.test.tsx`: Markdown `Preview` <-> `Raw` query preservation, KaTeX `.katex-html` vs `.katex-mathml`, real diagram source fallback, HTML `Preview` disabled button + `Raw -> Preview` focus-preserving close, keyed & in-place path reset, same-path token-renewal preservation, and `Escape` closing find before drawer.
  - `DiffView.test.tsx`: Staged + Unstaged combined count, mixed plain/hunk sections, out-of-order `onPostRender`, open after already hydrated, refresh replacing/removing a section, theme repaint without jump, file-step reset, and non-textual diff omission.
  - `ConversationFindBar.test.tsx` & `workbenchMemory.test.tsx`: updated repeat-`Cmd+F` refocus contract, conversation find persistence across transcript-link / Files / diff drawer open+close without split-brain empty input, and mounted-row subtle tint (in both `History` and `TranscriptView`) + landed-entry active highlight alongside authoritative entry count.
- **Build & Real-Browser Verification (Playwright Chromium):**
  - `task build-web` passes cold-load Brotli budgets (`<= 140 KiB` entry, `<= 550 KiB` total) and deferred CSS/module checks (`.sf-findbar`, `FindBar.tsx`, `domFind.ts`, `FileFindBar.tsx`, `DiffFindBar.tsx`).
  - Real Chrome checks verifying: native `page.keyboard.press('Escape')` single-layer dismissal in AntD `<Drawer>` (with input, gutter, button, and body focus); `@pierre/diffs` Shadow DOM highlight painting in dark/light themes; 2D reveal on wide source lines and Markdown `<pre>`/`<table>`; sticky `.sf-source-pages` unobstructed below `.sf-findbar`; representative large/dense file timing (5,000+ lines, dense 2,000-row 2 MiB JSON-lines, and a concentrated long single line to observe behavior); and narrow `390–430px` `FileViewerHeader` zero overlap with `L120-180` + `Preview | Raw` + `Find`.

## Performance and Resource Considerations

- **Cold startup bundle:** Eager additions are strictly `FindShortcutContext.tsx`, `FindTrigger.tsx` (CSS-free), `data-find-row` attributes, and 6 CSS custom property lines in `styles.css` + 4 lines in `ViewHeader.css`. `FindBar.tsx`, `FindBar.css`, `domFind.ts`, `FileFindBar.tsx`, and `DiffFindBar.tsx` stay deferred until first `open === true`. Post-change cold-load bytes are verified against the existing 140 KiB entry / 550 KiB total Brotli policy via `task build-web`.
- **Large & dense files:** Exact full-document totals are computed over cached normalized lines without building DOM nodes. `Range` materialization uses iterative `Highlight.add` (avoiding `RangeError` from variadic spread) and filters by visible viewport rows/blocks (+ overscan) plus the active match. Note an explicit boundary: row/block filtering bounds work across ordinary multi-line files and diffs, whereas a degenerate file concentrating tens of thousands of matches inside a single unwrapped line or single `<pre>` block still materializes ranges for that mounted row/block; real browser timing on both multi-line dense files and a concentrated single line will be checked during implementation before considering any speculative sub-line virtualization.
- **Idle/background overhead:** Covered surfaces disconnect `MutationObserver`s and skip DOM scans until regaining foreground ownership; `DiffView` ignores `onPostRender` invalidation bumps while Find is closed.

## Rollout and Data Migration

- No backend deployment ordering, database migration, or configuration migration is required.
- Rebuilding embedded Web Workbench assets via `task build-web` / `task build` ships the entire feature atomically.
- Rollback is a standard Git revert of the frontend commit with zero persistent state impact.

## Security Considerations

- No new trust boundaries, API endpoints, authentication tokens, or storage writes are introduced.
- `HtmlPreviewFrame` retains `sandbox="allow-scripts"` (opaque origin, no `allow-same-origin`); in-view find never bridges into or queries rendered HTML iframe DOM.
- All highlight painting uses browser `Range` + `CSS.highlights` without `innerHTML` rewriting or script injection.

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Viewport-bounded `Range` materialization (`FileFindBar`, `DiffFindBar`):* Justified by direct Chrome measurements on a 2 MiB dense file (`310,000` hits for `'e'` threw `RangeError` on spread and took ~90 ms on naive range creation); bounding paint to visible rows/blocks + active match preserves exact full-document totals without Web Workers or arbitrary hit caps.
  - *Query-independent block projection with compact `TextRun` back-mapping:* Avoids re-walking DOM on every keystroke and avoids per-character offset arrays on unchanged prose, while accurately matching Markdown phrases across soft breaks (`mode\nbefore`) and inline formatting.
  - *Single `FindShortcutProvider` + `handleClose` `defaultPrevented` guard:* Directly fixes the Chrome-verified AntD Portal Escape double-dismissal bug and replaces ad-hoc `window` listeners with one authoritative owner.
  - *Simplifications applied from audit:* Removed `CodeViewer`'s redundant slice mirror/counter (`FND.01`), replaced per-section diff `kind`/`ready`/`epoch` state with `onPostRender` `{ patch, container }` tracking (`FND.02`), separated query-independent block projection from matching (`FND.03`), removed test-only providerless `hasProvider`/`handleLocalEscape` paths (`FND.04`), replaced lowercase+clamp matching with shared escaped-literal `RegExp` on cached lines (`FND.05`), centralized count/guidance/spinner derivation inside `FindBar` (`FND.06`), dropped `docIdentity` sentinel in favor of existing keyed viewer lifetime (`FND.07`), dropped speculative Shadow-DOM horizontal scroller discovery (`FND.08`), dropped extra `changes/shared.tsx` barrel (`FND.09`), shared one `isVisibleElement` helper (`FND.10`), dropped dead `.sf-embed-actions` selector (`FND.11`), and dropped the redundant `'drawer-barrier'` role / 3-tier rank table from `DEC.01` in favor of `MonitorShell`'s existing `streamCovered` flag (`QST.01`).
- **Overall assessment:** Every retained mechanism serves an approved requirement or verified runtime constraint with zero redundant mirrors, test-only branches, or speculative abstractions.
- **Implementation discretion:**
  - Exact overscan margin (e.g., 30–50 rows or 1 viewport height) for viewport-bounded range materialization.
  - Internal helper decomposition inside `domFind.ts`.
  - Whether platform shortcut tooltips render `⌘F` on macOS vs `Ctrl+F` elsewhere or stay uniform `(Ctrl+F)` matching existing `TopBar` (`Ctrl+K`) and `MonitorShell` (`Ctrl+F`) conventions.

## Open Questions

No open questions remain.

## References

- [Problem Statement](problem.md) - Approved problem definition (`PRM.01`, `PRM.02`)
- [Terms and Definitions](terms.md) - Feature terminology
- [Product Requirements Document](prd.md) - Approved functional and non-functional requirements (`FRQ.01`–`FRQ.06`, `NRQ.01`–`NRQ.03`)
- [Critical Scenarios](scenarios.md) - Approved EARS verification scenarios
- [Conceptual UI Mockup](mockup.html) - Approved interactive dark/light desktop/narrow UI mockup
- [Architecture](architecture.md) - Approved system architecture and decisions (`DEC.01`–`DEC.06`)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md) - Canonical Workbench quiet-chrome and header rules
- [Session Memory and Search PRD](../session-memory-and-search/prd.md) - Prior conversation find specification (`FRQ.08` repeat-shortcut clause superseded by `FRQ.02`)
