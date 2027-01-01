# Technical Solution: Unified Web Workbench Navigation History (ISS.60)

## Problem Statement

See [problem.md](problem.md), [prd.md](prd.md), and [scenarios.md](scenarios.md). Backward compatibility for internal URL query shapes and router `location.state` is not required.

## Proposed Solution

Replace all four divergent navigation/inspection stacks (`useCodeHistory` + `SymbolBack`, `useFileBrowser` preview stack, `MonitorShell` local `hostedReview` state, and `useReview` `reviewDepth`/`fileDepth` counters) with **one browser-backed navigation history architecture** hosted in the stable root data-router layout (`App.tsx` `RootLayout`).

Five cohesive mechanisms deliver the requirements cleanly without duplicate state machines:

1. **Root-Scoped Navigation Trail & Minimal Visit State (`web/src/state/navigationHistory.ts` + `NavigationHistoryContext.tsx`):**
   - Every committed visit carries only `{ visitId: string; reveal?: NavigationReveal }` under `location.state.nav` (orthogonal to `memoryJump` and `lifecycleRequest`).
   - A bounded, tab-local `NavigationTrail` (stored inside the root `NavigationHistoryProvider` and mirrored best-effort to `sessionStorage`) tracks ordered committed visits `{ visitId, routeKind, ownerKey, taskKey, isSession, isInspection, isStandaloneGrant, standaloneDiffKey }` plus active `cursor`.
   - **Mount & reload hydration:** When `location.state?.nav?.visitId` matches an entry at `idx` in hydrated `trail`, trim only unverified **predecessors** beyond `currentIndex` (from an injected browser-bounds adapter reading `window.navigation?.currentEntry?.index`), retaining matching **forward** entries so reloading at slot 0 after `Close` preserves browser `Forward` ancestry! When `visitId` is absent (initial untagged cold URL), seed a fresh `visitId` once via state-preserving `REPLACE` (retaining pathname, search, hash, and unrelated state, without running arrival commands) so later `PUSH -> Back` matches the real visit ID. When `visitId` is absent/unmatched (or a single-entry duplicated tab reports zero predecessors and no forward trail), normalize to `[current], cursor = 0`.
   - **`PUSH`, preference `REPLACE`, semantic `REPLACE`, and `POP`:**
     - `PUSH` truncates forward entries after `cursor`, appends the new `visitId`, and prunes position snapshots to live trail IDs.
     - Preference `REPLACE` (`panel`, `tab`, Hosted Review pair) keeps the **exact same `visitId`**, preserving `reveal` ONLY if `visitId` has not yet been acknowledged in `consumedReveals` (and omitting `reveal` once consumed so panel/tab swaps never replay jumps).
     - Semantic `REPLACE` (cold fallback, deleted task/project redirect, cold multi-file transcript trim) assigns a fresh `visitId` and overwrites `trail[cursor]` in place while keeping forward entries intact, so revisiting a forward entry dynamically recomputes its true depth and verified anchor!
     - `POP` looks up incoming `visitId` in `trail` and sets `cursor` (or re-anchors safely at `[current], cursor = 0` on an unknown `POP`).
   - **Inclusive root-close & live bounds:** Every Workbench screen above the main task or project window (Subagent Detail `SessionHeader`, `FileViewer`, `DiffView`, `HostedReviewView`, starting from depth 1) always shows both `← Back` (single-step history back) and `× Close` (close all stacked sessions and inspections straight back to the main `/tasks/:taskId` or `/projects/:projectKey` screen). The root-close anchor scan walks offsets `0..maxBack` **inclusively** across contiguous sessions and inspections belonging to the same root task/project (`rootOwnerKey`), returning `rootClosePopOffset` when a verified matching non-session, non-inspection main task/project entry precedes the run (else `null`, falling back to `PUSH` when `canStepBack` or semantic `REPLACE` on cold root). Numeric traversal actions (`back`, `closeToRoot`, `returnToParentTask`) re-evaluate the live browser-bounds adapter immediately before calling `navigate(-offset)` so asynchronous browser history eviction never causes a no-op traversal.
   - **One-shot push commands:** Commands such as `Open in Files` desktop dock open, sidebar project reveal, task Rename/Focus activation, and launch receipt acknowledgment (`work.local.created === taskId`) are staged in an in-memory `pendingCommandRef` bound to `targetVisitId` and executed **only** when that exact `targetVisitId` commits via `PUSH` (never replayed on `POP`, hydration, or preference `REPLACE`, and discarded on blocker cancellation).

