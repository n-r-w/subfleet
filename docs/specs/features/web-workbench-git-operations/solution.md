# Technical Solution: RM46 Git Operations in Web Workbench

## Problem Statement

See [problem.md](problem.md), [prd.md](prd.md), [scenarios.md](scenarios.md), [architecture.md](architecture.md), and [RM50 Technical Solution](../shared-settings/solution.md).

## Proposed Solution

Implement selected-checkout Git inspection and safe write operations, hosted GitHub/GitLab review integration, isolated one-shot CLI-backed AI commit and review drafting with RM50 writing preferences, and the lazy-loaded redesigned Web Workbench `Changes` UI.

### Folder structure

```txt
- internal/domain/gitops/ (new)
  - state.go       # CheckoutState, CommittedChanges, CommitSummary, CommitDetail, DiffLayer
  - actions.go     # CommitResult, PushResult, PushErrorKind, ReviewStatus, HostedReview, DraftResult
  - settings.go    # git.commit & git.review NamespaceSpecs, built-in default instructions, typed decoders
  - errors.go      # Domain error sentinels and structured CommandError
- internal/infra/gitops/ (new)
  - service.go     # Service constructor (injecting hostfile.Service and gitworktree.Service), safe git runner, literal path validation
  - inspect.go     # InspectState (reusing gitworktree refs/defaults + index_hash + conflicts)
  - status.go      # Porcelain status, index fingerprint, and protected path exclusions
  - history.go     # CommittedChanges, RecentCommits, CommitDetail
  - patch.go       # CommittedPatch, CommitFilePatch
  - write.go       # Stage, Unstage, DiscardTracked, DeleteUntracked, Commit, CheckoutBranch
  - remote.go      # Push, Fetch, PullFFOnly
  - draft_diff.go  # Bounded full-prompt staged diff and target...source log + diff extraction with hostfile pre-exclusion
  - *_integration_test.go
- internal/infra/hostreview/ (new)
  - service.go     # Service constructor, remote URL parser (GitHub/GitLab/unsupported + host/repo identity)
  - github.go      # gh availability/auth classification, repo-verified open PR lookup, PR creation
  - gitlab.go      # glab availability/auth classification, repo-verified open MR lookup, MR creation
  - *_test.go / *_integration_test.go
- internal/infra/driver/{pi,codex}/ (existing)
  - textgen.go     # GenerateText implementing usecase/gitops.TextGenerator via native isolated one-shot CLI flags
- internal/usecase/gitops/ (new)
  - interfaces.go  # CheckoutAuthorizer, GitExecutor, HostedReviewer, TextGenerator, SettingsReader, CatalogReader, LiveNotifier
  - service.go     # Per-root mutex, authorization, single-source writing-backend eligibility, SSE notification
  - mutations.go   # Stage, Unstage, Discard, DeleteUntracked, Commit (+Commit&Push), Push, Fetch, Pull, Checkout
  - review.go      # ReviewStatus, CreateReview
  - draft.go       # WritingBackends, ValidateWritingSettings, DraftCommit, DraftReview
  - *_test.go
- internal/usecase/workbench/ (existing)
  - interfaces.go  # Add GitInspector & WorkspaceCheckouts ports
  - review.go      # Live checkout/worktree association, additive git_state/committed/recent_commits, historical diff layers, CheckoutAuthorizer
- internal/usecase/workspace/ (existing)
  - worktrees.go   # Read-only ResolveCheckoutBinding helper for Reviewer
- internal/controller/web/ (existing)
  - interfaces.go  # Add GitOpsUsecase; extend ReviewUsecase signatures for base/commit/layer params
  - review.go / review_types.go # Map additive WebChanges & WebDiff fields
  - gitops.go      # HTTP handlers for /tasks/{id}/git/* and /git/writing-backends
  - gitops_errors.go # Structured Git error mapping
- internal/app/ (existing)
  - service.go     # Wire settings, gitops, hostreview, TextGenerator map, and RM50 namespace registrations
- api/operator/main.tsp (existing)
  - Extend WebChanges/WebDiff and add Git mutation, hosted review, drafting, and writing-backend endpoints
- web/src/api/ (existing + new)
  - git.ts         # Typed API functions for Git mutations, hosted review, AI drafting, and writing backends
  - settings.ts    # Typed API functions for RM50 shared settings
- web/src/state/useReview.ts (existing)
  - Carry diffLayer, diffBase, diffCommit in URL state and history navigation
- web/src/components/changes/ (existing + new)
  - Changes.tsx           # Thin DiffView + shared useCheckout hook (extended with base/commit params)
  - ChangesPanel.tsx      # Lazy-loaded Changes inspector shell
  - gitDecision.ts        # Pure state-driven primary action & alternative menu decision engine
  - ChangesToolbar.tsx    # Branch picker popover, tracking line, primary/split button, review shortcut, banners
  - CommitComposer.tsx    # Staged message editor, inline AI generate/stop button, stale-index banner
  - ChangesTree.tsx       # Compressed directory tree, Staged/Changes/Committed/Recent-commit groups, Changes-only in-place hover quick actions, overflow + right-click menus, confirmation dialogs
  - changes.css           # Deferred CSS imported only by lazy ChangesPanel
  - GitReviewDrawer.tsx   # Lazy-loaded hosted review form
  - git-review.css        # Deferred CSS imported only by lazy GitReviewDrawer
- web/src/components/settings/ (new, lazy-loaded)
  - SettingsModal.tsx          # Tabbed global Workbench Settings modal (General, Memory & Search, Git writing)
  - GitWritingForm.tsx         # Shared global/project writing form (Backend / Model / Thinking chips / Instructions / View full prompt)
  - ProjectGitSettingsTab.tsx  # Per-project overrides & resets inside ProjectSettingsModal
  - git-settings.css           # Deferred CSS imported only by lazy Git settings components
  - settings-modal.css         # Deferred CSS imported only by lazy SettingsModal
```

