# Technical Solution: Web Workbench Project & Host File Browser (RM14, RM14.1, RM14.2)

## Problem Statement

See [`problem.md`](problem.md), [`terms.md`](terms.md), [`prd.md`](prd.md), and [`mockup.html`](mockup.html).

## Proposed Solution

Implement RM14, RM14.1, and RM14.2 across four coordinated mechanisms while strictly preserving Clean Architecture consumer-owned ports, existing `RM10` viewer/grant invariants, and Web Workbench UI conventions:

1. **Task-Anchored Project & Host File Browsing (`internal/usecase/filebrowser`, `internal/usecase/webfile`, `internal/infra/hostfile`, `internal/infra/projectdir`)**:
   - Introduce `internal/usecase/filebrowser` to own task-anchored project tree listing, project search, host single-folder listing/completion, and pre-grant path resolution for browser file opens.
   - Anchor `Project` strictly to a task's **actual registered working directory** (`roots.physical_cwd` — never an inferred observed child directory, never the Git top level, never a sidebar project path, and never substituting the main checkout when a bound worktree is removed or stale). Verify the canonical base through `hostfile.ResolvePath` **before** checkout/worktree validation, share live checkout verification with `workspace.Service.WorktreeRemovedForTask`, and reject any changed canonical base even if it still resolves inside a bound worktree.
   - Keep strict consumer ownership on browser file opening: extend `web.FileUsecase` (implemented directly by `webfile.Service`) with `OpenBrowserFile(ctx, OpenBrowserFileRequest) (FileInspectView, error)`. `webfile.Service` receives a required `BrowserPathResolver` port implemented by `filebrowser.Service`, then mints a standard task-origin grant and returns the exact `RM10` `web.FileInspectView` in one round trip — with zero pass-through of outer view models across intermediate use cases and zero import cycles. Project containment applies at `scope: "project"` admission time; once minted, standard `RM10` token reads and nested Markdown links follow `webfile` host-file semantics with live protected-path checks.
   - Enforce a **single Project boundary** across tree listing, project search, project `@` (`@./`, `@dir/`, and ranked search), and `scope: "project"` opens: operate strictly within the chat's verified registered directory using `os.Root`/no-symlink traversal and skip `.git` by name regardless of whether it is a directory or a linked-worktree regular file.
   - Expose a policy-aware path resolver on `internal/infra/hostfile.Service` (`ResolvePath`) that walks raw slash components without pre-collapsing `..` lexically, resolves each symlink hop before applying following `..` against the resolved parent, and checks `IsDenied` on every intermediate and rewritten candidate **before** probing via `Lstat`. Use it across checkout verification, `projectdir.Browser`, `projectdir.Review` direct path navigation, and existing `projectdir.Service.ListDirectories` (including its child `.git` marker probes) so symlinked or chained aliases targeting protected paths are never probed before filtering.
   - Teach `projectdir`'s shared Git runner to execute `git check-ignore -z --stdin` without `--literal-pathspecs`, treating exit code 1 as "no matches" and falling back to the local `.gitignore` matcher only on `ErrNotRepository` or `ErrGitUnavailable` (never swallowing other Git failures).
