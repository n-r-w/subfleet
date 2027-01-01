# Architecture: RM46 Git Operations in Web Workbench

## Architectural Goals and Constraints

- Deliver full selected-checkout Git inspection, staging, commit, branch, synchronization, optional AI drafting, and hosted GitHub/GitLab review inside Web Workbench ([prd.md](prd.md)).
- Preserve single-source checkout authorization, live worktree association, and `hostfile` protected-path enforcement on reads, diffs, and AI draft inputs without duplicating path or ref resolution logic.
- Enforce Clean Architecture boundaries: zero provider-specific CLI/protocol logic outside `internal/infra/driver/*`, zero serialization tags in `internal/domain/*` or `internal/usecase/*`, consumer-owned interfaces with zero import cycles, and all HTTP endpoints defined in `api/operator/main.tsp`.
- Keep Antigravity authentication untouched (`AGENTS.md`) and advertise AI drafting only on drivers that offer a clean, isolated one-shot non-interactive text generation mode (`pi`, `codex`).
- Preserve Web Workbench startup bundle budgets (`web/build/startupPolicy.ts`, where baseline entry is 136.7 KiB / 140 KiB) by lazy-loading `ChangesPanel`, `GitReviewDrawer`, and Git writing settings panels with dedicated deferred CSS and inline chunk-failure recovery.

## Key definitions and abbreviations

See [terms.md](terms.md), [docs/terms.md](../../../terms.md), and [RM50 architecture](../shared-settings/architecture.md).

## System Context

- **Local Git repositories & worktrees**: Accessed through `git` CLI via `infra/projectdir` (read-only working-tree status/diff), `infra/gitworktree` (shared ref inspection, default branch resolution, literal ref validation, and remote fetches), and `infra/gitops` (selected-checkout inspection of `index_hash`/conflicts/committed/recent commits and safe checkout mutations), using `infra/hostfile.Service` for read/diff/draft path protection.
- **Hosting CLIs (`gh`, `glab`)**: Optional daemon-host executables invoked by `infra/hostreview` for open PR/MR discovery (filtered by repository + source + target) and explicit PR/MR creation, independent of Git remote credentials and AI backends.
- **Configured CLI AI backends**: Invoked on demand through an optional driver capability (`TextGenerator`) implemented cleanly using native non-interactive one-shot flags (`pi --print --no-session --no-tools --no-mcp --no-approve`, `codex exec --ephemeral --sandbox read-only --ignore-user-config`). Backends without a clean isolated one-shot mode (`acp`, `tmux`) do not implement `TextGenerator`.
- **Shared settings (`RM50`)**: `usecase/settings` stores and resolves global and per-project writing preferences for `git.commit` and `git.review`.
- **Web Workbench**: Renders the lazy-loaded `ChangesPanel`, single-file `DiffView` supporting all layers and commits, lazy-loaded `GitReviewDrawer`, and lazy-loaded global/project writing preferences editors.

## Solution Overview

> **Superseded ownership note:** Live checkout selection and `gitops.CheckoutAuthorizer` are now owned by `internal/usecase/checkout.Service` rather than `usecase/workbench.Reviewer`. Git authorization enriches the verified selection with project/base-ref metadata; file operations use `webfile.RootVerifier` without that lookup. See [`docs/arch.md`](../../../arch.md) and [code navigation architecture](../web-workbench-code-navigation/architecture.md).

1. **Unified Read Path & Live Worktree Association (`workbench.Reviewer` + `infra/gitops` + `infra/gitworktree` + `infra/projectdir`)**:
   - `workbench.Reviewer` remains the single authorization owner for task/session checkouts: it verifies task/member origin, resolves live root and Git common directory, derives `projectKey` (`projectid.Key`), and resolves any recorded worktree `base_ref` by matching the **actual selected live checkout root** via `domain/workspace.CheckoutIndex.Associate`.
   - `GET /api/v1/web/tasks/{id}/changes` and `GET /api/v1/web/tasks/{id}/diff` remain backward-compatible for existing callers while additively carrying `project_key`, `git_state`, `committed`, `recent_commits`, `selected_commit`, and scoped historical diff selectors (`layer`, `base`, `commit`) end to end through URL, cache keys, and drawer paging. History/base lookup failures never hide local uncommitted changes.