### Data Models

1. **RM50 Writing Preferences Namespaces (`internal/domain/gitops/settings.go`)**:
   - `NamespaceCommit = settings.Namespace("git.commit")`
   - `NamespaceReview = settings.Namespace("git.review")`
   - Shared field schema on both namespaces (all `KindString`, `AllowProjectOverride: true`, `AllowEmpty: true`):
     - `backend` (default `""`, max length 128): empty means auto-select; non-empty must name a configured backend whose driver supports `TextGenerator` (`pi`, `codex`).
     - `model` (default `""`, max length 256): optional model override.
     - `thinking` (default `""`, max length 64): optional thinking/effort level.
     - `instructions` (max length 16384): built-in Conventional Commits commit instructions and concise review instructions; explicit `""` disables extra style instructions while keeping the core output-format contract.
   - Validation uses `usecase/gitops.ValidateWritingSettings` (wired once in `internal/app` using the exact same `CatalogReader` + prioritized `[]TextGeneratorRegistration` list that serves `GET /git/writing-backends` and `Draft*`).

2. **Checkout Git State (`internal/domain/gitops/state.go`)**:
   - `CheckoutState`: `HeadOID`, `Branch mo.Option[string]`, `Detached`, `Unborn`, `IndexHash`, `Upstream mo.Option[string]`, `UpstreamRemote mo.Option[string]`, `UpstreamBranch mo.Option[string]`, `UpstreamOID mo.Option[string]`, `UpstreamGone`, `UpstreamUnknown`, `Remote mo.Option[string]`, `Remotes []string`, `Ahead`, `Behind`, `HasConflicts`, `ConflictFiles []string`, `BaseRef mo.Option[string]`, `DefaultBaseRef mo.Option[string]`, `CompareRefs []string`, `LocalBranches []string`, `HistoryError mo.Option[string]`.
   - `CommittedFile`: `Path`, `OldPath mo.Option[string]`, `Status` (`A|M|D|R|C|T`), `Added mo.Option[int]`, `Removed mo.Option[int]`, `Preview` (`review.Preview`), `Diagnostic mo.Option[string]`.
   - `CommittedChanges`: `BaseRef`, `CommitCount`, `Files []CommittedFile`.
   - `CommitSummary`: `OID`, `ShortOID`, `Subject`, `Author`, `CommittedAtMs int64`.
   - `CommitDetail`: `CommitSummary` + `Files []CommittedFile`.

### Programming Interfaces

