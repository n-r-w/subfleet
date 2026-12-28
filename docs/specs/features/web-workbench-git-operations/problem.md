# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `operator`, `backend`, `driver`, `profile`), see [docs/terms.md](../../../terms.md). For shared settings terminology (`global setting`, `project override`, `effective value`), see [RM50 terms](../shared-settings/terms.md). Feature-specific Git and review definitions (`index`, `push destination`, `upstream`, `comparison base`, `review source and target`, `primary action`) are recorded in [terms.md](terms.md).

## Context

Web Workbench currently includes a read-only `Changes` panel inside the right inspector showing local working-tree and index edits for a selected task or subagent checkout, plus a single-file diff drawer. Project and worktree management separately supports creating/removing worktrees and fetching project refs, while all staging, discarding, committing, branch switching, pushing, pulling, drafting commit or review text, and creating hosted pull/merge requests happen outside Workbench.

## Observed Problem

- PRM.01: Operators reviewing agent-authored or manual edits in Web Workbench cannot prepare, commit, synchronize, or submit changes for hosted review without leaving Workbench or delegating Git commands to an agent.
  - PRB.01: Preparing a commit requires switching to a terminal or external Git client. Scenario: An operator reviews edits in `Changes`, wants to stage specific files or folders, discard stray edits or delete untracked temporary files, write or draft a commit message, and commit the staged snapshot while keeping unrelated local edits intact. Step where it breaks: `Changes` exposes only read-only file lists, path copy menus, and diff previews.
  - PRB.02: Committed work disappears from `Changes`, blocking review and publication of agent or local commits. Scenario: A coding agent commits its changes (or the operator commits locally and needs to push or compare against the branch base). Step where it breaks: `Changes` shows only uncommitted edits, so committed files relative to the base branch, recent commits, ahead/behind tracking state, and publish/push/pull/fetch commands are absent.
  - PRB.03: Opening or creating a GitHub pull request or GitLab merge request requires manually re-checking remotes, duplicates, and committed diffs outside Workbench. Scenario: After publishing a feature branch, the operator wants to verify whether an open PR/MR already exists, optionally draft a title and description from committed changes against the chosen target using project-specific conventions, and create or open the request without mixing in local uncommitted edits. Step where it breaks: Workbench provides no hosted review integration, no text-drafting assistant, and no project-overridable writing preferences.

## Affected Audience

- Subfleet operators using Web Workbench locally or remotely to review, commit, synchronize, and publish work across main checkouts and subagent worktrees.

## Evidence

- [docs/specs/features/web-workbench-git-operations/proposal.md](proposal.md), [git-process.md](git-process.md), [research.md](research.md), and [mockup.html](mockup.html).
- `web/src/components/changes/Changes.tsx` and `internal/usecase/workbench/review.go` currently provide read-only uncommitted status and diffs only.

## Impact

- **HIGH (Core review-to-publish workflow):** Forces constant context switching out of Web Workbench (or delegating risky Git mutations to coding agents) during every review, commit, push, and PR/MR cycle.

## Current State

- `Changes` lists only uncommitted files grouped by immediate directory, with checkout switching, path copy menus, and single-file diff previews.
- No staging, unstaging, discarding, untracked deletion, committing, pushing, pulling, fetching, branch creation/switching, base comparison, recent-commit browsing, AI commit/review drafting, or `gh`/`glab` hosted review workflows exist in `Changes`.

## Desired State

Operators can inspect local, base-compared, and historical commit changes, perform explicit safe Git staging, commit, branch, and remote synchronization operations, optionally generate editable commit and review drafts using global or project-overridden preferences, and discover, create, or open GitHub PRs and GitLab MRs directly from Web Workbench.

## Problem Boundary

Covered:
- Selected-checkout Git inspection (`All changes`, `Uncommitted`, `Recent commits`), single-file diffs, and manual staging/discard/commit/branch/remote commands.
- State-driven primary action recommendation with non-duplicated alternatives and partial-failure recovery.
- Optional AI drafting for commit messages (index only) and MR/PR title + description (committed target diff only), backed by [RM50](../shared-settings/prd.md) writing preferences.
- Hosted GitHub (`gh`) and GitLab (`glab`) review discovery, creation, draft flag, browser opening, and no-CLI/unauthenticated text-only fallback.

Not covered:
- Hunk/line staging, arbitrary multi-select, amend/reset/stash/rebase/merge/cherry-pick/revert, conflict editor, initializing repositories or managing remotes, PR/MR comment/merge/CI management, or automatic chained commit-to-PR submission (see [research.md](research.md#ideas-outside-rm46)).

## Assumptions

- ASM.01: Hosted review submission runs through `gh` or `glab` on the daemon host when installed and authenticated; Git push/fetch authentication remains managed by the host's Git configuration.

## Open Questions

None.
