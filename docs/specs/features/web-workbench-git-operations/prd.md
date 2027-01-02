# Idea: RM46 Git Operations in Web Workbench

## Definitions

See [terms.md](terms.md), [docs/terms.md](../../../terms.md), and [RM50 terms](../shared-settings/terms.md).

## Context and Problem

See [problem.md](problem.md), [proposal.md](proposal.md), [git-process.md](git-process.md), and the interactive design reference [mockup.html](mockup.html).

## Goal

Enable operators to inspect uncommitted, base-compared, and recent-commit changes, execute safe manual Git staging, commit, branch, and remote synchronization workflows, optionally draft editable commit and MR/PR text with persistent global/project writing preferences ([RM50](../shared-settings/prd.md)), and discover, create, or open GitHub PRs and GitLab MRs directly inside Web Workbench.

## Affected Scenarios

- Reviewing partial/mixed staged and unstaged edits, committing staged work without capturing later edits, and publishing or pushing commits.
- Reviewing commits created by coding agents or outside Subfleet against a selectable base branch or in recent commit history.
- Recovering cleanly from partial `Commit & Push` failures, behind/diverged remotes, rejected leases, or missing/unauthenticated hosting CLIs.
- Drafting commit messages and MR/PR descriptions using globally configured or per-project overridden CLI agent preferences.

## Scope and Non-Scope

In scope:
- All capabilities in [proposal.md](proposal.md) (`FRQ.01`–`FRQ.06`), the workflow decision and safety rules in [git-process.md](git-process.md) (`FRQ.07`–`FRQ.10`, `NRQ.01`), resolved open design questions (`QST.01`–`QST.03`), and [RM50](../shared-settings/prd.md)-backed writing preferences (`git.commit` and `git.review` namespaces with Settings and Project Settings UI).