2. **Extended `@` Mentions & Direct Path Completion (`RM14.2`)**:
   - Upgrade `GET /api/v1/web/tasks/{id}/mentions` (`WebMentions`) to return `{ base_path: string, items: WebMentionItem[], truncated: boolean }`, where each `WebMentionItem` carries target facts (`abs_path`, `name`, `parent?`, `kind`, `nav_path?`) and `base_path` is populated by the verified-origin owner (`workbench.Reviewer`).
   - Keep **one single owner of default reference formatting** (`web/src/utils/fileReferences.ts`): given `{ absPath, baseDir, isDir, lineRange }`, both `Files` and `@` derive the identical relative-inside / absolute-outside path and quoting.
   - For task-only `GetMentions` (no `session_id`), route root verification through the same `workspace.Service` liveness check (via a narrow consumer port on `workbench.Reviewer`, matching the existing `workspace → workbench` edge) while keeping explicit `session_id` member lookup unchanged. In `workbench.Reviewer.Mentions` / `projectdir.Review`, classify queries cleanly: `@./` and `@dir/` use the **Project** reader (no symlinks, `.git` excluded, Git-ignored hidden, non-ignored dotfiles visible); `@~`, `@..`, `@~/`, `@../`, and `@/` use intentional **Host** traversal via `hostfile.ResolvePath`. Explicit existing empty directories return an empty list without falling back to fuzzy search; non-literal slash queries or non-matching basename fragments fall back to ranked workspace search.
   - In `DraftEditor.tsx`, keep `Enter`/`Tab`/row click bound to insertion and make directory drill-down (`ArrowRight` when not IME-composing, plus a trailing `›` button stopping `mousedown` propagation before CodeMirror's tooltip-container listener) strictly mutually exclusive with acceptance, guarded by the editor's own trigger constraints (no whitespace or `@` in `nav_path`).
3. **Inverse Reference Formatting & Transcript Round-Trip Parsing**:
   - Standardize one closed inverse literal reference grammar across `web/src/utils/fileReferences.ts`, `internal/pkg/fileref`, `web/src/utils/fileTokens.ts`, and `web/src/markdown/render.ts`:
     - Emit bare references only when the reference contains no whitespace, no token separators (`'`, `"`, `` ` ``, `<`, `>`), does not start with `#`, and is recognized bare by `plainFilePath`.
     - Wrap all other references (spaces, apostrophes/separators, leading `#`, dotfiles such as `.env`, extensionless/unrecognized names such as `LICENSE#L12` or `docs/Release Notes.rstx`) in double quotes (`"..."`), falling back to `` `...` `` when the path contains `"`.
     - `rawPathParts` splits `#L...` at `strings.LastIndex(raw, "#")` only for literal references (leaving Markdown URI destination parsing unchanged).
     - `extractPlainFileRefs` recognizes single-line `"..."` and `` `...` `` delimited candidates under relaxed delimited eligibility (relying on live `webfile.AvailableFiles` so ordinary quoted prose is never linked) **and** still extracts inner bare tokens from multi-token spans; trims unmatched trailing `)` / `]` / `}` symmetrically in Go and TS.
     - `MarkdownTargets` inline `CodeSpan` emits both the full trimmed span (when delimited-eligible) and inner tokens; `web/src/markdown/render.ts` `codespan` renderer prefers an exact whole-span grant and falls back to rendering non-overlapping inner `fileTokens` links inside `<code>` with escaping and anchor-depth protection.
     - `web/src/utils/fileTokens.ts` checks delimited `"..."` and `` `...` `` spans against granted `targets` first, falling back to tokenizing inside when the whole span is not granted.
4. **Web Workbench Right `Files` Tab, Reusable `FileViewer` Preview Tab, & Live Main Editor Integration**:
   - Add `Files` beside `Activity` and `Changes` in `MonitorShell` (`?panel=files`, keeping all existing `Changes` boolean checks explicit, preserving `?file=` and `diff` independence, and updating `TopBar`'s inspector toggle label to cover `Files`).
   - Require `task.origin === 'registered' && Boolean(task.physical_cwd)` on the client as the registered reference base and initial `File system` location (falling back to daemon home if unavailable, never substituting header display `cwd` or observed-only origins).
   - Mount a compact `Chat | <filename> ×` center tab bar inside `Timeline` (`TaskActivity.tsx`) only when a file preview is open. Keep `Chat` (`TaskHeader` + `History`) laid out in a column flex chain at its real dimensions and marked `inert` underneath an absolute `inset: 0` preview surface (`position: relative; flex: 1; min-height: 0`) — reusing `MonitorShell`'s proven `.sf-review` preservation model so Virtuoso never collapses to zero height or loses reading anchors/tail-follow state. Keep `Composer` mounted continuously outside the stage.
   - Reuse **`FileViewer.tsx`** directly (lazy-loaded behind `Suspense` + `ChunkErrorBoundary`) for the center preview tab with an explicit `presentation: 'standalone' | 'drawer' | 'center'` prop (never inferring standalone solely from `!onClose`): keep only lightweight navigation descriptors in `ChatFilesState.previewStack`, let `CenterFilePreview` pass the browser request or nested token to `FileViewer`, whose live query owns the fetched document (`['centerFile', taskId, requestId]` calling `POST /api/v1/web/files/open` with `gcTime: 0`, `refetchOnWindowFocus: false`, and `['webFile', token]` for nested Markdown entries), supply a per-stack-entry scroll key for nested Markdown, retain HTML Preview reconciliation, `Copy contents`, `Download` preflight recovery, and derive the Reference Bar path strictly from the loaded response's `path` + chat's registered working directory.
   - Publish one task-scoped live main-editor insertion callback (`insertReference?: (ref: string) => void`) from `Composer` whenever the main `DraftEditor` is mounted and editable (`work.ready && !failed`, independent of transient submit/command locks or queue editing), reading CodeMirror's own live `view.state.selection.main` directly. On narrow viewports (`< 920px`), both file open and row-menu Insert dismiss the right overlay panel, dereferencing the live main editor to insert and focus after panel inertness cleanup completes.

### Folder structure

```text
api/operator/                                       # [existing] Add file-browser routes, WebFileErrorCode extensions, WebMentionItem in main.tsp; regenerate
internal/
├── pkg/fileref/                                    # [existing] Last-# literal split, delimited "..."/`...` spans, non-destructive CodeSpan, relative #L...
├── controller/web/                                 # [existing] Add FileBrowserUsecase + file_browser.go + extend FileUsecase.OpenBrowserFile + review.go mentions
├── usecase/
│   ├── filebrowser/                                # [new] Project tree, project search, host entries, and pre-grant browser path resolution
│   │   ├── interfaces.go                           # Consumer interfaces: TaskWorkspaces, BrowserFS + browser contract types & errors
│   │   ├── interfaces_mock_test.go                 # mockgen-generated mocks
│   │   ├── service.go                              # Service constructor + ResolveProjectFile / ResolveHostFile (webfile.BrowserPathResolver)
│   │   └── browse.go                               # TaskFileTree, SearchTaskFiles, ListHostEntries
│   ├── webfile/                                    # [existing] Add BrowserPathResolver consumer port & OpenBrowserFile on Service
│   ├── workspace/                                  # [existing] Implement filebrowser.TaskWorkspaces (registered origin + shared checkout liveness)
│   └── workbench/                                  # [existing] Update ReviewFiles.Search & Reviewer.Mentions to structured MentionItem + BasePath
├── infra/
│   ├── hostfile/                                   # [existing] Expose policy-aware ResolvePath (checks IsDenied at every symlink hop before probing)
│   └── projectdir/                                 # [existing] Add Browser adapter + policy-aware directory listing + check-ignore runner + RM14.2 mentions
└── app/                                            # [existing] Wire hostFiles into projectdir.Service, projectdir.Browser, filebrowser.New, webfile, webCtrl
web/src/
├── api/                                            # [existing] Regenerated schema.gen.ts + client methods + updated WebFileErrorDetail reader
├── utils/
│   ├── fileReferences.ts                           # [new] Single owner of relative/absolute path calculation, #L formatting, and inverse quoting
│   ├── fileTokens.ts                               # [existing] Match delimited "..."/`...` spans against granted targets alongside whitespace tokens
│   └── mentions.ts                                 # [existing] Structured MentionItem highlight/display helpers
├── state/
│   ├── useReview.ts                                # [existing] Add 'files' panel while keeping Changes checks explicit
│   └── useFileBrowser.ts                           # [new] Per-chat Project & File system view state (separate tree/search scroll), preview stack, recents
└── components/
    ├── files/                                      # [new] FilesPane, ProjectTree, HostBrowser, PathBar, FileRowMenu, CenterFilePreview, ReferenceBar
    ├── fileviewer/                                 # [existing] Add center-tab mode + browser-open query + interactive CodeViewer line selection on FileViewer
    ├── composer/                                   # [existing] Expose live-selection insertReference from DraftEditor/Composer; ArrowRight + › drill-in
    ├── task/                                       # [existing] Add Chat | Preview tab bar & inert Chat stage in TaskActivity with continuously mounted Composer
    └── shell/                                      # [existing] Add Files tab in right inspector, task-deletion state cleanup, narrow overlay dismiss+focus
tests/cases/workbench/                              # [existing] End-to-end JSONC coverage for RM14, RM14.1, RM14.2, pre-probe denied paths, LAN parity
```

### Data Models

#### Go Contract Types

- **Controller consumer contracts (`internal/controller/web/file_browser_types.go`, `interfaces.go`, `types.go`)**:
  - `FileEntryKind` (`"file"`, `"dir"`), `OpenFileScope` (`"project"`, `"host"`).
  - `FileBrowserEntry`: `Name string`, `Path string`, `AbsPath string`, `Kind FileEntryKind`, `Ignored bool`, `Size mo.Option[int64]`.
  - `ProjectTreeResult`: `RootPath string`, `Path string`, `Entries []FileBrowserEntry`, `Truncated bool`.
  - `ProjectSearchResult`: `RootPath string`, `Entries []FileBrowserEntry`, `Truncated bool`.
  - `HostEntriesResult`: `Path string`, `ParentPath mo.Option[string]`, `IsRoot bool`, `HomePath string`, `Entries []FileBrowserEntry`, `Truncated bool`.
  - `OpenBrowserFileRequest`: `TaskID string`, `Scope OpenFileScope`, `Path string`.
  - `MentionItem`: `AbsPath string`, `NavPath mo.Option[string]`, `Name string`, `Parent string`, `Kind FileEntryKind`.
  - `Mentions`: `BasePath string`, `Items []MentionItem`, `Truncated bool`.
  - Existing `FileInspectView` and `FileOrigin` (`internal/controller/web/types.go`) are reused unchanged for `OpenBrowserFile`.
- **Use-case consumer contracts (`internal/usecase/filebrowser/interfaces.go`)**:
  - `Entry`: `Name string`, `Path string`, `AbsPath string`, `Kind EntryKind`, `Ignored bool`, `Size mo.Option[int64]`.
  - `TreeListing`: `RootPath string`, `Path string`, `Entries []Entry`, `Truncated bool`.
  - `SearchListing`: `RootPath string`, `Entries []Entry`, `Truncated bool`.
  - `HostListing`: `Path string`, `ParentPath mo.Option[string]`, `IsRoot bool`, `HomePath string`, `Entries []Entry`, `Truncated bool`.
- **Workbench review contracts (`internal/usecase/workbench/interfaces.go`)**:
  - `MentionEntry`: `AbsPath string`, `NavPath mo.Option[string]`, `Name string`, `Parent string`, `IsDir bool`.
  - `MentionResult`: `Entries []MentionEntry`, `Truncated bool` (`BasePath` is populated directly by `workbench.Reviewer.Mentions` from the resolved directory).

#### Frontend State Models (`web/src/state/useFileBrowser.ts`)

- `CenterPreviewEntry`: lightweight navigation descriptor (never storing full file documents in the map):
  - `{ kind: 'browser'; scope: 'project' | 'host'; path: string; name: string; requestId: number; scrollKey: string }` (root file opened from `Files`), or
  - `{ kind: 'nested'; token: string; name: string; lineStart?: number; lineEnd?: number; requestId: number; scrollKey: string }` (nested Markdown link clicked inside the preview).
- `PreviewStack`: `CenterPreviewEntry[]` (in-tab navigation stack; top entry is currently displayed, `length > 1` exposes `← Back` inside the single preview tab without creating extra tabs; opening a new file from `Files` replaces the stack with a single fresh root entry and increments `requestId` so superseded results are discarded).
- `LineSelection`: `{ start: number; end: number } | undefined` — interactive selection state, completely separate from an incoming scroll-triggering locator (`#L...` from a nested Markdown link); cleared immediately whenever the preview entry changes or view mode leaves `Raw`.
- `ProjectBrowserState`: `{ expanded: Set<string>; searchOpen: boolean; searchQuery: string; includeIgnored: boolean; treeScrollTop: number; searchScrollTop: number; refreshNonce: number }`.
- `HostBrowserState`: `{ path?: string; backStack: string[]; forwardStack: string[]; searchOpen: boolean; searchQuery: string; showHidden: boolean; scrollTop: number; refreshNonce: number }`.
- `ChatFilesState`: `{ mode: 'project' | 'filesystem'; project: ProjectBrowserState; host: HostBrowserState; previewStack: PreviewStack; centerTab: 'chat' | 'preview' }`, stored in an in-memory map keyed by `taskId` and pruned on task deletion in `MonitorShell`.
- Recent host folders: `string[]` (max 12 unique paths, newest first), stored in `localStorage` under `subfleet:recent-fs-folders`.

### Programming Interfaces

1. **`web.FileBrowserUsecase`** (`internal/controller/web/interfaces.go`)
   - Consumer: `internal/controller/web.Service` (`GetTaskFileTree`, `SearchTaskFiles`, `ListHostEntries`).
   - Provider: `internal/usecase/filebrowser.Service` (`var _ web.FileBrowserUsecase = (*Service)(nil)`).
   - Methods: `TaskFileTree`, `SearchTaskFiles`, `ListHostEntries`.
2. **`web.FileUsecase`** (`internal/controller/web/interfaces.go`, extended)
   - Consumer: `internal/controller/web.Service` (`OpenWebFile`, alongside existing `AvailableFiles`, `InspectFile`, `OpenFile`, `OpenHTMLPreview`).
   - Provider: `internal/usecase/webfile.Service` (`var _ web.FileUsecase = (*Service)(nil)`).
   - Added method: `OpenBrowserFile(ctx context.Context, req OpenBrowserFileRequest) (FileInspectView, error)`.
3. **`webfile.BrowserPathResolver`** (`internal/usecase/webfile/interfaces.go`, required constructor dependency)
   - Consumer: `internal/usecase/webfile.Service`.
   - Provider: `internal/usecase/filebrowser.Service` (`var _ webfile.BrowserPathResolver = (*Service)(nil)`).
   - Methods:
     - `ResolveProjectFile(ctx context.Context, taskID, relPath string) (string, error)` — verifies the task's registered working directory, rejects `.git` components and symlinks/escapes outside the root, returns the contained absolute path.
     - `ResolveHostFile(ctx context.Context, taskID, hostPath string) (string, error)` — verifies task existence, expands `~/` against daemon home, resolves via `hostfile.ResolvePath` (preserving physical `..` across symlinks), validates clean absolute path.
4. **`filebrowser.TaskWorkspaces`** (`internal/usecase/filebrowser/interfaces.go`) & **`workbench.TaskDirectoryVerifier`** (`internal/usecase/workbench/interfaces.go`)
   - Consumers: `internal/usecase/filebrowser.Service` and `internal/usecase/workbench.Reviewer` (for task-only mentions without `session_id`).
   - Provider: `internal/usecase/workspace.Service` (`var _ filebrowser.TaskWorkspaces = (*Service)(nil)`, `var _ workbench.TaskDirectoryVerifier = (*Service)(nil)`), reading registered origins from `internal/repository/workspace` (`RegisteredTaskCheckout`, querying `VisibleRootsCTE` without `NavigationCTE`'s observed fallback) and checking `hostfile.ResolvePath` before checkout verification.
   - Methods:
     - `ResolveTaskDirectory(ctx context.Context, taskID string) (string, error)` — verifies registered `roots.physical_cwd` via policy-aware resolution first, runs shared bound-worktree / liveness validation, rejects any changed canonical base even inside a bound worktree, and returns the exact verified `PhysicalCWD`.
     - `TaskExists(ctx context.Context, taskID string) (bool, error)` — verifies task existence in `VisibleRootsCTE` regardless of directory liveness.
5. **`filebrowser.BrowserFS`** (`internal/usecase/filebrowser/interfaces.go`)
   - Consumer: `internal/usecase/filebrowser.Service`.
   - Provider: `internal/infra/projectdir.Browser` (`var _ filebrowser.BrowserFS = (*Browser)(nil)`).
   - Methods: `ListProjectTree`, `SearchProjectFiles`, `ListHostEntries`, `ValidateProjectFile`, `ResolveHostPath`.
6. **`hostfile.Service.ResolvePath`** (`internal/infra/hostfile/service.go`)
   - Shared policy-aware hop-by-hop resolver walking raw components without pre-collapsing `..` lexically, resolving each symlink hop before applying a following `..` against the resolved parent, and checking `IsDenied` on every lexical and rewritten candidate **before** probing via `Lstat`. Consumed by `hostfile.Service.Open`/`IsRegular`, `projectdir.Browser`, `projectdir.Review`, and `projectdir.Service.ListDirectories` (wired first in `internal/app/service.go` right after `agDenier` so `dirs` receives `hostFiles`).
   - Note on pre-existing adapter coupling: `internal/infra/projectdir` already imports `internal/infra/hostfile` directly for `Review`; keeping that single adapter edge consistent across `Service`, `Review`, and `Browser` avoids creating a reverse cycle (`hostfile → projectdir`).
7. **`web.ReviewUsecase.Mentions`** & **`workbench.ReviewFiles.Search`** (`internal/controller/web/interfaces.go`, `internal/usecase/workbench/interfaces.go`)
   - Updated to return structured `Mentions` (`BasePath`, `Items`, `Truncated`) and `MentionResult` (`Entries`, `Truncated`) respectively, mapped at `workbench.Reviewer.Mentions`.

**Verified Go import direction & construction order (acyclic DAG)**:
- `controller/web` → `api/operator/webapi`, `domain/*`
- `usecase/webfile` → `controller/web`, `usecase/lifecycle`, `usecase/webmonitor`, `pkg/fileref`
- `usecase/filebrowser` → `controller/web`, `usecase/webfile`
- `usecase/workspace` → `controller/web`, `usecase/workbench`, `usecase/filebrowser`
- `infra/hostfile` → `usecase/webfile`
- `infra/projectdir` → `infra/hostfile`, `usecase/filebrowser`, `usecase/workbench`, `usecase/workspace`, ...
- `app` construction order: `agDenier` → `hostFiles` → `projectdir.New(hostFiles)` → `gitworktree` → `workspace` → `projectdir.NewBrowser(hostFiles, home)` → `filebrowser` → `webfile` → `webmonitor` → `workbench` → `lifecycle` → `webCtrl` (zero constructor cycles or delayed setters).

### Contracts

All HTTP routes are defined in `api/operator/main.tsp` (`@tag("web")`) and generated via `task generate`:

1. **`GET /api/v1/web/tasks/{id}/files/tree`** (`GetTaskFileTree`)
   - Query: `path?: string` (clean slash-relative path, empty for root), `include_ignored?: boolean = false`.
   - `200`: `WebProjectTreeResponse { root_path, path, entries: WebFileBrowserEntry[], truncated }`.
   - Errors: `400` (`ErrorDetail` for malformed/invalid path or query), `403`/`404`/`409`/`422`/`500` (`WebFileBrowserError { code: WebFileBrowserErrorCode, error }`).
   - `WebFileBrowserErrorCode`: `unknown_task` (404), `not_found` (404 — missing child directory or host directory), `no_working_directory` (422), `missing_directory` (422 — unavailable/removed task root), `stale_checkout` (409), `protected_path` (403), `permission_denied` (403), `not_directory` (422 — target exists as a regular file rather than a directory), `internal_error` (500).
2. **`GET /api/v1/web/tasks/{id}/files/search`** (`SearchTaskFiles`)
   - Query: `q?: string`, `include_ignored?: boolean = false`.
   - `200`: `WebProjectSearchResponse { root_path, entries: WebFileBrowserEntry[], truncated }`.
   - Errors: same `400` / `WebFileBrowserError` contract.
3. **`GET /api/v1/web/fs/entries`** (`ListHostEntries`)
   - Query: `path?: string` (absolute or `~`/`~/...`; empty defaults to daemon home), `show_hidden?: boolean = false`, `dirs_only?: boolean = false`, `prefix?: string` (presence of `prefix` or `dirs_only=true` applies the 100-entry completion cap; omission applies the 2,000-entry folder browsing cap).
   - `200`: `WebHostEntriesResponse { path, parent_path?, is_root, home_path, entries: WebFileBrowserEntry[], truncated }`.
   - Errors: `400` (`ErrorDetail` for non-absolute/malformed path), `403` (`protected_path` | `permission_denied`), `404` (`not_found`), `422` (`not_directory`), `500` (`internal_error`).
4. **`POST /api/v1/web/files/open`** (`OpenWebFile`)
   - Body: `WebOpenFileRequest { task_id: string, scope: "project" | "host", path: string }`.
   - `200`: existing `WebFileResponse` (with docstrings updated in `api/operator/main.tsp` and `internal/controller/web/interfaces.go` to reflect explicit browser-initiated grants alongside transcript links).
   - Errors: `400` (`ErrorDetail`), `403`/`404`/`409`/`422`/`500` (`WebFileErrorDetail`).
   - Extended `WebFileErrorCode` table (existing `GET /api/v1/web/files/{token}*` mappings unchanged; `FileViewerBody` adapts recovery wording by `presentation` mode so center opens never refer to transcript links):
     - `unknown_task` → `404`
     - `no_working_directory` / `missing_directory` → `422`
     - `stale_checkout` → `409`
     - `grant_invalid` (including protected path) → `404`
     - `file_not_found` → `404`
     - `permission_denied` → `403`
     - `non_regular_file` → `422`
     - `internal_error` → `500`
5. **`GET /api/v1/web/tasks/{id}/mentions`** (`GetMentions`, updated)
   - Query unchanged: `session_id?: string`, `q?: string`.
   - `200`: `WebMentions { base_path: string, items: WebMentionItem[], truncated: boolean }`, where `WebMentionItem` is `{ abs_path: string, nav_path?: string, name: string, parent?: string, kind: WebFileEntryKind }`.

### Behavior and Configuration

#### Backend Behavior

1. **Task Root Resolution (`workspace.Service.ResolveTaskDirectory` & `TaskExists`)**:
   - Queries `VisibleRootsCTE` + `orchestrators` + `worktrees` (selecting strictly `roots.physical_cwd` — never `NavigationCTE`'s observed child fallback!).
   - Missing row → `ErrUnknownTask` (404).
   - Empty `physical_cwd` (e.g. ownerless standalone run or unregistered observed-only external task) → `ErrBrowserNoWorkingDirectory` (422).
   - Durably removed worktree → `ErrBrowserMissingDirectory` (422).
   - Bound `worktree_id`: validates with `ValidateWorktreeForLaunch` (rejecting missing/removed/replaced checkouts without ever substituting the main checkout), then returns the task's **original verified `PhysicalCWD`** (not `worktree.Path`).
   - Unbound root: checks `dirs.ResolveWorkingDirectory(physicalCWD)`: `fs.ErrNotExist` → `ErrBrowserMissingDirectory` (422), changed physical path → `ErrBrowserStaleCheckout` (409).
   - `TaskExists` queries `VisibleRootsCTE` only, so an existing task without a live checkout can still open host files under `scope: "host"` with attribution and deletion-revocation tied to `{ kind: "task", id }`.
2. **Single Project Boundary (`ListProjectTree`, `SearchProjectFiles`, `ValidateProjectFile`)**:
   - Rejects any path containing a `.git` path segment (whether file or directory, covering linked worktrees).
   - Opens `root` via `os.Root` and checks `hostfile.IsDenied` on both `root` and every relative candidate before accessing it.
   - `ListProjectTree`: validates `relPath` (`""` or `fs.ValidPath` without `.git` segment); verifies each component from `root` to `relPath` is a real non-symlink directory (`Lstat`); reads immediate children; skips `.git`, symlinks, special non-regular/non-dir files, invalid UTF-8 names, and `hostfile.IsDenied` entries. Computes Git-ignored status via the shared Git runner invoking `check-ignore -z --stdin` grouped by nearest enclosing Git checkout (without `--literal-pathspecs`, exit 1 = none ignored, falling back to local `.gitignore` rules only on `ErrNotRepository`/`ErrGitUnavailable`, surfacing other Git errors). Drops ignored entries when `!includeIgnored`, marks `Ignored: true` when `includeIgnored`. Sorts directories first then files (case-folded name with exact tie-break), caps at `2,000` entries (`Truncated: true`).
   - `SearchProjectFiles`: 5-second timeout and a scan budget of 50,000 examined candidates (Git records or walked directory entries, not just matching files). `Truncated` signals that the scan budget or result cap may have left results incomplete. When `!includeIgnored`, shares `git ls-files -z --cached --others --exclude-standard` + non-symlink walk fallback from `mentions.go` (recursively enumerating populated non-symlink, non-denied submodules and nested Git checkouts under the same deadline and budget), emitting files and deduplicated ancestor directories, ranked by shared `scoreMention` (cap `100`). When `includeIgnored`, walks under `os.Root` skipping `.git`/`.hg`/`.svn`, symlinks, invalid UTF-8 names, and denied paths, collects files and directories, ranks top `100` matches, then runs batched `check-ignore -z --stdin` grouped by nearest enclosing Git checkout (or `.gitignore` fallback) on the <=100 returned matches to populate `Ignored`.
   - `ValidateProjectFile`: verifies `fs.ValidPath(relPath)` with no `.git` segment, checks `IsDenied`, confirms every parent segment and final target inside `root` via `Lstat` is non-symlink (rejecting symlinks with `non_regular_file` / project boundary error) and returns `filepath.Join(root, filepath.FromSlash(relPath))` to `webfile.OpenBrowserFile`.
3. **Policy-Aware Host Folder Listing & Existing Picker (`ListHostEntries` & `ListDirectories`)**:
   - Expands `~` / `~/...` against `homePath`; defaults blank input to `homePath` (or `/`); rejects invalid paths with a 400 `ErrorDetail` response.
   - Resolves the requested directory through `hostfile.Service.ResolvePath` (which checks `IsDenied` on the full lexical path and every rewritten symlink hop **before** probing) while computing lexical display path/parent (`listingPath`, handling `..` physically).
   - Reads immediate entries; checks `IsDenied(lexicalChild)` **before** `Lstat`/`ResolvePath`; resolves symlink targets through `hostfile.Service.ResolvePath` so denied targets or chained aliases are omitted without probing the forbidden target; omits broken links and special files.
   - Filters dot-prefixed entries when `!showHidden`, filters `kind == "dir"` when `dirsOnly`, applies a case-insensitive substring filter on `prefix` before capping, sorts directories first then prefix-matches then case-folded name, and sets `Truncated: true` when filtered entries exceed the cap.
   - Applies the same `hostfile.Service.ResolvePath` pre-probe check inside existing `projectdir.Service.ListDirectories` (covering target dir, child entries, and child `.git` markers) while preserving its wire contract. Repository enrichment and checkout inspection also resolve Git's returned metadata paths under the shared policy before Go probes them.
   - `ListHostEntries` uses the 100-entry cap whenever `dirs_only=true` or `prefix` is supplied (even empty `""` after a trailing slash during path completion), and the 2,000-entry cap only for unfiltered folder browsing (`!dirs_only && prefix == nil`), always filtering before truncation.
4. **Browser File Open (`webfile.Service.OpenBrowserFile`)**:
   - Calls `BrowserPathResolver.ResolveProjectFile` (`scope == "project"`) or `ResolveHostFile` (`scope == "host"`), returning pre-grant errors (`unknown_task`, `no_working_directory`, `missing_directory`, `stale_checkout`, `grant_invalid` on protected path) directly before minting any grant.
   - Calls `IssueGrant({Kind: Task, ID: taskID}, absPath)` and immediately `InspectFile(ctx, token)`.
   - Intentionally supersedes the transcript-only grant premise for explicit browser opens while keeping existing token-only `GET /api/v1/web/files/{token}`, `/content`, `/preview`, and `hostfile` denial unchanged.
5. **Direct Path Navigation in Mentions (`RM14.2`)**:
   - For task-only `GetMentions` (no `session_id`), `workbench.Reviewer` verifies the registered task base via `TaskDirectoryVerifier` (same checkout liveness + pre-probe policy as `Files`); explicit `session_id` preserves verified member-session lookup.
   - Given `(physicalCWD, query, limit=100)`:
     - `query == "~"` -> returns `~/` entry (`abs_path: homePath`, `nav_path: "~/"`, `kind: dir`) if `!IsDenied(homePath)`.
     - `query == ".."` -> returns `../` entry (`abs_path: filepath.Dir(physicalCWD)`, `nav_path: "../"`, `kind: dir`) if `!IsDenied(parent)`.
     - Explicit host prefixes (`~/`, `/`, `../`): split at last `/` into `(dirSpec, nameFilter)`; anchor `../` at the verified working directory, then call `ListHostEntries` with a present `nameFilter` (even when empty), allowing dotfiles when it starts with `.`. The shared resolver preserves physical `..` across symlinks. Map denial to `review.ErrProtected` and an unavailable directory to `{ Entries: [], Truncated: false }`. Apply any smaller caller limit to the listing and compute `nav_path` as `dirSpec + name + "/"` on directories.
     - Explicit project-relative prefix `./` (without `..` escapes) OR slash-containing project query (`internal/`, `internal/re`): split at last `/`. Use the **Project** reader (non-symlink, `.git` excluded by name, Git-ignored hidden, non-ignored dotfiles visible) on `dirPart` inside `physicalCWD`. If `dirPart` is a valid existing Project directory and `nameFilter == ""` (explicit `./` or `internal/`), return that exact directory listing (even if empty — never fall back to fuzzy search!). If `nameFilter != ""` and zero direct children match, OR if `dirPart` is not an existing directory (and query did not start with `./`), fall back to ranked workspace search inside `physicalCWD`.
     - Plain query without `/` (`""`, `retry.go`): existing ranked workspace search mapped to `MentionEntry` (`AbsPath: filepath.Join(physicalCWD, relPath)`, `NavPath: relPath` for dirs).
6. **Inverse File Reference Extraction (`internal/pkg/fileref`, `web/src/utils/fileTokens.ts`, `web/src/markdown/render.ts`)**:
   - `rawPathParts`: uses `strings.LastIndex(raw, "#")` only for literal references (Markdown URI destinations retain `strings.Cut` + percent-decoding).
   - `trimFileToken` (Go) and `fileTokens.ts` (TS): trim unmatched trailing `)`, `]`, and `}` consistently so references inside `[see internal/retry.go#L31]` or `{internal/retry.go#L31}` parse cleanly.
   - `extractPlainFileRefs`: scans each line for single-line `"..."` and `` `...` `` delimited spans; when the inner string passes relaxed delimited-path checks (nonempty, <= `MaxPathBytes`, no NUL/glob/scheme/trailing `/`), emits it as a candidate **and** also runs standard tokenization on multi-word spans so valid inner paths inside quoted commands are never lost; unquoted text uses existing `plainFilePath` rules.
   - `MarkdownTargets` inline `CodeSpan`: emits the full trimmed span (under relaxed delimited-path checks) **and** runs `extractPlainFileRefs` on the span content; `web/src/markdown/render.ts` `codespan` renderer prefers an exact whole-span grant and otherwise renders non-overlapping inner `fileTokens` links inside `<code>` with HTML escaping and anchor-depth protection.
   - `web/src/utils/fileTokens.ts`: matches delimited `"..."` and `` `...` `` spans against granted `targets` first, falling back to tokenizing inside the span when the whole span is not granted.

#### Frontend Behavior

1. **Right Inspector `Files` Tab (`MonitorShell.tsx`, `useReview.ts`, `FilesPane.tsx`)**:
   - Add `Files` button (`aria-pressed`) beside `Activity` and `Changes` in `.sf-tabs`; update every panel check in `useReview.ts` and `MonitorShell.tsx` to compare explicitly against `'changes'` / `'files'` / `'activity'`.
   - `FilesPane`: quiet toolbar (`Project ▾` / `File system ▾` dropdown + `Search`, `Refresh`, `More options ⋮` `26×26px` `IconButton`s).
   - `ProjectTree`: root bar showing chat working directory basename (full path tooltip + `⋮` `FileRowMenu`), inline debounced (~150ms) search bar, lazily expanded tree rows (fixed leading chevron slot, folder/file icon, truncating label + tooltip, dimmed styling for Git-ignored entries, active highlight when matching currently displayed preview, hover/focus-revealed `⋮` `FileRowMenu`), separate saved `treeScrollTop` vs `searchScrollTop` so clearing search restores the exact pre-search tree position, and unavailable-checkout empty/error state with `Switch to File system`.
   - `HostBrowser`: quiet navigation bar (`Back`, `Forward`, `Up`, `Home` `26×26px` `IconButton`s + `Recent ▾` dropdown), clickable `PathBar` breadcrumbs switching to an editable input with live completion (`ListHostEntries` with `dirs_only=true`, `prefix`, `ArrowDown`/`ArrowUp`/`Tab`/`Enter`/`Escape`; entering a regular file path opens it and navigates to its parent), inline current-folder filter querying `ListHostEntries` with `prefix` when truncated (or instant local filter when complete), and flat folder listing with `FileRowMenu`.
   - Delayed loading indicator (`150ms`) prevents fast-load flicker; distinct `"Folder is empty"` vs `"No matching files"` states.
2. **Center `Chat | <filename> ×` Tab Bar & Reused `FileViewer` (`TaskActivity.tsx`, `CenterFilePreview.tsx`, `FileViewer.tsx`)**:
   - Rendered inside `TaskActivity` only while `previewStack.length > 0`, aligning horizontally (`40px`) with right-panel tabs.
   - Layout structure inside `TaskActivity`:
     1. Center tab bar (`Chat` | `<active filename> ×`) when `previewStack.length > 0`.
     2. Stage (`position: relative; flex: 1; min-height: 0`):
        - Chat content (`TaskHeader` + `History` + `ChatNotice` + `LiveProgress`), kept mounted at its real layout dimensions and marked `inert` (`aria-hidden="true"`, `visible={centerTab === 'chat' && visible}`) while `centerTab === 'preview'`, guaranteeing zero Virtuoso collapse and exact reading-position / tail-follow preservation on return.
        - Center preview overlay (`position: absolute; inset: 0; background: var(--sf-bg)`) rendered when `centerTab === 'preview'`, wrapped in `ChunkErrorBoundary` + `Suspense` (keeping tab bar, Chat return, and narrow dismiss outside the failing boundary!).
     3. Bottom surface (`Composer`, `ArchivedBar`, or `RemovedWorktreeBar`) continuously mounted outside the stage.
   - `CenterFilePreview` mounts `FileViewer` with explicit `presentation="center"`, keeping only lightweight descriptors in `ChatFilesState.previewStack`:
     - `FileViewer` owns one live query (`['centerFile', taskId, entry.requestId]` calling `POST /api/v1/web/files/open` for root entries, or `['webFile', entry.token]` for nested Markdown entries) with `gcTime: 0` and `refetchOnWindowFocus: false` — never duplicating documents in React state and never issuing a second `GET` after `POST`.
     - Passes `entry.scrollKey` so nested Markdown Preview preserves independent scroll positions on `← Back`.
     - Reuses `FileViewer`'s mode (`Preview | Raw`), HTML refresh reconciliation, `Copy contents`, `Download` preflight recovery, `Open in new tab` (using active `#L...` locator when selected), omits redundant top-toolbar path-copy in `center` mode, and renders `← Back` whenever `previewStack.length > 1`.
     - Opening a new file from `Files` increments `requestId`, replaces `previewStack`, clears `lineSelection` immediately, and discards any stale in-flight response/error.
     - Renders `ReferenceBar` below the viewer body, deriving the displayed/copied/inserted path strictly from the **loaded** `file.path` and the chat's registered working directory (`task.origin === 'registered' ? task.physical_cwd : undefined`) via `buildFileReference` (disabled while loading or errored).
3. **Interactive Line Selection in `CodeViewer`**:
   - Optional props `selectedRange?: LineSelection` and `onSelectRange?: (range?: LineSelection) => void`, kept completely separate from incoming `lineStart`/`lineEnd` scroll locators.
   - Enabled only for `preview_kind === 'text'` or `Raw` Markdown/HTML when content is non-empty.
   - Uses original 1-based file line numbers (`data-line` offset from `CodeViewer` paging), never DOM row ordinals.
   - Line-number gutter buttons handle plain click (select/toggle single line) and Shift-click (inclusive range); `mouseup`/`keyup` inside the source table captures non-collapsed text selections into React state so clicking `Insert into chat` preserves the range across blur.
4. **Live Main Editor Insertion, Narrow Focus Handoff, & `@` Direct Path Completion (`Composer.tsx`, `DraftEditor.tsx`)**:
   - `Composer` registers a task-scoped `insertReference` handler whenever the main `DraftEditor` is mounted and editable (`work.ready && !failed`, independent of transient submit/command locks or separate queue editing).
   - `DraftEditor.insertReference(ref)` reads the live `view.state.selection.main`, computes boundary-aware spacing (no doubled spaces, no space before `. , ; : ! ? ) ] }`), dispatches one normal undoable CodeMirror transaction, and focuses `view`.
   - On narrow viewports (`< 920px`), row-menu Insert dismisses the right overlay (`panels.dismiss()`) and dereferences the live main editor after overlay inertness/focus-restoration settles (`requestAnimationFrame`), ensuring focus lands cleanly in the draft.
   - `DraftEditor` `@` completion consumes `WebMentions { base_path, items, truncated }`:
     - Uses `buildFileReference` with `item.abs_path`, `base_path`, and `item.kind === 'dir'` on `Enter`/`Tab`/row click so `@` and `Files` produce byte-identical references (including quoting for spaces/separators).
     - Allows drill-down ONLY when `item.kind === 'dir'`, `item.nav_path` is present, and `!/[\s@]/.test(item.nav_path)`.
     - High-priority `ArrowRight` key handler (guarded against IME composition / `keyCode === 229`) replaces `@<query>` with `@<nav_path>` (no trailing space) and calls `startCompletion`.
     - Trailing `›` icon button on eligible directory rows handles `mousedown` with `event.preventDefault(); event.stopPropagation()` (preventing CodeMirror's `UL` mousedown listener from accepting the row) and executes the same drill-down handler.

#### Configuration

No new configuration keys. Existing `server.web` local and LAN listeners serve the new endpoints uniformly with `ProtectWebHandler` admission and `hostfile` protected-path enforcement.

## Performance and Resource Considerations

- **Bounded payloads**: `GetTaskFileTree` caps at `2,000` entries; `ListHostEntries` uses the browse or completion cap described above. Project search and `@` mentions cap at `100` entries (filtering applied **before** truncation); file previews retain `webfile`'s `2 MiB` UTF-8 cap and streaming `/content`.
- **Git subprocess bounds**: `ListProjectTree` executes at most one `git check-ignore -z --stdin` per expanded directory; `SearchProjectFiles` with `include_ignored=true` checks ignore flags only on the <=100 returned matches.
- **Web startup bundle**: `CenterFilePreview` and `FileViewer` remain behind `React.lazy` + `ChunkErrorBoundary`, preserving `web/vite.config.ts` `140 KiB` per-entry and `550 KiB` total startup Brotli budgets (verified directly by `task build-web`).

## Rollout and Data Migration

No database schema migrations or configuration migrations. `task generate` regenerates OpenAPI, Go, and TypeScript contracts, and `task build-web` embeds the compiled frontend bundle. Update operator documentation (`docs/operation.md`, `docs/arch.md`, `docs/roadmap.md`) to reflect the browser-initiated file open behavior alongside local/LAN listener trust semantics.

## Security Considerations

- **Trusted listener model & explicit browser exception**: Subfleet's Web listener is a single-owner local/LAN surface (`docs/arch.md`, `docs/operation.md`). `POST /api/v1/web/files/open` intentionally allows explicit browser-initiated file grants beyond transcript-only links, protected by existing `ProtectWebHandler` Host/Origin (local) and `CrossOriginProtection` (LAN) middleware, while keeping token-only `GET /api/v1/web/files/{token}`, `/content`, and `/preview` endpoints, grant revocation on task deletion, and agent permission boundaries unchanged.
- **Pre-probe protected-path policy**: `hostfile.Service.ResolvePath` evaluates `IsDenied` (including Antigravity auth roots) on every lexical path and rewritten symlink target **before** probing filesystem targets across checkout verification, `ListProjectTree`, `SearchProjectFiles`, `ListHostEntries`, `ListDirectories` (including child `.git` markers), `GetMentions`, and `OpenBrowserFile`. Git subprocesses (`git ls-files`, `git check-ignore`) execute only on an already-verified non-denied checkout root and have their output filtered by the same denier (no custom OS process sandbox is added for Git).
- **Project boundary isolation**: `Project` operations (`ListProjectTree`, `SearchProjectFiles`, `ValidateProjectFile`, and project `@`) enforce non-symlink containment inside the task's verified registered working directory and exclude `.git` regardless of file/directory type. Once a `scope: "project"` open mints an `RM10` grant, subsequent `/content`, `/preview`, and nested links use existing `RM10` host-file grant semantics with live protected-path checks.

## Overengineering and Overspecification Considerations

- **Complexity**:
  - Keeping `webfile.Service` as the direct implementer of `web.FileUsecase.OpenBrowserFile` (calling `filebrowser` only for pre-grant path resolution) eliminates duplicate document models and outer-type pass-throughs while maintaining a strict acyclic import graph.
  - Reusing `FileViewer.tsx` directly for the center preview tab eliminates duplicating mode state, HTML preview reconciliation, download recovery, and nested Markdown navigation.
  - Using `TaskActivity`'s inert laid-out stage overlay mirrors `MonitorShell`'s existing `.sf-review` pattern instead of introducing a second scroll store.
  - Accepted limitations:
    - `@` direct path navigation stays whitespace-delimited and omits drill-in for directory names containing whitespace or `@` (such folders remain insertable via `@` with quoting and browsable via `Files`).
    - A literal filename containing glob/template metacharacters (`*?{}` or `...`), both `"` and `` ` ``, or literally ending in `#L<digits>` without an additional line locator, remains excluded or ambiguous in plain-text link extraction.
    - Non-UTF-8 directory entry names are omitted rather than emitted with lossy JSON replacement characters.
    - Default `Project` search (`include_ignored=false`) relies on `git ls-files` (including populated submodules/nested checkouts) and therefore omits empty directories; empty directories remain visible in the lazy `Project` tree and direct `@dir/` navigation.
    - Disk changes require explicit `Refresh` rather than live filesystem watchers.
    - Task deletion racing an already-admitted grant issue is not transactionally serialized (bounded local-owner grant + normal deletion revocation is proportional).
    - `internal/infra/projectdir` retains its single pre-existing direct import of `*hostfile.Service` across `Service`, `Review`, and `Browser` rather than introducing a duplicate host adapter.
- **Overall assessment**: Every added interface, route, and component directly serves `RM14`, `RM14.1`, or `RM14.2` while reusing existing Subfleet owners (`workspace`, `webfile`, `hostfile`, `projectdir`, `FileViewer`, `DraftEditor`).
- **Implementation discretion**:
  - Internal helper layout and CSS class naming within `web/src/components/files/` and `internal/infra/projectdir/`.
  - Exact debounce duration (~120–200ms) for project search and path-bar completion.
  - Exact Ant Design dropdown/segmented composition adhering to `docs/guidelines/ui-controls-and-navigation.md` and `docs/guidelines/ui-time-and-metadata.md`.

## Open Questions

No open questions.

## References

- [`problem.md`](problem.md) — observed problem and boundaries.
- [`terms.md`](terms.md) — domain terminology.
- [`prd.md`](prd.md) — functional and non-functional requirements and critical scenarios.
- [`mockup.html`](mockup.html) — conceptual UX flow guide.
- [`docs/arch.md`](../../../arch.md) — Subfleet high-level architecture.
- [`docs/operation.md`](../../../operation.md) — operator listener and security model.
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) — Web Workbench controls and navigation rules.
- [`docs/guidelines/ui-time-and-metadata.md`](../../../guidelines/ui-time-and-metadata.md) — Web Workbench metadata, icon, and truncation rules.