1. **`internal/usecase/gitops/interfaces.go`**:
   - `CheckoutAuthorizer`: `AuthorizeCheckout(ctx context.Context, taskID string, sessionID mo.Option[string], expectedRoot string) (AuthorizedCheckout, error)` where `AuthorizedCheckout` contains `Root`, `ProjectKey mo.Option[string]`, `WorktreeBaseRef mo.Option[string]`.
   - `GitExecutor` (narrowed to methods `usecase/gitops` invokes): `InspectState`, `RemoteURL`, `ResolveRefOID`, `CommitCountBetween`, `Stage`, `Unstage`, `DiscardTracked`, `DeleteUntracked`, `Commit`, `Push`, `Fetch`, `PullFFOnly`, `CheckoutBranch`, `StagedDiffForDraft`, `ReviewDiffForDraft`.
     - `CommitCountBetween` accepts only full, resolved commit OIDs (base and head). `ReviewDiffForDraft` resolves its branch pair and rejects zero commits using those same OIDs before extracting input.
     - `StagedDiffForDraft` takes the expected index hash, rejects stale or empty snapshots before extraction, and returns the verified hash after checking that the index did not change during extraction.
   - `HostedReviewer`: `InspectReview(ctx, req ReviewInspectRequest) (gitops.ReviewStatus, error)`, `CreateReview(ctx, req ReviewCreateRequest) (gitops.CreateReviewResult, error)`.
   - `TextGenerator`:
     - `GenerateText(ctx context.Context, req GenerateTextRequest) (string, error)`
   - `SettingsReader`: `Resolve(ctx context.Context, ns settings.Namespace, projectKey mo.Option[string]) (settings.ResolvedNamespace, error)`.
   - `CatalogReader`: `Backends(ctx context.Context) []CatalogBackend` (configured backends + live availability).
   - `LiveNotifier`: `NotifyWorkspaceChanged()`.

