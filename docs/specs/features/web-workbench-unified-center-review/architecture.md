# Architecture: Web Workbench Unified Center Stage and Diff Review

## Architectural Goals and Constraints

- Satisfy approved requirements [FRQ.01–FRQ.11 and NRQ.01–NRQ.03](prd.md), [problem statement](problem.md), [conceptual mockup](mockup.html), and [critical scenarios](scenarios.md).
- Retire all right-side sliding inspection drawers across Chat View, External Sessions, and Project View in favor of one unified center stage while keeping the right Inspector live and preserving underlying conversation/overview scroll positions (and composer drafts in managed chats).
- Support single-mount full-width focus mode for `Diff View`, `File Viewer`, and the embedded `Terminal` without detaching live terminal PTY connections or losing mounted center state.
- Add side-by-side split diff, toggleable line wrapping, version-validated lazy on-demand unmodified-context expansion across all five diff scopes (`local`, `staged`, `unstaged`, `committed`, `commit`) for both task and project checkouts, file-position stepping, a standalone diff browser tab, and an explicit path-copy menu.
- Operate within Subfleet's existing architecture: single-owner local Go daemon + embedded React SPA, zero new third-party dependencies, strict Go Clean Architecture import direction (extending consumer-owned interfaces in `internal/controller/web/checkout_interfaces.go` and `internal/usecase/workbench/interfaces.go`), all custom HTTP contracts defined in TypeSpec (`api/operator/main.tsp`), and strict remote-link transfer and startup-bundle budgets (`web/build/startupPolicy.ts`).

## Key definitions and abbreviations

See [terms.md](terms.md), [`docs/terms.md`](../../../terms.md), and [`docs/specs/features/web-workbench-project-workspace/terms.md`](../web-workbench-project-workspace/terms.md).

- **Focus mode**: Ephemeral page-local layout state (`none | center | terminal`) that expands either the active center inspection view (`Diff View` or `File Viewer`) or the embedded `Terminal` across the workspace area beneath the Top Bar while keeping all views single-mounted.
- **Comparison identity vs. patch version**: **Identity** is `(owner target, root, path, parent layer, requested base, commit)`; **patch version** (`Subfleet-Patch-Version`) is a deterministic server-computed SHA-256 digest over the exact bounded diff returned by `GetDiff` / `GetProjectDiff`.
- **Exposure**: Whether a mounted surface is actually visible and interactive to the operator (distinct from being mounted in the DOM, selected in the URL, or saved in dock preferences).
- **Lazy diff hydration**: Fetching full before/after file contents only when the operator requests unmodified-context expansion for an eligible concrete diff section, verified against `Subfleet-Patch-Version`.

## System Context

Subfleet Web Workbench runs as a browser SPA served directly by the local Subfleet Go daemon over Operator HTTP, SSE, and WebSocket (for interactive PTY terminals).

- **Integration baseline:** Local `master` revision `c78833cd` (built directly on `0753796c` Project Workspace `RM55` plus worktree status top-level verification), which already parameterizes Files, Changes, Diff, GitOps, and Terminal APIs and frontend hooks by `WorkspaceTarget` (`task` or `project`), and already renders inline `BrowserFilePreview` and `DiffView` beneath `ProjectWorkspace`'s project header while leaving Chat View/External Sessions and Hosted Review (`GitReviewDrawer`) in `FileViewerDrawer`.
- **Neighboring active specifications synchronized with this architecture:**
  - *Live Workspace Monitoring* ([`docs/specs/features/web-workbench-live-workspace-monitoring/solution.md`](../web-workbench-live-workspace-monitoring/solution.md), `RM60`): coordinates on the shared additive `Subfleet-Patch-Version` header contract across `GetDiff`, `GetProjectDiff`, `GetDiffContents`, and `GetProjectDiffContents`, separates last-good presentation from refresh attempts, and consumes true surface exposure from the single page coordinator.
  - *Open in External Editor* ([`docs/specs/features/web-workbench-open-in-editor/solution.md`](../web-workbench-open-in-editor/solution.md)): adds a compact split editor launcher to `FileViewerHeader` and `DiffView` tools groups and prepends an editor submenu inside `ReferenceActions` context menus.
  - *Show in Files* ([`docs/specs/features/web-workbench-show-in-files/proposal.md`](../web-workbench-show-in-files/proposal.md)): adds a target-aware close-and-reveal action before `‹` / `›` in center-stage `DiffView` (distinct from ordinary `tab('files')`, omitted in standalone diff tabs).
  - *Changes Tree Interactive Summary* ([`docs/specs/issues/web-changes-tree-interactive-summary/problem.md`](../../issues/web-changes-tree-interactive-summary/problem.md)): fixes interactive action nesting in `ChangesTree` by keeping actions as siblings of `<summary>`.

## Solution Overview

The architecture extends existing Subfleet frontend and backend boundaries along six cohesive lines without adding new services, daemons, databases, or third-party packages:

1. **Unified Center Stage & Coordinated Selection Transitions (Retiring `FileViewerDrawer`):**
   - Replace `FileViewerDrawer` (the sole AntD `<Drawer>` in `web/src/`) with one shared `CenterInspectionStage` rendered inline inside `<main>` for Chat View and External Sessions (overlaid via CSS on `.sf-task` / `.sf-review` so `Timeline` and `Subagent Detail` remain mounted underneath).
   - Keep `ProjectWorkspace`'s project header bar (checkout switcher, `+ New chat`, settings) in Project View, render `HostedReviewView` inline alongside `BrowserFilePreview` and `DiffView`, and keep `.sf-project-overview` mounted (hidden + `inert`) during active previews so multi-checkout scroll position is preserved across Back.
   - Coordinate all inspection transitions (replace-sibling, push-child, page-in-place, change-tab, Back, close-file-stack, owner/checkout change) through one unified transition seam in `MonitorShell` + `useReview`: switching right Inspector tabs updates only `panel` (`replace: true`) while preserving active center inspections, `worktree`/`checkout`, and history depth; paging a diff preserves the active Inspector tab (`Terminal`, `Files`, `Changes`, `Activity`); opening any sibling surface clears incompatible transient states (`hostedReview`, `fileBrowser`, URL review params) so exactly one active inspection surface owns the center stage.
   - Derive `←` Back and `×` Close header buttons strictly from **semantic viewer stack depth** (depth 1 -> `←` Back only; nested viewer stack depth > 1 -> simultaneous `←` Back and `×` Close, including loading and error fallback headers), never from `history.state.reviewDepth`.
