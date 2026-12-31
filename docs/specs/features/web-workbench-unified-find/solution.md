# Technical Solution: Unified In-View Find Across Web Workbench (`RM53`)

## Problem Statement

See the upstream specifications:

- [Problem Statement](problem.md) (`PRM.01`, `PRM.02`, `PRB.01`–`PRB.05`)
- [Terms and Definitions](terms.md)
- [Product Requirements Document](prd.md) (`FRQ.01`–`FRQ.06`, `NRQ.01`–`NRQ.03`)
- [Critical Scenarios](scenarios.md)
- [Architecture](architecture.md) (`DEC.01`–`DEC.06`)
- [RM64 Unified Code Contour Architecture](../web-workbench-file-editing/architecture.md)

This technical solution implements **`RM53`** on top of the unified `CodeMirror 6` code surface established in `RM64`, entirely within the Web Workbench frontend (`web/src/`) with zero backend API changes, zero SQLite migrations, and zero new npm dependencies.

## Proposed Solution

Implement one shared in-view find subsystem (`web/src/components/find/`) split across the cold-load boundary:

1. **Eager arbitration & triggers (`FindShortcutContext.tsx`, `FindTrigger.tsx`):** Mounted once in `App.tsx`, routing `Cmd/Ctrl+F` (including when focus is inside `CodeMirror 6`), enforcing explicit foreground `Escape` dispatch coordinated with `MonitorShell`, `CenterInspectionStage`, `DiffViewerPage`, and `hasVisibleOverlayPopup()`, tracking foreground highlight ownership, and rendering `FindTriggerButton` + `FindBarBoundary` (mounting lazy surface bars strictly when `open === true`).
2. **Lazy canonical bar & dual match engines (`FindBar.tsx`, `FindBar.css`, `codeFind.ts`, `domFind.ts`):**
   - `codeFind.ts` attaches a `CodeMirror 6` **`ViewPlugin`** (reacting to `docChanged || viewportChanged || findStateChanged`) across both `CodeSourceSurface` (`FileViewer` source) and `CodeDiffSurface` (`DiffView` `Split` and `Unified`), computing compact full-document matches on query/doc/chunk changes (never rescanning on `Word wrap` layout repaints!), painting two-tier `Decoration.mark` ranges strictly within `view.visibleRanges`, and calling the renderer-owned `revealMatch` method on `CodeSourceSurface` / `CodeDiffSurface` (handling Split sibling alignment, collapsed unchanged context expansion, and deleted-chunk reveal + `CSS.highlights` widget repainting).
   - `domFind.ts` handles query-independent `ProjectedBlock` / `TextRun` scanning, viewport-bounded iterative `CSS.highlights`, and two-axis `revealRangeInScrollports` for Markdown Preview, plain non-hunk `<pre>` metadata patches, and Conversations.
3. **Thin surface adapters** in `FileViewer` (`FileFindBar.tsx`), `DiffView` (`DiffFindBar.tsx`), and Conversations (`useWorkbenchMemory.ts`, `ConversationFindBar.tsx`, `MonitorShell.tsx`).

### Folder structure