2. **Serialized Git Mutations, Hosted Review & AI Drafting (`usecase/gitops`)**:
   - Uses a lightweight per-physical-root mutex inside `usecase/gitops` to prevent concurrent Git writes on the same checkout while keeping unrelated checkouts concurrent.
   - Enforces reviewed preconditions (`expected_branch` and `expected_index_hash` on commits; explicit `remote`, destination ref, and `expected_upstream_oid` on publish/lease push), literal path selection, exact confirmed leaf lists on `DeleteUntracked`, `hostfile` exclusion on reads/diffs/drafts, and `--no-overwrite-ignore` / `--no-autostash` safety flags.
3. **Lightweight Optional Driver `TextGenerator` Capability (`infra/driver/{pi,codex}`)**:
   - `pi` and `codex` implement `usecase/gitops.TextGenerator` via their native ephemeral/read-only/no-MCP one-shot CLI flags (`pi --print`, `codex exec`), reusing `proc` process-group teardown on `ctx.Done()`. `internal/app` injects `map[driver.Kind]gitops.TextGenerator` directly into `usecase/gitops`, serving as the single source of truth for writing-backend discovery, RM50 validation, and drafting.
4. **Lazy-Loaded Web Workbench Architecture**:
   - `MonitorShell` lazy-loads `ChangesPanel` (with `ChunkErrorBoundary`, since `activity` is the default inspector tab), `GitReviewDrawer` (with its own `git-review.css`), and `GitSettingsSection` / `ProjectGitSettingsTab` (with `git-settings.css`), keeping startup Brotli well below the `140 KiB` entry / `550 KiB` total limits.

## Components

- `internal/domain/gitops` (new): Pure models and rules for checkout Git state, committed/historical files, commit/push/review outcomes, RM50 writing preferences (`git.commit` / `git.review` specs, built-in default instructions, typed decoders), and domain error sentinels (`ErrStaleIndex`, `ErrLeaseRejected`, `ErrDiverged`, `ErrCheckoutConflict`, `ErrUnresolvedConflicts`, `ErrNotUntracked`, `ErrNoWritingBackend`, etc.).
- `internal/usecase/gitops` (new): Application orchestrator for selected-checkout mutations, hosted review status/creation, writing-backend discovery/validation, and AI commit/review drafting. Consumes `CheckoutAuthorizer` (`usecase/workbench.Reviewer`), `GitExecutor` (`infra/gitops`), `HostedReviewer` (`infra/hostreview`), `SettingsReader` (`usecase/settings`), `CatalogReader` (`usecase/catalog`), `TextGenerator` map (`infra/driver/{pi,codex}`), and `LiveNotifier` (`usecase/live`). Implements `controller/web.GitOpsUsecase`.
- `internal/usecase/workbench` (existing, extended): Extends `Reviewer` with live project/worktree association (`WorkspaceCheckouts`), base/committed/recent-commit inspection (`GitInspector`), historical single-file diffs, and implements `usecase/gitops.CheckoutAuthorizer`.
- `internal/usecase/workspace` (existing, extended): Provides read-only live checkout binding lookup (`ResolveCheckoutBinding`) for `Reviewer` using `domain/workspace.CheckoutIndex.Associate`.
- `internal/infra/gitops` (new): Safe, non-shell `git -C <root>` adapter injecting `infra/hostfile.Service` and reusing `infra/gitworktree.Service` for shared ref inspection, default-branch resolution, literal branch validation, and remote fetch. Owns `index_hash`, committed/recent-commit inspection, bounded full-prompt diff extraction, and selected-checkout write commands. Implements `usecase/workbench.GitInspector` and `usecase/gitops.GitExecutor`.
- `internal/infra/hostreview` (new): Remote URL parser and non-shell `gh`/`glab` CLI adapter for CLI availability/auth classification, repository-scoped open PR/MR lookup, and explicit PR/MR creation via stdin body/description flags. Implements `usecase/gitops.HostedReviewer`.
- `internal/infra/driver/{pi,codex}` (existing, extended): Implement `usecase/gitops.TextGenerator` using native isolated one-shot CLI invocations (`pi --print --no-session --no-tools --no-mcp --no-approve`, `codex exec --ephemeral --sandbox read-only --ignore-user-config --no-subagents -o <tmpFile>`).
- `internal/controller/web` (existing, extended): Extends `review.go` DTO mapping and adds `gitops.go` implementing generated TypeSpec Git/review/draft endpoints.
- `web/src/components/changes/` & `web/src/components/settings/` (existing + new): Thin route/query wiring in entry chunk; lazy `ChangesPanel` (`gitDecision.ts`, `ChangesToolbar.tsx`, `CommitComposer.tsx`, `ChangesTree.tsx`, `changes.css`), lazy `GitReviewDrawer` (`git-review.css`), and lazy `GitSettingsSection` / `ProjectGitSettingsTab` (`git-settings.css`), all wrapped in `ChunkErrorBoundary`.