2. **Single-Mount Full-Width Focus Mode Separating Preferences, Mount State, and Exposure:**
   - Model full-width expansion as one ephemeral page-local state `focusMode: 'none' | 'center' | 'terminal'` in `MonitorShell`, applied via `.sf-work[data-focus]`.
   - Keep **saved dock preferences** (`usePanels`), **mount state** (keeping `TerminalPane` mounted during desktop `focusMode === 'terminal'` even across the `1120px` Inspector preference bucket), **effective panel layout** (overriding inline `flexBasis` and hiding splitters/tab chrome), and **TopBar toggle presentation** cleanly separated.
   - During `focusMode !== 'none'`, TopBar sidebar icons render in outline state and clicking `Chats` or `Inspector` explicitly exits focus mode and **opens** (`panel.open()`) that sidebar rather than toggling it closed.
   - `TerminalViewport`'s `ResizeObserver` skips fitting when its container has zero size (preventing bogus `0×0` PTY resizes while covered by `focusMode === 'center'`), and refits smoothly in place when expanding/restoring `focusMode === 'terminal'` with zero WebSocket reconnect.
   - Apply `inert` strictly to covered sibling panes (never ancestors of the active view), guard window shortcuts (`[`, `]`, `Escape`) against covered layers, and keep `Escape` routed to the shell while `focusMode === 'terminal'` or focus is inside `.sf-terminal-viewport`.
3. **Version-Bound Lazy Diff Hydration & Single Renderer Owner (`@pierre/diffs`):**
   - Split eager `useCheckout` + lightweight identity helpers from the lazy `DiffView` module so `DiffView`, `@pierre/diffs`, and `shiki` remain strictly outside startup entry chunks (`web/build/startupPolicy.ts`).
   - Pair `GetDiff` / `GetProjectDiff` with an additive `Subfleet-Patch-Version` response header and separate **last successful presentation** from transient `checkout.dataUpdatedAt` refetches: an unchanged `Subfleet-Patch-Version` reuses the already-hydrated `FileDiffMetadata`, expanded lines, and scroll position without refetching `/diff/contents`; a new version replaces it cleanly; a stale/missing comparison revalidates owner/root before showing a labelled out-of-date snapshot (disabling stepping) and purges on access revocation.
   - Let `@pierre/diffs` `FileDiff` remain the single owner of hydrating `FileDiffMetadata` (both hunk-separator clicks and `expandUnchanged` toggles converge on its native `loadDiffFiles` hook in installed `1.7.3`), backed by one version-checked loader per eligible concrete section. Clearing `Expand all` resets incremental hunk expansions locally using already-loaded contents with zero refetch.
4. **Decoupled Comparison Navigation & Standalone Diff Tab (`DiffViewerPage`):**
   - Decouple `DiffView` and `ChangesTree` from the full shell `Review` hook via a narrow comparison navigation contract (`DiffSelection`, ordered filtered identities, host `onSelectDiff` callback, and optional mutation props on `ChangesTree`).
   - Add a lazy-loaded `DiffViewerPage` on `/tasks/:taskId/diff` and `/projects/:projectKey/diff` using a shared selector codec (preserving target, checkout/member, `uncommitted` scope, `layer`, `base`, `commit`, `root`, `diff`, and optional non-authoritative display `baseDir`) with a collapsible **right-side read-only** `Changes` file list (selection, path filter, path-copy menu).
   - When an active path filter excludes the currently displayed diff (`index < 0`), retain the displayed diff, omit `<current>/<total>`, and disable `‹`/`›` and `[`/`]` without silently switching files.
5. **Path-Copy Menu & Standalone Reference Base:**
   - Replace `PathCopyButtons` (`./` and `/`) with one compact `PathCopyMenu` (`[copy + caret]`) powered by an isolated copy-only helper in `ReferenceActions.tsx` (strictly separate from context-menu-only actions such as future `Open in Editor` and `Show in Files`).
   - Forward optional non-authoritative display `?base=<registeredBase>` when opening standalone `FileViewerPage` (`/files/:token?base=...#L...`, carried across nested Markdown links) and standalone `DiffViewerPage` (falling back to `checkout.data.root` when omitted), keeping server authorization untouched and allowing legacy bare `/files/:token` URLs to offer `Copy absolute path` cleanly.
6. **Version-Validated Lazy Diff Contents API (Go Backend):**
   - Extend `api/operator/main.tsp` with additive `Subfleet-Patch-Version` response header on `GetDiff` / `GetProjectDiff` and two additive `GET` endpoints (`GetDiffContents`, `GetProjectDiffContents`) requiring `Subfleet-Patch-Version`, parent comparison `layer`, and concrete `section` (`staged | unstaged | committed | commit`).
   - Extend existing consumer-owned `web.ReviewUsecase` (`internal/controller/web/checkout_interfaces.go`), `workbench.Reviewer`, and consumer-owned `workbench.ReviewFiles` / `workbench.GitInspector` ports (`internal/usecase/workbench/interfaces.go`) to revalidate the parent patch version around bounded 1 MiB before/after reads in `infra/projectdir` and `infra/gitops` (using `--raw` OIDs for historical blobs and `os.OpenRoot` regular reads for worktree files), returning existing `reviewError` / `reviewCode` responses (`409 stale` on version mismatch).