```txt
- web/src/
  - App.tsx                                 (existing) Wrap router inside <FindShortcutProvider>
  - styles.css                              (existing) Add --sf-find-match-bg, --sf-find-active-bg, --sf-find-active-fg tokens (dark/light)
  - components/
    - find/                                 (new) Shared unified in-view find subsystem
      - FindShortcutContext.tsx             (new, eager) Tree-scoped Cmd+F / foreground Escape / paint arbitration
      - FindTrigger.tsx                     (new, eager) FindTriggerButton, FindBarBoundary, useFindFocus
      - FindBar.tsx                         (new, lazy) Canonical floating find bar presentation
      - FindBar.css                         (new, lazy) Deferred .sf-findbar, .sf-find-viewport clearance, .sf-cm-find-*, ::highlight rules
      - codeFind.ts                         (new, lazy) Shared CM6 ViewPlugin visible-range decorator & Split/Unified diff scanner
      - domFind.ts                          (new, lazy) Escaped-literal matcher, ProjectedBlock/TextRun, owner-scoped CSS.highlights, 2D reveal
    - fileviewer/
      - FileViewer.tsx                      (existing, lazy) Wires find open state, useFindSurface, CM6 find extension, lazy FileFindBar
      - FileViewerHeader.tsx                (existing, lazy) Places FindTriggerButton in Priority+ header (disabled + tooltip on HTML Preview)
      - FileFindBar.tsx                     (new, lazy) Bridges FindBar to codeFind (source mode) and domFind (Markdown Preview)
    - changes/
      - DiffView.tsx & DiffViewerPage.tsx   (existing, lazy) Wires find open state, useFindSurface (deactivated while narrow Changes overlay open), FindTriggerButton, lazy DiffFindBar
      - DiffFindBar.tsx                     (new, lazy) Bridges FindBar to codeFind across all diff sections and domFind for plain <pre> patches
    - memory/
      - ConversationFindBar.tsx             (existing, lazy) Thin server-backed adapter over FindBar & domFind
      - conversation-find.css               (removed) Retired into FindBar.css and BoundedPayloadBlock.css
    - shell/
      - useWorkbenchMemory.ts & MonitorShell.tsx (existing, eager) Per-conversation find lifetime, useFindSurface base registration, explicit Escape dispatch, FindTriggerButton
    - transcript/
      - History.tsx & TranscriptView.tsx    (existing, eager) Add data-find-row attribute on entry wrappers
    - ui/
      - SearchIcons.tsx & ViewHeader.css    (existing, eager) Rename FindInConversationIcon -> FindInViewIcon; add pressed state
      - BoundedPayloadBlock.css             (existing, eager) Host retired [data-find-match] .sf-payload-fade rule
- web/build/
  - startupPolicy.ts                        (existing) Add FindBar.tsx, codeFind.ts, domFind.ts, FileFindBar.tsx, DiffFindBar.tsx to deferredModules; keep .sf-findbar deferred
```

### Data Models

- **`FindSurfaceConfig` (`FindShortcutContext.tsx`):** `{ active: boolean; searchable: boolean; open: boolean; containerRef?: RefObject<HTMLElement | null>; onOpenOrFocus: (invoker: HTMLElement | null) => void; onClose: () => void }`.
- **Compact Code Match Index (`codeFind.ts`):** Compact packed offsets (`sectionIndex`, `side: 'doc' | 'a' | 'b' | 'deleted'`, `from`, `to`, plus optional `chunkIndex` for unified deleted chunks) stored alongside plain `<pre>` `BlockMatch` entries in one visual top-to-bottom ordering across sections without materializing DOM ranges or heavy per-hit objects for off-screen occurrences.
- **`ProjectedBlock` & `BlockMatch` (`domFind.ts`):** Query-independent DOM block projection with `literal` and contracted `space` `TextRun` entries for Markdown Preview, plain `<pre>` metadata patches, and Conversations.
- **`ConversationFindState` (`useWorkbenchMemory.ts`):** `{ conversationKey: string; open: boolean; query: string; selected?: number; request?: MemoryJump }`.

### Programming Interfaces

- **`FindShortcutProvider` / `useFindSurface(config)` / `tryCloseForegroundFind()` (`FindShortcutContext.tsx`):** Provided by `App.tsx`; consumed by `useWorkbenchMemory`, `FileViewer`, `DiffView`, `MonitorShell`, and `DiffViewerPage` (enabling deterministic Escape dispatch rather than listener-order races).
- **`FindTriggerButton` / `FindBarBoundary` / `useFindFocus` (`FindTrigger.tsx`):** Consumed by `MonitorShell`, `FileViewerHeader`, `FileViewer`, and `DiffView`.
- **`FindBar` (`FindBar.tsx`):** Presentational component centrally deriving `min 3`, delayed spinner (`useDelayedValue`), `N / M` or `0 / 0` status, disabled steppers, `Enter`/`Shift+Enter` submit, and guarded auto-focus.
- **`createCodeFindPlugin` / `scanSourceMatches` / `scanDiffMatches` (`codeFind.ts`):** Attaches via `RM64`'s composable `extensions` prop and calls the renderer-owned `revealMatch` handle on `CodeSourceSurface` / `CodeDiffSurface`.
- **`compileLiteralPattern` / `collectReadableBlocks` / `findBlockMatches` / `setFindHighlights` / `clearOwnedHighlights` / `revealRangeInScrollports` (`domFind.ts`):** Shared literal matcher and DOM highlight/reveal utilities.

