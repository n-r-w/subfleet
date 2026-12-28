# Problem Statement: Reviewing a changing workspace in Web Workbench

## Key definitions and abbreviations

- **Worktree:** a Git checkout with its own working files and staging area. A project may have several worktrees, and several chats can use the same one.
- **Files:** the browser of actual files and directories. Project shows the selected working directory; Host shows a location on the daemon host.
- **Changes:** the Git view of changed paths. A live diff compares versions that can still change, unlike a comparison between fixed commits.
- **Git-ignored entry:** a file or directory excluded by Git ignore rules. Its contents can still matter to the developer. A tracked file does not become untracked merely because a pattern matches it.
- **Git status:** the current state relative to the index and working copy, not a history of recent writes. A saved file can be clean again.

## Context

Developers keep Workbench open while an agent, an editor or a terminal works on the same files. They use both the project and chat views, sometimes looking at a different worktree from the one being edited. They also inspect generated files that are not part of a commit.

## Observed Problem

- PRM.01: A developer cannot tell whether the workspace on screen still represents what is on disk. Checking it repeatedly interrupts review.
  - PRB.01: An agent creates or replaces a file in a folder the developer is viewing. When the developer looks at Files, the listing or open file can still show the previous state. The developer has to refresh before deciding what to inspect next.
  - PRB.02: During review, a terminal stages, commits or restores a file, or edits an already modified file again. The open diff, Changes and worktree indicators can disagree. The developer may review obsolete content or mistake a change already committed for pending work.
- PRM.02: Files does not give a developer a complete picture of the paths relevant to the task and their Git state.
  - PRB.03: The developer looks for a generated artifact by browsing or searching the project. Its absence from the default results is indistinguishable from the file not having been generated until the developer changes a filter or checks elsewhere.
  - PRB.04: The developer opens the file tree after an agent has edited several nested folders. The names alone do not reveal which branches contain new, modified or conflicting files. The developer switches between Files and Changes to correlate the paths manually.

## Affected Audience

Developers reviewing ongoing local work in Web Workbench, including those working remotely against a daemon on Linux or macOS.

## Evidence

The reported workflow requires repeated manual refresh of Files and Changes. The existing [file browser requirements](../web-workbench-file-browser/prd.md) describe default exclusion of ignored entries. The [project workspace requirements](../web-workbench-project-workspace/prd.md) distinguish changes made in Workbench from arbitrary edits outside it. See also the [current behaviour investigation](analysis.md#observations).

## Impact

- PRM.01: HIGH for ongoing review. A stale diff can change the developer's decision about what remains to be done. No data loss has been reported.
- PRM.02: MEDIUM. The information is available elsewhere but takes extra navigation and verification.

## Current State

Manual refresh, returning focus and some actions in Workbench can bring parts of the display up to date. They do not reliably reflect all external edits while the developer keeps reading. Project Files has an opt-in setting for ignored entries, and Files does not show the Git state of each file and its containing folders.

## Desired State

Developers can follow current work, find permitted files regardless of Git ignore rules and see where changes are concentrated without repeatedly refreshing or losing their place.

## Problem Boundary

The problem concerns the workspace being viewed, including a plain folder, visible worktree summaries and the current Host location. It does not concern discovering changes that exist only on a remote Git server, browsing protected files, or rewriting the contents of fixed historical revisions.

## Assumptions

No incident frequency or measured time lost per review is available. The impact reflects the reported workflow rather than measured failure rates.

## Open Questions

None about the problem or its audience.