## Component diagram

```mermaid
flowchart LR
    WebUI["Web Workbench (lazy ChangesPanel, DiffView, lazy GitReviewDrawer, lazy Settings)"] -->|Operator HTTP API| WebCtrl["controller/web"]
    WebCtrl -->|ReviewUsecase| Reviewer["usecase/workbench.Reviewer"]
    WebCtrl -->|GitOpsUsecase| GitOpsUC["usecase/gitops"]
    WebCtrl -->|SettingsUsecase| SettingsUC["usecase/settings"]
    GitOpsUC -->|CheckoutAuthorizer| Reviewer
    Reviewer -->|WorkspaceCheckouts| WorkspaceUC["usecase/workspace"]
    GitOpsUC -->|SettingsReader| SettingsUC
    GitOpsUC -->|CatalogReader| CatalogUC["usecase/catalog"]
    GitOpsUC -->|LiveNotifier| LiveUC["usecase/live"]
    GitOpsUC -->|GitExecutor| GitOpsInfra["infra/gitops"]
    Reviewer -->|GitInspector| GitOpsInfra
    Reviewer -->|Review| ProjectDir["infra/projectdir"]
    GitOpsInfra -->|Shared refs & fetch| GitWorktree["infra/gitworktree"]
    GitOpsInfra -->|ProtectedPath| HostFile["infra/hostfile"]
    GitOpsUC -->|HostedReviewer| HostReview["infra/hostreview (gh / glab)"]
    GitOpsUC -->|TextGenerator| Drivers["infra/driver/{pi,codex}"]
```

## Overengineering and Overspecification Considerations

- **Complexity:** Using native one-shot CLI flags in `pi` and `codex` avoids building custom JSON-RPC state machines or a new ACP `TextGenProfile` hierarchy. Keeping a local per-root mutex inside `usecase/gitops` avoids cross-usecase worktree-removal locking. Reusing `infra/gitworktree` for refs/fetch/branch validation, `usecase/workbench.Reviewer` for authorization, and `CheckoutIndex.Associate` for live worktree base lookup avoids duplicating existing mechanisms.
- **Overall assessment:** Lean and proportionate for a single-owner local developer tool.
- **Specification boundary:** Concrete endpoint payloads, Git flags, prompt byte budgets, and React component details live in [solution.md](solution.md).

## Folder structure

```txt
- internal/domain/gitops (new) - pure Git state, review, drafting, and RM50 writing-preference models and rules
- internal/usecase/gitops (new) - serialized checkout mutations, hosted review orchestration, AI drafting
- internal/infra/gitops (new) - policy-checked git CLI inspection, diffing, and write operations
- internal/infra/hostreview (new) - remote parsing and gh/glab CLI adapter
- internal/infra/driver/{pi,codex} (existing) - add lightweight one-shot TextGenerator capability
- internal/usecase/workbench (existing) - extend Reviewer with live worktree association, Git state/history/base inspection, and CheckoutAuthorizer
- internal/usecase/workspace (existing) - add read-only ResolveCheckoutBinding helper for Reviewer
- internal/controller/web (existing) - extend review mapping and add gitops HTTP handlers
- internal/app (existing) - wire settings, gitops, infra adapters, and TextGenerator map
- api/operator/main.tsp (existing) - extend Changes/Diff and add Git/Review/Draft endpoints
- web/src/components/changes (existing) - lazy ChangesPanel split into decision/toolbar/composer/tree + DiffView + lazy GitReviewDrawer
- web/src/components/settings (new) - lazy RM50 Git writing preferences UI for global and project settings
```

## Data Models