### Contracts

- **Theme Tokens & Highlight Styling (`web/src/styles.css`, `FindBar.css`):**
  - Dark: `--sf-find-match-bg: rgba(210, 153, 34, 0.28);`, `--sf-find-active-bg: #d29922;`, `--sf-find-active-fg: #0d1117;`.
  - Light: `--sf-find-match-bg: rgba(212, 167, 44, 0.32);`, `--sf-find-active-bg: #b4690e;`, `--sf-find-active-fg: #ffffff;`.
  - Applied identically to `.sf-cm-find-match` / `.sf-cm-find-active` (`codeFind.ts`) and `::highlight(sf-find-match)` / `::highlight(sf-find-active)` (`domFind.ts`).
- **Pinned Viewport Clearance (`FindBar.css`):**
  - `.sf-find-viewport.sf-has-find` reserves `padding-top: 42px;` outside the scrolling CM6 / Markdown container so `.sf-findbar` (`position: absolute; top: 5px; right: 16px; z-index: 6;`) stays pinned while scrolling and never obscures line 1 or sticky chrome.
- **Startup Bundle Policy (`web/build/startupPolicy.ts`):**
  - Keeps `.sf-findbar` in `deferredCssSelectors` and adds `FindBar.tsx`, `codeFind.ts`, `domFind.ts`, `FileFindBar.tsx`, and `DiffFindBar.tsx` to `deferredModules`.

### Behavior and Configuration

#### 1. Shortcut Arbitration & Deterministic Foreground `Escape` (`DEC.01`, `DEC.02`)
- `FindShortcutProvider` resolves the single active foreground surface (`active: true`):
  - `MonitorShell` sets conversation `active: view.managed && !view.covered && !searchOpen && !projectDialog` (covering `CenterInspectionStage`, `WorkspaceBoardOverlay`, and narrow sidebars).
  - `FileViewer` and `DiffView` set `active: exposed && !shellOverlayCovering` (where `DiffViewerPage` passes `exposed: !narrowChangesOpen`).
- Yields `Cmd/Ctrl+F` to any visible unrelated `[aria-modal="true"]` modal above the active surface; otherwise intercepts `Cmd/Ctrl+F` **even when focus is inside a `CodeMirror 6` editor** and invokes `onOpenOrFocus(invoker)`. If `searchable: false`, stops without falling through to covered conversations.
- Deterministic `Escape` dispatch via shell/standalone owners:
  1. If `event.defaultPrevented`, `event.isComposing`, or `hasVisibleOverlayPopup()` (`BlamePopover`, context menu, dropdown, popconfirm), yield so the popup handles it.
  2. If a top-level overlay (Board / floating sidebar / standalone Changes drawer) covers the workspace, dismiss that overlay first (any covered FindBar underneath is already `active: false`).
  3. Otherwise call `tryCloseForegroundFind()`: if the foreground surface has `open === true`, prevent default, close only the find bar, and restore focus safely (working even when keyboard focus is inside a `CodeMirror 6` editor!).
  4. Otherwise continue to center full-width focus and inspection `Back` (consulting `DirtyGuardContext`).

