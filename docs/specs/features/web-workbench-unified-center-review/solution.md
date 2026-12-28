# Technical Solution: Web Workbench Unified Center Stage and Diff Review

## Problem Statement

See [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), [mockup.html](mockup.html), [scenarios.md](scenarios.md), and [architecture.md](architecture.md).

Operators currently review diffs in a narrow unified-only right-side drawer with static unmodified-line separators, lose access to the right Inspector (`Changes`, `Files`, `Terminal`) whenever inspecting diffs, files, links, or PR/MR forms in Chat View, lack a quick full-width view for wide diffs, files, or cramped right-panel terminal output, and repeatedly misread bare `./` and `/` header path-copy controls.

This solution builds directly on committed `master` baseline `c78833cd` (built atop `0753796c` Project Workspace `RM55` and live Git worktree top-level verification) and synchronizes its contracts and layout boundaries with the neighboring specifications: *Live Workspace Monitoring* (shared `Subfleet-Patch-Version` contract, exposure semantics, and last-good retention), *Open in External Editor*, *Show in Files*, and *ISS.56* (`ChangesTree` interactive summary fix).

## Proposed Solution

Implement the approved architecture ([`DEC.01`–`DEC.08`](architecture.md#architectural-decisions)) across four cohesive parts without adding third-party packages, new Go modules, or database tables:

1. **Version-validated lazy diff contents API (Go backend + TypeSpec):** Extend `GetDiff` and `GetProjectDiff` with an additive `Subfleet-Patch-Version` response header (leaving `WebDiff` JSON bodies unchanged) and add `GetDiffContents` and `GetProjectDiffContents` serving bounded `1 MiB` UTF-8 before/after file versions strictly on demand, validated before and after bounded side reads against the displayed patch version without a redundant intermediate checkout lookup.
2. **Unified center stage, coordinated navigation, and single-mount focus mode (Web Workbench shell):** Retire `FileViewerDrawer` (preserving its full transcript-link grant/renewal resolver inside `CenterInspectionStage`), render `DiffView`, `FileViewer`, and width-bounded `HostedReviewView` inline inside `<main>` (isolated stacking context for Chat View/External Sessions) and `ProjectWorkspace` (keeping `.sf-project-overview` mounted hidden/`inert`), coordinate all sibling replacements and Back/Close depth across `MonitorShell` + `useReview`, and implement `focusMode: 'none' | 'center' | 'terminal'` via `.sf-work[data-focus]` CSS layout with separated dock preference, mount, TopBar reveal, and exposure states.
3. **Upgraded lazy `DiffView`, standalone `DiffViewerPage`, and copy-only `PathCopyMenu`:** Extract eager `useCheckout` + lightweight metadata helpers out of `Changes.tsx` so lazy `DiffView` stays strictly outside startup chunks; wire `@pierre/diffs` `FileDiff` as the single hydration owner with a pre-hydration hunk-compatibility guard (protecting against `.gitattributes` clean filters and rare concurrent edits) and a unified Changes/patch/contents retention decision table; add `Split | Unified` (auto-`Unified` when narrow), `Word wrap | Scroll`, `<current>/<total>` + `[`/`]`, metadata-bar branch placement, lazy standalone `/tasks/:taskId/diff` and `/projects/:projectKey/diff` routes with collapsible right-side read-only `ChangesTree`, and copy-only `PathCopyMenu` with `?base=` display forwarding placed before `#L` fragments.
4. **UI guidelines and test migration:** Update `docs/guidelines/ui-controls-and-navigation.md` and migrate/extend Go unit/integration/E2E, frontend unit/integration, Chromium renderer, and `task build-web` startup bundle checks.

```mermaid
---
config:
  layout: elk
  flowchart:
    wrappingWidth: 700
    htmlLabels: true
---
sequenceDiagram
  participant UI as DiffView (FileDiff)
  participant API as controller/web
  participant UC as workbench.Reviewer
  participant Git as projectdir / gitops

  UI->>API: GET /diff (root, path, layer, base/commit)
  API->>UC: Diff(target, root, path, layer, base, commit)
  UC->>Git: Patch / CommittedPatch / CommitFilePatch
  Git-->>UC: bounded ReviewDiff
  UC-->>API: ReviewDiff + SHA-256 Version
  API-->>UI: 200 WebDiff + Subfleet-Patch-Version

  Note over UI: Operator clicks hunk separator or Expand all
  UI->>API: GET /diff/contents (layer, section, Subfleet-Patch-Version)
  API->>UC: DiffContents(..., expectedVersion)
  UC->>Git: Resolve root/base + pre-check parent patch Version
  alt Version mismatch
    UC-->>API: review.ErrStale
    API-->>UI: 409 stale (keep hunks, show inline alert)
  else Version matches
    UC->>Git: Read bounded 1 MiB old/new UTF-8 sides (reuse root/base)
    UC->>Git: Fresh post-check authorization + parent patch Version
    UC-->>API: review.DiffContents
    API-->>UI: 200 WebDiffContents
    UI->>UI: Pre-hydration hunk check -> FileDiff hydrates in place
  end
```

### Folder structure

```txt
api/operator/
  main.tsp                                       # Existing: add WebDiffResponse (Subfleet-Patch-Version header on GetDiff/GetProjectDiff), WebGitDiffContentSection, WebDiffContents, GetDiffContents, GetProjectDiffContents
  *.gen.go, webapi/server.gen.go                 # Existing (generated via go generate ./api/operator then task generate)
  web_schema_test.go                             # Existing: assert Subfleet-Patch-Version header and /diff/contents schema bindings
internal/
  domain/review/
    review.go                                    # Existing: add MaxPreviewBlobBytes (1 MiB) and DiffContents value object (no serialization tags)
  controller/web/
    checkout_interfaces.go                       # Existing: extend ReviewUsecase with DiffContents; regenerate checkout_interfaces_mock_test.go
    review_types.go                              # Existing: add Version string field to ReviewDiff
    review.go                                    # Existing: wrap GetDiff200JSONResponse with Body + Headers; add GetDiffContents + mapDiffContents
    project_review.go                            # Existing: wrap GetProjectDiff200JSONResponse with Body + Headers; add GetProjectDiffContents
    review_test.go                               # Existing: unit tests for header emission, diff contents handlers, and error mapping
  usecase/workbench/
    interfaces.go                                # Existing: extend ReviewFiles (Contents) and GitInspector (CommittedContents, CommitFileContents); regenerate interfaces_mock_test.go
    review_history.go                            # Existing: factor diff-with-resolved-context helper; populate Version in Diff; add DiffContents with single whitelist check and pre/post validation
    review_version.go                            # New: canonical SHA-256 patchVersion over all projected ReviewDiff fields + (layer, section) whitelist
    review_test.go                               # Existing: unit tests for version determinism, pre/post mismatch -> ErrStale, (layer, section) whitelist
  infra/projectdir/
    review.go, diff.go                           # Existing: align maxContent with review.MaxPreviewBlobBytes; fix .R unstaged rename paths in layerPaths
    diff_contents.go                             # New: Review.Contents for staged (HEAD vs index) and unstaged (index vs os.OpenRoot worktree), handling unborn HEAD, RM, .R, .A, filename-safe cat-file -s
    diff_contents_test.go                        # New (integration): staged/unstaged, unborn HEAD, RM, .R, .A, newlines in path, symlink escape, protected, oversized, binary
  infra/gitops/
    patch.go                                     # Existing: align previewBlobBytes with review.MaxPreviewBlobBytes; factor admitted-file + unique rawDiffEntry helper
    contents.go                                  # New: CommittedContents and CommitFileContents reading unique --raw --no-abbrev -z blob OIDs
    contents_test.go                             # New (integration): committed/commit, root commit, modified & pure renames, file->dir replacement, type-change T, submodule, oversized, binary
web/
  build/
    startupPolicy.ts                             # Existing: replace .sf-git-review-drawer with .sf-hosted-review; guard DiffView.tsx, HostedReviewView.tsx, DiffViewerPage.tsx
  src/
    App.tsx                                      # Existing: add lazy /tasks/:taskId/diff and /projects/:projectKey/diff routes before wildcard
    styles.css, workbench.css                    # Existing: isolate <main> stacking context, add .sf-center-stage & .sf-work[data-focus], remove retired drawer & PathCopyButtons rules, review <=520 branch pill rule
    api/
      schema.gen.ts                              # Existing (regenerated via task generate)
      types.ts                                   # Existing (manual aliases): add DiffContents, DiffContentSection, DiffResult
      client.ts, client.test.ts                  # Existing: fetchDiff uses requestResponse (returns { diff, version }); add fetchDiffContents sending Subfleet-Patch-Version header; update tests
    state/
      useReview.ts, useReview.test.ts            # Existing: preserve active panel/worktree/checkout on tab() and diff(); preserve subagent pathname when diffing over session; single-navigation sibling replacement clearing arg/item/slot/source/file
      diffRoute.ts                               # New: shared selector codec, DiffSelection, DiffHostNavigation, and normalized diffViewKey(target, selection)
      usePanels.ts                               # Existing: expose desktop flag clearly alongside saved dock preferences
    components/
      shell/
        MonitorShell.tsx                         # Existing: replace FileViewerDrawer with CenterInspectionStage; own focusMode, coordinated sibling clearing, unified exposure, layered Escape, TopBar reveal
        Panel.tsx                                # Existing: single expanded?: boolean prop keeping children stable while overriding hidden/flexBasis/header/splitter
        TopBar.tsx                               # Existing: render outline icon, title, badge, aria-expanded, and reveal-on-click using effectiveVisible
      projects/
        ProjectWorkspace.tsx                     # Existing: include hosted in activePreview; render HostedReviewView inline; keep .sf-project-overview mounted hidden+inert; unify semantic Back/Close
        project-workspace.css                    # Existing: hide .sf-project-workspace-header under .sf-work[data-focus="center"]
      fileviewer/
        FileViewerDrawer.tsx                     # Deleted (migrate tests to CenterInspectionStage.test.tsx)
        CenterInspectionStage.tsx                # New: unified inline center stage for Chat View & External Sessions (hosted, link with migrated grant/renewal resolver + stable scrollKey, browser, lazy diff)
        BrowserFilePreview.tsx                   # Existing: retire drawer mode; enforce semantic Back/Close (depth 1 -> Back only; depth > 1 -> Back + Close)
        FileViewer.tsx                           # Existing: thread focus-mode props to FileViewerHeader; keep scrollKey stable across tab switches
        FileViewerHeader.tsx, FileViewerHeader.css # Existing: retire 'drawer' presentation; replace PathCopyButtons with PathCopyMenu; place ?base= before #L in standalone route; add focus-mode toggle
        FileViewerPage.tsx                       # Existing: parse ?base= separately from pathname + hash, pass as registeredBase, preserve across nested links
      files/
        PathCopyButtons.tsx                      # Deleted (all callers migrated to PathCopyMenu)
        PathCopyMenu.tsx, PathCopyMenu.css       # New: quiet-chrome [copy + caret] dropdown with middle-truncated filename/line previews and full tooltips
        ReferenceActions.tsx                     # Existing: extract copy-only useCopyReferenceItems returning native AntD menu items with optional preview formatter
      changes/
        useCheckout.ts                           # New (eager): extract useCheckout, checkoutReference, and lightweight CheckoutProps/FileChange/Layers/Problem/reviewMessage (zero @pierre/diffs imports; updated imports in ChangesPanel, CheckoutIdentity, ChangesTree, MonitorShell, ProjectWorkspace)
        DiffView.tsx, changes.css                # Lazy: retained-snapshot decision table, Split/Unified + ResizeObserver, Wrap/Scroll, counter + [/], metadata-bar branch, optional host slots
        DiffPatchPart.tsx                        # Lazy-only child of DiffView: patch parsing, per-section renderer and pre-hydration verification
        HostedReviewView.tsx, git-review.css     # Renamed from GitReviewDrawer.tsx: centered 680 px max-width inline layout with leading Back header (preserve Generate title and description & drafts)
        ChangesTree.tsx, changes-tree.css        # Existing: group writable props into optional mutations?: TreeMutations (read-only when omitted); load shared tree CSS on lazy tree path; keep actions outside <summary> (ISS.56); unify effective selection/order with DiffView
        DiffViewerPage.tsx                       # New (lazy): standalone diff tab with collapsible right-side read-only Changes list
      terminal/
        TerminalPane.tsx, TerminalPane.css       # Existing: add Expand to full width / Restore width toggle next to +; notify settled empty list via onSessionsEmpty
        TerminalViewport.tsx                     # Existing: guard measure() against 0x0 hidden host on initial, delayed, and resize callbacks
docs/guidelines/
  ui-controls-and-navigation.md                  # Existing: update drawer-free center stage, focus mode, diff controls, standalone tab, and path-copy menu guidance
tests/
  cases/workbench/                               # Existing: extend review_mentions_changes_diff.jsonc and project_checkout_api.jsonc for Subfleet-Patch-Version and /diff/contents
```

### Data Models

- **`internal/domain/review.DiffContents`** (`internal/domain/review/review.go`):
  - `Preview Preview` — reuses existing `review.Preview` constants (`Text`, `Binary`, `Oversized`, `Conflict`, `Submodule`, `Inaccessible`).
  - `Diagnostic mo.Option[string]` — original adapter diagnostic for an unavailable text preview, absent when there is no diagnostic.
  - `OldName mo.Option[string]`, `OldContent mo.Option[string]` — repository-relative source path and UTF-8 bytes of the before side (`mo.Some("")` for an empty file; `mo.None[string]()` when absent or `Preview != Text`).
  - `NewName mo.Option[string]`, `NewContent mo.Option[string]` — repository-relative destination path and UTF-8 bytes of the after side (`mo.Some("")` for an empty file; `mo.None[string]()` when absent or `Preview != Text`).
  - Every `review.DiffContents` struct literal initializes all 6 fields explicitly (complying with `exhaustruct_v5`).
  - Shared constant: `MaxPreviewBlobBytes = 1 << 20` (`1 MiB`), referenced by `projectdir` (`maxContent = review.MaxPreviewBlobBytes`) and `gitops` (`previewBlobBytes = review.MaxPreviewBlobBytes`).
- **`web.ReviewDiff`** (`internal/controller/web/review_types.go`):
  - Adds `Version string` (hex-encoded SHA-256 digest written only to the HTTP `Subfleet-Patch-Version` header; initialized in both `ReviewDiff` literals in `internal/usecase/workbench/review_history.go`).
- **Frontend `DiffSelection`, `DiffHostNavigation`, and `diffViewKey`** (`web/src/state/diffRoute.ts`):
  - `DiffSelection`: `{ root: string; path: string; layer: Layer; base?: string; commit?: string; uncommitted?: boolean; baseDir?: string }`.
  - `diffViewKey(target, selection)`: single normalized identity string over `(workspaceTargetKey(target), root, path, layer, base ?? '', commit ?? '')`, used identically as the React `key` on `DiffView` (discarding prior state automatically on selection change) and as the async guard identity.
  - `DiffHostNavigation`: `{ selection?: DiffSelection; selectDiff(root: string, path: string, scope: DiffOptions): void; onBack?: () => void; onOpenStandalone?: () => void; onShowInFiles?: (path: string) => void }`.
- **Frontend `FocusMode` & exposure** (`web/src/components/shell/MonitorShell.tsx`):
  - `focusMode: 'none' | 'center' | 'terminal'` (ephemeral, never persisted).
  - Derived exposure booleans (`centerExposed`, `terminalExposed`, `timelineVisible`) shared across `Timeline`, session stream, find bar, `DiffView`, and future *Live Workspace Monitoring*.
- **Frontend browser preferences (`localStorage` via `usePreference`):**
  - `subfleet:diff-style`: `'split' | 'unified'` (default `'split'`).
  - `subfleet:diff-wrap`: `'wrap' | 'scroll'` (default `'wrap'`).

### Programming Interfaces

- **`web.ReviewUsecase`** (`internal/controller/web/checkout_interfaces.go` — provider: `internal/usecase/workbench.Reviewer`, consumer: `internal/controller/web.Service`):
  ```go
  DiffContents(
      ctx context.Context,
      target ReviewTarget,
      root, path string,
      layer gitops.DiffLayer,
      section gitops.DiffLayer,
      base, commit mo.Option[string],
      expectedVersion string,
  ) (review.DiffContents, error)
  ```
  Regenerate `internal/controller/web/checkout_interfaces_mock_test.go`.
- **`workbench.ReviewFiles`** (`internal/usecase/workbench/interfaces.go` — provider: `internal/infra/projectdir.Review`, consumer: `internal/usecase/workbench.Reviewer`):
  ```go
  Contents(ctx context.Context, root, path string, staged bool) (checkout.DiffContents, error)
  ```
- **`workbench.GitInspector`** (`internal/usecase/workbench/interfaces.go` — provider: `internal/infra/gitops.Service`, consumer: `internal/usecase/workbench.Reviewer`):
  ```go
  CommittedContents(ctx context.Context, root, baseRef, path string) (checkout.DiffContents, error)
  CommitFileContents(ctx context.Context, root, commit, path string) (checkout.DiffContents, error)
  ```
  Regenerate `internal/usecase/workbench/interfaces_mock_test.go`.
- **`useCopyReferenceItems`** (`web/src/components/files/ReferenceActions.tsx` — consumers: `PathCopyMenu` and `useReferenceActions`):
  - Builds native copy-only AntD `MenuProps['items']` (plus `manualDialog` and `copyValue`), accepting an optional `renderLabel?: (label: string, referenceText: string) => ReactNode` so `PathCopyMenu` renders middle-truncated filename/line previews + full hover tooltips while row/line context menus keep plain labels and compose future commands (`Open in Editor`, `Show in Files`) outside it.
- **`ChangesTree` optional `mutations`** (`web/src/components/changes/ChangesTree.tsx`):
  - Accepts narrow selection (`selected`, `onOpen`) and optional `mutations?: { stagePrimary: boolean; disabled: boolean; run: Run }`. When `mutations` is omitted (standalone tab), all Stage/Unstage/Discard/Delete buttons, menus, and Popconfirms are excluded cleanly.
- **`TerminalPaneProps`** (`web/src/components/terminal/TerminalPane.tsx`):
  - Adds optional `focusExpanded?: boolean`, `canToggleFocus?: boolean`, `onToggleFocus?: () => void`, and `onSessionsEmpty?: () => void`.

### Contracts

#### 1. TypeSpec Operator HTTP Contract (`api/operator/main.tsp`)

1. **Additive `Subfleet-Patch-Version` header on existing `GetDiff` and `GetProjectDiff`:**
   ```tsp
   model WebDiffResponse {
     @statusCode status: 200;
     @header("Subfleet-Patch-Version") patchVersion: string;
     @body body: WebDiff;
   }
   ```
   Replace bare `WebDiff` in the return unions of `getDiff` and `getProjectDiff` with `WebDiffResponse`. The JSON body `WebDiff` remains unchanged. Generated `GetDiff200JSONResponse` and `GetProjectDiff200JSONResponse` become structs carrying `Body: mapReviewDiff(diff)` and `Headers: webapi.GetDiff200ResponseHeaders{SubfleetPatchVersion: diff.Version}` (and its project counterpart).

2. **New lazy diff-contents endpoints (`GetDiffContents` and `GetProjectDiffContents`):**
   ```tsp
   union WebGitDiffContentSection {
     staged: "staged",
     unstaged: "unstaged",
     committed: "committed",
     commit: "commit",
   }

   model WebDiffContents {
     preview: WebChange.preview;
     diagnostic?: string;
     old_name?: string;
     old_content?: string;
     new_name?: string;
     new_content?: string;
   }

   @get
   @route("/api/v1/web/tasks/{id}/diff/contents")
   @operationId("GetDiffContents")
   @tag("web")
   op getDiffContents(
     @path id: string,
     @query root: string,
     @query path: string,
     @query layer: WebGitDiffLayer,
     @query section: WebGitDiffContentSection,
     @query session_id?: string,
     @query base?: string,
     @query commit?: string,
     @header("Subfleet-Patch-Version") patchVersion: string,
   ): WebDiffContents | WebReviewFailure | { @statusCode status: 400; @body detail: ErrorDetail; };

   @get
   @route("/api/v1/web/projects/{projectKey}/diff/contents")
   @operationId("GetProjectDiffContents")
   @tag("web")
   op getProjectDiffContents(
     @path projectKey: string,
     @query root: string,
     @query path: string,
     @query layer: WebGitDiffLayer,
     @query section: WebGitDiffContentSection,
     @query worktree_id?: string,
     @query base?: string,
     @query commit?: string,
     @header("Subfleet-Patch-Version") patchVersion: string,
   ): WebDiffContents | WebReviewFailure | { @statusCode status: 400; @body detail: ErrorDetail; };
   ```
   - Note: `WebDiffContents.preview` references `WebChange.preview` (matching `api/operator/main.tsp`'s anonymous union without renaming existing Go symbols).
   - Map `mo.Option[string]` fields via `.ToPointer()` so `mo.Some("")` serializes as `""` and `mo.None[string]()` omits the key.
   - **Staged regeneration order:** run `go generate ./api/operator` first (after `task build-web` if `dist/` is absent), update the `GetDiff`/`GetProjectDiff` 200 struct literals, add `GetDiffContents`/`GetProjectDiffContents` handlers and port implementations, then run `task generate` to regenerate both mock files and `web/src/api/schema.gen.ts` (and add thin type aliases in `web/src/api/types.ts`).

#### 2. Standalone SPA Routes (`web/src/App.tsx` + `web/src/state/diffRoute.ts`)

- `/tasks/:taskId/diff?root=<root>&diff=<path>[&worktree=<sessionId>][&uncommitted=1][&layer=<layer>][&base=<ref>][&commit=<oid>][&baseDir=<registeredBase>]`
- `/projects/:projectKey/diff?root=<root>&diff=<path>[&checkout=<worktreeId>][&uncommitted=1][&layer=<layer>][&base=<ref>][&commit=<oid>][&baseDir=<registeredBase>]`
- `/files/:token[?base=<registeredBase>][#L<start>[-L<end>]]` (`?base=` strictly precedes `#L...` so the query parameter is never swallowed into the URL fragment).
- `internal/controller/web/static.go` already serves `index.html` for non-`/api/` SPA routes.

### Behavior and Configuration

#### 1. Backend Patch Version, Validation & Lazy Content Reads

- **Canonical `Subfleet-Patch-Version` (`internal/usecase/workbench/review_version.go`):**
  Compute a deterministic SHA-256 hex digest over length-prefixed ordered fields with explicit option-presence bits covering the full projected `web.ReviewDiff`: `File.Path`, `File.Original` (present + value), `File.Preview`, `File.Diagnostic`, `File.Index` (`Status` + `Lines` present/added/removed), `File.Worktree` (`Status` + `Lines` present/added/removed), `CommittedLayer` (present + `Status` + `Lines`), `Index`, `Worktree`, and `Committed` (present + value).
- **Single whitelist check & factored pre/post validation (`Reviewer.DiffContents`):**
  1. Own `(layer, section)` whitelist validation once in `Reviewer.DiffContents` (returning `workspace.ErrInvalidRequest` -> `400`):
     - Require non-empty `expectedRoot`, `path`, `expectedVersion` (preserving valid whitespace in Git paths).
     - Allowed `(layer, section)` pairs: `("local", "staged")`, `("local", "unstaged")`, `("staged", "staged")`, `("unstaged", "unstaged")`, `("committed", "committed")`, `("commit", "commit")` (requiring non-empty `commit` when `layer == "commit"`). Reject any other pair or unknown enum value.
  2. Factor internal `diffResolved(ctx, target, expectedRoot, path, layer, base, commit)` returning `(web.ReviewDiff, reviewRoot, resolvedBaseRef string, error)` (reusing existing `selectedReviewRoot`, `reviewBase`, and pinned-ref stale translation `errors.Join(review.ErrStale, err)`).
  3. Call `beforeDiff, selected, resolvedBase, err := s.diffResolved(...)`:
     - Verify `beforeDiff.Version == expectedVersion`; on mismatch return `review.ErrStale` (`409 stale`).
     - For local sections (`staged` / `unstaged`), verify the requested section is actually present on `beforeDiff.File` (`Index.Status != ""` / `Worktree.Status != ""`) BEFORE short-circuiting non-text previews (returning `review.ErrStale` if absent).
     - If `beforeDiff.File.Preview != review.Text`, return explicit `review.DiffContents` with `Preview`, `Diagnostic`, and `mo.None[string]()` for all four side fields without reading blobs.
  4. Read bounded sides using the already-resolved `selected.path` and `resolvedBase` (eliminating a redundant intermediate checkout resolution):
     - `staged` / `unstaged` -> `s.files.Contents(ctx, selected.path, path, section == gitops.DiffLayerStaged)`
     - `committed` -> `s.git.CommittedContents(ctx, selected.path, resolvedBase, path)` (reusing the exact same `reviewBase` ref and stale-ref handling as `CommittedPatch`)
     - `commit` -> `s.git.CommitFileContents(ctx, selected.path, commit.OrEmpty(), path)`
  5. Run a fresh post-read verification with `s.diffResolved(...)`. Preserve any verification error, including its access or availability classification. Return `review.ErrStale` (`409 stale`) only if verification succeeds but the version differs from `expectedVersion`; otherwise return the read `review.DiffContents`.
- **Local side reads (`internal/infra/projectdir/diff_contents.go` + `diff.go`):**
  - Wrap with `readTimeout` matching `Patch`, and call `s.changes(ctx, root, mo.Some(path))` first for live admission, protected-path filtering, rename pairing, and preview status.
  - Fix `layerPaths` in `diff.go` so unstaged intent-to-add renames (porcelain `.R` from `git add -N`) include both `Original` and `Path` when diffing worktree (without altering `RM` where `Index.Status == "R"` already diffs `HEAD:Original -> :0:Path` and worktree diffs `:0:Path -> Path`).
  - Read Git blobs via filename-safe `git cat-file -s <rev>` (single revision argument — safe when paths contain newlines!) checking `<= review.MaxPreviewBlobBytes`, followed by `gitOutput` capped at `review.MaxPreviewBlobBytes` with `git cat-file blob <rev>` and `binaryData` check (`errOutputLimit` -> `Oversized`, `binaryData` -> `Binary`).
  - Side resolution rules:
    - `staged == true` (`HEAD -> index`): if `file.Index.Status == ""` -> `ErrStale`. Before side: `None` if `status.Unborn` or `file.Index.Status == "A"`, else `HEAD:<file.Original.OrElse(file.Path)>`. After side: `None` if `file.Index.Status == "D"`, else `:0:<file.Path>`.
    - `staged == false` (`index -> worktree`): if `file.Worktree.Status == ""` -> `ErrStale`. Before side: `None` if `file.Worktree.Status == "?"` or `file.Worktree.Status == "A"` (plain intent-to-add `.A` whose patch uses `/dev/null`), else `:0:<oldPath>` where `oldPath = file.Original` when `file.Index.Status == "" && file.Worktree.Status == "R"` (porcelain `.R`), otherwise `file.Path` (preserving `RM`). After side: `None` if `file.Worktree.Status == "D"`, else open `os.OpenRoot(root)` + `regularBytes` capped at `review.MaxPreviewBlobBytes` (enforcing symlink `O_NOFOLLOW`/containment; `errOutputLimit` -> `Oversized`, `binaryData` -> `Binary`, other I/O errors -> `Inaccessible`).
- **Historical side reads (`internal/infra/gitops/contents.go` + `patch.go`):**
  - Share the existing admitted-file lookup (`s.pathError(root, path)` + `s.changedPaths(ctx, root, c)` checking `excluded` -> `review.ErrProtected` before matching `file.Path`, using `diff-tree --root --diff-merges=first-parent -M`).
  - Factor `rawDiffEntry` out of `blobPreview`: parse all `--raw --no-abbrev -z` records returned for `diffPaths(file)` and require **exactly one** matching record for the admitted endpoints (preventing ambiguous file-to-directory replacements such as `D f` + `A f/child` from matching blindly; reject ambiguous extra records through the existing error path).
  - Classify mode `160000` -> `Submodule` and check `checkBlobSizes` against `review.MaxPreviewBlobBytes` before reading any blob bytes.
  - For each non-zero OID (`strings.Trim(oid, "0") != ""`), run `git cat-file blob <oid>` into `cappedOutput{limit: review.MaxPreviewBlobBytes}`, classifying truncation as `Oversized` and `!utf8.Valid || NUL` as `Binary`, setting `OldName = file.OldPath.OrElse(file.Path)` and `NewName = file.Path` (distinguishing nonzero empty-blob OID -> `mo.Some("")` from all-zero absent OID -> `mo.None[string]()`). Preserve context cancellation vs. `Inaccessible` diagnostics.

#### 2. Unified Center Stage, Coordinated Transitions & Transcript Resolver (Frontend)

- **Retire `FileViewerDrawer` & isolate `<main>` stacking context:**
  - Give `<main>` its own stacking context (`isolation: isolate; z-index: 0;`) in `styles.css` so `.sf-center-stage` (`position: absolute; inset: 0; z-index: 2;`) sits cleanly above `.sf-review` (`z-index: 1`) while remaining below `.sf-shade` (`z-index: 2` in `.sf-work`), `.sf-float` (`z-index: 3`), and `WorkspaceBoardOverlay` (`z-index: 4`).
  - Move `FileViewerDrawer.tsx`'s complete transcript-link resolver (`readOrigin` with `cursor`/`item`/`slot`/`arg`, `cachedFileGrant`, `renewFileGrant`, nested `raw_target` traversal, `grant_invalid` renewal retry, `recoverGrant`, and `onLoadedPath` cleanup) into `CenterInspectionStage.tsx`.
  - Pass a stable link-stack `scrollKey` (derived from `JSON.stringify([origin, files])`, NOT `location.key`) into `FileViewer` so switching Inspector tabs (`replace: true`) never resets Markdown scroll position.
  - In `ProjectWorkspace.tsx`: include `hosted` in `activePreview` (keeping the checkout switcher accessible during PR/MR drafting), render `HostedReviewView` inline alongside `BrowserFilePreview` and lazy `DiffView`, and keep `.sf-project-overview` mounted with `hidden={!!activePreview}` and `inert={!!activePreview}` (preserving multi-checkout scroll; never setting `inert` on `.sf-task` when a project preview is active).
- **Coordinated navigation & sibling transitions (`useReview.ts` + `MonitorShell.tsx`):**
  - `useReview.inspector(tab = explicitPanel)` preserves `panel` (when not `'activity'`), `worktree` (across ALL tabs, not only `Changes`), and `checkout`.
  - `useReview.tab(next)` updates ONLY `panel` in place (`replace: true`), preserving `location.pathname`, `diffParams`, `file`/`source`/`item`/`slot`/`arg`, `worktree`, `checkout`, and `location.state`.
  - `useReview.diff(directory, file, scope)` preserves `location.pathname` (so opening a diff over an inspected subagent keeps `/tasks/:id/sessions/:sid` or `/sessions/:sid` as parent without changing `terminalTarget`!), preserves the active `panel` (so `[`/`]` and `‹`/`›` keep `Terminal` open!) and `worktree`/`checkout`, strips incompatible transcript params (`file`, `source`, `item`, `slot`, `arg`), and replaces history when switching between sibling diffs or replacing a sibling transcript file.
  - `openFile` clears `diffParams` and `arg`/`item`/`slot`/`source`/`file` in one navigation resetting file depth to `1`; `back` / `closeFiles` clear `arg` alongside `item`/`slot`/`source`/`file`.
  - Centralize sibling clearing in `MonitorShell` (covering row clicks, Activity card toggle, hosted review open/close, checkout switch, project/chat switch, and history `POP`): opening any surface clears incompatible transient states (`setHostedReview(undefined)`, `fileBrowser.close()`, URL review params) while preserving hosted drafts in `reviewDrafts` keyed by canonical pair.
  - In `Files` (`ProjectTree` relative paths and `HostBrowser` absolute paths): compare `(workspaceTargetKey, scope, entryPath)` against the active `fileBrowser` root entry (including loading/error/nested states) so clicking the already-active item toggles the viewer closed; clear obsolete `fileBrowser` stacks on actual owner changes.
  - On narrow viewports (`< 920px`), opening a file, diff, or hosted review dismisses the floating Inspector overlay and forgets mobile Inspector history source cleanly without triggering on ordinary tab switches.
- **Semantic header Back/Close contract (`FileViewerHeader` + `DiffView` + `HostedReviewView`):**
  - Retire the `'drawer'` presentation variant from `FileViewerHeader.tsx` (`'inline' | 'standalone'`) and remove obsolete `mode` props.
  - Derive Back/Close strictly from semantic stack depth (applied identically to loaded views, `ChunkLoading`, and `ChunkErrorBoundary` fallback headers):
    - Depth 1 (`DiffView`, `HostedReviewView`, `BrowserFilePreview` with `stack.length === 1`, transcript link with `files.length === 1`) -> `onBack={closeSurface}`, `onClose={undefined}`.
    - Nested depth > 1 (`BrowserFilePreview` with `stack.length > 1`, transcript link with `files.length > 1`) -> `onBack={stepBack}`, `onClose={closeViewerStack}`.

#### 3. Single-Mount Focus Mode, Exposure & Layered `Escape`

- **Single `expanded` prop on `Panel.tsx` & `TerminalPane` mount lifecycle:**
  - `const terminalExpanded = panels.desktop && focusMode === 'terminal';`
  - Right `<Panel>` receives `expanded={terminalExpanded}` (no separate `forceVisible` prop): renders `hidden={!visible && !expanded}`, omits inline `flexBasis`, `<header>`, and `<Splitter>` when `expanded`, sets `data-expanded={expanded || undefined}`, and keeps `{children}` in the exact same React position so `TerminalPane` never unmounts when toggling expansion or crossing `1120px`.
  - `TerminalPane` mounts when `route.panel === 'terminal' && terminalTarget && (activity.visible || terminalExpanded)`.
  - `TerminalPane` invokes `onSessionsEmpty` ONLY when the query settles with zero sessions (`query.isSuccess && !query.isFetching && !busy && sessions.length === 0 && !autoStart`), never during initial loading, auto-create, or exited-but-readable tabs.
  - `TerminalViewport.tsx`: guard `measure()` at initial, delayed (`FIT_DELAY_MS`), reconnect, and `ResizeObserver` callbacks (`if (element.clientWidth === 0 || element.clientHeight === 0) return gridRef.current;`) so covering Terminal during `focusMode === 'center'` never sends a `0×0` resize frame.
  - Auto-exit `focusMode`: exit `center` when `!panels.desktop` or active center surface is not `diff`/`browser`/`link`; exit `terminal` when `!panels.desktop`, `route.panel !== 'terminal'`, `workspaceTargetKey(terminalTarget)` changes, or `onSessionsEmpty` fires.
  - Restore across `1120px`: per `DEC.02`, restoring to a closed-Inspector preference bucket detaches the viewport (preserving the live daemon PTY for instant replay), whereas clicking Top Bar `Inspector` exits focus mode and calls `activity.open()` to reveal Inspector in that bucket.
- **TopBar & `inert` & unified exposure:**
  - `TopBar` computes `effectiveVisible = focusMode === 'none' && panel.visible` for filled/outline icon, `aria-expanded`, title, and closed-only badge count; clicking either toggle during `focusMode !== 'none'` runs `setFocusMode('none'); panel.open();`.
  - Apply `inert` strictly to covered sibling containers (OR-ed with `boardOpen` and mobile `overlay`; never on an ancestor of the active surface).
  - Compute `centerExposed = !boardOpen && !overlay && focusMode !== 'terminal'` and feed it to `Timeline`, session stream, find bar, `DiffView`, and future *Live Workspace Monitoring*.
- **Layered `Escape` order (`MonitorShell.tsx`):**
  - Ignore if `defaultPrevented`, target inside `.sf-terminal-viewport`, editable input/textarea, or any visible `[role="dialog"]` / `[role="menu"]`.
  - Order: `boardOpen` -> mobile `overlay` -> if `focusMode === 'terminal'` return (never intercept shell `Escape`) -> if `focusMode === 'center'` set `focusMode('none')` -> step back one level in active center inspection (`hosted` / `link` / `browser` / `diff` / `viewingSession`).

#### 4. Eager `useCheckout`, Lazy `DiffView`, Pre-Hydration Guard, `DiffViewerPage`, and `PathCopyMenu`

- **Startup isolation (`web/src/components/changes/useCheckout.ts` + `DiffView.tsx`):**
  - Move `useCheckout`, `checkoutReference`, `CheckoutProps`, `FileChange`, `previews`, `statuses`, `Layers`, `Problem`, and `reviewMessage` into eager `useCheckout.ts` (zero `@pierre/diffs` or `shiki` imports); update all existing callers (`MonitorShell`, `ProjectWorkspace`, `ChangesPanel`, `CheckoutIdentity`, `ChangesTree`, `Changes.test.tsx`).
  - Keep `@pierre/diffs` imports in `DiffPatchPart.tsx`, imported only by lazy `DiffView.tsx`. Keep the renderer behind a chunk error boundary so the viewer retains its navigation on a renderer load failure.
  - Update `web/build/startupPolicy.ts`: replace `.sf-git-review-drawer` with `.sf-hosted-review`; guard `DiffView.tsx`, `HostedReviewView.tsx`, and `DiffViewerPage.tsx` in `deferredModules`.
- **Header-preserving `fetchDiff` & `fetchDiffContents` (`web/src/api/client.ts`):**
  - Implement `fetchDiff` using `requestResponse` (`web/src/api/transport.ts`) with `'review'`, `cache: 'no-store'`, and `signal` to return `{ diff: Diff, version: response.headers.get('Subfleet-Patch-Version') ?? '' }`.
  - Implement `fetchDiffContents` calling `${workspaceUrl(target)}/diff/contents` with `{ root, path, layer, section, base, commit, ...workspaceCheckoutParams(target) }` and HTTP header `'Subfleet-Patch-Version': version` (never in query params).
  - If a `fetchDiff` response lacks `Subfleet-Patch-Version`, refresh the patch once; if still absent, render the patch normally with expansion disabled and an inline diagnostic (matching *Live Workspace Monitoring*).
- **Unified retention & failure decision table (`DiffView.tsx` — keyed by `diffViewKey(target, selection)`):**
  Because `DiffView` is React-keyed on `diffViewKey(target, selection)`, changing target/root/path/layer/base/commit cleanly mounts a fresh instance with zero stale bleed. Within one mounted `DiffView`:

  | Observed outcome | Action |
  | --- | --- |
  | Cold invalid / error (no prior snapshot) | Show inline `Problem` / unavailable message only. |
  | Owner/root changed or confirmed access loss (`403`, `404`, `422` on Changes, patch, or contents) | Cancel in-flight reads, purge retained snapshot, show `Problem`. |
  | Ambiguous binding failure (`409 stale` or root mismatch) while retained snapshot exists | Suspend display briefly, run one non-placeholder `checkout.refetch()` verifying original `(target, root)`. If verification fails, purge retained snapshot; if same root is confirmed valid, treat as vanished comparison below. |
  | Same authorized root, comparison vanished from Changes (for example, staging the open unstaged file) — accounting for `git_state.history_error` before declaring historical absence | Keep last successful diff rendered with an out-of-date alert banner, disable stepping and new hydration. |
  | Path filter excludes current file (`index < 0`) while comparison is still live | Keep live diff open, omit `<current>/<total>`, disable `‹`/`›` and `[`/`]`. |
  | Refresh returns same `Subfleet-Patch-Version` | Reuse existing `FileDiffMetadata` instance (preserve expanded lines, scroll, and zero `/diff/contents` refetch). |
  | Refresh returns new `Subfleet-Patch-Version` | Replace `FileDiffMetadata` cleanly and reset `expandAll` to `false` (never auto-fetching full files on refresh without a click). |
  | Contents fails (`409 stale` with intact access, transient error, non-text 200, or pre-hydration mismatch) | Keep rendered hunks and any hydrated metadata in other sections. Show the failure inline and exclude that section from expansion until Refresh. Disable the header toggle when no usable expandable section remains. A stale response clears file-wide intent even if another section is usable. Refresh clears failed-section errors without replaying expansion against the retained patch. |

- **Single-owner `@pierre/diffs` hydration & pre-hydration hunk guard (`DiffPatchPart.tsx`):**
  - Map concrete section identifiers explicitly: `index -> 'staged'`, `worktree -> 'unstaged'`, `committed -> (layer === 'commit' ? 'commit' : 'committed')`.
  - Parse each patch once per `(section, version)` via `useMemo(() => getSingularPatch(patch), [patch])`.
  - Section is expandable (`canExpand`) iff `file.preview === 'text'`, `patch.includes('\n@@ ')`, `!isTypeChange(file, section)` (status `'T'` stays on plain patch fallback), and parsed `fileDiff.type === 'change' || fileDiff.type === 'rename-changed'`.
  - Rely on `@pierre/diffs` `1.7.3`'s native `loadFilesIfNecessary` in-flight guard per mounted `<FileDiff>` instance (no separate pending-request map, no protected `clearHunkExpansions()` call).
  - Inside `loadDiffFiles(fileDiff)`:
    1. Call `fetchDiffContents(...)` and verify current `(identityKey, version)` did not change while awaiting.
    2. Require `contents.preview === 'text'` and both `old_content !== undefined` and `new_content !== undefined` (empty string `""` is valid!).
    3. **Pre-hydration hunk-compatibility verification:** split `old_content` and `new_content` into lines and verify every hunk's deletion/addition/context lines match the slices at `hunk.deletionStart` / `hunk.additionStart` and trailing line counts match (`oldLines.length - lastDeletionEnd === newLines.length - lastAdditionEnd`). If any check fails (for example, `.gitattributes` clean filter transformed the unstaged worktree file), reject BEFORE returning to `@pierre/diffs` so `FileDiffMetadata` is never mutated and rendered hunks stay intact with an inline diagnostic.
    4. Return `{ oldFile: { name: contents.old_name ?? path, contents: contents.old_content }, newFile: { name: contents.new_name ?? path, contents: contents.new_content } }`.
  - On `Collapse unmodified lines` (`expandAll: true -> false`), increment a local `collapseKey` on `<FileDiff>` ONLY when hydrated/expanded (never remounting an in-flight load!), resetting prior incremental hunk expansions cleanly over the already-hydrated `FileDiffMetadata` with zero network refetch.
- **Layout, controls & standalone `DiffViewerPage.tsx`:**
  - `ResizeObserver` on `.sf-diff-body`: `narrowPane = width > 0 && width < 760` -> render `diffStyle: 'unified'` and omit `Split | Unified` without writing to `subfleet:diff-style`.
  - `overflow: wrapLines ? 'wrap' : 'scroll'` backed by `subfleet:diff-wrap` (default `'wrap'`), with styled thin horizontal scrollbars on split columns in Dark and Light themes.
  - Place checkout branch pill right-aligned in `.sf-diff-meta-bar` (removing the old header `.sf-diff-branch` narrow hide collision in `workbench.css:331-343`); keep `Stage`/`Unstage` out of the diff header; reserve header tools room for planned `Open in editor`, `Show in Files`, and find.
  - Window `[` / `]` listener runs only when `exposed && valid && index >= 0` and target is outside editable inputs and `.sf-terminal-viewport`.
  - `DiffViewerPage.tsx` (`/tasks/:taskId/diff`, `/projects/:projectKey/diff`): parses selection via `diffRoute.ts` (rejecting unknown `layer` values instead of coercing to `local`), calls `useCheckout(target, undefined, true, 0, { base, commit })` (never using `useProjectWorkspace` auto-redirect), renders `DiffView` beside a collapsible right-side panel (`268px` desktop, overlay `< 920px`) with path filter and read-only `<ChangesTree>` (`mutations={undefined}`, shared tree CSS imported directly by `ChangesTree.tsx`, actions kept outside `<summary>` per `ISS.56`). Unify effective selection, resolved default committed base, group order, and combined `local` handling between `ChangesTree` and `DiffView` pager; never close the sole standalone viewer when re-clicking the active row.
- **`PathCopyMenu.tsx` & standalone `?base=` hint:**
  - Replaces `PathCopyButtons.tsx` in both `FileViewerHeader.tsx` and `DiffView.tsx` (using server-confirmed `checkout.data.root` + validated `path` for diffs, never unverified URL strings).
  - Compact `26px` quiet-chrome AntD `<Dropdown trigger={['click']} menu={{ items }}>` trigger (`CopyOutlined` + `DownOutlined`), tooltip `Copy line reference` when `lineRange` is set else `Copy file path`.
  - `buildFileViewerRoute(token, lineStart, lineEnd, baseDir)` places `?base=<encoded>` strictly BEFORE `#L...`; `FileViewerPage.tsx` parses `location.search` separately from `pathname + hash`, passes `base` as `registeredBase`, and preserves `?base=` on nested navigation (without affecting HTML preview or PDF content URLs). Keep existing `useCopyText` manual fallback and `FeedbackProvider` feedback (using non-obstructing placement so header controls are never covered).

### Verification and Test Migration Plan

- **Go unit tests (`!integration`):**
  - `internal/usecase/workbench/review_test.go`: canonical `Subfleet-Patch-Version` determinism across all `ReviewDiff` fields, `(layer, section)` whitelist matrix, pre-read and post-read mismatch -> `review.ErrStale`, single checkout resolution before side read, pinned-ref stale join.
  - `internal/controller/web/review_test.go`: `GetDiff` & `GetProjectDiff` `Subfleet-Patch-Version` header emission with unchanged JSON body, `GetDiffContents` & `GetProjectDiffContents` parameter binding (`400`), `mo.Some("")` vs `mo.None[string]()` JSON serialization, and `reviewError` mapping.
  - `api/operator/web_schema_test.go`: generated OpenAPI schema assertions for headers and `/diff/contents` endpoints.
- **Go package integration tests (`integration`):**
  - `internal/infra/projectdir/diff_contents_test.go`: `staged` (normal, unborn HEAD, `A`, `D`, `R`, `RM`), `unstaged` (normal, `?`, `.A`, `.R`, `RM`, `D`), paths containing newlines, symlink escape (`Inaccessible`), protected path, `1 MiB` oversized boundary, binary/invalid UTF-8.
  - `internal/infra/gitops/contents_test.go`: `committed` and `commit` (normal, root commit, modified rename, pure rename, file-to-directory replacement ambiguity rejection, type-change `T`, submodule, `1 MiB` oversized boundary, binary/invalid UTF-8, protected rename source/destination).
- **Go E2E JSONC tests (`tests/cases/workbench/`):**
  - Extend `review_mentions_changes_diff.jsonc` and `project_checkout_api.jsonc` using `CallHTTP` header capture/replay to verify task and project `/diff` (`Subfleet-Patch-Version`) -> `/diff/contents` across scopes, concurrent-edit `409 stale`, missing header `400`, and identical non-text/unauthorized handling across task and project targets.
- **Frontend unit, integration & browser tests:**
  - Migrate retired drawer/Close/`./` assumptions while preserving behavioral assertions in `BrowserFilePreview.test.tsx`, `CenterInspectionStage.test.tsx` (replacing `FileViewerDrawer.test.tsx`), `HostedReviewView.test.tsx` (replacing `GitReviewDrawer.test.tsx`), `Changes.test.tsx`, `client.test.ts`, `useReview.test.ts`, `fileBrowser.test.tsx`, `shellFileLinks.test.tsx`, `shellLayoutAndReview.test.tsx`, `shellProjectWorkspace.test.tsx`, `FileViewerPage.test.tsx`, and `workbenchDiffRecovery.test.tsx`.
  - Add targeted tests for: `Diff + Terminal` persistence across tab switches and `[`/`]` paging; `Create PR -> select changed file` sibling clearing with preserved PR draft; semantic Back/Close depth on loaded, loading, error, and cold URLs; `focusMode` (`center` & `terminal`) across `1120px` and `920px`, TopBar outline/reveal, `TerminalViewport` zero-size guard, and shell `Escape`; single-owner `@pierre/diffs` hydration, pre-hydration `.gitattributes` mismatch fallback, `Collapse all` reset, unchanged-version refocus retention, staging-drops-open-file stale snapshot, access-revocation purge, narrow `Unified` fallback, and filter-excluded counter omission; `DiffViewerPage` standalone reload/filter/selection/diagnostics; `PathCopyMenu` path & `#L18-L26` switching, clipboard-denial fallback, and standalone `?base=` before `#L` propagation.
  - Run `task build-web` to verify `STARTUP_BUNDLE_POLICY` (`140 KiB` entry / `550 KiB` total Brotli budgets and all lazy boundaries), followed by `task fmt`, `task fix_dry_run`, `task lint`, and `task check`.

## Performance and Resource Considerations

- **Initial diff & lazy transfer bounds:** Initial `GetDiff` / `GetProjectDiff` responses carry only unified patches (bounded at `2 MiB` **per patch section** via existing `projectdir.maxPatch` / `gitops.previewPatchBytes`; a combined `local` response may carry both `index` and `worktree` sections) plus a 64-byte `Subfleet-Patch-Version` header. Full before/after file bodies (`1 MiB` per side via `review.MaxPreviewBlobBytes`) transfer strictly on demand upon first expansion request per patch version.
- **Startup bundle isolation:** Splitting eager `useCheckout.ts` out of lazy `DiffView.tsx` keeps `DiffView`, `DiffViewerPage`, `HostedReviewView`, `@pierre/diffs`, `shiki`, `FileViewer`, and `TerminalPane` strictly outside startup entry chunks (`140 KiB` entry / `550 KiB` total Brotli limits enforced by `task build-web`).
- **Pre/post patch validation cost:** Re-running the parent comparison patch before and after bounded side reads occurs strictly on explicit expand clicks (reusing the pre-check's resolved root and base to eliminate a third checkout lookup), never on initial loads or background refreshes.
- **Terminal & rendering efficiency:** CSS single-mount focus mode preserves live xterm.js buffers, WebSocket connections, and syntax-highlighted diffs across focus transitions without remounting.

## Rollout and Data Migration

- Ship daemon and embedded Web UI assets together in one release (`task build-web` + `task build`).
- No database migrations, no config changes, and no breaking changes to existing `WebDiff` JSON response bodies or existing SPA routes (`/tasks/:id`, `/projects/:key`, `/sessions/:id`, `/files/:token`).
- **Recommended sequence and coordination:** Implement in order `RM58` (Unified Center Review) -> `RM59` ([Open in External Editor](../web-workbench-open-in-editor/solution.md)) -> `RM60` ([Live Workspace Monitoring](../web-workbench-live-workspace-monitoring/solution.md)). Both `RM58` and `RM60` share the exact `Subfleet-Patch-Version` response/request header and `/diff/contents` contract; landing `RM58` first adds `WebDiffResponse` (`Subfleet-Patch-Version`) in `api/operator/main.tsp` and regenerates once via `task generate`, so `RM59` attaches to the final headers/menus and standalone `DiffViewerPage`, and `RM60` reuses `RM58`'s version contract and exposure signals without throwaway drawer wiring.
- Rollback requires only reverting the release binary/assets; browser `localStorage` keys (`subfleet:diff-style`, `subfleet:diff-wrap`) are safely ignored by older builds.

## Security Considerations

- No new trust boundaries or authentication mechanisms; all endpoints remain behind Subfleet's existing local Operator boundary.
- `GetDiffContents` and `GetProjectDiffContents` authorize targets exclusively via `Reviewer.selectedReviewRoot`, enforce existing protected-path and `.git` exclusions, read working-tree files exclusively via symlink-safe `os.OpenRoot` + `regularBytes` (without executing `.gitattributes` clean filters), read historical blobs strictly by unique `--raw --no-abbrev -z` OIDs after admission, use filename-safe single-argument `git cat-file -s` for paths that may contain newlines, and enforce `1 MiB` blob size and UTF-8/NUL checks.
- `?base=` / `?baseDir=` query parameters on standalone routes are purely non-authoritative display hints validated against server-returned canonical paths via `isStrictChildPath` and never influence server file admission.
- Revoked task/project/checkout ownership immediately purges retained diff snapshots in the browser.

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *`Subfleet-Patch-Version` pre/post validation + client pre-hydration hunk check:* Justified because Chromium tests on installed `@pierre/diffs` `1.7.3` proved both concurrent edits and `.gitattributes` clean-filtered worktree files trigger persistent `DiffRowCursor: trailing context mismatch` errors if unvalidated. Together they close both paths with zero daemon locks, zero snapshot storage, and zero filter execution.
  - *Eager `useCheckout.ts` split from lazy `DiffView.tsx`:* Minimal split required so `MonitorShell`'s static import of `useCheckout` does not drag `DiffView` into the startup bundle (`NRQ.02`).
  - *Single `expanded` prop on `Panel.tsx`:* Minimal addition keeping `TerminalPane` mounted across the `1120px` desktop preference bucket during full-width focus without duplicating props or introducing React portals.
  - *Simplifications applied from review:* Removed redundant intermediate `selectedReviewRoot` lookup in `Reviewer.DiffContents`; removed redundant `forceVisible` prop on `Panel.tsx`; eliminated any custom in-flight request registry or protected `clearHunkExpansions()` call in favor of `@pierre/diffs`'s native `loadFilesIfNecessary` guard + local collapse key; consolidated comparison identity onto one `diffViewKey`; returned native copy-only AntD menu items directly from `useCopyReferenceItems`; centralized `(layer, section)` whitelist validation once in `Reviewer.DiffContents`.
  - *Rejected heavier alternatives:* Daemon file locks or cross-request diff snapshots; running `.gitattributes` clean filters inside content reads; duplicating `ChangesPanel` Git write/mutation orchestration into standalone diff tabs; altering daemon file-grant schemas for standalone display bases.
- **Overall assessment:** Net UI complexity decreases by retiring `FileViewerDrawer` and its drawer-vs-inline branching, while backend additions reuse existing authorization, admission, and error-mapping paths cleanly.
- **Accepted limitations:**
  1. Unstaged files transformed by `.gitattributes` clean filters fall back cleanly to patch-only review with an inline diagnostic (rejected prior to `@pierre/diffs` mutation).
  2. Partial patches before hydration show `@pierre/diffs`'s native provisional trailing-context separator rather than an exact pre-hydrated trailing line count.
  3. Continuous writes during local reads cannot be snapshotted atomically without a filesystem lock; bounded `409 stale` recovery is accepted.
  4. Restoring an expanded desktop `Terminal` after resizing across `1120px` into a closed-Inspector preference bucket detaches the viewport (preserving the live daemon PTY for instant replay), whereas clicking Top Bar `Inspector` exits focus mode and reveals the Inspector.
  5. Standalone diff tabs keep the right `Changes` list read-only; legacy bare `/files/:token` URLs without `?base=` offer `Copy absolute path` only.
  6. Unsent composer draft preservation applies to managed chats only (External Sessions are read-only with no composer); scroll preservation applies to both.
- **Implementation discretion:** Private helper function names, exact CSS spacing tweaks within existing design tokens, test fixture copy, and exact formatting of inline diagnostic messages.

## Open Questions

None.

## References

- [problem.md](problem.md) - Approved problem statement (`PRM.01`–`PRM.03`, `PRB.01`–`PRB.08`).
- [terms.md](terms.md) - Approved feature glossary.
- [prd.md](prd.md) - Approved functional and non-functional requirements (`FRQ.01`–`FRQ.11`, `NRQ.01`–`NRQ.03`).
- [mockup.html](mockup.html) - Approved interactive conceptual UI mockup (visually verified in Dark and Light themes).
- [scenarios.md](scenarios.md) - Approved critical end-to-end test scenarios.
- [architecture.md](architecture.md) - Approved system architecture and decisions (`DEC.01`–`DEC.08`).
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) - Web Workbench control, header, navigation, and panel conventions.
- [`docs/specs/features/web-workbench-project-workspace/solution.md`](../web-workbench-project-workspace/solution.md) - Committed Project Workspace baseline (`0753796c`).
- [`docs/specs/features/web-workbench-open-in-editor/solution.md`](../web-workbench-open-in-editor/solution.md) - Neighboring header and context-menu integration plan (`RM59`).
- [`docs/specs/features/web-workbench-live-workspace-monitoring/solution.md`](../web-workbench-live-workspace-monitoring/solution.md) - Neighboring live workspace monitoring plan (`RM60`) sharing `Subfleet-Patch-Version` and exposure contracts.
- [`docs/specs/features/web-workbench-show-in-files/proposal.md`](../web-workbench-show-in-files/proposal.md) - Neighboring target-aware close-and-reveal plan.
- [`docs/specs/issues/web-changes-tree-interactive-summary/problem.md`](../../issues/web-changes-tree-interactive-summary/problem.md) - `ChangesTree` disclosure/button sibling structure constraint.