2. **`internal/usecase/workbench/interfaces.go`**:
   - `GitInspector` (implemented by `infra/gitops`): `InspectState`, `CommittedChanges`, `RecentCommits`, `CommitDetail`, `CommittedPatch`, `CommitFilePatch`.
   - `WorkspaceCheckouts` (implemented by `usecase/workspace`): `ResolveCheckoutBinding(ctx context.Context, checkout workspace.CheckoutInfo) (projectKey mo.Option[string], worktreeBaseRef mo.Option[string], err error)` (reuses Reviewer's observed `CheckoutInfo`, derives `projectid.Key`, and calls `domain/workspace.CheckoutIndex.Associate` on the live root without re-inspecting disk).

3. **Driver-local isolated one-shot `TextGenerator` (`internal/infra/driver/{pi,codex}/textgen.go` + `internal/infra/driver/proc/process.go`)**:
   - **`proc.RunWithStdinStdout`**: Small extension beside `proc.RunWithStdout` sharing the exact detached process-group teardown on `ctx.Done()` while piping bounded prompt text to stdin.
   - **`pi`**: Resolves executable via `proc.LookPath` with backend env, runs in an ephemeral empty temp directory (`os.MkdirTemp`, cleaned on `defer`):
     `pi --print --no-session --no-tools --no-mcp --no-extensions --no-skills --no-prompt-templates --no-context-files --no-approve --system-prompt <system> [--model <model>] [--thinking <thinking>]`
     passing `req.Prompt` on stdin, returning trimmed stdout (or stderr on non-zero exit).
   - **`codex`**: Resolves executable via `proc.LookPath` with backend `CODEX_HOME` env, creates an ephemeral empty temp working directory and output file (both cleaned on `defer`), runs:
     `codex exec --ephemeral --sandbox read-only --ignore-user-config --ignore-rules --no-subagents --skip-git-repo-check --color never -c project_doc_max_bytes=0 -C <emptyTmpDir> [-m <model>] [-c model_reasoning_effort=<thinking>] -o <tmpFile> -`
     passing system instructions + prompt on stdin (neutral working directory + `project_doc_max_bytes=0` guarantees zero checkout `AGENTS.md` or file reads), reading `<tmpFile>` (falling back to stdout if empty).
   - **`acp` and `tmux`**: Do not implement `TextGenerator`; omitted from the injected `map[driver.Kind]gitops.TextGenerator`.

### Contracts

In `api/operator/main.tsp` (all routes tagged `@tag("web")`, with concrete request and response models):
- **Extended read endpoints**:
  - `GET /api/v1/web/tasks/{id}/changes?session_id=&base=&commit=` → `WebChanges` (existing fields preserved; additive `project_key?`, `git_state?`, `committed?`, `recent_commits?`, `selected_commit?`).
  - `GET /api/v1/web/tasks/{id}/diff?root=&path=&session_id=&layer=&base=&commit=` → `WebDiff` (`layer` enum `"local" | "staged" | "unstaged" | "committed" | "commit"`, default `"local"`; existing required `file`, `index`, `worktree` always populated with non-null `file.index` and `file.worktree` empty-status layer objects and `""` patch strings for historical views, plus additive `committed?: string` and `committed_layer?: WebChangeLayer`).
- **Mutation endpoints** (structured `WebGitError` `{ error: string; code: WebGitErrorCode }` on 400/403/404/409/422/502/503 preserving original stderr):
  - `POST /api/v1/web/tasks/{id}/git/stage` (`{ session_id?, root, paths?: string[], all?: boolean }`) → `WebGitActionResult`
  - `POST /api/v1/web/tasks/{id}/git/unstage` (`{ session_id?, root, paths?: string[], all?: boolean }`) → `WebGitActionResult`
  - `POST /api/v1/web/tasks/{id}/git/discard` (`{ session_id?, root, paths?: string[], all?: boolean }`) → `WebGitActionResult` (tracked unstaged edits/deletions only; never deletes untracked files)
  - `POST /api/v1/web/tasks/{id}/git/delete-untracked` (`{ session_id?, root, paths: string[] }`) → `WebGitDeleteUntrackedResult { deleted_paths: string[] }` (exact confirmed untracked leaf paths only)
  - `POST /api/v1/web/tasks/{id}/git/commit` (`{ session_id?, root, message, expected_branch?: string, expected_index_hash: string, push?: boolean, remote?: string, destination_branch?: string, set_upstream?: boolean }`) → `WebGitCommitResult`
  - `POST /api/v1/web/tasks/{id}/git/push` (`{ session_id?, root, remote: string, destination_branch: string, set_upstream?: boolean, force_with_lease?: boolean, expected_upstream_oid?: string }`) → `WebGitPushResult`
  - `POST /api/v1/web/tasks/{id}/git/fetch` (`{ session_id?, root, remote?: string }`) → `WebGitFetchResult`
  - `POST /api/v1/web/tasks/{id}/git/pull` (`{ session_id?, root }`) → `WebGitPullResult`
  - `POST /api/v1/web/tasks/{id}/git/checkout` (`{ session_id?, root, branch: string, create?: boolean }`) → `WebGitCheckoutResult`
- **Hosted review endpoints**:
  - `GET /api/v1/web/tasks/{id}/git/review?session_id=&root=&remote=&source=&target=` → `WebGitReviewStatus` (includes `provider`, `host?`, `repo?`, `remote?`, `cli_name?`, `cli_status`, `cli_reason?`, `source_branch`, `target_branch`, `source_tip_oid?`, `target_tip_oid?`, `source_published`, `source_ahead`, `source_behind`, `same_branch`, `commit_count`, `lookup_status`, `lookup_error?`, `existing?`, `source_branches`, `target_branches`)
  - `POST /api/v1/web/tasks/{id}/git/review` (`{ session_id?, root, remote?, source_branch, target_branch, title, description, draft }`) → `WebGitCreateReviewResult`
- **Drafting & writing backends endpoints**:
  - `GET /api/v1/web/git/writing-backends` → `WebWritingBackendsResponse`
  - `POST /api/v1/web/tasks/{id}/git/draft-commit` (`{ session_id?, root, expected_index_hash: string }`) → `WebGitDraftCommitResult`
  - `POST /api/v1/web/tasks/{id}/git/draft-review` (`{ session_id?, root, remote?, source_branch, target_branch }`) → `WebGitDraftReviewResult`

### Behavior and Configuration

1. **Exact Git CLI Operations (`internal/infra/gitops`)**:
   - The Git operations runner uses `git -C <root> --no-pager -c core.fsmonitor=false ...` with sanitized `GIT_*` env, `LC_ALL=C`, `GIT_TERMINAL_PROMPT=0` (`GIT_OPTIONAL_LOCKS=0` on reads only). It adds `--literal-pathspecs` only for plain literal path arguments, leaving explicit pathspec magic enabled for exclusions.
   - **Shared ref & fetch reuse**: Adds a focused read-only observation helper `ObserveRefs` inside `infra/gitworktree` (returning `domain/workspace` ref/remote/default facts reused by both `gitworktree.ListRefs` and `infra/gitops.InspectState`), plus reuses `FetchRemote` and `CheckRefFormat` (forbidding `@{-1}` and non-literal ref specs).
   - **`index_hash` (single canonical staged projection)**: Computed by one helper shared across `Changes`, `DraftCommit`, and `Commit`: hashes `hostfile`-filtered staged index entries (mode, OID, stage, path from `git ls-files --stage -z` combined with staged status flags `X != '.'` excluding working-tree-only `Y` columns) so later unstaged edits (`M.` → `MM`) never falsely invalidate a staged draft while `git add -N` and staging changes always update the hash.
   - **Protected-path enforcement on reads, diffs & drafting**:
     - Explicit path arguments are validated relative, clean, non-escaping, non-`.git`, and checked against `hostfile.Service`.
     - Read-only `CommittedChanges`, `CommitDetail`, `CommittedPatch`, `CommitFilePatch`, `StagedDiffForDraft`, and `ReviewDiffForDraft` exclude `hostfile`-denied paths (checking both old and new paths of renames, using `--no-ext-diff --no-textconv`) before computing stats or extracting diffs.
   - **DiscardTracked & DeleteUntracked**:
     - `DiscardTracked`: enumerates tracked unstaged modified vs deleted paths within requested paths (or all): runs `git --literal-pathspecs checkout -- <modifiedPaths...>` for modified files and non-forcing `git --literal-pathspecs checkout-index -- <deletedPaths...>` for deleted tracked files (which refuses to overwrite if an untracked directory now occupies that path, preserving untracked children without a custom tree walker!).
     - `DeleteUntracked`: accepts ONLY exact confirmed leaf paths, verifies via `git status --porcelain=v2 -z --untracked-files=all -- <paths...>` that every path is strictly an untracked `?` non-protected file inside the checkout root, and removes each verified file via `os.Root.Remove`.
   - **Commit & Push**:
     - `Commit`: under checkout mutex, verifies live branch == `expected_branch` (when non-empty), live `index_hash == expected_index_hash`, index has staged changes, and zero unresolved conflicts exist; runs `git commit --file -`; returns `commit_oid` + `short_oid`.
     - `Commit & Push`: runs Commit first; if push succeeds returns `push_succeeded: true`; if push fails returns `200` with `committed: true, push_succeeded: false, push_error, push_error_kind`.
     - `Push`: verifies configured `remote` and `destination_branch`; publishes with `git push --set-upstream -- <remote> HEAD:refs/heads/<destBranch>`, ordinary pushes with `git push -- <remote> HEAD:refs/heads/<destBranch>`, and lease-pushes with `git push --force-with-lease=refs/heads/<destBranch>:<expected_upstream_oid> -- <remote> HEAD:refs/heads/<destBranch>` (never falling back to bare `git push` or `--force`).
   - **Autostash & ignored-file protection**:
     - `PullFFOnly`: `git pull --ff-only --no-autostash`.
     - `Fetch`: delegates remote refresh to `gitworktree` and wraps failures as `CommandError`, retaining the original cause and the stderr already captured in its text.
     - `CheckoutBranch`: validates branch via `gitworktree.CheckRefFormat`; create runs `git switch --no-overwrite-ignore -c <branch>` (or `git checkout -b <branch>` on unborn); switch runs `git switch --no-overwrite-ignore <branch>`.

2. **Hosted Review Adapter (`internal/infra/hostreview`)**:
   - Parses remote URL (`https://`, `http://`, `ssh://`, SCP `git@host:path`) into `{Host, RepoPath, Provider}`.
   - `gh pr list --repo <host>/<repoPath> --state open --head <source> --base <target> --json number,title,url,isDraft,headRefName,baseRefName,headRepository,headRepositoryOwner --limit 10` — filters strictly to entries whose head repository matches `<repoPath>` so fork branches never false-match.
   - `gh pr create --repo <host>/<repoPath> --head <source> --base <target> --title <title> --body-file - [--draft]`.
   - `glab mr list --repo <remoteURL> --source-branch <source> --target-branch <target> --output json --per-page 10` — filters to entries where `source_project_id == target_project_id` so fork MRs never false-match.
   - `glab mr create --repo <remoteURL> --head <remoteURL> --source-branch <source> --target-branch <target> --title <title> --description-file - --no-editor --yes [--draft]`.
   - Runs with `GH_PROMPT_DISABLED=1`, `NO_PROMPT=1`, `GIT_TERMINAL_PROMPT=0`, 30s timeout. Classifies missing binary (`cli_status: "missing"`, naming Subfleet host), auth failure (`cli_status: "unauthenticated"`), unsupported host (`cli_status: "unsupported_host"`), and lookup/create errors cleanly.

3. **AI Drafting (`internal/usecase/gitops/draft.go`)**:
   - **Total prompt budget & timeout**: Cap the entire assembled user prompt (`<= 100 KiB` combined across branch context, guaranteed commit-log/stat summaries up to `8 KiB` each, and fairly water-filled per-file unified diff sections clipped on line boundaries with `...(diff truncated, N bytes omitted)`), setting `truncated: true` when trimmed; bound one-shot execution with a `60s` timeout and clean leading `<think>...</think>` reasoning blocks (plus trailing commit-subject periods).
   - **Commit draft**: Strictly staged index only (`Branch: ...`, `git diff --cached --stat`, and fairly budgeted `git diff --cached`, excluding protected paths). Verifies `expected_index_hash` matches live index before generating and returns `index_hash`.
   - **Review draft**: Strictly selected `target...source` (`Source branch: ...` / `Target branch: ...`, `git log --max-count=50 <target>..<source>`, `git diff --stat <target>...<source>`, and fairly budgeted `git diff <target>...<source>`, excluding protected paths — always using selected `source`, never `HEAD` when `source != branch`).
   - **Backend selection**: Uses resolved RM50 `backend` if set (failing cleanly if missing or unsupported); if empty (`Auto`), picks the first available backend in deterministic driver priority order (`pi` before `codex`, then alphabetical by backend name), independent of the current chat's backend.

4. **Web Workbench UI (`web/src/components/changes/` & `web/src/components/settings/`)**:
   - **Lazy boundaries**:
     - `MonitorShell.tsx` lazy-loads `ChangesPanel` (`React.lazy(() => import('../changes/ChangesPanel'))`) wrapped in `ChunkErrorBoundary` + `Suspense`. `changes.css` is imported ONLY by `ChangesPanel.tsx`.
     - `FileViewerDrawer.tsx` / `MonitorShell.tsx` lazy-loads `GitReviewDrawer` (`git-review.css` imported ONLY there) wrapped in `ChunkErrorBoundary`.
     - `TopBar.tsx` lazy-loads `SettingsModal` (`General`, `Memory & Search`, `Git writing`) and `ProjectSettingsModal.tsx` lazy-loads `ProjectGitSettingsTab` (`git-settings.css` and `settings-modal.css` imported ONLY there), both wrapped in `ChunkErrorBoundary`.
     - Register all new lazy modules and deferred CSS selectors (`.sf-changes-toolbar`, `.sf-git-review-drawer`, `.sf-git-settings`, `.sf-settings-dialog`) in `web/build/startupPolicy.ts`.
   - **Historical diff URL & drawer routing**:
     - Extend `useReview.ts` with `diffLayer`, `diffBase`, `diffCommit` query params (`layer`, `base`, `commit` when non-local).
     - `DiffView` includes `(layer, base, commit)` in its query key, renders `Staged`, `Unstaged`, `Committed (<base>)`, or `<shortOID> <subject>` headers, and pages Previous/Next across the active scope's visible file list (including historical-only files when local working tree is clean).
   - **Changes file-row hover exception**:
     - `.sf-changes-file-row` and `.sf-git-directory` follow the shared Workbench hover-reveal standard: `.sf-layer` diff stats remain visible while `.sf-changes-row-actions` reserves `0px` at rest on `@media (hover: hover)` and expands trailing space on `:hover`, `:has(:focus-visible)`, and `:has([data-open="true"])` (always visible on `@media (hover: none)`).
   - **Confirmed leaf lists for Delete Untracked**:
     - Bulk Delete Untracked confirmation modal freezes the exact list of untracked leaf paths shown to the user and submits those exact `paths: string[]` on confirm.
   - **Review caching & target isolation**:
     - Status lookups are keyed by request-known identity `(task, session, root, remote, branch, source, target, head_oid, upstream_oid, base_ref)`. A remote URL changed under the same alias is learned on refresh.
     - Draft and submission state use `(root, remote, host, repo, provider, source, target)`, taking hosted identity and branch names from the resolved status. The remote alias also distinguishes remotes whose host or repository is unknown. Changing source or target cancels in-flight drafting via `AbortController`, switches drafts, and re-queries status.

## Performance and Resource Considerations

- Lazy-loading `ChangesPanel`, `GitReviewDrawer`, and Git settings panels keeps initial entry Brotli well below 140 KiB.
- Local `GET /changes` performs no network calls; `GET /git/review` runs lazily when the panel is open on a repo with remotes or when the review drawer opens.

## Rollout and Data Migration

Depends on `RM50` migration `029_shared_settings.sql`. No additional migration is required for `RM46`.

## Security Considerations

- All Git, hosting CLI, and text-generation commands execute without a shell (`exec.CommandContext`), use `--` separators where supported, enforce checkout-root confinement and `hostfile.Service` protection on reads/diffs/drafts, isolate AI drafting via native read-only/no-tools/no-MCP flags, and preserve Antigravity authentication boundaries (`AGENTS.md`).

## Overengineering and Overspecification Considerations

- **Complexity:** Every remaining safeguard (`--literal-pathspecs`, exact untracked leaf confirmation, `--no-autostash`, `--no-overwrite-ignore`, `index_hash` + `expected_branch` on Commit, `--force-with-lease=<dest>:<oid>`, native one-shot `pi`/`codex` flags, and lazy `ChangesPanel`) is small, low-risk, and addresses a verified real-operation issue or hard build budget.
- **Accepted limits / rejected assessment additions:**
  - Rejected writing three custom low-level JSON-RPC clients below execution actors and an ACP `TextGenProfile` hierarchy (`FND.01`): replaced with native `pi --print` and `codex exec` one-shot flags; `acp`/`tmux` are simply excluded from AI drafting.
  - Rejected cross-usecase `CheckoutGate` coupling `usecase/workspace.RemoveWorktree` with `usecase/gitops` (`FND.14`): kept a simple per-root mutex inside `usecase/gitops`; concurrently removing a worktree while pushing in the same single-owner tool is an accepted rare limit.
  - Rejected whole-tree protected-path pre-blocking on `Commit`/`Checkout`/`Pull` (`FND.07`): kept `hostfile` pre-exclusion on reads, diffs, and AI draft inputs where content leaves disk to browser or LLM.
  - Rejected mandatory `expected_head_oid` + `expected_unborn` on every commit/push/pull (`FND.06`): kept `expected_branch` + `expected_index_hash` on Commit and explicit `remote`/`destination_branch` + `expected_upstream_oid` on Publish/Lease-Push.
  - Rejected bespoke directory-obstruction checks on tracked restore and custom empty-parent directory pruning on `DeleteUntracked` (`FND.05`): kept `--literal-pathspecs` and exact confirmed leaf deletion.
- **Overall assessment:** Lean, maintainable, and proportionate for a single-owner personal tool.
- **Implementation discretion:** Internal helper decomposition, exact Ant Design / SVG icon selection within project guidelines, and test fixture layout are left to the implementer.

## Open Questions

None.

## References

- [problem.md](problem.md)
- [prd.md](prd.md)
- [scenarios.md](scenarios.md)
- [architecture.md](architecture.md)
- [mockup.html](mockup.html)
- [RM50 Technical Solution](../shared-settings/solution.md)