#### 2. `FileViewer` Adapter (`FileFindBar.tsx` + `codeFind.ts` / `domFind.ts`)
- **Source view (`CodeSourceSurface`):**
  - Attaches `createCodeFindPlugin()` via `CodeSourceSurface`'s `extensions` prop strictly while `findOpen === true`.
  - Scans `view.state.doc.iterLines()` with `compileLiteralPattern(query)` on query change or `tr.docChanged` (live editing from `RM64`); `ViewPlugin.update` repaints `Decoration.mark` ranges strictly over `view.visibleRanges` (plus the active match) whenever `docChanged || viewportChanged || findStateChanged`—ensuring highlights never vanish on scroll and `Word wrap` never rescans the full file.
  - Stepping (`Enter`/`Shift+Enter`/`‹`/`›`) calls `CodeSourceSurface`'s `revealMatch(from, to)` (two-axis scroll with top clearance below `.sf-findbar` and horizontal clearance past sticky gutters) without modifying `selectedRange` (`L<n>`).
- **Markdown Preview (`domFind.ts`):**
  - Scans `.sf-file-markdown` leaf blocks via `collectReadableBlocks` (literal `<pre>`, whitespace-collapsed prose `TextRun`s, `.katex-html` included, `.katex-mathml` excluded), observing async embed completions only while `open && isForegroundOwner`, painting viewport-bounded `CSS.highlights`, and revealing inner horizontal scrollers before `.sf-viewer-body`.
- **Mode & file transitions:**
  - Markdown `Preview <-> Raw` keeps `findOpen === true` and `query` intact, re-evaluating against the active mode (reflecting live draft text in both modes when dirty).
  - HTML `Raw -> Preview` closes find via `closeFind({ restore: false })` without stealing focus from `Preview | Raw`; `FileViewerHeader` keeps Find visible as focusable disabled with tooltip `Switch to Raw to find in source`.
  - Navigating to another file resets find cleanly (same-path grant renewal or self-save echo preserves active search).

#### 3. `DiffView` Adapter (`DiffFindBar.tsx` + `codeFind.ts` + `domFind.ts`)
- **Multi-section scanning:** Iterates rendered `DiffView` sections in visual order (`Staged`, then `Unstaged`/`Untracked`, or `Committed`/`Commit`):
  - **`Split` (`MergeView`):** Uses `CodeDiffSurface`'s side/chunk snapshot (`a` changed deletion chunks + `b` full lines interleaved in visual chunk order so unchanged context is counted once, never twice). Editing side `b` re-evaluates both `b` and updated chunk mapping on `a`.
  - **`Unified` (`unifiedMergeView`):** Interleaves `view.state.doc` matches with deleted-chunk matches from `getChunks(state)` / `getOriginalDoc(state)` in visual top-to-bottom order.
  - **Wholly deleted file in `Unified`:** Searches the virtualized read-only `EditorView` directly.
  - **Plain metadata patch (`<pre class="sf-plain-text">`):** Uses `domFind.ts` block matching in the same combined `N / M` order.
- **Renderer-owned reveal & repaint (`CodeDiffSurface.revealMatch`):**
  - Scrolls the target side (`a` or `b` in Split, keeping sibling alignment intact) or unified `EditorView` with top/left clearance.
  - If the active match lies inside a collapsed unchanged range and exact fold-start coordinates are unavailable through public CM6 APIs, expands unchanged context via `CodeDiffSurface`'s supported `MergeView.reconfigure` / `Compartment` toggle cleanly (never touching private widget DOM).
  - For hits inside `.cm-deletedChunk` widgets (including large elided partial deletions), reveals via supported renderer expansion or original-side reveal and repaints visible deleted-chunk ranges via owner-scoped `CSS.highlights` after reveal/scroll recycling.
- **Live updates vs. wrap:** Working-tree edits (`RM64`), `Split <-> Unified` switches, and `Refresh` rescan matches; `Word wrap` keeps current matches/index intact and repaints visible marks and reveal geometry only. Stepping to another changed file (`‹` / `›`) resets find state cleanly.

#### 4. Conversation Adapter (`useWorkbenchMemory.ts` + `ConversationFindBar.tsx`)
- Preserves server-backed `/memory/find` search (`min 3`, 180 ms debounce, 200-entry pages, newest-first initial selection, Enter flush, delayed spinner, inline error alert, bounded payload reveal).
- Unifies `{ conversationKey, open, query, selected, request }` by conversation identity across `CenterInspectionStage` open/close, pausing highlight paint while covered and restoring without re-jumping on return.
- Paints mounted `[data-find-row]:not(.sf-memory-landed)` rows with `sf-find-match` and `.sf-memory-landed` with `sf-find-active` via `domFind.ts`.

