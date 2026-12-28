# Test scenarios for RM46 Git Operations in Web Workbench

## SCN.01: Partially staged file, index-only drafting, and stale-index guard

Staging a fix and then making an additional unstaged edit to the same file preserves both layers cleanly, drafts only from the index, commits only the staged snapshot, and guards against external index changes.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE a checkout has file `app.go` staged with a fix and subsequently edited unstaged with a debug line

**Triggers:**
- WHEN the operator inspects `All changes`, opens each layer diff, generates a commit message, and either commits immediately or sees the index modified externally before committing

**Shall:**
- THE system SHALL display `app.go` in both `Staged` and `Changes` with distinct per-layer line counts and diffs
- THE drafting endpoint SHALL send only the staged index diff to the writing backend, excluding the unstaged debug line
- THE commit endpoint SHALL commit only the staged snapshot and leave the unstaged debug line intact in `Changes`
- WHEN the index changes (`index_hash` differs) before committing, THE daemon SHALL reject the stale commit request with HTTP `409` while the UI preserves the draft and prompts review/regeneration before retrying

### How to test
- Stage version 1 of a file, write version 2 unstaged, call `GET /changes`, `GET /diff?layer=staged`, `GET /diff?layer=unstaged`, `POST /git/draft-commit`, and `POST /git/commit` with both a stale and fresh `expected_index_hash`.

### Examples
- Stale `expected_index_hash` → HTTP `409` (`code: "stale_index"`), draft retained.
- Fresh `expected_index_hash` → commit contains version 1; `git diff` still shows version 2 unstaged.

## SCN.02: Mixed state command independence (Commit vs Push vs Commit & Push)

When staged edits and existing outgoing commits coexist, each command performs strictly its own scope.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE a checkout has 2 staged files, 2 outgoing commits (`ahead = 2, behind = 0`), and a ready commit message

**Triggers:**
- WHEN the operator invokes `Commit`, `Push`, or `Commit & Push`

**Shall:**
- `Commit` SHALL create 1 local commit consuming the index without pushing (leaving `ahead = 3`)
- `Push` SHALL push only the 2 existing commits while preserving the staged files and commit message untouched
- `Commit & Push` SHALL create 1 local commit and then push all 3 outgoing commits

### How to test
- Verify each branch independently in integration and E2E tests against a local bare remote repository.

### Examples
- Push in mixed state: remote advances by 2 commits; local `git diff --cached` still lists both staged files.

## SCN.03: New worktree publish, original base comparison, and duplicate-free hosted review

A Subfleet-created worktree publishes its branch, retains comparison against its original base rather than its newly created upstream, and discovers an existing open PR/MR instead of duplicating it.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE a Subfleet-created worktree branched from `origin/main` has committed changes and no upstream

**Triggers:**
- WHEN the operator confirms `Publish Branch`, inspects `Committed`, creates a draft MR/PR, and reopens the review status for the same pair

**Shall:**
- `Publish Branch` SHALL push to `origin/<branch>` and set upstream tracking without switching the comparison base away from `origin/main`
- `Committed` SHALL continue comparing `HEAD` against `origin/main`
- Creating a draft review SHALL invoke `gh`/`glab` with `--draft` and return the created number and URL
- Re-checking the same `(source, target)` pair SHALL report the existing open review and offer `Open MR !N` / `Open PR #N` instead of `Create`

### How to test
- Use a local bare remote and a stub `gh`/`glab` executable in `PATH` during integration/E2E tests.

### Examples
- `GET /changes` after publish: `git_state.upstream = "origin/feat/x"`, `git_state.base_ref = "origin/main"`, `committed.commit_count >= 1`.

## SCN.04: Partial Commit & Push failure and safe recovery

A transport failure during `Commit & Push` preserves the new local commit and enables retrying `Push` alone without duplicating the commit or picking up subsequent edits.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE staged files are ready to `Commit & Push` and the push step fails (transport error or remote advance)

**Triggers:**
- WHEN `Commit & Push` executes and fails on push, another file is subsequently modified unstaged, and the operator retries `Push` (or `Fetch` when diverged)

**Shall:**
- THE daemon SHALL return `committed: true`, `commit_oid`, `push_succeeded: false`, and the original push stderr + error classification
- THE UI SHALL clear the consumed staged draft, display the partial-success banner, and recommend `Push` (on transport failure) or `Fetch` (on remote advance)
- Retrying `Push` SHALL push only the committed work and exclude the later unstaged edit

### How to test
- Configure a failing push remote (invalid path or rejecting pre-receive hook), run `Commit & Push`, edit another file unstaged, restore remote, and run `Push`.

### Examples
- Partial result: `committed: true, push_succeeded: false, push_error_kind: "transport"`.

## SCN.05: Bulk Discard safety vs Delete Untracked Files

Bulk `Discard` never deletes untracked files; only the explicit confirmed `Delete Untracked Files` command removes untracked files.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE directory `pkg/` contains two tracked modified files, one deleted tracked file, and one untracked file `new.txt`

**Triggers:**
- WHEN the operator discards tracked unstaged changes in `pkg/`, restores a deleted tracked file, or invokes `Delete Untracked Files` on `pkg/`