2. **Single-Gate Transactional Dirty Guard (`web/src/state/DirtyGuardContext.tsx`):**
   - `RouterBlockerBridge` (`useBlocker`) is the single authorization gate for ALL router transitions (`PUSH`, `REPLACE`, `POP`), using one pure `navigationDocumentKey(location)` comparator: staying on the same pathname with identical `navigationDocumentKey` is non-destructive across `PUSH`, `REPLACE`, and `POP` (preserving live edits and never prompting); any document change or pathname change with dirty `routeOnly` Project Settings blocks cleanly. No test-only `hasRouterBlocker` production branch is exported; affected navigation tests migrate to `createMemoryRouter` + root layout.
   - When multiple dirty handlers are endangered simultaneously (e.g., open file/diff plus `routeOnly` Project Settings when leaving a project route), the guard presents **one combined leave decision** (`Save all` / `Discard all` / `Cancel`) covering all endangered drafts: `Cancel` discards zero drafts, `Discard all` discards all endangered drafts only when confirmed for the live decision, and `Save all` saves all endangered drafts and proceeds only if every save succeeds cleanly (keeping acknowledged disk/API writes saved on partial failure while suppressing competing `ProjectSettings` `setParams` tab switches while blocked/previewing).
   - **Blocker supersession safety:** Each blocked transition owns a monotonic `decisionId`. When a new `blocker` state supersedes an open modal (blocked -> blocked) or resets, the obsolete modal destroys immediately and its `decisionId` invalidates; `Discard`, post-`await Save`, `proceed()`, and `reset()` all verify live decision ownership and `blocker.state === 'blocked'`. Closing/Escape is disabled while `saving === true`.
   - Explicit preflight `confirmNavigation` is reserved strictly for non-router mutations: `ChangesPanel.setFileScope` **only when `review.inspection?.kind === 'diff'`** (filtering Changes while an unrelated file is dirty never prompts!) and destructive task/project deletion.

3. **Canonical Document Identity, Shared Markdown Fragment Interception & Live Editor Preservation (`web/src/markdown/`, `web/src/components/fileviewer/`, `internal/usecase/webfile/service.go`):**
   - Minimal 3-line root-cause fix in `internal/usecase/webfile/service.go`: `documentLinks(origin, currentPath, currentToken, markdown)` reuses `currentToken` when the lexically resolved `ref.Path == currentPath` (exact resolved-path equality without extra filesystem symlink walks; symlink aliases remain distinct safe grants).
   - **Shared Markdown fragment handling (`web/src/markdown/render.ts` + `Markdown.tsx`):** `render.ts` stamps deterministic document-local slug attributes (`data-sf-heading="<slug>"` with `-1`, `-2` disambiguation, avoiding global DOM ID collisions) on Markdown headings. `Markdown.tsx` (shared by BOTH `TranscriptEntryBody` AND `FileViewerBody`) intercepts plain clicks on `a[href^="#"]`, ALWAYS calling `event.preventDefault()` so no unindexed native browser history entry (`history.state === null`) can ever bypass `useBlocker`: if `onLineFragment` is supplied (File Viewer only) and `href` matches `#L<start>[-L<end>]`, delegates to `onLineFragment`; otherwise scrolls matching `[data-sf-heading]`, `[id]`, or `[name]` inside the rendered root.
   - `FileViewerBody.tsx` matches verified `/files/<token>` links against live `file.token` (`sameDocument = target.token === file.token`), supporting self-links with or without line locators.
   - The single `FileViewer` export keys on `navigationDocumentKey` (browser previews use `['browserFile', workspaceKey, scope, path]` directly, independent of the visit), keeps `SourceEditorWithBlame` mounted (`hidden` + `inert`) once opened across same-document `Raw <-> Preview` swaps (including HTML revalidation) so CodeMirror undo/redo history stays intact, and passes `visitId` to `useCodeNavigation` so any visit change immediately aborts in-flight lookups.