Out of scope:
- Items explicitly excluded in [research.md](research.md#ideas-outside-rm46): hunk/line staging, multi-selection, amend/reset/stash/rebase/merge/cherry-pick/revert, conflict editor, `git init`/remote management, PR/MR review comments/CI/merge management, and automatic commit-to-PR pipelines.

## Requirements

### Functional Requirements

- [X] FRQ.01: Support manual Git operations in the selected checkout while keeping its branch and location visible (especially for subagent and shared worktrees):
  - Stage / Unstage a file or directory; Stage All / Unstage All in the selected checkout (Unstage preserves working files).
  - Confirm before discarding tracked unstaged edits or restoring a deleted tracked file from the index (keeping staged content and never deleting untracked files). Offer Delete File for an untracked file and a separate confirmed Delete Untracked Files command at directory and Changes-group scope listing all affected files.
  - Commit staged changes with a manually entered or drafted message (leaving later unstaged edits outside the commit); explicit manual `Commit & Push` that pushes only after commit succeeds and reports local commit success if push fails.
  - `Publish Branch` to an existing remote setting upstream; ordinary `Push`; distinct confirmed `Force Push with Lease` that never falls back to unconditional `--force` on rejection.
  - `Fetch` without integrating changes; `Pull` by fast-forward only (`--ff-only`) without automatic merge or rebase on divergence.
  - Create and switch branches in the selected checkout (distinct from creating a worktree) without discarding changes or silently stashing.
- [X] FRQ.02: Provide file path search, a compressed directory tree, and three review scopes inside `Changes`, opening single-file diffs only (never aggregate diffs):
  - **All changes**: collapsible `Staged`, `Changes`, and `Committed` groups. A partially staged file appears in both `Staged` and `Changes` with its respective layer diff.
  - **Uncommitted**: `Staged` and `Changes` only (including untracked files in `Changes`).
  - **Recent commits**: filterable recent commit list where selecting a commit inspects its read-only file list and individual diffs.
  - `Committed` compares the checked-out branch against a selectable comparison base (using the [Unified Checkout Control FRQ.07 automatic base precedence](../web-workbench-unified-checkout-control/prd.md#functional-requirements) for recorded, local and remote candidates, including self-ref exclusions, remembering manual selection per checkout without switching branches).
- [X] FRQ.03: Provide the commit, branch, and remote commands in `FRQ.01`; `Commit & Push` is an explicit manual shortcut, never an automatic chain leading to review submission.
- [X] FRQ.04: Support manual text entry and optional editable AI drafting via a configured Subfleet CLI backend that supports isolated non-interactive text generation (`pi`, `codex`). Generate commit messages from the staged index diff only; generate MR/PR title and description from committed changes relative to the selected target only (never local edits or only the latest commit). Generation supports cancellation and never stages, commits, pushes, or submits. Manual actions work without an AI backend configured.
- [X] FRQ.05: Support GitHub pull requests through `gh` and GitLab merge requests through `glab` on the daemon host as a separate review step outside the general Git command menu. Support source/target selection, editable title and description, Draft toggle, existing open request detection (offering Open in browser instead of creating a duplicate), explicit creation offering Open in browser, and a fallback mode when the hosting CLI is missing, unauthenticated, or the host is unsupported (preserving generation and per-field copying, and replacing Draft + submit below Description with a warning naming the CLI, actual reason, and Subfleet host as installation location when missing).
- [X] FRQ.06: Follow [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) and [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) with the RM46 interaction constraints in [proposal.md](proposal.md#interaction-constraints):
  - File/directory/group action matrix for `Changes` vs `Staged`; hide inapplicable actions (such as Discard on an untracked-only directory) and omit duplicate `Stage All` from the `Changes` group header whenever `Stage All` is the primary command.
  - Follow the unified Workbench hover-reveal standard across all `Changes` file and directory rows (`STAGED`, `CHANGES`, `COMMITTED`): keep status and line counts visible while revealing row actions on hover, keyboard `:focus-visible`, or open menu (and always visible on touch devices), reserving trailing space only while revealed without pinning actions after pointer clicks.
  - Identical menu from overflow `⋮` and right-click preserving existing path-copy actions without duplicating quick actions, placing bulk `Delete untracked files` in directory and group menus.
  - Shared directional chevron for groups/folders, bent return arrow for discard/restore, trash icon for untracked deletion, drawer navigation in header, no manual resize handles, no ellipsis on `Commit`, commit generator inside top-right of message editor, **Generate title and description** above both review fields with separate copy buttons per field.
- [ ] FRQ.07 (Decided under delegated authority): Determine the primary action and available alternatives strictly from live checkout state (re-evaluated after every command, refresh, checkout switch, or observed change), never from the last clicked button. Never silently change the target of an in-progress action.
- [X] FRQ.08: Apply the ordered state-decision model from [git-process.md](git-process.md) with `Push` / `Publish Branch` prioritized over `Stage All` after a partial commit when outgoing commits can be sent safely (resolving `QST.01` — while keeping file/folder/group staging visible in `Changes`). Show one primary action and non-duplicated applicable Git alternatives in the split menu beside it, including when a review action is primary. Keep the menu trigger stationary during review checks and keep review actions outside the menu.
- [ ] FRQ.09 (Decided under delegated authority): Keep branch selection/creation and `Fetch` independent of workflow progress, handle detached HEAD (offering branch creation), unborn repos (no commits yet), missing remotes (allowing local commits), unresolved merge conflicts (blocking ordinary commit and pointing to conflicted files), and confirm publication destination before committing when `Commit & Push` targets an unpublished branch.
- [ ] FRQ.10 (Decided under delegated authority): Protect against partial failures and shared/changing checkout state (resolving `QST.02`). Review and stale-index checks cover the actual staged set, including both rename endpoints. If a Git record cannot be represented, report incomplete inspection rather than a clean checkout and refuse commit:
  - Track checkout `branch`, `index_hash`, and `upstream_oid`. Reject commits with a stale-index error (preserving the message draft) if the staged snapshot or branch changed since review, and warn/require confirmation or regeneration before committing a generated draft after `index_hash` changes.
  - Never overwrite manual edits with a late AI generation response; cancel in-flight generation on edit, ref change, checkout switch, or drawer close (`Escape`, close button, scrim).
  - Pass explicit `--force-with-lease=<ref>:<expected_oid>` on lease push; never auto-refresh lease or fall back to `--force`.
  - On `Commit & Push` partial failure (commit succeeded, push failed), preserve the new local commit, clear the consumed commit draft, report both the completed commit and original push error, and recommend `Push` (on transport error) or `Fetch` (on divergence/remote advance).
  - Distinguish review lookup failure/uncertain submission from absence; on uncertain submission, preserve draft and recheck open requests before retrying creation.
- [ ] FRQ.11 (Decided under delegated authority): Surface hosted review cleanly when work overlaps (resolving `QST.03`): when an open MR/PR exists for `(branch, base)`, or when the branch is published, synchronized, distinct from base, and has reviewable commits while unrelated local edits exist, show a dedicated review shortcut row below the primary Git command (`Open MR !N` / `Open PR #N` or `Create`/`Prepare` with `→ <base>`), explicitly noting inside the review form that local edits are excluded.
- [ ] FRQ.12 (Decided under delegated authority): Persist optional AI writing preferences through [RM50 shared settings](../shared-settings/prd.md) under two independent namespaces (`git.commit` and `git.review`), each supporting global values and independent per-project overrides for `backend` (configured isolated text-generation backend or deterministic `Auto` priority `pi` -> `codex`, independent of the current chat), `model`, `thinking`, and `instructions` (Conventional Commits built-in default for `git.commit`, concise review default for `git.review`, allowing explicit empty string distinct from inheritance). Expose global editing in the tabbed Web Workbench Settings modal (`General`, `Memory & Search`, `Git writing`) and per-project overrides/resets in Project Settings with a collapsible full-prompt preview, and bound the total prompt input deterministically (stat summary + log + capped patch excerpt) without filtering paths by provider installation.

### Non-Functional Requirements

- [ ] NRQ.01 (Decided under delegated authority): Execute long-running Git, hosting CLI, and AI drafting operations asynchronously without blocking other chats or views, serialize mutating Git operations per physical checkout root, preserve per-checkout drafts and pair-keyed review drafts across switches, and prevent background refreshes from shifting a destructive control under the pointer or dismissing an open confirmation.
- [ ] NRQ.02 (Decided under delegated authority): Keep initial Web Workbench bundle size within `web/build/startupPolicy.ts` limits by lazy-loading `ChangesPanel`, `GitReviewDrawer`, and Git writing settings panels, and keep backend-specific AI drafting execution isolated inside each supporting CLI driver (`pi`, `codex`) with zero provider-specific details in shared layers and strict adherence to Antigravity authentication boundaries.

## Justification of Requirements

- `FRQ.01`–`FRQ.06` directly implement the agreed scope from [proposal.md](proposal.md) and [mockup.html](mockup.html), closing `PRM.01` (`PRB.01`–`PRB.03`).
- `FRQ.07`–`FRQ.11` settle the draft workflow and open questions `QST.01`–`QST.03` from [git-process.md](git-process.md) for safe shared-checkout operation.
- `FRQ.12` connects AI drafting cleanly to `RM50` without temporary Git-specific settings tables.
- `NRQ.01`–`NRQ.02` protect responsiveness, concurrency safety, bundle budgets, and clean driver boundaries.

## Critical Scenarios

See [scenarios.md](scenarios.md) for full EARS test scenarios (`SCN.01`–`SCN.09`).

## Open Questions

None. (`git-process.md` `QST.01`, `QST.02`, `QST.03` and `research.md` `QST.02`, `QST.03` are settled in `FRQ.08`, `FRQ.10`, `FRQ.11`, and `FRQ.12`.)

## Technical Supplement

No additional technical supplement beyond [architecture.md](architecture.md) and [solution.md](solution.md).

## References

- [proposal.md](proposal.md)
- [git-process.md](git-process.md)
- [mockup.html](mockup.html)
- [research.md](research.md)
- [RM50 PRD](../shared-settings/prd.md)
