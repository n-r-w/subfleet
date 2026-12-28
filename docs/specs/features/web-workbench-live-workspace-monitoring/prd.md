# Requirements: Web Workbench Live Workspace Monitoring

Checked items record explicit scope decisions. Unchecked items labelled “Decided under delegated authority” are settled design decisions, not outstanding approvals.

## Definitions

- Checkout: one physical working directory, including a main or linked Git worktree. A registered plain folder has no Git indicators.
- Visible consumer: an on-screen Workbench view that needs current filesystem or Git information. Several chats or tabs may use the same checkout.
- Live view: a listing, search result, file or comparison whose source can change. A pinned commit is not a live working copy.

## Context and Problem

See [problem and glossary](problem.md).

## Goal

Keep related views consistent without interrupting reading or repeatedly scanning idle checkouts. Show all permitted project files and make local Git state visible directly in Files.

## Affected Scenarios

Reviewing an agent's work, navigating a project without a chat, editing externally, inspecting generated artifacts, staging and committing from a terminal, switching worktrees, project search, and browsing a host folder.

## Scope and Non-Scope

Covers Project and Chat views, visible worktree rows, Files, Changes, current files and diffs, and the directly viewed Host location. Existing access restrictions, protected paths, Project symlink rules and `.git` exclusion remain. No automatic remote fetch, host-wide monitoring, edits to historical revisions, changes to chat `@` suggestions or general-purpose watcher product. The Files change supersedes the earlier Project ignore toggle, not the Host hidden-file setting.

## Requirements

### Functional Requirements

- [X] FRQ.01: Automatically refresh the selected checkout and the other worktrees represented by visible status rows. Reflect local changes in Files, Changes, open live files and diffs, branch information and Git indicators. Cover edits made outside Subfleet as well as inside it.
- [X] FRQ.02: Release monitoring attributable only to a hidden browser tab after 60 seconds. Refresh on return. Other visible users of the same checkout retain coverage.
- [X] FRQ.03: In Host mode observe the open folder's direct entries and the viewed file, not the host subtree.
- [X] FRQ.04: Always include Git-ignored entries in Project Files and path search. Remove the Show Git-ignored files control. Show ignored entries in muted grey. Ignore status alone must not make a path inaccessible.
- [ ] FRQ.05: Decided under delegated authority. In Project Files, colour the filename and show a right-hand marker: green U for untracked, green A for added to the index, yellow M for modified, yellow R for renamed, red ! for conflict. Use ordinary styling without a marker for clean files. Use theme-appropriate colours in light and dark modes.
- [ ] FRQ.06: Decided under delegated authority. Colour folder names and show a small right-hand indicator for descendant Git changes even when collapsed. Conflicts take precedence over modification, rename or deletion; these take precedence over additions alone. Ignored content alone does not count as a Git change.
- [X] FRQ.07: Update open live files and diffs in place, retaining reading position, selection and display mode as far as the updated content allows. When a file disappears or the comparison no longer exists, retain the last loaded content clearly marked as out of date.
- [X] FRQ.08: Notify the user when the source of an interactive HTML preview changes and offer reload. Do not automatically restart the preview. Update the source-code view automatically.
- [X] FRQ.09: If full monitoring is unavailable, keep working partial coverage, show the reason and retry with increasing intervals. Preserve manual refresh.
- [ ] FRQ.10: Decided under delegated authority. For combined Git states, use the strongest current local state across index and working copy, not the comparison selected in Changes. For example, an added file with subsequent unstaged edits shows M; an untracked replacement for a staged deletion shows U while the parent still reflects deletion. Show statuses on project search results as well. A deleted path has no synthetic row in Files. A rename updates both parent folders.
- [ ] FRQ.11: Decided under delegated authority. Include ignored paths on every user search. While results are visible, refresh on path membership changes within the available observation budget. If full coverage is unavailable, keep the results, disclose partial freshness and allow manual rerun. Do not claim a complete search when existing enumeration or result limits are reached.
- [ ] FRQ.12: Decided under delegated authority. Do not initiate background reads solely for a hidden tab during its grace period; reconcile on reconnect, detected event loss and return to visibility. Keep expanded folders, scroll and selection stable. Do not allow actions against a disappeared comparison as if it were current. Do not retain content across a revoked access boundary.

- [ ] FRQ.13: Decided under delegated authority. Follow the visible file or diff independently of the Inspector tab, including standalone tabs. On return from full-width Terminal reconcile the uncovered view. Never mix expanded lines from one comparison version with another. Preserve reading mode, paging identity and drafts without changing navigation.

### Non-Functional Requirements

- [X] NRQ.01: On healthy local filesystems, use change notifications without routine timed filesystem or Git scans. Coalesce bursts. Resource use must follow demand, not the full project registry.
- [X] NRQ.02: Target initiation within one second of a filesystem change for Files and viewed files, and within five seconds for Git state and diffs, excluding read duration. A sustained stream of edits must not indefinitely postpone refresh.
- [X] NRQ.03: Support Linux and macOS without requiring CGO for the released binaries.
- [ ] NRQ.04: Decided under delegated authority. Multiple views of a checkout share observation; one checkout's edit must not cause unrelated checkouts to be scanned. Limit concurrent work and preserve one pending follow-up if an edit arrives during a read. Keep file listing updates independent of slower Git indicators.

## Justification of Requirements

FRQ.01–04 establish visibility and freshness without persistent background monitoring. FRQ.05–06 and FRQ.10 describe Git state, not a transient highlight of recently written files. FRQ.07–09 and FRQ.12 protect reading continuity and make loss of freshness visible. FRQ.13 aligns FRQ.07 with [Unified Center Stage](../web-workbench-unified-center-review/prd.md), without implementing that redesign. Filename and folder colour plus markers are explicit choices; the exact status mapping and priority are delegated details. FRQ.11 and NRQ.01–04 balance completeness, portability and server load. The earlier proposal to exclude ignored folders from Files is superseded; Git-only observation still need not process unrelated ignored output. The original periodic scan idea is replaced by event-driven updates and recovery on specific signals.

## Critical Scenarios

See [acceptance scenarios](scenarios.md). They are design checks, not claims about the existing product.

## Open Questions

None for design. QST.01 is resolved by FRQ.11: request live path membership across the searchable tree only while search is visible, including ignored entries, subject to resource limits. A truncated result and partial monitoring are different states. A fresh explicit search remains available in either state.

## Technical Supplement

The selected implementation direction is an internal Subfleet component with fsnotify on Linux and a minimal adaptation of the ironpark Darwin FSEvents backend via purego. No separate library or CGO requirement. See [architecture](architecture.md) and [technical solution](solution.md). Design does not authorize implementation.

## References

- [Monitoring research](analysis.md), [watcher audit](fswatch-assessment.md), [alternatives](watcher-alternatives.md), and external macOS probe evidence collected during design research.
- Existing project documents: `docs/specs/features/web-workbench-file-browser/prd.md` (FRQ.03–04), `docs/specs/features/web-workbench-project-workspace/prd.md` (earlier non-scope). `web/src/components/files/FilesPane.tsx`, `ProjectTree.tsx` and `FileRows.tsx` establish current browser behaviour.