## Components

- **Web Workbench Shell (`MonitorShell`, `useReview`, `usePanels`, `TopBar`, `ProjectWorkspace`):**
  - *Purpose:* Coordinates workspace layout, panel dock preferences vs. effective visibility, Inspector tab persistence, coordinated inspection transitions, `focusMode` (`none | center | terminal`), layered `Escape`, and surface exposure reporting.
  - *Consumes:* Operator HTTP APIs, React Router location state, browser-local preferences.
  - *Produces:* Single-mounted panes (`Chats`, `<main>`, `Inspector`) and unified center-stage props.
- **Unified Inspection Stage (`CenterInspectionStage`, `BrowserFilePreview`, `HostedReviewView`, `FileViewerHeader`):**
  - *Purpose:* Hosts `DiffView`, `FileViewer` (browser + transcript links), and width-bounded `HostedReviewView` inline in `<main>` (Chat View/External Sessions) and inside `ProjectWorkspace` (Project View) with uniform semantic Back/Close depth and chunk-error recovery.
  - *Consumes:* `useCheckout`, Operator file/gitops APIs, `PathCopyMenu`.
- **Lazy Diff Viewer & Standalone Diff Tab (`DiffView`, `DiffViewerPage`, `ChangesTree`, `PathCopyMenu`):**
  - *Purpose:* Renders `Split | Unified` (with `ResizeObserver` narrow-pane fallback), `Word wrap | Scroll`, `@pierre/diffs` single-owner lazy context hydration, `<current>/<total>` paging + `[`/`]`, metadata-bar branch pill, target-aware optional host action slots (`Show in Files`, `Open in Editor`), and standalone multi-monitor diff review with a collapsible right-side read-only `Changes` list.
  - *Consumes:* `useCheckout` (split into an eager module), Operator `/diff` and `/diff/contents` APIs, `copyableReferences`, `@pierre/diffs`.
- **Embedded Terminal (`TerminalPane`, `TerminalViewport`):**
  - *Purpose:* Renders live PTY terminal sessions with the `Expand to full width` / `Restore width` toggle when sessions exist, notifies `MonitorShell` when the last session closes (auto-exiting `terminal` focus), and guards `ResizeObserver` against zero-sized hidden hosts.
- **Web Controller (`internal/controller/web`):**
  - *Purpose:* Validates generated OpenAPI inputs for `GetDiff`, `GetProjectDiff`, `GetDiffContents`, and `GetProjectDiffContents`, maps `Subfleet-Patch-Version` headers and concrete section parameters, and translates errors via existing `invalidDiffRequest`, `reviewError`, and `reviewCode`.
  - *Interfaces consumed:* `web.ReviewUsecase` (`internal/controller/web/checkout_interfaces.go`).
- **Workbench Review Use Case (`internal/usecase/workbench`):**
  - *Purpose:* Authorizes task/project checkouts (`selectedReviewRoot`), resolves comparison base ref (`reviewBase`), computes deterministic `Subfleet-Patch-Version` hashes over the bounded diff projection, and validates version continuity immediately before and after bounded side reads on `/diff/contents`.
  - *Interfaces implemented:* `web.ReviewUsecase`.
  - *Interfaces consumed:* `workbench.ReviewFiles` (`Contents`) and `workbench.GitInspector` (`CommittedContents`, `CommitFileContents`).
