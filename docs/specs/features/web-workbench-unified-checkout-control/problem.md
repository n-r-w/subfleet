# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), the [Web Workbench glossary](../web-workbench/terms.md), the [Web Workbench worktrees glossary](../web-workbench-worktrees/terms.md), and [Project Workspace terminology](../web-workbench-project-workspace/terms.md).

## Context

In Subfleet Web Workbench, operators work on Git repositories through a chat's right Inspector (**Activity**, **Changes**, **Files**, **Terminal**) and through **Project View** (**Changes**, **Files**, **Terminal**). Alongside creating worktrees upfront through **New chat**, operators regularly start chats or subagents in the main checkout and ask them to create isolated linked Git worktrees on the fly (for example, under `/tmp/...`), or create linked worktrees directly with Git outside Subfleet.

When work happens across several linked worktrees and local branches of the same repository, operators rely on Web Workbench to inspect what changed in each worktree, browse its files, run shell commands inside it, and see what was committed relative to their local baseline.

## Observed Problem

- **PRM.01**: Operators cannot consistently see, switch to, or inspect live linked Git worktrees across Web Workbench, and receive misleading context about what a worktree's changes represent.
  - **PRB.01**: Unregistered live worktrees created during work are not visible in checkout switchers unless manually imported into the project. Scenario: An operator starts a chat or delegated subagents on the main checkout and asks them to create separate linked Git worktrees and work there, or creates a linked worktree directly in Git and wants to inspect it from the chat or Project View. Step where it breaks now and why: Worktrees created after a chat or subagent has started do not appear in the chat's checkout switcher unless a later subagent happens to be launched directly in that folder; Project View lists only worktrees already added to the project (created via Subfleet or manually imported). Examples: Running two parallel agents from `master` that each create a worktree under `/tmp/subfleet-...` leaves their newly created files and edits unreachable in Web Workbench unless the operator leaves the task and manually imports each worktree in project settings.
  - **PRB.02**: Switching to another checkout inside a chat affects only **Changes**, leaving **Files** and **Terminal** pointing at different directories without showing the selected checkout context. Scenario: While inspecting a chat, an operator switches to a linked worktree to review diffs, inspect surrounding files, and run commands in a terminal in that same worktree. Step where it breaks now and why: Selecting a worktree switches only the **Changes** tab; moving to **Files** still shows the chat's original launch directory, moving to **Terminal** still opens shells in the active conversation's or subagent's launch directory, and the selected checkout label and return link disappear outside **Changes**. Examples: Switching **Changes** from `master` to a worktree branch, then opening **Files** to inspect newly written documents or opening **Terminal** to run tests, silently browses and executes in `master` instead of the selected worktree.
  - **PRB.03**: Viewing a linked worktree used by multiple subagent sessions of the same chat shows a permanent warning that falsely implies external changes are mixed into the worktree. Scenario: An operator selects a linked worktree in **Changes** where two or more subagents of the same chat ran, including read-only sessions or a clean worktree with zero uncommitted edits. Step where it breaks now and why: The **Changes** header displays `Shared worktree · Includes changes by others.` whenever more than one session of the chat used that worktree, even when the working tree is clean and no other task or person touched it, while the switcher already operates on whole worktrees and shows the session count (`×N`). Examples: Selecting a clean worktree where two read-only audit sessions ran shows `Shared worktree · Includes changes by others.` directly above an unrelated committed file, making it look as though another task's changes bled into the worktree.

- **PRM.02**: Committed-change comparisons on branches and worktrees without a Subfleet-recorded creation base default to comparing against the remote default branch instead of the operator's local baseline, surfacing unrelated commits from the local default branch.
  - **PRB.04**: Opening **Changes** on a branch or worktree branched from a local default branch that has unpushed commits shows those unrelated commits as changes of the new branch. Scenario: An operator has unpushed local commits on the local default branch (for example, `master`), creates a new branch or linked worktree from that local base (directly or via an agent), and opens **Changes** to see what changed in that branch. Step where it breaks now and why: Whenever a checkout has no Subfleet-recorded creation base (unregistered worktrees, imported external worktrees, and non-default branches in the main checkout), **Changes** defaults `Committed` comparisons to the remote default branch (`origin/master`) rather than the local default branch (`master`). Examples: Creating `refactor/rm26-execution` from local `master` while local `master` has one unpushed commit (`docs(rm68)`) causes the untouched worktree to show that unrelated RM68 commit under `Committed` until the operator manually switches the comparison base to `master` or pushes `master`.