- **Read state (`domain/gitops.CheckoutState`, `CommittedChanges`, `CommitSummary`, `CommitDetail`)**: Computed on demand from the physical checkout.
- **Writing preferences (`domain/gitops.CommitWritingSettings`, `ReviewWritingSettings`)**: Decoded from `RM50` `shared_settings` namespaces `git.commit` and `git.review`.
- **Per-checkout base selection**: Stored client-side in `localStorage` keyed by `(checkoutRoot, branch)` with server-side default fallback (`matched worktree base_ref -> remote default branch -> local default branch`).

## Programming Interfaces

- `controller/web.GitOpsUsecase`: in `internal/controller/web/interfaces.go`, consumed by `controller/web`, provided by `usecase/gitops`.
- `usecase/gitops.CheckoutAuthorizer`: in `internal/usecase/gitops/interfaces.go`, consumed by `usecase/gitops`, provided by `usecase/workbench.Reviewer`.
- `usecase/gitops.GitExecutor`: in `internal/usecase/gitops/interfaces.go`, consumed by `usecase/gitops`, provided by `infra/gitops` (narrowed strictly to operations `usecase/gitops` invokes).
- `usecase/gitops.HostedReviewer`: in `internal/usecase/gitops/interfaces.go`, consumed by `usecase/gitops`, provided by `infra/hostreview`.
- `usecase/gitops.TextGenerator`: in `internal/usecase/gitops/interfaces.go`, consumed by `usecase/gitops`, provided by `infra/driver/{pi,codex}`.
- `usecase/gitops.SettingsReader`: in `internal/usecase/gitops/interfaces.go`, consumed by `usecase/gitops`, provided by `usecase/settings`.
- `usecase/gitops.CatalogReader`: in `internal/usecase/gitops/interfaces.go`, consumed by `usecase/gitops`, provided by `usecase/catalog`.
- `usecase/workbench.GitInspector`: in `internal/usecase/workbench/interfaces.go`, consumed by `usecase/workbench`, provided by `infra/gitops`.
- `usecase/workbench.WorkspaceCheckouts`: in `internal/usecase/workbench/interfaces.go`, consumed by `usecase/workbench`, provided by `usecase/workspace`.

## Contracts

- All REST contracts defined in `api/operator/main.tsp` and generated via `task generate` (`oapi-codegen` + `openapi-typescript`).
- Existing `GET /api/v1/web/tasks/{id}/changes` and `GET /api/v1/web/tasks/{id}/diff` remain backward-compatible for callers omitting new query parameters.
- New routes under `/api/v1/web/tasks/{id}/git/*` and `/api/v1/web/git/writing-backends`.

## Key Behavior

- **Local per-checkout serialization:** A lightweight per-root mutex inside `usecase/gitops` prevents concurrent Git writes on the same checkout while unrelated checkouts run concurrently.
- **Reviewed preconditions:** Commits verify `expected_branch` and `expected_index_hash` (computed over staged diff/status so intent-to-add changes are detected); publish/push bind explicit `remote` and destination branch; lease push passes `--force-with-lease=<destBranch>:<expectedUpstreamOID>` and never falls back to `--force`.
- **Literal pathspecs & confirmed untracked lists:** Use `--literal-pathspecs` for commands receiving plain literal paths, not for commands using explicit pathspec magic; `DeleteUntracked` deletes only verified untracked paths from the explicit confirmed list.
- **Protected-path enforcement on reads, diffs & drafting:** `hostfile.Service` pre-excludes protected paths on reads, committed/historical diffs (checking both rename sides), and AI draft inputs so protected content is never shown or sent to a model.
- **No implicit actions or autostash:** `Pull` uses `--no-autostash`; `switch` sets `--no-overwrite-ignore`; no endpoint combines staging with committing or pushing with review submission.

## Configuration

- Daemon backends remain configured in `config.yaml`; eligible writing backends are determined dynamically by matching configured backends against the registered `TextGenerator` map (`pi`, `codex`).
- Writing preferences (`backend`, `model`, `thinking`, `instructions`) for `git.commit` and `git.review` are persisted via `RM50`.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- Local `GET /changes` never performs network I/O and bounds `recent_commits` to 50 entries.
- AI drafting bounds the entire combined prompt payload (`<= 100 KiB` total, reserving space for branch context, commit log, and stat summary, then fairly sharing the remaining patch budget across files with a `60s` generation timeout).
- Lazy-loaded `ChangesPanel`, `GitReviewDrawer`, and Git settings panels preserve `startupPolicy.ts` budgets (`<= 140 KiB` entry / `<= 550 KiB` total Brotli).