### Verification Plan

- **Vitest (`npm --prefix web test`):**
  - `FindShortcutContext.test.tsx`: `CenterInspectionStage` coverage over conversations, `CodeMirror 6` focused `Cmd/Ctrl+F`, standalone `DiffViewerPage` narrow overlay exclusion, foreground `Escape` ordering (`BlamePopover` / menu -> active `FindBar` vs. covering Board/sidebar -> center focus -> `Back`), repeat `Cmd/Ctrl+F` refocus, highlight ownership handoff.
  - `FindBar.test.tsx`: status derivation (`min 3`, delayed spinner, `0 / 0`, `N / M`, error alert, `Enter`/`Shift+Enter`, `×`).
  - `codeFind.test.ts`: full-file virtualized scan, `ViewPlugin` viewport-scroll repainting, wrap repaint without rescanning/resetting active index, live edit count updates, `Split` unchanged deduplication + sibling chunk refresh when `b` changes, `Unified` deleted-chunk interleaving, collapsed-match reveal.
  - `domFind.test.ts`: `compileLiteralPattern`, `TextRun` collapsed whitespace boundaries, viewport-bounded `Range` materialization, owner-scoped cleanup, plain `<pre>` patch search, 2D `revealRangeInScrollports`.
  - `FileViewer.test.tsx`, `DiffView.test.tsx`, `DiffViewerPage.test.tsx`, `ConversationFindBar.test.tsx`, `workbenchMemory.test.tsx`: end-to-end surface integration.
- **Build & Real-Browser Verification (`task build-web`, Playwright Chromium):**
  - Verifies cold-load Brotli budgets (`<= 140 KiB` entry, `<= 600 KiB` total) and deferred module/CSS isolation empirically.
  - Verifies in Chromium (dark & light themes, desktop & narrow `430px`): actual highlighted text, viewport clearance, sticky gutter clearance, scroll repainting, `Split` sibling alignment, collapsed-match reveal, large partial deletion reveal, plain `<pre>` + code combined search, dense 2 MiB 1-character query responsiveness, and full `Escape` cascade.

## Performance and Resource Considerations

- Zero backend cost; zero startup CSS added; eager arbitration/trigger footprint verified empirically against the `140 KiB` / `600 KiB` Brotli startup policy via `task build-web`.
- `codeFind.ts` bounds `Decoration.mark` creation strictly to `view.visibleRanges` plus the active match via `ViewPlugin`, avoiding per-occurrence DOM allocations on dense 1-character queries over 2 MiB files.
- `domFind.ts` bounds `Range` materialization to viewport blocks plus the active match and pauses `MutationObserver`s while covered.

## Release Process and Data Migration

No backend deployment steps, SQLite migrations, or configuration changes required. Ships atomically via `task build-web`.

## Security Considerations

No new trust boundaries, API endpoints, or persistent writes. `HtmlPreviewFrame` remains sandboxed (`sandbox="allow-scripts"`).

## Overengineering and Overspecification Considerations

- **Complexity:** Reusing `RM64`'s unified CM6 engine eliminates legacy pagination math, Shadow DOM probing, and duplicate search engines while `ViewPlugin` + renderer-owned reveal directly close verified virtual-viewport and diff-chunk failure modes.
- **Overall assessment:** Minimal, cohesive design with zero speculative toggles or duplicate contracts.
- **Implementation discretion:** Exact viewport overscan margin in `domFind.ts`, exact reveal padding pixels, and internal helper decomposition inside `codeFind.ts`.

## Open Questions

No open questions remain (`RM53` depends on `RM64`).

## References

- [Problem Statement](problem.md)
- [Terms and Definitions](terms.md)
- [Product Requirements Document](prd.md)
- [Critical Scenarios](scenarios.md)
- [Architecture](architecture.md)
- [RM64 Unified Code Contour Architecture](../web-workbench-file-editing/architecture.md)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