**Shall:**
- `POST /git/discard` for `pkg/` SHALL revert the tracked edits and restore the deleted tracked file from the index while leaving `pkg/new.txt` intact and preserving any staged index changes
- `POST /git/delete-untracked` SHALL delete only verified untracked paths inside the checkout and reject tracked or protected paths
- In the UI, `Discard` is hidden on untracked-only directories, hover and keyboard `:focus-visible` on `Changes` file/directory rows reveal actions beside visible diff stats without pinning after pointer clicks, and `⋮` and right-click open identical menus

### How to test
- Run backend integration/E2E tests on mixed directories plus Vitest and Playwright visual checks for row actions and confirmations.

### Examples
- `POST /git/discard` with `paths: ["pkg"]` → `pkg/new.txt` still exists on disk.
- `POST /git/delete-untracked` with `paths: ["pkg/tracked.go"]` → HTTP `400`/`409` rejected; tracked file untouched.

## SCN.06: Hosting CLI fallback, uncertain create recheck, and target isolation

Missing or unauthenticated hosting CLIs preserve drafting and copy workflows, uncertain creation rechecks before duplicating, and changing target isolates drafts and results.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE a published branch has reviewable commits against `origin/main`

**Triggers:**
- WHEN `gh`/`glab` is missing or unauthenticated, OR creation returns an uncertain timeout/error, OR the operator changes the target branch while drafting

**Shall:**
- Missing/unauthenticated CLI SHALL return `cli_status: "missing" | "unauthenticated"` with the CLI name and reason (naming the Subfleet host when missing), while allowing `POST /git/draft-review` and per-field copy
- Uncertain creation SHALL preserve the draft and allow rechecking existing open requests before retrying
- Changing source or target SHALL cancel in-flight drafting, switch to that pair's independent draft, and recompute commits and existing-request lookup against the new pair

### How to test
- Test `infra/hostreview` and `usecase/gitops` with missing binary, non-zero auth check, simulated timeout/error on create followed by found lookup, plus UI tests verifying pair switching and cancellation.

### Examples
- Missing `gh`: `cli_status: "missing", cli_name: "gh", cli_reason: "gh is not installed on the Subfleet host..."`.

## SCN.07: Behind-only fast-forward Pull vs diverged Fetch and Force Push with Lease

Fast-forward pull works only when behind; divergence never auto-merges/rebases and never promotes `Force Push with Lease` to primary or falls back to unconditional `--force`.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE Checkout A is behind its upstream only (`ahead = 0, behind = 2`), and Checkout B has diverged (`ahead = 2, behind = 1`)

**Triggers:**
- WHEN the operator runs `Fetch`, `Pull`, or `Force Push with Lease` with a stale `expected_upstream_oid`

**Shall:**
- Checkout A SHALL recommend `Pull` and fast-forward cleanly (or abort safely without overwriting dirty working files)
- Checkout B SHALL recommend `Fetch`, refuse `Pull --ff-only`, keep `Force Push with Lease` only as an explicit confirmed menu alternative, and fail without fallback when the remote tip does not match `expected_upstream_oid`

### How to test
- Construct behind-only, dirty-behind, diverged, and moved-remote-tip repositories against a local bare remote and exercise `fetch`, `pull`, and `push` (`force_with_lease: true`).

### Examples
- Stale lease push → HTTP `409` (`code: "lease_rejected"`) with original Git stderr; remote branch unchanged.

## SCN.08: Branch creation/switching and edge checkout states

Branch operations never discard or stash local changes, and detached HEAD, unborn, no-remote, and merge-conflict states surface accurate primary actions.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE a checkout is in normal dirty state, detached HEAD, unborn branch, no-remote state, or unresolved merge conflict state

**Triggers:**
- WHEN the operator inspects `Changes` or attempts branch creation/switching

**Shall:**
- Switching to a branch that would overwrite local changes SHALL fail with the original Git conflict error without discarding or stashing
- Creating and switching to a new branch SHALL carry local edits cleanly
- Detached HEAD SHALL disable direct push and offer branch creation; no-remote SHALL still permit local commits; unresolved conflicts SHALL disable ordinary Commit and identify conflicted paths

### How to test
- Integration tests covering each Git state against real temporary repositories and frontend unit tests verifying the primary action reducer for all states.

### Examples
- Unresolved conflict (`UU` in porcelain v2) → `git_state.has_conflicts = true`, `conflict_files: ["file.go"]`, primary action = `Refresh`.

## SCN.09: AI drafting using RM50 global and project writing preferences

Commit and MR/PR drafting honor RM50 global/project preferences across worktrees, exclude protected paths, and respect cancellation.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE global `git.commit` and `git.review` preferences are stored in `shared_settings`, project A overrides `git.commit.instructions`, and an isolated text-generation CLI backend (`pi` or `codex`) is configured (while `acp` and `tmux` backends are reported ineligible)

**Triggers:**
- WHEN the operator triggers `POST /git/draft-commit` and `POST /git/draft-review` from a linked worktree of project A, or cancels an in-flight generation

**Shall:**
- Commit drafting SHALL apply project A's `git.commit.instructions` and the staged diff only (excluding host-policy protected paths)
- Review drafting SHALL apply the inherited global `git.review.instructions` and the committed `target..source` diff/log only
- Canceling the HTTP request SHALL terminate the ephemeral writing backend process promptly and leave no orphan process or draft mutation

### How to test
- E2E/integration test with a fake non-terminal CLI backend recording received system prompt and user prompt, verifying project override vs global inheritance and context cancellation cleanup.

### Examples
- Worktree of project A receives project A commit instructions on `draft-commit` and global review instructions on `draft-review`.
