# Technical Solution: Git blame in the Web Workbench File Viewer

## Problem Statement
See [problem.md](problem.md) for the observed problem, [terms.md](terms.md) for feature terminology, and [prd.md](prd.md) for requirements (`FRQ.01`–`FRQ.10`, `NRQ.01`–`NRQ.04`) and critical scenarios (`SCN.01`–`SCN.08`). Approved UI layout and disabled-state behavior follow the conceptual mockup (`/tmp/subfleet-scratch/workbench-iss56-rm56-rm62-mockup.html`) and Web Workbench UI guidelines ([`ui-time-and-metadata.md`](../../../guidelines/ui-time-and-metadata.md), [`ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md)).

## Proposed Solution
Extend the existing grant-based file viewer pipeline rather than adding a parallel checkout-scoped file-blame route, because every File Viewer surface (embedded `Files > Project`, embedded `Files > Host`, transcript links, nested Markdown links, linked worktrees, submodules, and standalone `/files/:token` tabs) already authorizes and inspects files through file grants.

To keep document delivery free of added Git latency, `InspectFile` (`GET /api/v1/web/files/{token}` and `POST /api/v1/web/files/open`) adds no blame Git calls (preserving existing checkout-admission checks unchanged) and adds only an in-memory SHA-256 `content_hash` on bounded text responses. Blame eligibility (`status` + `head_oid`) is exposed through a separate lightweight generated endpoint `GET /api/v1/web/files/{token}/blame/status`, fetched asynchronously only for visible, non-empty source views, while full line attribution is exposed through `GET /api/v1/web/files/{token}/blame` strictly on user activation.

On the backend, `internal/usecase/webfile` remains the single authority for grant lookup, linked-checkout validation, host deny policy, symlink resolution, bounded UTF-8 text classification, and File Viewer line-ending eligibility (factoring one private bounded-source helper shared across `InspectFile`, `CheckFileBlameStatus`, and `BlameFile`). `webfile` defines a consumer-owned `FileBlameReader` port implemented by `internal/infra/gitops`. `infra/gitops` reuses `internal/infra/gitworktree` for policy-aware `.git` marker discovery, worktree top-level verification, and `HEAD` commit resolution (`ResolveCommitOID` + tightened `unbornHEAD` verifying exact ref absence), verifies exact NUL-delimited index membership via `git ls-files -z`, and streams `git blame --no-textconv --porcelain --contents - -- <relPath>` with process-group termination on cancel while verifying every echoed line against the supplied bytes, unquoting Git-escaped paths with `strconv.Unquote`, deduplicating commits, and run-length encoding contiguous line blocks.

On the frontend, `useFileBlame` keeps blame off by default, queries `/blame/status` asynchronously for visible non-empty source views (observing `gitFilesTarget` rather than an unrelated `Changes` review member), keys `/blame` strictly by `(token, content_hash)` (waiting for an in-flight initial status probe on early click and triggering a non-cancelling refetch only when a confirmed `head_oid` changes), cancels and removes blame queries on disable/revocation, routes file-level access loss immediately into `FileViewer`'s snapshot denial gate so denied source and header actions disappear right away, and supplies state for the blame gutter, Commit Details popover, and inline error bar.

### Folder structure
```text
api/operator/
  main.tsp                                  # existing: add content_hash on WebFileResponse; add GET /files/{token}/blame/status and GET /files/{token}/blame
  openapi.yaml, *.gen.go, webapi/*.gen.go   # existing (generated via task generate)

internal/controller/web/
  checkout_interfaces.go                    # existing: add CheckFileBlameStatus and BlameFile to FileUsecase
  interfaces.go                             # existing: add file blame sentinel errors alongside existing ErrFile* sentinels
  types.go                                  # existing: add ContentHash on FileInspectView; add FileBlameStatusView, FileBlameView, FileBlameCommit, FileBlameBlock
  files.go                                  # existing: populate content_hash in fileResponse
  file_blame.go                             # new: GetWebFileBlameStatus and GetWebFileBlame handlers, response mapping, and error mapping reusing fileError
  file_blame_test.go                        # new: controller unit tests

internal/usecase/webfile/
  interfaces.go                             # existing: add FileBlameReader port, BlameAvailability, BlameStatus, BlameResult, BlameCommit, BlameBlock, ErrBlame*
  interfaces_mock_test.go                   # existing (generated via mockgen)
  service.go                                # existing: inject FileBlameReader; compute in-memory ContentHash in InspectFile via shared bounded-source helper
  classify.go                               # existing: share bounded source text opening/validation helper across inspect, status, and blame
  blame.go                                  # new: CheckFileBlameStatus and BlameFile orchestration (including lone-CR viewer compatibility check)
  blame_test.go                             # new: unit tests for ContentHash, CheckFileBlameStatus, and BlameFile orchestration

internal/infra/gitworktree/
  checkout.go                               # existing: expose diagnostic-preserving InspectVerifiedCheckout (marker discovery + top-level verification without collapsing errors)
  exec.go                                   # existing: expose or share process-group cancellation helper if reused cleanly
  checkout_test.go / integration tests      # existing: cover diagnostic-preserving verified checkout helper

internal/infra/gitops/
  inspect.go                                # existing: tighten unbornHEAD on failure path to confirm exact branch ref absence via show-ref --verify --quiet
  blame.go                                  # new: FileBlameReader implementation reusing s.worktrees, s.files, validPath, unbornHEAD, exact ls-files -z, process-group-managed streaming git blame
  blame_parser.go                           # new: streaming porcelain decoder, echoed-line verifier, Git C-path unquoter (strconv.Unquote), commit dedup, block RLE
  blame_test.go                             # new: unit tests for porcelain parser, unquoting, echo verification, metadata bounds, malformed output
  blame_integration_test.go                 # new: real-Git integration tests (tracked, staged/unstaged, conflict, rename, quoted/unicode path, submodule, symlink, unborn vs corrupt ref, non-git, empty, clean filter, dir-replaced-by-file, slow helper cancellation)

internal/app/
  service.go                                # existing: construct gitOpsAdapter immediately before webfile.New and pass it as FileBlameReader
  web_file_viewer_integration_test.go       # existing: verify wired blame status and blame endpoints

web/src/
  api/schema.gen.ts                         # existing (generated via task generate)
  api/types.ts                              # existing: export WebFileBlame* type aliases
  api/client.ts                             # existing: add WebFileBlameApiError, fetchWebFileBlameStatus, fetchWebFileBlame
  utils/time.ts, time.test.ts               # existing: add year-aware formatCalendarDate, formatCalendarDateTime, formatFullCalendarDateTime
  state/useWebStream.ts                     # existing: purge webFileBlame and webFileBlameStatus queries on grant invalidation
  components/shell/MonitorShell.tsx         # existing: purge webFileBlame and webFileBlameStatus queries on workspace/grant removal; pass filesTarget to CenterInspectionStage
  components/fileviewer/
    blame.ts, blame.test.ts                 # new: pure button-state derivation, age bucketing, checkout-containment helper (via fileReferences.ts), and paginated page-block projection
    BlamePopover.tsx                        # new: Commit Details / Uncommitted popover with Copy SHA and inline BlameErrorBar
    BlameGutter.css                         # new: blame gutter, recency stripe, uncommitted styling, popover, error bar, narrow container rules
    FileViewerHeader.tsx                    # existing: add Git blame toggle / focusable disabled tooltip / delayed loading spinner
    FileViewerBody.tsx                      # existing: render BlameErrorBar above CodeViewer and pass blame props
    FileViewer.tsx                          # existing: own blameEnabled state, async status/blame queries, useMonitorRead Git coalescing, snapshot reconciliation, immediate access-loss gating
    FileViewerPage.tsx                      # existing: purge blame queries on standalone grant/workspace revocation
    CodeViewer.tsx                          # existing: render blame gutter column, contiguous block hover/active state, popover trigger, Escape ordering
    CenterInspectionStage.tsx               # existing: forward Files checkout target (filesTarget) to FileViewer
    BrowserFilePreview.tsx                  # existing: forward Files checkout target to FileViewer
    FileViewer.test.tsx / CodeViewer.test.tsx # existing / new: component and interaction tests

tests/cases/workbench/
  file_blame.jsonc                          # new: end-to-end daemon JSONC tests covering /files/{token}/blame/status, /files/{token}/blame, and content_hash

docs/
  roadmap.md                                # existing: mark RM62 Implemented
  guidelines/ui-time-and-metadata.md        # existing: document year-aware blame date format
  guidelines/ui-controls-and-navigation.md  # existing: document File Viewer Git blame toggle & popover conventions
```

### Data Models
- **`WebFileResponse` addition** (`api/operator/main.tsp`):
  - `content_hash?: string`: lowercase hex SHA-256 of the exact inline UTF-8 text bytes; always populated whenever `text` is present (`text`, `markdown`, `html`, including 0-byte empty text `""`), omitted for non-source previews. No Git fields are added to `WebFileResponse`.
- **`WebFileBlameStatusResponse`** (`api/operator/main.tsp`):
  - `status: WebFileBlameStatus`: enum (`available`, `not_in_repository`, `untracked`, `no_commits`, `git_unavailable`).
  - `head_oid?: string`: always populated with the resolved full `HEAD` commit OID when `status == available`, omitted otherwise.
- **`WebFileBlameResponse`** (`api/operator/main.tsp`):
  - `content_hash: string`: lowercase hex SHA-256 of the exact bytes passed to `git blame --contents -`.
  - `line_count: int32`: total blamed lines (`0` for an empty tracked file).
  - `commits: WebFileBlameCommit[]`: distinct commits referenced by `blocks[]`, each carrying `oid: string`, `short_oid: string` (7-char prefix), `author: string`, `authored_at: string` (RFC3339 UTC timestamp), `subject: string`, and optional `previous_path?: string` (populated only when the unquoted, policy-admitted historical filename for that commit is unambiguous and differs from the file's current repository-relative path).
  - `blocks: WebFileBlameBlock[]`: ordered, non-overlapping contiguous ranges covering `1..line_count`, each carrying `start_line: int32`, `end_line: int32`, and optional `commit_oid?: string` (omitted when lines are uncommitted local changes).
- **`WebFileBlameErrorDetail`** (`api/operator/main.tsp`):
  - `code: WebFileBlameErrorCode`: dedicated enum (`grant_invalid`, `file_not_found`, `permission_denied`, `non_regular_file`, `unsupported_file`, `incompatible_content`, `not_in_repository`, `untracked`, `no_commits`, `git_unavailable`, `timeout`, `command_failed`, `internal_error`). Kept separate from `WebFileErrorCode` so `FileViewerBody`'s exhaustive open-error title table remains narrowly scoped.
  - `error: string`: complete original diagnostic message (including complete Git stderr on command failures, without truncation).
  - `path?: string`, `origin?: WebFileOrigin`: populated when the grant is valid; omitted on `grant_invalid` (matching `WebFileErrorDetail`).
- **Usecase consumer contract models** (`internal/usecase/webfile/interfaces.go`):
  - `BlameStatus`, `BlameAvailability` (`Status`, `HeadOID mo.Option[string]`), `BlameResult` (`LineCount int`, `Commits []BlameCommit`, `Blocks []BlameBlock`), `BlameCommit`, `BlameBlock`, and `ErrBlame*` sentinel errors. Owned by `webfile` so `internal/infra/gitops` depends strictly on its consumer `usecase/webfile` and never imports `internal/controller/web`.

### Programming Interfaces
- **`web.FileUsecase`** (`internal/controller/web/checkout_interfaces.go`, implemented by `internal/usecase/webfile.Service`):
  - Add `CheckFileBlameStatus(ctx context.Context, token string) (FileBlameStatusView, error)`
  - Add `BlameFile(ctx context.Context, token string) (FileBlameView, error)`
- **`webfile.FileBlameReader`** (`internal/usecase/webfile/interfaces.go`, implemented by `internal/infra/gitops.Service`):
  - `CheckBlameAvailability(ctx context.Context, physicalPath string) (BlameAvailability, error)`
  - `BlameFile(ctx context.Context, physicalPath string, content []byte) (BlameResult, error)`
  - Dependency direction: `controller/web` ← `usecase/webfile` ← `infra/gitops`, assembled in `internal/app/service.go` by constructing `gitOpsAdapter` immediately before `webfile.New`. Zero import cycles (`infra/gitops` already imports `infra/hostfile` which imports `usecase/webfile`).
- **`gitworktree.Service` diagnostic-preserving checkout helper** (`internal/infra/gitworktree/checkout.go`):
  - Expose `InspectVerifiedCheckout(ctx context.Context, physicalDir string) (workspace.CheckoutInfo, error)` reusing existing `inspectCheckout` and `verifyCheckoutTopLevel` without collapsing errors the way `InspectLiveCheckout` does, so `infra/gitops` reuses the single marker/gitdir/policy/top-level authority instead of duplicating `.git` discovery.
- **Frontend API** (`web/src/api/client.ts`):
  - `fetchWebFileBlameStatus(token: string, signal?: AbortSignal): Promise<WebFileBlameStatusResponse>`
  - `fetchWebFileBlame(token: string, signal?: AbortSignal): Promise<WebFileBlameResponse>`
  - Shared `WebFileBlameApiError` parsing `{ status, code, message, path, origin }`.

### Contracts
- **`GET /api/v1/web/files/{token}/blame/status`** (`operationId: GetWebFileBlameStatus`, tag `web`):
  - Path param: `token: string` (matches `GetWebFile`: rejects empty `""` token with `400 ErrorDetail`; mux routing handles malformed empty path segments).
  - `200 OK`: `WebFileBlameStatusResponse` (`Cache-Control: no-store`; semantic negatives `not_in_repository`, `untracked`, `no_commits`, and `git_unavailable` are normal `200` status values here).
  - `400 Bad Request`: `ErrorDetail`.
  - `403 Forbidden`: `WebFileBlameErrorDetail` (`permission_denied`).
  - `404 Not Found`: `WebFileBlameErrorDetail` (`grant_invalid` without `path`/`origin`, or `file_not_found`).
  - `422 Unprocessable Entity`: `WebFileBlameErrorDetail` (`non_regular_file`, `unsupported_file`).
  - `504 Gateway Timeout`: `WebFileBlameErrorDetail` (`timeout`).
  - `500 Internal Server Error`: `WebFileBlameErrorDetail` (`command_failed`, `internal_error`).
- **`GET /api/v1/web/files/{token}/blame`** (`operationId: GetWebFileBlame`, tag `web`):
  - Path param: `token: string`.
  - `200 OK`: `WebFileBlameResponse` (`Cache-Control: no-store`).
  - `400 Bad Request`: `ErrorDetail`.
  - `403 Forbidden`: `WebFileBlameErrorDetail` (`permission_denied`).
  - `404 Not Found`: `WebFileBlameErrorDetail` (`grant_invalid` without `path`/`origin`, or `file_not_found`).
  - `422 Unprocessable Entity`: `WebFileBlameErrorDetail` (`non_regular_file`, `unsupported_file`, `incompatible_content`, `not_in_repository`, `untracked`, `no_commits`).
  - `503 Service Unavailable`: `WebFileBlameErrorDetail` (`git_unavailable`).
  - `504 Gateway Timeout`: `WebFileBlameErrorDetail` (`timeout`).
  - `500 Internal Server Error`: `WebFileBlameErrorDetail` (`command_failed`, `internal_error`).
- **`GET /api/v1/web/files/{token}` and `POST /api/v1/web/files/open`**:
  - Unchanged routes, status codes, required fields, and no added blame Git execution; additive optional `content_hash` on `WebFileResponse`.

### Behavior and Configuration
1. **Shared bounded source helper and file inspection (`internal/usecase/webfile`):**
   - Factor one private helper in `webfile` (`readSourceBytes` / shared bounded text classification reusing `classify` and `readBoundedText`) used by `InspectFile`, `CheckFileBlameStatus`, and `BlameFile`, always closing `file.Content` immediately after reading and emitting Markdown `file_links` only in `InspectFile`.
   - `InspectFile` runs no Git calls for blame; whenever bounded text is valid (`view.Text.IsSome()`, including `""`), sets `view.ContentHash = mo.Some(sha256Hex(data))`.
2. **Shared Git target & eligibility resolution (`infra/gitops.resolveBlameTarget`):**
   - Used identically by `CheckBlameAvailability` and `BlameFile`, operating on `filepath.Dir(physicalPath)` (the policy-resolved physical regular file opened by `webfile.Service.open`, handling tracked/external symlinks and nested submodules accurately).
   - Step 1 (marker & worktree discovery via `s.worktrees.InspectVerifiedCheckout(ctx, filepath.Dir(physicalPath))`):
     - If no `.git` marker exists along ancestors, `InspectCheckout` returns an empty `CheckoutInfo` with **zero Git subprocesses** → `BlameNotInRepository`.
     - If `exec.ErrNotFound` → `BlameGitUnavailable`.
     - If `workspace.ErrWorkingDirectoryProtected` (Git metadata restriction while the file itself was readable) → `BlameNotInRepository` (non-disclosing Git-level unavailability; never triggers false file-grant revocation).
     - If the file is inside `.git/` or `verifyCheckoutTopLevel` reports outside worktree / `ErrWorktreeNotFound` → `BlameNotInRepository`.
     - If deadline exceeded (`context.DeadlineExceeded`) → `ErrBlameTimeout`.
     - Any other discovery error (for example, corrupt gitfile or I/O failure) is preserved and returned as an error rather than silently classified as `not_in_repository`.
   - Step 2 (canonical path validation): compute slash-relative `relPath` from `info.Root` to `physicalPath` and verify `s.pathError(info.Root, relPath)` (rejecting `.`, `..`, `.git` components, or denied paths → `BlameNotInRepository`).
   - Step 3 (`HEAD` commit verification — takes precedence over untracked status in unborn repos):
     - Call `s.worktrees.ResolveCommitOID(ctx, info.Root, head)`.
     - If `exec.ErrNotFound` → `BlameGitUnavailable`; if `context.DeadlineExceeded` → `ErrBlameTimeout`.
     - If `exited(err, gitFatal) && unbornHEAD(ctx, info.Root)` → `BlameNoCommits`.
     - Tighten shared `unbornHEAD(ctx, root)` in `internal/infra/gitops/inspect.go` on the failure path only: after `git symbolic-ref --quiet HEAD` returns `refs/heads/<branch>`, verify `git show-ref --verify --quiet -- <ref>` exits with code `1` (confirmed absent ref) rather than `0` or `128` (corrupt/unreadable tip object), so a damaged branch preserves the original `ResolveCommitOID` diagnostic instead of falsely reporting `no_commits`.
     - Any other `HEAD` resolution error is returned as a real command/internal error.
   - Step 4 (exact index membership):
     - Run `git -C <root> --no-pager -c core.fsmonitor=false --literal-pathspecs ls-files -z -- <relPath>` (5 s timeout, sanitized env `GIT_OPTIONAL_LOCKS=0`, `GIT_TERMINAL_PROMPT=0`, `LC_ALL=C`).
     - Split stdout on `\x00` and require an **exact** match `entry == relPath` (accepting unmerged stage 1/2/3 entries while rejecting directory-prefix matches such as a tracked directory replaced on disk by a file).
     - If no exact match → `BlameUntracked`.
   - Otherwise return `(root, relPath, headOID, BlameAvailable)`.
3. **Blame status and full blame orchestration (`webfile/blame.go` + `infra/gitops/blame.go`):**
   - `CheckFileBlameStatus`: opens and validates bounded source text via the shared helper (closing the descriptor before Git; non-source/binary/oversized → `ErrBlameUnsupportedFile`), then calls `s.blame.CheckBlameAvailability(ctx, file.Path)` and returns `{ Status, HeadOID }`.
   - `BlameFile`: opens and validates bounded source text via the shared helper (closing the descriptor before Git). On success, the response identifies the exact bytes with `contentHash = sha256Hex(data)`.
     - Rejects any `\r` not followed by `\n` (including a final bare `\r`) with `ErrBlameIncompatibleContent` (`422 incompatible_content`) because Git and the viewer would split the rows differently.
     - Calls `s.blame.BlameFile(ctx, file.Path, data)` for all compatible bytes, including empty content:
       - Runs `resolveBlameTarget` (returning typed errors for unavailable states).
       - If eligible and empty, returns an empty result without starting `git blame`; the response carries `line_count: 0, commits: [], blocks: []`.
       - Executes `git -C <root> --no-pager -c core.fsmonitor=false -c core.quotePath=false --literal-pathspecs blame --no-textconv --porcelain --contents - -- <relPath>` with `stdin = bytes.NewReader(data)`, `blameTimeout = 15s` (bounded by parent `ctx`), process-group termination on cancellation (`Setpgid: true` + killing `-pid` + `WaitDelay: pipeDrain`, matching `internal/infra/gitworktree/exec.go`), closing stdout pipe on cancellation/error (matching `internal/infra/projectdir/review.go`), complete stderr capture (`bytes.Buffer`, no truncation), and streaming `parseBlamePorcelain`.
       - **Streaming parser & echo verifier (`blame_parser.go`):**
         - Reads non-content header lines with a `64 KiB` per-line limit and tracks accumulated commit metadata against a `16 MiB` budget (no arbitrary raw stream cap on total verified source echo bytes, so valid `< 2 MiB` files with 600k short lines succeed).
         - On each `\t<source line>` record, verifies the echoed line (stripping trailing `\n` and optional `\r` on CRLF lines) directly against the corresponding line slice of `content`; any text or count mismatch (for example, caused by a repository `clean` filter rewriting rows) fails immediately with `ErrBlameIncompatibleContent`.
         - Decodes Git C-quoted `filename` values (`raw[0] == '"'`) using standard library `strconv.Unquote` (preserving raw unquoted UTF-8 paths otherwise), compares the decoded canonical path against `relPath`, checks `s.pathError(root, decoded) == nil`, and records `PreviousPath` only when different, policy-admitted, and unambiguous for that commit OID (omitting `PreviousPath` if the same commit reports two distinct paths).
         - Recognizes all-zero OIDs (every byte `'0'`, supporting both 40-char SHA-1 and 64-char SHA-256) as uncommitted (`CommitOID: mo.None[string]()`). Records `ShortOID = oid[:min(7, len(oid))]`, UTC `AuthoredAt`, `Author`, and `Subject`.
         - Merges adjacent sequential lines with identical attribution into contiguous `BlameBlock` runs and requires exact `blamedLines == expectedLineCount` at EOF.
         - Always waits once for `cmd.Wait()`, requires both parser completion and zero exit status, discards partial data on any failure, and preserves the primary parser/mismatch error over cleanup-induced cancellation (`ErrBlameIncompatibleContent`, `ErrBlameTimeout`, `ErrBlameGitUnavailable`, or `ErrBlameCommandFailed` wrapping `*gitops.CommandError` with complete stderr).
4. **Controller error mapping (`internal/controller/web/file_blame.go`):**
   - Reuses `fileError(err)` for `grant_invalid` (`404`, no path/origin), `file_not_found` (`404`), `permission_denied` (`403`), and `non_regular_file` (`422`), then maps blame-specific sentinels (`unsupported_file`, `incompatible_content`, `not_in_repository`, `untracked`, `no_commits` → `422`; `git_unavailable` → `503`; `timeout` → `504`; `command_failed` → `500`), attaching `path` and `origin` from `*FileGrantError` on valid grants.
   - `GetWebFileBlameStatus` returns semantic negatives (`not_in_repository`, `untracked`, `no_commits`, `git_unavailable`) as `200`, `timeout` as `504`, file-level errors via `fileError`, and unexpected Git/internal failures as `500`.
5. **Frontend state, Files-checkout live refresh, access-loss gating, and UI:**
   - **Ownership:** `useFileBlame` owns eligibility and attribution queries, Git observation, snapshot reconciliation, and bounded denial recovery. `FileViewer` owns inspection and the access gate for the displayed source.
   - **Files checkout target:** `MonitorShell` passes the Files owner as `gitFilesTarget` through the inspection surfaces only when Files is backed by Git. It does not use the Changes selection or the transcript session. Browser POST and navigation keep the original browser target. Git observation requires either a Project-scope browser request or lexical containment of the inspected path within `registeredBase`.
   - **Async status query:** `useQuery` with key `['webFileBlameStatus', activeToken]`, `retry: false`, enabled for visible, exposed, nonempty source that is not stale or revoked, unless an access denial blocked this route for the current snapshot. While pending or on transient non-access errors, status is `unknown` (button stays in its fixed slot and remains clickable).
   - **Blame query without OID-churn aborts (`FND.03`):**
     - Key: `['webFileBlame', activeToken, inspected?.content_hash ?? '']`, `staleTime: Infinity`, `gcTime: 0`, `retry: false`.
     - Enabled when the source is eligible for a probe, blame is toggled on, the initial probe is no longer pending, the button is enabled, and an access denial has not blocked attribution for the current snapshot.
     - Clicking `Git blame` sets `blameEnabled = true` immediately (`aria-pressed="true"`); if the initial status probe is still in flight (`statusQuery.isPending`), the blame query waits for that probe to settle before firing at most ONE `/blame` request (and proceeds directly if the probe fails transiently).
     - Track `lastHeadOIDRef` for the last confirmed `status === 'available'` `head_oid`; when a background `/blame/status` recheck confirms a **new** `head_oid` (ignoring transient probe errors), call `blameQuery.refetch({ cancelRefetch: false })` while keeping the current same-`content_hash` gutter visible (zero blank flash, zero aborts on unrelated checkout edits!).
     - Explicit cancellation & fresh re-toggle: disabling blame, switching to `Preview`, losing visibility/exposure, or grant revocation explicitly calls `queryClient.cancelQueries` for `['webFileBlame', activeToken]` (and explicit disable calls `queryClient.removeQueries({ queryKey: ['webFileBlame', activeToken] })` so re-enabling revalidates status and fetches fresh blame).
   - **Bidirectional Files-checkout Git observation (`FND.01`):** When the Files owner is known to be Git-capable and a visible, non-empty, non-stale source view passes `belongsToFilesCheckout` (whether blame is on or off), subscribe to `useMonitorInterest({ ...monitorOwner(gitFilesTarget), kind: 'git' })` and coalesce ticks via `useMonitorRead` onto `statusQuery.refetch({ cancelRefetch: false })`. Unrelated edits return the same `status` and `head_oid` (zero `/blame` calls, zero 2 MiB file transfers); commits/rebases change `head_oid` (refreshing active blame once); staging/first-commit/untracking updates `status` in both directions immediately.
   - **Immediate access-loss gating & cache cleanup (`FND.02`):**
     - On the first access denial from either Git route for a grant token and content hash, `useFileBlame` tells `FileViewer` to immediately hide source, its actions, and attribution, then requests one authoritative reinspection. The viewer uses its existing browser reopen, transcript grant recovery, or standalone inspection path.
     - A successful reinspection restores readable source but does not itself restart the denied query for an unchanged snapshot. Status and attribution have separate denial blocks; another denial on the same route (for example, on a later Git monitor read) does not trigger reinspection again. A changed token or hash starts a new snapshot; explicit activation clears the blocks, and explicit Retry clears the attribution block.
     - On `file_not_found` or `unsupported_file`, call file inspection `refetch()` (retaining stale content + disabling blame as `File is out of date` for missing files, or updating preview kind for unsupported files).
     - On `/blame` semantic unavailable codes (`not_in_repository`, `untracked`, `no_commits`, `git_unavailable`), update/refetch `statusQuery` so the header button transitions cleanly to its disabled state.
     - On direct revocation, `useWebStream` cancels then removes token-keyed inspection, status, and attribution entries using the shared helper, after the surface reconciles navigation and any cached replacement grants. Workbench and standalone workspace-removal handlers also use that helper.
   - **Snapshot & line-count guard (`FND.05`):** Before rendering blame in `CodeViewer`, require `blame.content_hash === inspected.content_hash && blame.line_count === countSourceLines(inspected.text ?? '')`. On `content_hash` mismatch, trigger file inspection `refetch()` (capped at 2 consecutive reconciliations per hash before showing the inline retry alert); on `incompatible_content` error, display the inline error alert with complete diagnostic text without entering a stale-file refetch loop.
   - **Gutter, popover, and delayed spinner:**
     - Delayed spinner (`150ms`) renders inside the `26×26px` `Git blame` button slot while blame is initially loading without shifting adjacent controls.
     - `CodeViewer` renders `.sf-blame-cell` left of sticky `<th scope="row">`, keeping `<th scope="row">` sticky at `left: 0; z-index: 1` while `.sf-blame-cell` scrolls horizontally away on wide lines. `slicePageBlame` handles `MAX_VISIBLE_LINES` pagination and repeats block headers on the first visible line of a page. Narrow viewports (`@container (max-width: 640px)`) collapse `.sf-blame-cell` to `108px` author-only.
     - `BlamePopover` shows commit details (or uncommitted notice), copies full OID via `useCopyText()`, and intercepts `Escape` to close itself and focus the triggering blame cell without closing center focus or the File Viewer.
   - **Configuration:** No new configuration flags or settings are introduced.

## Performance and Resource Considerations
- **Document delivery latency:** Zero added Git work on `GET /api/v1/web/files/{token}` and `POST /api/v1/web/files/open` (only in-memory SHA-256 on already-read bounded text bytes).
- **Async availability probe:** Runs only for visible non-empty source views; spawns zero Git subprocesses outside Git repositories (marker walk via `gitworktree.InspectCheckout`) and returns compact JSON (`status` + optional `head_oid`).
- **Busy-checkout efficiency:** Checkout `git` ticks coalesce via `useMonitorRead` to the lightweight `/blame/status` check; unchanged `head_oid` skips `git blame` completely, preventing wasted blame runs, aborts, and 2 MiB file transfers during active agent editing.
- **Memory and wire size:** Streaming `bufio.Reader` parsing verifies source echo lines directly against the bounded in-memory `content` slice without buffering raw porcelain stdout; per-header (`64 KiB`) and commit-metadata (`16 MiB`) caps bound memory while allowing valid high-line-count `< 2 MiB` files to succeed. Run-length-encoded `blocks[]` + deduplicated `commits[]` keeps JSON responses compact.
- **Execution bounds:** Probe commands use existing local/read timeouts (`3s`/`5s`); `git blame` uses `blameTimeout = 15s` with process-group termination and pipe closure on cancellation.

## Release Process and Data Migration
Releasing this change requires no special deployment order, prerequisites, or data migrations: Subfleet ships its Go daemon and embedded Web Workbench frontend together in a single binary (`internal/controller/web/dist`), adds only an optional `content_hash` field to `WebFileResponse`, introduces two new read-only HTTP routes, and makes no durable storage or schema changes.

## Security Considerations
- Both `/blame/status` and `/blame` reuse `webfile.Service.open` (grant lookup, linked-checkout validation, and `hostfile.Open` deny policy + symlink hop checks), ensuring no ungranted or protected host file can be probed or blamed and `grant_invalid` responses never leak host paths or origins.
- `git` is invoked directly via `exec.CommandContext` without a shell, with sanitized environment (`GIT_*` stripped, `GIT_TERMINAL_PROMPT=0`, `GIT_OPTIONAL_LOCKS=0`), `--literal-pathspecs`, `--no-textconv`, and `--` path delimiters, plus `gitworktree` policy-aware discovery and `s.pathError` validation on both the current file path and any published `previous_path`.
- No new trust boundaries, authentication changes, or secret handling are introduced.

## Overengineering and Overspecification Considerations
- **Complexity:**
  - *Separate `/blame/status` endpoint returning `{ status, head_oid }`* (justified over synchronous probe in `InspectFile` and over re-running `/blame` on every Git tick): keeps primary document delivery free of added Git latency, avoids re-transferring 2 MiB files when rechecking availability, and prevents unrelated working-tree edits in a busy checkout from aborting or re-running slow `git blame` calls.
  - *Streaming `bufio.Reader` parser with inline echo verification, `strconv.Unquote`, and process-group cancellation* (justified over buffered stdout / `bufio.Scanner`): prevents 64 KiB line failures on minified files, supports high-line-count `< 2 MiB` files without an arbitrary raw-stream cutoff, guarantees bare `\r` or active `clean` filters cannot silently misattribute visible rows, and ensures stalled Git helpers terminate cleanly.
  - *Reusing `gitworktree` + `useMonitorRead` on the Git-capable Files checkout instead of adding grant-scoped watchers or bridging tokens into `liveworkspace`'s checkout `git_scheduler`* (deliberate simplification): avoids duplicating `.git` discovery and avoids complex grant-to-scheduler plumbing while delivering live refresh for files inside the Files checkout and clean re-toggle refresh for standalone tabs and external repos.
- **Accepted limitations:**
  - `HEAD`/index may change between probe and blame execution; read-only snapshot revalidation is proportionate without locking the repository.
  - The Files checkout's `kind: 'git'` watch does not follow a nested submodule's own refs, standalone tabs, or symlink targets/external repositories outside lexical `registeredBase` containment; toggling blame off/on or reopening refreshes those cases.
  - Files transformed by a repository `clean` filter or containing lone `\r` line separators are rejected with `incompatible_content` rather than implementing a custom line-diff mapper.
  - Full Git stderr is preserved without truncation and local repository-configured Git filters/promisor fetches run under the daemon user's ordinary local Git CLI environment bounded by the `15s` timeout.
- **Overall assessment:** Every added component directly resolves a verified operational requirement or architectural defect while reusing existing Clean Architecture boundaries and monitoring primitives.
- **Implementation discretion:** Exact CSS variable mixes, popover widget primitives (AntD `Popover` vs controlled positioned overlay), internal helper layout within `internal/infra/gitops` and `web/src/components/fileviewer/`, and specific test repository fixture histories remain at implementer discretion provided all requirements, guidelines, and accessibility behaviors hold.

## Open Questions
None.

## References
- [problem.md](problem.md) — problem statement and boundary
- [terms.md](terms.md) — terminology
- [prd.md](prd.md) — requirements and critical scenarios
- [`api/operator/main.tsp`](../../../../api/operator/main.tsp) — Operator HTTP TypeSpec contract
- [`internal/usecase/webfile/service.go`](../../../../internal/usecase/webfile/service.go) — file grant authorization and inspection
- [`internal/infra/gitworktree/checkout.go`](../../../../internal/infra/gitworktree/checkout.go) — policy-aware checkout discovery and top-level verification
- [`internal/infra/gitworktree/exec.go`](../../../../internal/infra/gitworktree/exec.go) — process-group cancellation helper
- [`internal/infra/gitops/service.go`](../../../../internal/infra/gitops/service.go) — Git CLI adapter conventions
- [`internal/infra/gitops/history.go`](../../../../internal/infra/gitops/history.go) — `ResolveCommitOID` + `unbornHEAD` pattern
- [`web/src/components/fileviewer/FileViewer.tsx`](../../../../web/src/components/fileviewer/FileViewer.tsx) — File Viewer state, recovery, and live monitoring
- [`web/src/components/fileviewer/CodeViewer.tsx`](../../../../web/src/components/fileviewer/CodeViewer.tsx) — paginated source table and line selection
- [`web/src/utils/fileReferences.ts`](../../../../web/src/utils/fileReferences.ts) — lexical path containment under checkout base