## Affected Audience

Subfleet operators working in Git repositories through Web Workbench, especially when running parallel chats, orchestrators, or subagents across multiple linked worktrees and local branches.

## Evidence

- Observed in Web Workbench on repository `subfleet-go` with local `master` one unpushed commit (`docs(rm68)`) ahead of `origin/master` and two agent-created worktrees under `/tmp/subfleet-...`:
  - `/tmp/subfleet-rm26-exec-refactor` (`refactor/rm26-execution`) had zero uncommitted edits and zero commits ahead of local `master`, yet switching to it in **Changes** showed `Shared worktree · Includes changes by others.` in the header and listed the unrelated RM68 `proposal.md` commit under `Committed` against `origin/master`.
  - `/tmp/subfleet-iss60-nav-history` (`fix/iss60-navigation-history`) contained newly written specification files on disk, yet remained absent from Project View and unreachable without manual import in project settings.
- In Chat view, switching a worktree in **Changes** leaves **Files** displaying the chat's initial working directory and **Terminal** opening shells in the active chat or subagent launch directory, with no active checkout indicator visible on **Files** or **Terminal**.
- In Project View, the checkout switcher and worktrees list display only the main checkout and explicitly registered (managed or imported) worktrees; live worktrees created via Git outside Subfleet appear only after manually opening the import flow in project settings.

## Impact

- **PRM.01**: **HIGH**. Operators cannot inspect or verify work done in agent-created or ad-hoc linked worktrees without interrupting their workflow to import each worktree manually, risk reading files or running shell commands in the wrong checkout when switching between **Changes**, **Files**, and **Terminal**, and are misled by false warnings about changes from others.
- **PRM.02**: **MEDIUM**. Operators reviewing new worktrees or local feature branches encounter unrelated commits from the local default branch in `Committed` diffs, creating confusion about what the branch or agent actually changed and requiring manual base overrides on every branch.

## Current State

- In Chat view, the checkout switcher exists only inside **Changes**, shows only linked worktrees where subagents of that chat were launched, and changes only **Changes** while **Files** and **Terminal** stay on different directories without displaying the selected checkout context.
- In Project View, **Changes**, **Files**, and **Terminal** switch together, but only across the main checkout and worktrees explicitly added to the project (managed or manually imported); other live worktrees of the repository remain hidden unless manually imported.
- Selecting a linked worktree used by multiple sessions of the same chat displays `Shared worktree · Includes changes by others.` in **Changes**, even when the worktree has no edits.
- For any checkout without a Subfleet-recorded creation base, **Changes** compares `Committed` changes against the remote default branch (`origin/master`) by default rather than the local default branch (`master`).

## Desired State

Operators in Web Workbench can see and switch to any live linked Git worktree of the active repository from both a chat's Inspector and Project View without manually importing it first. Switching checkouts keeps **Changes**, **Files**, and **Terminal** aligned on the same active checkout with clear, persistent checkout orientation across those tabs, without misleading shared-worktree warnings. When viewing committed changes on a branch or worktree without an explicit override, **Changes** compares against the operator's local baseline so only that branch's own commits appear, while still letting operators see unpushed local commits when inspecting the default branch itself and compare manually against any local or remote ref.

## Problem Boundary

Covered:
- Operators inspecting and working across the main checkout, linked Git worktrees (managed, imported, and unregistered live worktrees), and local branches of a single Git repository in Web Workbench's Chat Inspector (**Changes**, **Files**, **Terminal**) and Project View.
- Misleading checkout attribution notices and inaccurate default committed-change baselines observed while reviewing those checkouts.

Not covered:
- Multi-repository workspaces spanning more than one Git repository.
- Creating or managing Git worktrees from agents, or deleting unregistered or externally created worktrees from disk.
- Automated Git merge, rebase, or remote synchronization workflows.

## Assumptions

No unverified assumptions affect whether the observed problems exist or their severity.

## Open Questions

None.