4. **Per-Visit Position Store, Authoritative Unified Diff Scope, Hosted Review Resolver & Stream Recall Precedence:**
   - `NavigationPositionStore` (`web/src/state/navigationPositions.ts`) lives inside `NavigationHistoryProvider`, pruned by live `trail.entries` IDs, mirrored best-effort to `sessionStorage`, validated by `documentKey`, and flushed via the registered active-viewer capture callback on `pagehide`.
   - Jump origins are staged as `{ fromVisitId, toVisitId, snapshot }` and committed **only** when the committed transition matches `fromVisitId -> toVisitId` (clearing on any other outcome so cancelled jumps never poison later departures). Plain 4-coordinate `PlainCodeRange` objects are projected at the codenav boundary (`toCodePosition`).
   - **Diff View:** `DiffEntryPosition` stores outer `.sf-diff-sections` `scrollTop`, working-editor `editorScrollLeft`, working `selection`, global `expanded` mode, and per-section `uncollapsedBlocks: Record<string, number[]>` (tracked via `@codemirror/merge`'s public `uncollapseUnchanged` effect). On arrival (both editor and plain read-only diff sections), restores `expanded` and per-section `uncollapsedBlocks` first, suppresses `revealFirstChange` on **all** sections, and then applies `scrollTop`, `editorScrollLeft`, and clamped `selection` once.
   - **One unified effective Changes scope:** While a diff is routed, `MonitorShell` computes ONE `effectiveChangesScope` (`commit: routedDiff.commit`, `base: routedDiff.base ?? scope.base`, `uncommitted: (routedDiff.layer === 'committed' || routedDiff.layer === 'commit') ? false : scope.uncommitted`) feeding `useCheckout`, `DiffView`, AND `ChangesPanel` controls/tree without overwriting remembered `fileScopes[scopeKey]`.
   - **Hosted Review:** Shared `buildReviewContext` in `reviewPair.ts` resolves optional URL hints against `checkout.data?.state`; `HostedReviewView` reads `context.pair` directly. Its required `onPairChange` asks the host to persist changes via preference `REPLACE` (`visitId` preserved). Background checkout failures retain the form while checkout data remains available. `CenterInspectionStage` and `ProjectWorkspace` keep `← Back` / `× Close` reachable even while project summary or checkout data is loading or errored.
   - **Stream recall vs search landing (`useWorkbenchMemory.ts`):** Track applied `memoryJump.token`s so returning via `POP` to an already-visited search landing lets the stream restore its newer saved reading position instead of re-seeking to the original hit (applying `memoryJump` on first arrival or when no saved stream position exists).

5. **Exposure Reconciliation, Grant Precedence & Container-Driven Header Slots:**
   - `usePanels(centerStageActive)` never restores a floating narrow Activity drawer on `POP` over an active inspection. `MonitorShell` reconciles `boardOpen`, `GlobalSearchOverlay` (`memory.closeSearch`), and covering `focusMode === 'terminal'` on committed `visitId` change (never on blocked Cancel).
   - **Grant/removal precedence:** On `onGrantInvalid` or linked-checkout `onMonitorRemoved` while a routed inspection is active, immediately enforce the viewer's denial gate and keep the inspection route + working `← Back` / `× Close` header visible (both in `MonitorShell` and `DiffViewerPage`, which now wires `onGrantInvalid` / `onMonitorRemoved` into `useWebStream`). Permanent project/task deletion keeps its existing owner redirect contract.
   - **`ViewHeader.tsx` + container-driven headers:** `ViewHeader` renders both `lifecycle` (`changesToggle`) and `onClose` side by side in the trailing group when both are supplied. `DiffView` and `FileViewerHeader` budget actual `26px` button widths for both slots and use `@container` wrapping in `changes.css` / header styles for narrow desktop split panes (`360px`) and mobile viewports (`320px`/`390px`). `DiffViewerPage` allows re-selecting the underlying diff from the Changes drawer whenever a grant override is open.

```mermaid
flowchart LR
  Input["Browser Back/Forward, Header Back/Close, Escape, Jumps, Links, Trees"] --> Actions["useReview / Standalone Nav Actions"]
  Actions --> Router["createBrowserRouter (URL + location.state.nav{visitId, reveal?})"]
  Router --> Blocker["DirtyGuardProvider RouterBlockerBridge (navigationDocumentKey + combined modal + supersession guard)"]
  Blocker -->|"Accepted commit"| Root["NavigationHistoryProvider (NavigationTrail + NavigationPositionStore + pendingCommand + pagehide flush)"]
  Root --> Shell["MonitorShell / CenterInspectionStage / FileViewerPage / DiffViewerPage"]
  Shell --> Editors["FileViewer / CodeSourceSurface / DiffView / CodeDiffSurface / HostedReviewView"]
```

### Folder structure

```text
internal/usecase/webfile/
├── service.go                        # MODIFIED: documentLinks reuses currentToken when ref.Path == currentPath
└── service_test.go                   # MODIFIED: Unit tests for project/host self-link token reuse and non-self distinct tokens

web/src/
├── App.tsx                           # MODIFIED: Mounts NavigationHistoryProvider inside RootLayout alongside DirtyGuardProvider
├── markdown/
│   ├── render.ts                     # MODIFIED: Adds document-local data-sf-heading slugs (with duplicate disambiguation) on headings
│   └── Markdown.tsx                  # MODIFIED: Shared local #fragment click handler (preventDefault always, optional onLineFragment, container-local heading scroll)
├── state/
│   ├── navigationHistory.ts          # NEW: Pure NavHistoryState, TrailEntry, NavigationTrail, URL inspection parser/builder, navigationDocumentKey, inclusive anchor/depth selectors, BrowserHistoryBounds adapter
│   ├── NavigationHistoryContext.tsx  # NEW: Root-layout provider owning NavigationTrail, NavigationPositionStore, consumedReveals, staged jump origin, one-shot pendingCommand, initial visitId seeding, and pagehide flush
│   ├── navigationPositions.ts        # NEW: Per-visit position map (pruned by live trail IDs) with documentKey validation and sessionStorage mirroring
│   ├── useReview.ts                  # MODIFIED: Unified owner + inspection actions delegating ancestry/depth/live bounds to NavigationHistoryContext (removes reviewDepth/fileDepth)
│   ├── DirtyGuardContext.tsx         # MODIFIED: Uses navigationDocumentKey across PUSH/REPLACE/POP; combined multi-draft modal; live blocker supersession guard
│   ├── useFileBrowser.ts             # MODIFIED: Removes local preview stack & previewPositions; retains tree/host browser UI state only
│   ├── usePanels.ts                  # MODIFIED: Accepts centerStageActive so narrow POP never restores Activity drawer over an inspection
│   ├── diffRoute.ts                  # MODIFIED: Adds optional onClose to DiffHostNavigation and standalone grant query helpers
│   └── useProjectWorkspace.ts        # MODIFIED: Uses semantic replace nav state on permanent project deletion; defers checkout reset while inspection denial is shown
├── components/
│   ├── codenav/
│   │   ├── host.ts                   # MODIFIED: Removes useCodeHistory & SymbolBack; keeps codeRevision and plain toCodePosition helper
│   │   └── useCodeNavigation.tsx     # MODIFIED: Accepts visitId to abort pending lookups on any visit change; projects plain coordinates
│   ├── ui/
│   │   └── ViewHeader.tsx            # MODIFIED: Renders both lifecycle and onClose in trailing group when both are present
│   ├── fileviewer/
│   │   ├── CenterInspectionStage.tsx # MODIFIED: Hosts all 5 routed inspection kinds (diff, link, browser, grant, hosted) with unified Back/Close/onJump/onNavigateFile/positions/revocation
│   │   ├── BrowserFilePreview.tsx    # REMOVED (folded into unified CenterInspectionStage browser-file rendering)
│   │   ├── FileViewer.tsx            # MODIFIED: Removes useCodeHistory wrapper; binds visitId/documentKey/position capture+restore/reveal acknowledgment/onJump/onNavigateFile
│   │   ├── FileViewerBody.tsx        # MODIFIED: Keeps SourceEditorWithBlame mounted (hidden+inert) across Raw<->Preview; passes onLineFragment to Markdown; matches live file.token
│   │   ├── FileViewerHeader.tsx      # MODIFIED: Budgets both changesToggle and onClose when both are rendered
│   │   └── FileViewerPage.tsx        # MODIFIED: Unified standalone file navigation (symbol jumps, Markdown links, Back/Close via NavigationTrail, Escape)
│   ├── changes/
│   │   ├── reviewPair.ts             # MODIFIED: Extracts shared buildReviewContext helper from ChangesPanel
│   │   ├── DiffView.tsx              # MODIFIED: Removes DiffInspection/useCodeHistory; adds onClose + accurate container-driven narrow budget; vertical+horizontal+expanded+per-block restore suppressing revealFirstChange on all sections
│   │   ├── changes.css               # MODIFIED: Container-driven header wrap rule instead of viewport-only media query
│   │   ├── DiffViewerPage.tsx        # MODIFIED: Hosts standalone diff + `?grant=<token>` file view with Changes toggle alongside Close, comparison-origin drill Back/Close via NavigationTrail, Escape, and stream grant/removal monitoring
│   │   ├── HostedReviewView.tsx      # MODIFIED: Accepts optional onClose and required onPairChange (preference REPLACE); displays loading/unavailable fallback cleanly
│   │   └── ChangesPanel.tsx          # MODIFIED: Uses shared buildReviewContext and effective comparison scope; wraps setFileScope in confirmNavigation ONLY when a diff is open
│   ├── codeeditor/
│   │   ├── CodeSourceSurface.tsx     # MODIFIED: Exposes synchronous scroll/selection capture (before EditorView.destroy & on visitId/pagehide) and saved-position vs reveal arbitration
│   │   └── CodeDiffSurface.tsx       # MODIFIED: Tracks/restores per-section uncollapsedBlocks (via uncollapseUnchanged), working editor selection + scrollLeft, and visitId changes
│   ├── sessions/
│   │   └── SessionHeader.tsx         # MODIFIED: Accepts onClose (forwarded to ViewHeader far-right slot, keeping Stop/Find/Copy in tools group)
│   ├── shell/
│   │   ├── MonitorShell.tsx          # MODIFIED: Removes local hostedReview, SymbolBack, clearTransient inspection dismissal; passes onClose to BranchHeader/SessionHeader and CenterInspectionStage; unified effectiveChangesScope; routes all inspections via useReview; reconciles Board/Search/Terminal focus on committed visitId change
│   │   └── useWorkbenchMemory.ts     # MODIFIED: Exposes closeSearch; tracks applied memoryJump tokens so POP prefers newer stream reading recall
│   ├── projects/
│   │   ├── ProjectWorkspace.tsx      # MODIFIED: Keeps active preview (with Back/Close) reachable even while project summary is pending or errored
│   │   └── ProjectSettings.tsx       # MODIFIED: Preserves location.state (same visitId) on tab REPLACE; suppresses automatic setParams tab switch when save fails while preview/blocked departure is active
│   ├── chats/
│   │   ├── Chats.tsx                 # MODIFIED: Navigates with pushed visit state (authorized by RouterBlockerBridge)
│   │   ├── Launch.tsx                # MODIFIED: Equal-URL safe Link with pushed visit state; acknowledges creation via one-shot push command verifying task ID
│   │   ├── LaunchDialog.tsx          # MODIFIED: Preserves launch receipt if navigation is cancelled; pushes visit state with one-shot acknowledgment
│   │   └── useTaskLifecycle.ts       # MODIFIED: Activates Rename/Focus via one-shot push command; resolves async restore destination against latest committed location; semantic replace on neighbor redirect
│   ├── workstages/
│   │   └── BoardCard.tsx             # MODIFIED: Equal-URL closes Board without pushing; otherwise navigates with pushed visit state; Board closes on committed visitId change
│   └── memory/
│       └── GlobalSearchOverlay.tsx   # MODIFIED: Navigates with pushed visit state + memoryJump; closes on committed visitId change
```

### Data Models

#### 1. `NavHistoryState` (in `location.state.nav`, `web/src/state/navigationHistory.ts`)

```ts
/** Plain 4-coordinate symbol range (decoupled from CodeLocation API payload). */
export interface PlainCodeRange {
  line: number;
  character: number;
  end_line: number;
  end_character: number;
}

/** One-shot target position applied when a visit has no saved position snapshot. */
export type NavigationReveal =
  | { kind: 'symbol'; position: PlainCodeRange }
  | { kind: 'lines'; lineStart?: number; lineEnd?: number };

/** Minimal serializable navigation metadata stored under location.state.nav. */
export interface NavHistoryState {
  /** Stable identifier for this visit; preserved on preference REPLACE, rotated on PUSH or semantic REPLACE. */
  visitId: string;
  /** Optional initial reveal; preserved on preference REPLACE while unconsumed, omitted once acknowledged. */
  reveal?: NavigationReveal;
}
```

#### 2. `TrailEntry` and `NavigationTrail` (`web/src/state/navigationHistory.ts`)

```ts
/** Compact summary of one committed visit in this tab's history trail. */
export interface TrailEntry {
  /** Matches location.state.nav.visitId. */
  visitId: string;
  /** Normalized route kind. */
  routeKind: 'workbench' | 'standalone-file' | 'standalone-diff';
  /** Owner base key (pathname + worktree/checkout), e.g. "/tasks/t1::wt" or "/projects/p1::c1". */
  ownerKey: string;
  /** Base task key for session parent matching (e.g. "/tasks/t1"), present on task and task-session routes. */
  taskKey?: string;
  /** True when the visit is a subagent session without an inspection. */
  isSession: boolean;
  /** True when an embedded inspection is open on a Workbench route. */
  isInspection: boolean;
  /** True when a standalone diff route is displaying a symbol-jumped granted file (?grant=...). */
  isStandaloneGrant: boolean;
  /** Same-document symbol drill rather than an explicit comparison selection. */
  isSameDocJump?: boolean;
  /** Normalized comparison key on standalone diff routes (excluding grant). */
  standaloneDiffKey?: string;
}
```

Pure trail & anchor rules:
- `BrowserHistoryBounds`: `{ currentIndex?: number }`. The injected `defaultBrowserHistoryBounds()` reads a nonnegative `window.navigation?.currentEntry?.index`. Without it, `window.history.length <= 1` proves zero predecessors (`currentIndex: 0`); a longer history may include Forward entries, so the index is unknown (`{}`) and traversal uses the retained trail best-effort.
- `maxBack = bounds.currentIndex !== undefined ? Math.min(cursor, bounds.currentIndex) : cursor`.
- **Inclusive root-close anchor scan (`0..maxBack`):**
  - Let `targetRootKey` be the main task key (`/tasks/:taskId`) or project+checkout key (`/projects/:projectKey::checkout`).
  - Walk backward inclusively (`0..maxBack`) across contiguous Workbench visits belonging to `targetRootKey` that are above the main screen (`isInspection || isSession`): let this count be `runLength`.
  - Check `predIndex = cursor - runLength`: if `runLength <= maxBack` and `entries[predIndex]` has `routeKind === 'workbench' && !isInspection && !isSession` matching `targetRootKey` (exact task `/tasks/:taskId` for tasks/sessions, or exact project+checkout for projects):
    - `rootClosePopOffset = runLength` (`× Close` runs `navigate(-runLength)`, preserving browser `Forward` through all closed sessions and inspections!).
  - Else:
    - `rootClosePopOffset = null` (`× Close` runs `PUSH` to the main task/project route if `maxBack >= 1`, or semantic `REPLACE` on cold root so it never exits Workbench!).
  - Notice `resolveRootCloseOffset` unifies BOTH `× Close` (from any inspection or `SessionHeader`) AND Activity Inspector active-session reselection into ONE single anchor rule!
  - `canStepBack = maxBack >= 1` (controls `← Back` `POP -1` vs cold fallback).
  - Embedded inspections and subagent sessions always render `× Close`, independently of ancestry.
- **Standalone diff drill anchor scan (`0..maxBack`):**
  - On `standalone-diff`, let `originDiffKey = current.standaloneDiffKey`.
  - Walk backwards through standalone diff visits, counting grants and same-document symbol jumps. Stop at a different non-grant comparison or the nearest explicit matching comparison (`!isSameDocJump`). Explicitly reselecting the same comparison therefore starts a new drill. If the explicit origin was evicted, the oldest retained matching non-grant visit serves as the origin.
    - If found at offset `originOffset > 0`: `canBack = true` (`POP -1`), `closePopOffset = originOffset >= 2 ? originOffset : null`.
    - Else if `originOffset === 0` (at undrilled diff): `canBack = false`, `closePopOffset = null`.
    - Else (no non-grant diff in run — i.e., cold `?grant=...` root):
      - If `runLength >= 2` (cold grant C → D), Back pops to C and Close pushes the underlying comparison without `grant`, preserving the cold stack for Back.
      - If `runLength === 1` (at cold `?grant=C` itself): `canBack = true` (semantic `REPLACE` stripping `grant` to reveal the underlying diff), `closePopOffset = null`.

#### 3. `WorkbenchInspection` and `EntryPosition`

```ts
export type WorkbenchInspection =
  | { kind: 'hosted'; root?: string; remote?: string; sourceBranch?: string; targetBranch?: string }
  | { kind: 'link'; files: string[] }
  | { kind: 'browser'; scope: 'project' | 'host'; path: string }
  | { kind: 'grant'; token: string; lineStart?: number; lineEnd?: number }
  | { kind: 'diff'; selection: DiffSelection };

export interface FileEntryPosition {
  kind: 'file';
  documentKey: string;
  mode: 'preview' | 'raw';
  scrollTop: number;
  scrollLeft: number;
  selection?: { anchor: number; head: number };
  originRange?: PlainCodeRange;
}

export interface DiffEntryPosition {
  kind: 'diff';
  documentKey: string;
  scrollTop: number;
  editorScrollLeft: number;
  expanded: boolean;
  /** Reopened unchanged-region offsets per section key (for CodeMirror merge uncollapseUnchanged). */
  uncollapsedBlocks?: Record<string, number[]>;
  selection?: { anchor: number; head: number };
  originRange?: PlainCodeRange;
}

export type EntryPosition = FileEntryPosition | DiffEntryPosition;
```

### Programming Interfaces

1. **`navigationDocumentKey(location: Pick<Location, 'pathname' | 'search'>): string`** (`web/src/state/navigationHistory.ts`)
   - Consumed by `DirtyGuardContext`, `CenterInspectionStage`, `FileViewerPage`, and `DiffViewerPage`.
   - Ignores `panel`, `tab`, `hash`, Hosted Review pair params (`sourceBranch`, `targetBranch`), and `location.state`.
2. **`DirtyGuardProvider` (`web/src/state/DirtyGuardContext.tsx`)**
   - Single `RouterBlockerBridge` for all router transitions (`PUSH`, `REPLACE`, `POP`), with monotonic `decisionId` supersession safety and combined multi-draft confirmation (`Save all` / `Discard all` / `Cancel`).
   - `confirmNavigation(proceed, onCancel?, leavingRoute?)` used strictly for pre-route non-router mutations (`ChangesPanel.setFileScope` when `review.inspection?.kind === 'diff'`, and destructive task/project deletes).
3. **`NavigationHistoryContext` (`web/src/state/NavigationHistoryContext.tsx`)**
   - Mounted inside `RootLayout`. Owns `NavigationTrail`, `NavigationPositionStore` (pruned on trail truncation/replacement), `consumedReveals`, `stagedJumpOrigin` (matched on `(fromVisitId, toVisitId)`), `pendingCommand` (matched on `PUSH` to `targetVisitId`), initial untagged-visit seeding, live `getAnchors()`, `acknowledgeReveal(visitId)`, and `pagehide` flush.
4. **`useReview` (`web/src/state/useReview.ts`)**
   - Unified owner + inspection actions calling live `getAnchors()` before numeric `navigate(-offset)` traversals, preserving `visitId` and unconsumed reveals on preference `REPLACE`, rotating `visitId` on `PUSH` and semantic `REPLACE`.
5. **Backend self-link reuse (`internal/usecase/webfile/service.go`)**
   - `documentLinks(origin web.FileOrigin, currentPath, currentToken, markdown string)`: reuses `currentToken` when `ref.Path == currentPath && currentToken != ""`.

### Contracts

No external HTTP, OpenAPI, or MCP contracts change. Internal SPA query contract:
- Workbench owner routes: workspace params `panel`, `worktree`, `checkout`, `tab`; mutually exclusive inspection params `diff`/`root`/`layer`/`base`/`commit`, `source`/`item`|`slot`/`arg`/`file`*, `browse`/`path`, `grant`(+`#L...`), or `review=1`/`root`/`remote`/`sourceBranch`/`targetBranch`.
- Standalone diff granted file: `/tasks/:taskId/diff?...&grant=<token>[#L...]` and `/projects/:projectKey/diff?...&grant=<token>[#L...]`.

### Behavior and Configuration

- **Initial untagged cold URL seeding:** On first mount when `location.state?.nav?.visitId` is absent, `NavigationHistoryProvider` runs a single `navigate(currentLocation, { replace: true, state: { ...existingState, nav: { visitId } } })` without running any pending commands so `visitId` is persisted onto the browser entry before subsequent pushes.
- **Reload at slot 0 with Forward entries:** When hydrated `trail` contains `location.state.nav.visitId` at index `idx`, `NavigationHistoryProvider` trims only unverified predecessors (`idx - currentIndex` when `currentIndex < idx`), preserving all forward entries after `cursor`.
- **Same-document `Raw <-> Preview` live editor:** `FileViewer` latches `sourceMounted = true` upon entering `'raw'` or becoming dirty and renders `<SourceEditorWithBlame>` inside `<div hidden inert>` while showing Markdown/HTML preview (including during HTML revalidation), unmounting it only when leaving `documentKey`.
- **Diff restoration timing:** `DiffView` restores `expanded` first, waits for editor/plain sections to settle, dispatches `uncollapseUnchanged` for saved `uncollapsedBlocks`, suppresses `revealFirstChange` across all sections, and applies `.sf-diff-sections` `scrollTop`, working editor `scrollLeft`, and clamped `selection` once per visit arrival.
- **Markdown fragment handling:** `render.ts` emits `data-sf-heading` slugs; `Markdown.tsx` intercepts all plain `#...` clicks (`preventDefault()` unconditionally), delegating `#L...` to `onLineFragment` when provided (File Viewer) and scrolling container-local heading targets otherwise.
- **One-shot commands vs exposure reconciliation:** Exposure reconciliation (dismissing Board, closing Global Search, exiting covering Terminal focus, suppressing covering narrow Activity drawer) runs on committed visit changes; one-shot push commands (opening desktop Files dock for `Open in Files`, Rename/Focus activation, acknowledging matching `work.local.created`) run strictly once on the originating `PUSH` commit.

## Performance and Resource Considerations

No material performance or resource impact:
- `NavigationTrail` is capped at 100 entries and prunes `NavigationPositionStore` to live trail IDs only, keeping `sessionStorage` compact with zero separate LRU bookkeeping.
- Keeping one `SourceEditorWithBlame` mounted across same-document `Raw <-> Preview` applies strictly to the single open Markdown/HTML document.
- Removing four parallel state stacks reduces total React state and effect work; bundle budgets and lazy boundaries remain unchanged.

## Release Process and Data Migration

Releasing this change requires no special deployment conditions, migrations, or backward compatibility. The Go binary embeds the rebuilt Web Workbench bundle via `task build-web`.

## Security Considerations

No material impact on trust boundaries or access control:
- `internal/usecase/webfile/service.go` reuses `currentToken` strictly when the lexically resolved `ref.Path == currentPath` (already admitted for the open document) without widening grant scope or adding filesystem traversal.
- Shared `Markdown.tsx` fragment interception stays scoped to the rendered container and prevents unindexed browser hash navigation; verified `/files/` links remain checked against daemon-supplied `file_links`.

## Overengineering and Overspecification Considerations

- **Complexity:**
  - Root-scoped `NavigationTrail` (~130 lines) replaces 8 fragile synchronized counters with a single `{ visitId, reveal? }` state shape, eliminates stale counters after semantic `REPLACE` + `Forward`, unifies standalone and embedded anchor resolution, and bounds position snapshots automatically by live trail IDs.
  - Shared `Markdown.tsx` local-fragment handler + `data-sf-heading` (~35 lines, zero new npm packages) closes the verified dirty-guard bypass (`history.state === null`) across both File Viewer and chat answers while supporting ordinary `[heading](#overview)` scrolling without global ID collisions.
  - 3-line Go `documentLinks` self-link token reuse fixes the root cause of project-vs-host self-link divergence without client path heuristics.
  - Keeping one `SourceEditorWithBlame` mounted (`hidden` + `inert`) during same-document `Raw <-> Preview` (~10 lines) preserves CodeMirror undo/redo without custom state serialization.
  - Tracking reopened unchanged blocks in `CodeDiffSurface` via public `uncollapseUnchanged` (~20 lines) preserves exact diff context geometry without private CM6 internals.
- **Overall assessment:** Net architectural simplification (deleting four parallel stacks and test-only authorization branches) while closing every verified architectural and browser-contract edge case.
- **Implementation discretion:** Exact internal helper names and module splits within `navigationHistory.ts` / `NavigationHistoryContext.tsx`, exact slug normalization edge cases for non-ASCII headings, exact CSS `@container` breakpoints for narrow header wrap, and test fixture helper structure are left to the implementer provided all requirements and scenarios are met.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) — ISS.60 problem statement.
- [prd.md](prd.md) — Functional and non-functional requirements.
- [scenarios.md](scenarios.md) — EARS test scenarios.
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) — Header anatomy, Priority+ overflow, container queries, and Escape precedence.
- [`docs/guidelines/web-ui.md`](../../../guidelines/web-ui.md) — Web Workbench stack and verification rules.
- [`docs/guidelines/go-backend.md`](../../../guidelines/go-backend.md) — Go backend conventions.