### Security

- All Git, hosting CLI, and text-generation CLI commands run without a shell (`exec.CommandContext`), use `--` separators where supported, enforce checkout-root confinement and `hostfile.Service` protection on reads/diffs/drafts, and isolate AI drafting via native ephemeral/read-only/no-MCP flags without touching Antigravity auth.

### Reliability and Observability

- Structured `slog` logging records operation kind, checkout root, duration, and errors without dumping diff contents.
- Git and hosting CLI adapters use `gitops.CommandError` for command failures. Original Git, `gh`/`glab`, and driver diagnostics are preserved in API responses and UI diagnostics.

## Evolution, Compatibility, and Transition

- Additive OpenAPI extensions preserve full compatibility with existing Changes/Diff callers.
- Driver one-shot `TextGenerator` helpers (`pi`, `codex`) can be reused directly by `RM52` (chat titles) without coupling to Git types.

## Architectural Decisions

- `DEC.01`: Extend `GET /changes` and `GET /diff` additively while propagating `(layer, base, commit)` selectors end to end through URL, cache keys, and drawer navigation. Rationale: preserves backward compatibility while supporting clean-checkout historical diffs cleanly.
- `DEC.02`: Implement `TextGenerator` using native isolated one-shot CLI flags in `pi` (`--print --no-session --no-tools --no-mcp --no-approve`) and `codex` (`exec --ephemeral --sandbox read-only --ignore-user-config -o`), excluding `acp` and `tmux`. Rationale: drastically simpler and safer than building custom JSON-RPC clients or running coding-agent profiles without verified tool suppression.
- `DEC.03`: Use `Push` / `Publish Branch` first after a partial commit (`QST.01`) while keeping `Stage All` visible in the `Changes` group header. Rationale: matches `git-process.md` and `mockup.html` defaults without capturing unrelated unstaged edits.
- `DEC.04`: Use a single staged-diff/status SHA-256 (`index_hash`) plus `expected_branch` on commits, and explicit `remote` + `destination_branch` + `--force-with-lease=<dest>:<oid>` on publish/lease push. Rationale: protects against external staging or branch changes without redundant per-call `head_oid`/`unborn` preconditions.
- `DEC.05`: Lazy-load `ChangesPanel`, `GitReviewDrawer`, and Git writing settings panels with separate deferred CSS files. Rationale: baseline entry bundle is already 136.7 / 140.0 KiB, so deferring non-default inspector and modal views guarantees startup headroom.

## Architecture Risks

- `RSK.01` (`MEDIUM`): `gh` or `glab` output formats may vary slightly across versions. Mitigation: use `--json`/`--output json` for list queries (verifying repository identity), parse URL from create stdout, and fall back to pair-scoped list lookup when stdout lacks a structured number.
- `RSK.02` (`LOW`): External Git processes outside Subfleet or concurrent worktree removal during an active Git write can race a command. Mitigation: accept as explicit single-owner operational boundaries rather than adding cross-usecase worktree locking.

## Trade-off/technical debt

- `acp` backends (including Antigravity) are not advertised for automatic commit/review drafting until a verified read-only one-shot CLI mode exists; operators with only `acp` configured retain full manual commit/review editing and all manual Git/hosting features.

## Assumptions

- ASM.01: Existing fake CLI executables or tiny shell/Go test stubs in `tests/` can exercise `pi --print`, `codex exec`, `gh`, and `glab` end to end without real LLM calls or live hosting requests.

## Open Questions

None.

## Standards Deviations

- Per [proposal.md](proposal.md#interaction-constraints) `FRQ.06`, `Changes` file and directory rows follow the unified Workbench hover-reveal standard in [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md): diff status and line counts stay visible while revealed actions expand trailing space, using `:focus-visible` so pointer clicks never pin hover chrome.

## References

- [problem.md](problem.md)
- [prd.md](prd.md)
- [scenarios.md](scenarios.md)
- [solution.md](solution.md)
- [RM50 Architecture](../shared-settings/architecture.md)
- [docs/arch.md](../../../arch.md)