- **Checkout & Git Infrastructure Adapters (`internal/infra/projectdir`, `internal/infra/gitops`):**
  - *Purpose:* Reads bounded 1 MiB UTF-8 before/after contents for local (`staged` = `HEAD` vs. index; `unstaged` = index vs. worktree via `os.OpenRoot`) and historical (`committed` / `commit` via `--raw --no-abbrev -z` blob OIDs), reusing existing admission, protected-path filtering, rename pairing, submodule checks, and binary/UTF-8 classification.
  - *Interfaces implemented:* `workbench.ReviewFiles` (`projectdir.Review`), `workbench.GitInspector` (`gitops.Service`).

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
  subgraph ui["Web Workbench SPA"]
    direction TB
    Shell["`**MonitorShell & ProjectWorkspace**
    CenterInspectionStage, Focus Mode & Exposure`"]
    Checkout["`**useCheckout (Eager Hook)**
    Checkout projection & diff identity`"]
    Diff["`**DiffView (Lazy) & PathCopyMenu**
    @pierre/diffs single-owner hydration`"]
    Stand["`**DiffViewerPage (Lazy Route)**
    Standalone tab + right read-only Changes`"]
    Term["`**TerminalPane (Lazy)**
    Single-mount PTY viewport`"]

    Shell --> Checkout
    Shell --> Diff
    Shell --> Term
    Stand --> Checkout
    Stand --> Diff
  end

  subgraph daemon["Subfleet Daemon (Operator API)"]
    direction TB
    Ctrl["`**controller/web**
    GetDiff, GetDiffContents,
    GetProjectDiff, GetProjectDiffContents`"]
    UC["`**usecase/workbench.Reviewer**
    Checkout auth, Patch-Version check & routing`"]
    PD["`**infra/projectdir.Review**
    Local staged/unstaged patch & contents`"]
    GO["`**infra/gitops.Service**
    Committed/commit patch & OID blobs`"]

    Ctrl -->|web.ReviewUsecase| UC
    UC -->|workbench.ReviewFiles| PD
    UC -->|workbench.GitInspector| GO
  end

  Checkout -->|Operator HTTP: changes| Ctrl
  Diff -->|Operator HTTP: diff & versioned diff/contents| Ctrl
```

The diagram shows runtime data and UI composition flow; Go compile-time package imports follow consumer-owned interfaces (`workbench` imports `controller/web`; `projectdir` and `gitops` import `usecase/workbench` and `domain/review`).

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *`Subfleet-Patch-Version` header validation on `/diff/contents` (`DEC.04`):* Adds deterministic SHA-256 hashing over the already-bounded diff output and revalidation only when the operator clicks expand. Prevents `@pierre/diffs` `DiffRowCursor` errors and mismatched context stitching when an agent edits a file between opening and expanding a diff, and aligns with Live Workspace Monitoring without adding snapshots or locks.
  - *Dedicated `/diff/contents` endpoints (`DEC.04`):* Preserves compact initial patch responses (`NRQ.02`) and handles dual-section `local` diffs (`Staged` + `Unstaged`) cleanly without bloating `GetDiff`.
  - *CSS single-mount focus mode with separated mount/preference state (`DEC.02`):* Preserves live `TerminalViewport` PTY WebSocket connections across desktop width crossings (`1120px`) and focus toggles without portals or duplicate terminals.
  - *Eager `useCheckout` split from lazy `DiffView` (`DEC.08`):* A small file split that actually enforces `NRQ.02` startup bundle isolation instead of pulling `DiffView` into the eager `MonitorShell` graph.
- **Overall assessment:** Every architectural element resolves a verified requirement or concrete integration defect while reducing net UI complexity by retiring `FileViewerDrawer`, removing drawer-vs-inline branching, and relying on `@pierre/diffs`'s native single-owner hydration lifecycle rather than building parallel hydration state.
- **Specification boundary:**
  - *Deferred to [`solution.md`](solution.md):* Exact TypeSpec definitions, SHA-256 canonicalization format, Go method signatures, React component props and hooks, CSS rules, `STARTUP_BUNDLE_POLICY` regex updates, UI guideline text updates, and verification matrices.
  - *Left to the implementer:* Private helper function names, minor CSS spacing tweaks within existing design tokens, and test fixture copy.

## Folder structure

No new top-level modules or Go packages are introduced; changes extend existing architectural boundaries:

```txt
- api/operator/ - TypeSpec Operator contract (Subfleet-Patch-Version header on diff ops; GetDiffContents and GetProjectDiffContents; regenerate Go and TS bindings)
- internal/
  - domain/review/ - Shared domain value object for validated before/after text content pairs and shared preview blob size constant (no serialization tags)
  - controller/web/ - Extend checkout_interfaces.go (ReviewUsecase), review.go, and project_review.go with patch-version headers and diff-contents handlers; regenerate mocks
  - usecase/workbench/ - Reviewer.Diff / DiffContents version hashing, pre/post-read validation, and ReviewFiles / GitInspector port extensions
  - infra/projectdir/ - Local staged/unstaged full-file content reads obeying existing open-root, protected-path, and 1 MiB bounds
  - infra/gitops/ - Historical committed/commit blob content reads via --raw OIDs obeying existing admission and 1 MiB bounds
- web/
  - build/ - Startup bundle policy update (replace retired drawer selector; guard lazy DiffView, HostedReviewView, DiffViewerPage)
  - src/
    - api/ - Generated schema and version-aware fetchDiff / fetchDiffContents client helpers
    - state/ - useReview coordinated tab/inspection transitions, usePanels mount vs. preference helpers, browser-local diff display preferences, shared diff URL selector codec
    - components/
      - shell/ - MonitorShell unified center stage, focusMode state, TopBar reveal-on-focus behavior, layered Escape, inert & exposure tracking
      - projects/ - ProjectWorkspace inline HostedReviewView, preserved hidden/inert overview scroll, semantic Back/Close, and center-focus header hiding
      - fileviewer/ - Retire FileViewerDrawer; introduce CenterInspectionStage; unify BrowserFilePreview, FileViewerHeader (Back/Close, PathCopyMenu, ?base forwarding), and FileViewerPage (?base consumption)
      - changes/ - Split eager useCheckout helper; lazy DiffView (single-owner hydration, last-good presentation, responsive Split/Unified, Wrap/Scroll, paging); HostedReviewView (bounded center layout); optional read-only ChangesTree; lazy DiffViewerPage
      - files/ - Replace PathCopyButtons with PathCopyMenu; isolate copy-only items in ReferenceActions
      - terminal/ - TerminalPane focus-mode toggle & empty-session auto-exit; TerminalViewport zero-size ResizeObserver guard
- docs/guidelines/ - Update ui-controls-and-navigation.md to document drawer-free center stage, focus mode, diff controls, standalone diff tab, and path-copy menu
```

## Data Models

- **Domain diff content pair (`internal/domain/review.DiffContents`):** Carries `Preview review.Preview`, optional `Diagnostic string`, and an explicit validated text pair (`OldName`, `OldContent`, `NewName`, `NewContent` populated only when `Preview == review.Text`, distinguishing empty text `Some("")` from an absent side `None`). Pure in-memory domain value with zero serialization tags; owned by `internal/domain/review` as the shared invariant between `projectdir`, `gitops`, `workbench`, and `controller/web`.
- **Controller diff response projection (`web.ReviewDiff`):** Extends the existing controller-owned `ReviewDiff` aggregate with `Version string` (populated by `workbench.Reviewer` from a deterministic SHA-256 over the returned bounded diff fields, serialized strictly as the HTTP `Subfleet-Patch-Version` response header without altering the `WebDiff` JSON body).
- **Focus mode & panel exposure (`MonitorShell` ephemeral React state):** Single `focusMode: 'none' | 'center' | 'terminal'` state; never persisted to URL or `localStorage`, and never mutates saved sidebar dock preferences (`usePanels`). Effective visibility and mounted status are derived separately for `Chats`, `<main>`, `Inspector`, and `TopBar`.
- **Diff comparison state (frontend):**
  - *Comparison identity:* `(workspaceTargetKey, root, path, parentLayer, requestedBase, commit)`.
  - *Last-good presentation:* Stored per comparison identity independently of transient `checkout.dataUpdatedAt` refetches, holding `{ diff, version }` and the memoized `@pierre/diffs` `FileDiffMetadata` keyed by `(identity, section, version)`.
  - *Browser-local display preferences (`localStorage`):* `diffStyle` (`'split' | 'unified'`, default `'split'`) and `diffWrap` (`boolean`, default `true`).

## Programming Interfaces

- **`web.ReviewUsecase` (`internal/controller/web/checkout_interfaces.go`):**
  - *Consumer:* `internal/controller/web` (`GetDiff`, `GetProjectDiff`, `GetDiffContents`, `GetProjectDiffContents`).
  - *Provider:* `internal/usecase/workbench.Reviewer`.
  - *Extension:* Add `DiffContents(ctx, target, expectedRoot, path, layer, section, base, commit, expectedVersion) (review.DiffContents, error)` and add `Version string` onto existing `web.ReviewDiff`. Regenerate `checkout_interfaces_mock_test.go`.
- **`workbench.ReviewFiles` (`internal/usecase/workbench/interfaces.go`):**
  - *Consumer:* `internal/usecase/workbench.Reviewer`.
  - *Provider:* `internal/infra/projectdir.Review`.
  - *Extension:* `Contents(ctx, root, path string, staged bool) (review.DiffContents, error)`.
- **`workbench.GitInspector` (`internal/usecase/workbench/interfaces.go`):**
  - *Consumer:* `internal/usecase/workbench.Reviewer`.
  - *Provider:* `internal/infra/gitops.Service`.
  - *Extensions:* `CommittedContents(ctx, root, baseRef, path string) (review.DiffContents, error)` and `CommitFileContents(ctx, root, commit, path string) (review.DiffContents, error)`.
- **Comparison navigation contract (`web/src/components/changes/`):**
  - *Consumers:* `DiffView`, `ChangesTree`.
  - *Providers:* `MonitorShell` / `ProjectWorkspace` (writing shell URLs while preserving active `panel` and `worktree`/`checkout`) and `DiffViewerPage` (writing `/diff` URLs with the shared selector codec).
- **Copy-only reference helper (`web/src/components/files/ReferenceActions.tsx`):**
  - *Consumers:* `PathCopyMenu` (copy-only items) and `useReferenceActions` (row/line context menus composing copy items alongside future `Open in Editor` / `Show in Files`).

## Contracts

- **Operator HTTP API (`api/operator/main.tsp`):**
  - `GetDiff` (`/api/v1/web/tasks/{id}/diff`) and `GetProjectDiff` (`/api/v1/web/projects/{projectKey}/diff`): unchanged `WebDiff` JSON body plus additive `Subfleet-Patch-Version` response header (`string`).
  - `GET /api/v1/web/tasks/{id}/diff/contents` (`@operationId("GetDiffContents")`): query params `root`, `path`, `layer` (parent comparison `WebGitDiffLayer`: `local | staged | unstaged | committed | commit`), `section` (concrete `WebGitDiffContentSection`: `staged | unstaged | committed | commit`), optional `session_id`, `base`, `commit`; required request header `Subfleet-Patch-Version`. Returns `WebDiffContents` (`preview`, optional `diagnostic`, optional `old_name`, `old_content`, `new_name`, `new_content`) or existing `WebReviewFailure` (`403 protected`, `404 unknown_*`, `409 stale`, `422 unknown_directory/missing_directory/not_repository`, `503 git_unavailable`, `500 read_error`) / `400 ErrorDetail`.
  - `GET /api/v1/web/projects/{projectKey}/diff/contents` (`@operationId("GetProjectDiffContents")`): same contract parameterized by `projectKey` and optional `worktree_id`.
- **Standalone SPA Routes (`web/src/App.tsx`):**
  - `/tasks/:taskId/diff?root=...&diff=...[&worktree=...][&uncommitted=1][&layer=...][&base=...][&commit=...][&baseDir=...]`
  - `/projects/:projectKey/diff?root=...&diff=...[&checkout=...][&uncommitted=1][&layer=...][&base=...][&commit=...][&baseDir=...]`
  - `/files/:token[?base=...][#L...]` (optional non-authoritative display `base` query param forwarded from Workbench opens and preserved across nested links).
  - Served by existing `internal/controller/web/static.go` SPA fallback; every data read re-verifies authorization on the daemon.

## Key Behavior

- **Version-bound lazy hydration (`FND.01`, `FND.02`, `FND.06`):**
  - `GetDiff` / `GetProjectDiff` returns the bounded patch plus `Subfleet-Patch-Version`.
  - `@pierre/diffs` `FileDiff` owns `FileDiffMetadata` mutation; `DiffView` supplies one version-checked `loadDiffFiles` callback per eligible concrete section (`staged` / `unstaged` / `committed` / `commit`). Both hunk-separator clicks and toggling `expandUnchanged: true` invoke this same `loadDiffFiles` callback natively inside `@pierre/diffs` `1.7.3`.
  - The backend revalidates `Subfleet-Patch-Version` by running the parent comparison immediately before and after bounded side reads and returns `409 stale` on mismatch. Client-side, the loader aborts/ignores obsolete promises if identity or `patchVersion` changed, captures errors into an inline alert outside `@pierre/diffs` without discarding rendered hunks, and resets failed `expandAll` intent so unrelated re-renders do not retry-loop.
  - Clicking `Collapse unmodified lines` (`expandAll: true -> false`) resets both `expandUnchanged` and any prior incremental hunk expansions locally using already-loaded contents with zero refetch.
  - Refreshing `useCheckout` (window focus, staging another file, or future Live Workspace Monitoring) without changing `Subfleet-Patch-Version` keeps the hydrated `FileDiffMetadata`, expanded context, and scroll position untouched.
  - When a previously loaded comparison disappears (`409 stale`), the viewer suspends display only long enough to revalidate the original owner/root; if access was revoked or the checkout was removed, it purges content immediately; if ownership is valid and only the comparison disappeared, it retains the last loaded diff clearly labelled as out of date with stepping disabled.
- **Non-expandable changes & renames:** Pure additions, pure deletions, pure renames, binary/non-text previews, and oversized revisions omit `loadDiffFiles` and the header `Expand all` toggle. Modified renames resolve `old_path` and `path` on both local and historical backends (and a staged rename followed by unstaged edits compares the destination path to itself in `unstaged`). Partial patches display `@pierre/diffs`'s native provisional trailing-context separator before hydration and exact trailing line counts once hydrated.
- **Coordinated inspection transitions & navigation (`FND.03`, `FND.07`, `FND.10`, `FND.11`):**
  - Switching right Inspector tabs preserves the active center inspection, `worktree`/`checkout`, and history depth.
  - Stepping files (`‹`/`›`, `[`/`]`) preserves the active Inspector tab (`Terminal`, `Files`, `Changes`, `Activity`) and updates the diff selection in place.
  - Opening any sibling inspection surface clears incompatible transient state (`hostedReview`, `fileBrowser`, or URL review params) so exactly one surface owns the center stage; `HostedReviewView` drafts persist independently by canonical pair.
  - Semantic depth governs headers (`←` Back only at depth 1; simultaneous `←` Back and `×` Close at nested viewer stack depth > 1, including loading/error fallbacks).
  - When the active path filter excludes the open diff (`index < 0`), the diff stays open, `<current>/<total>` is omitted, and `‹`/`›` and `[`/`]` are disabled.
  - `DiffView` exposes an optional target-aware host action callback for planned `Show in Files` (closing the diff and revealing in the target checkout; omitted in `DiffViewerPage`).
  - `ProjectWorkspace` keeps `.sf-project-overview` mounted hidden/`inert` during inline inspection so multi-checkout scroll position is preserved on Back.
- **Single-mount focus mode & keyboard isolation (`FND.04`):**
  - `focusMode === 'center'` hides sidebars and `.sf-project-workspace-header` (`display: none` + `inert`) while expanding `<main>`.
  - `focusMode === 'terminal'` keeps `TerminalPane` mounted on desktop regardless of the `1120px` preference bucket, hides `Chats`, `<main>`, splitters, and Inspector tab chrome (`inert` on covered siblings), and overrides the Inspector `<Panel>` `flex-basis` to `100%`. `TerminalViewport` skips fitting when its host measures `0×0`.
  - TopBar sidebar buttons show outline state during focus mode and explicitly exit focus mode + open the chosen sidebar (`panel.open()`).
  - Layered `Escape` (outside editable inputs and `.sf-terminal-viewport`): open menu/dialog -> Workspace Board -> mobile overlay -> `focusMode === 'center'` -> one step back in the inspection stack. `Escape` never exits `focusMode === 'terminal'`; window `[`/`]` shortcuts ignore events whenever `DiffView` is not exposed (for example, covered by `focusMode === 'terminal'` or Board).

## Configuration

- No new daemon CLI flags, environment variables, or Settings modal options.
- Browser-local preferences (`diffStyle`, `diffWrap`) persist per browser via existing `usePreference` (`localStorage`) with defaults `split` and `wrap = true`.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- **Initial diff loads** transfer only unified patches (bounded at `2 MiB` per patch section via existing `projectdir.maxPatch` / `gitops.previewPatchBytes`; a combined `local` response may carry both index and worktree sections); full before/after file contents (bounded at `1 MiB` per side via shared `review.MaxPreviewBlobBytes`) transfer strictly on demand upon first expansion request per patch version.
- `DiffView`, `DiffViewerPage`, `@pierre/diffs`, `shiki`, `FileViewer`, `HostedReviewView`, and `TerminalPane` stay strictly outside startup entry chunks (`140 KiB` entry / `550 KiB` total Brotli budgets in `web/build/startupPolicy.ts`) by keeping `useCheckout` in an eager module.
- Single-mount CSS focus mode eliminates duplicate xterm/WebSocket allocation and redundant re-highlighting.

### Security

- Trust boundary remains unchanged (local Operator HTTP/WebSocket).
- `GetDiffContents` and `GetProjectDiffContents` pass through `selectedReviewRoot`, existing local status/denier admission and `os.OpenRoot` regular-file containment (`projectdir`), and existing historical path validation + `--raw --no-abbrev -z` OID lookup (`gitops`). Neither endpoint reads client-supplied paths directly from disk without prior admission or injects arbitrary paths into Git revisions.
- Optional `?base=` / `?baseDir=` query parameters on standalone routes are strictly non-authoritative display hints validated against the server-returned canonical path via `isStrictChildPath` and never participate in file authorization.
- Standalone diff URLs carry no bearer tokens and re-verify checkout membership on every load; revoked ownership purges any retained diff snapshot immediately.

### Reliability and Observability

- All backend errors preserve original causes and map cleanly through existing `invalidDiffRequest`, `reviewError`, and `reviewCode` (`400`, `403 protected`, `404 unknown_*`, `409 stale`, `422`, `503`, `500`).
- Failed lazy content loads (including `409 stale` when an agent edited the file before expansion) retain already-rendered diff hunks, display an inline actionable diagnostic, and recover cleanly on refresh without retry loops.
- Chunk load failures in `CenterInspectionStage`, `ProjectWorkspace`, and `DiffViewerPage` render inline recovery via `ChunkErrorBoundary` with intact header navigation.

## Evolution, Compatibility, and Transition

- **Backward compatibility:** Existing `GetDiff` and `GetProjectDiff` JSON bodies remain untouched (`Subfleet-Patch-Version` is an additive response header); `/diff/contents` endpoints are additive; existing task, session, project, and `/files/:token` URLs remain valid.
- **Synchronization with concurrent specs:**
  - *Live Workspace Monitoring (`RM60`):* Uses the exact agreed `Subfleet-Patch-Version` header contract, shared last-good presentation and exposure semantics, and compatible `/diff/contents` validation regardless of which feature ships first; recommended implementation sequence is `RM58` -> `RM59` -> `RM60`.
  - *Project Workspace (`0753796c`):* Preserves `ProjectWorkspace`'s header and checkout switcher, preserves overview scroll, moves `HostedReviewView` out of the retired drawer, and unifies Back/Close depth and focus mode.
  - *Open in Editor:* Moving the diff branch pill to the metadata bar secures header headroom for `OpenInEditorButton`, while isolating copy-only reference builders prevents editor items from entering `PathCopyMenu`.
  - *Show in Files & `ISS.56`:* `DiffView` supports a distinct target-aware host action callback (omitted in standalone tabs), and `ChangesTree` keeps interactive row controls outside `<summary>`.
- **Transition:** Ship daemon and embedded Web UI together in a single release; no database or persisted-state migration required.

## Architectural Decisions

- **DEC.01: Unify Chat View / External Sessions via `CenterInspectionStage` while preserving `ProjectWorkspace`'s project header bar (and keeping `.sf-project-overview` mounted hidden/`inert`).**
  - *Why:* Eliminates `FileViewerDrawer` everywhere, unifies Back/Close depth and `HostedReviewView`, preserves `0753796c`'s checkout switcher in Project View, and preserves overview scroll on Back.
  - *Alternatives rejected:* Unmounting `.sf-project-overview` (loses scroll on multi-checkout projects); covering the Project header permanently (loses checkout switching in Project View).
- **DEC.02: Realize single-mount full-width focus mode (`none | center | terminal`) via `.sf-work[data-focus]` CSS layout while separating saved dock preferences, mount state, TopBar presentation, and exposure.**
  - *Why:* Preserves a single live `TerminalViewport` PTY WebSocket throughout expansion (including across the `1120px` preference bucket) and on returning to an open Inspector without portals or reconnects, keeps center state intact underneath, and guarantees TopBar buttons reveal rather than hide the requested sidebar. If the operator resizes across `1120px` into a closed-Inspector preference bucket and clicks `Restore width`, returning to that bucket's closed Inspector detaches the viewport (preserving the live daemon PTY for instant replay on reopen), whereas clicking Top Bar `Inspector` exits focus mode and explicitly opens Inspector in that bucket.
  - *Alternatives rejected:* Moving Terminal into `<main>` with a right-panel stub (dead 350 px stub + displaces open diff); gating Terminal mount solely on `activity.visible` (detaches PTY while expanded across `1120px`).
- **DEC.03: Coordinate inspection selection, tab persistence, and semantic header depth through one `MonitorShell` + `useReview` transition seam.**
  - *Why:* Keeps `Diff + Terminal` alive across both tab switches and `[`/`]` file paging, prevents sibling surfaces (`HostedReviewView`, `BrowserFilePreview`, `DiffView`) from masking each other, and keeps Back/Close accurate on cold URLs and nested stacks.
  - *Alternatives rejected:* Independent transient overlays with priority rendering (causes hidden masking and inconsistent Back); deriving header Close from `history.state.reviewDepth`.
- **DEC.04: Add `Subfleet-Patch-Version` header on `GetDiff` / `GetProjectDiff`, dedicated version-checked `/diff/contents` endpoints taking parent `layer` + concrete `section`, and a client-side pre-hydration hunk-compatibility check.**
  - *Why:* Prevents `@pierre/diffs` context corruption when files change between initial patch load and lazy expansion, supports dual-section `local` diffs cleanly, keeps initial patch payloads compact (`NRQ.02`), and aligns directly with *Live Workspace Monitoring*. Because Git's unstaged `git diff` compares against clean-filtered worktree output (`.gitattributes` clean filters) whereas `os.OpenRoot` reads raw disk bytes safely without re-executing filters, `Subfleet-Patch-Version` equality alone is not sufficient for clean-filtered worktree files; verifying hunk line/trailing compatibility before handing files to `@pierre/diffs` rejects incompatible unstaged payloads cleanly without mutating `FileDiffMetadata` or losing rendered hunks.
  - *Alternatives rejected:* Unversioned `/diff/contents` (confirmed `DiffRowCursor` error on concurrent agent edits); executing `.gitattributes` clean filters inside content reads (extra complexity and side effects for a rare case); embedding full files in `GetDiff` (violates constrained-link budgets).
- **DEC.05: Reuse `useCheckout`, lazy `DiffView`, and read-only `ChangesTree` via a narrow comparison navigation contract in lazy `DiffViewerPage` (`/tasks/:taskId/diff`, `/projects/:projectKey/diff`).**
  - *Why:* Delivers multi-monitor diff review with a collapsible right-side `Changes` list (selection, filter, path copy) without duplicating Git write orchestration or shell `Review` coupling, keeping standalone staging out of scope per `FRQ.10`.
  - *Alternatives rejected:* Passing full shell `useReview` to standalone tabs (routes back into the shell); duplicating `ChangesPanel` mutation workflows into standalone tabs (disproportionate scope beyond `FRQ.10`).
- **DEC.06: Let `@pierre/diffs` `FileDiff` remain the single hydration owner behind one version-checked `loadDiffFiles` callback, and retain last-good presentation keyed by `(identity, patchVersion)`.**
  - *Why:* Installed `@pierre/diffs` `1.7.3` triggers `loadDiffFiles` natively for both hunk separators and `expandUnchanged`, eliminating duplicate manual `hydratePartialDiff` logic; version keying prevents window refocus or unrelated staging from wiping expanded context.
  - *Alternatives rejected:* Keying `FileDiffMetadata` by `checkout.dataUpdatedAt` (resets expanded diff on refocus); manual `hydratePartialDiff` competing with `@pierre/diffs`.
- **DEC.07: Replace `PathCopyButtons` with copy-only `PathCopyMenu` and carry optional non-authoritative `?base=` / `?baseDir=` display hints into standalone tabs.**
  - *Why:* Isolates header copy actions from future `Open in Editor` / `Show in Files` context-menu entries and preserves eligible relative path/line copying in standalone tabs without altering daemon file grant schemas.
  - *Alternatives rejected:* Sharing `useReferenceActions` directly (leaks editor actions into header copy menu); encoding display base inside opaque server grants (unnecessary backend churn).
- **DEC.08: Split eager `useCheckout` + lightweight identity helpers out of lazy `DiffView.tsx` and move checkout branch pill to the diff metadata bar.**
  - *Why:* Enforces startup bundle exclusion of `DiffView` (`NRQ.02`) and secures ~120 px of horizontal header headroom for long paths and planned peer controls (`NRQ.01`).
  - *Alternatives rejected:* Keeping `DiffView` statically imported via `Changes.tsx` (defeats startup bundle isolation).

## Architecture Risks

- **MEDIUM — `@pierre/diffs` split-mode horizontal scrollbars and collapse-reset behavior:** Browser-specific scrollbar visibility in `overflow: 'scroll'` split mode and ensuring `Collapse unmodified lines` clears prior incremental hunk expansions rely on `@pierre/diffs` runtime internals.
  - *Mitigation:* Verify in real browser tests across Dark/Light themes during implementation; if `FileDiff` requires calling `clearHunkExpansions()` or resetting its internal expansion map on `expandAll: true -> false`, keep that logic isolated in one wrapper component using already-loaded contents.
- **MEDIUM — Coordinated transition regressions across Chat View, External Sessions, Project View, and narrow mobile overlays:** Unifying four inspection surfaces and focus mode touches `MonitorShell`, `useReview`, `usePanels`, and `ProjectWorkspace`.
  - *Mitigation:* Cover every transition loop (diff -> Terminal -> next file, Create PR -> select file, nested links -> Back/Close, focus expand/restore across `1120px` and `920px`, narrow overlay dismiss, cold URLs) with automated frontend integration tests.
- **LOW — Non-atomic multi-read window during continuous local writes:** Local `projectdir` reads Git status/index and working-tree files sequentially without a filesystem lock.
  - *Mitigation:* Pre- and post-read `Subfleet-Patch-Version` checks detect almost all concurrent edits and return `409 stale`; a daemon lock or snapshot store is disproportionate for a single-owner local tool (accepted limitation).

## Trade-off/technical debt

- **Pros:** Retires the only right-side AntD `<Drawer>`, unifies inspection UX, delivers version-safe lazy diff expansion, single-mount full-width Terminal focus, enforceable startup bundle isolation, and clean synchronization with *Live Workspace Monitoring*, *Open in Editor*, *Show in Files*, and *Project Workspace*.
- **Cons:** Re-running the parent comparison patch before/after `/diff/contents` adds bounded Git work strictly on explicit expand clicks (never on initial diff load). Standalone diff tabs keep the right `Changes` list read-only (staging remains in the main Workbench `Changes` panel). Legacy bare `/files/:token` links without `?base=` offer `Copy absolute path` only.
- **Accepted limitations:**
  1. Partial patches before hydration cannot display an exact trailing EOF line count without pre-reading the full file; `@pierre/diffs`'s native provisional trailing-context separator is accepted until hydration.
  2. Continuous writes during local diff/content reads cannot be snapshotted atomically without a filesystem lock; bounded `409 stale` recovery is accepted.
  3. Unstaged files whose `.gitattributes` clean filters transform worktree line content relative to raw disk bytes fall back safely to patch-only review with an inline diagnostic (detected prior to `@pierre/diffs` hydration without corrupting rendered hunks).
  4. Unsent composer draft preservation (`FRQ.01`) applies to managed chats only (External Sessions are read-only with no composer); scroll preservation applies to both.

## Assumptions

- Installed `@pierre/diffs` (`^1.7.3`) `FileDiff` `loadDiffFiles` + `expandUnchanged` behavior (verified directly in Chromium against installed `1.7.3`) remains available without library upgrades.
- Existing `1 MiB` per-side blob limit (`review.MaxPreviewBlobBytes`, matching existing `projectdir.maxContent` and `gitops.previewBlobBytes`) is sufficient for unmodified-context expansion; larger files remain classified as `oversized` and omit expansion controls.

## Open Questions

None. All architectural questions raised during review (`QST.01`–`QST.04` — standalone read-only list, filter-excluded pager omission, parent-layer + concrete-section version contract & full collapse reset, and `?base=` display hint for standalone relative copy) are resolved above and aligned with [mockup.html](mockup.html).

## Standards Deviations

None. All Go interfaces extend existing consumer-owned contracts (`internal/controller/web/checkout_interfaces.go` and `internal/usecase/workbench/interfaces.go`), all HTTP contracts are declared in TypeSpec, all deferred views stay outside startup chunks, and no custom hacks bypass project rules.

## References

- [problem.md](problem.md)
- [terms.md](terms.md)
- [prd.md](prd.md)
- [mockup.html](mockup.html)
- [scenarios.md](scenarios.md)
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md)
- [`docs/specs/features/web-workbench-project-workspace/solution.md`](../web-workbench-project-workspace/solution.md)
- [`docs/specs/features/web-workbench-open-in-editor/solution.md`](../web-workbench-open-in-editor/solution.md)
- [`docs/specs/features/web-workbench-live-workspace-monitoring/solution.md`](../web-workbench-live-workspace-monitoring/solution.md)
- [`docs/specs/features/web-workbench-show-in-files/proposal.md`](../web-workbench-show-in-files/proposal.md)
- [`docs/specs/issues/web-changes-tree-interactive-summary/problem.md`](../../issues/web-changes-tree-interactive-summary/problem.md)
