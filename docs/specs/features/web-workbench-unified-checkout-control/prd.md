# Idea: Unified Live Worktree Control and Local-First Diff Baselines in Web Workbench

> **Status:** Approved requirements and Target UI mockup.

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), [Web Workbench glossary](../web-workbench/terms.md), [Web Workbench worktrees glossary](../web-workbench-worktrees/terms.md), and [Project Workspace terminology](../web-workbench-project-workspace/terms.md).

## Context and Problem

See [problem.md](problem.md) for the observed problems (`PRM.01`, `PRM.02`; `PRB.01`-`PRB.04`), evidence, impact, and problem boundary.

## Goal

1. Give operators immediate, zero-import visibility and 1-click switching across all live linked Git worktrees of the active repository in both Chat view and Project View.
2. Unify checkout switching across all checkout-scoped Inspector tabs (**Changes**, **Files**, and **Terminal**) with persistent, unmistakable checkout orientation and zero misleading shared-worktree warnings.
3. Align default `Committed` comparison baselines with the operator's local workflow so branches and worktrees without a Subfleet-recorded creation base compare against the local default branch while the default branch itself still compares against its remote counterpart.

## Affected Scenarios

- Launching a chat or parallel subagents from the main checkout where agents create linked Git worktrees on the fly (for example, under `/tmp/...`) and immediately inspecting their diffs, files, and shells from the chat's Inspector or Project View without manual import.
- Switching between the chat checkout, subagent worktrees, registered project worktrees, and unregistered live worktrees while moving across **Changes**, **Files** (including file previews, editing, Git blame, code navigation, and **Show in Files** / **Open in Files**), and **Terminal** in the same worktree.
- Drilling into a subagent transcript that ran in a separate linked worktree and inspecting its changes, files, and terminal together, or explicitly choosing a different checkout without losing context.
- Reviewing a clean or multi-session worktree without false alarms implying external changes leaked into the checkout.
- Recovering cleanly when an agent or external Git command deletes an unregistered worktree on disk while the operator is inspecting it.
- Inspecting committed changes on a newly created worktree or feature branch while the local default branch has unpushed commits, and inspecting unpushed commits on the local default branch itself.

## Scope and Non-Scope

### In Scope

- Live discovery and deduplicated presentation of all live linked Git worktrees of the active repository (managed, imported, and unregistered live worktrees, including detached `HEAD` checkouts) in Chat Inspector and Project View checkout switchers, excluding bare/prunable entries and known CLI-agent internal scratch directories unless directly occupied by a chat subagent.
- Unified active checkout selection and a shared Inspector checkout context bar across **Changes**, **Files**, and **Terminal** in Chat view (omitted when no alternate worktrees exist and the chat's own checkout is active), including **Files > Project**, **Files > File system** working-directory shortcut, file preview/editing, Git blame, code navigation, **Show in Files** / **Open in Files**, **Terminal**, and live filesystem/Git refresh.
- Structured checkout grouping and live unregistered worktree visibility in Project View's header switcher and **Project settings -> Worktrees** (with click-to-inspect, path copy, and inline **Import** for eligible named-branch worktrees), while keeping **New chat -> Existing worktree** and sidebar checkout filters limited to registered worktrees.
- Removal of the `Shared worktree · Includes changes by others.` notice from **Changes** (superseding the shared-worktree notice clause in `web-workbench/prd.md` `FRQ.18`) while retaining factual `×N` session counts on subagent worktree entries in the switcher popover.
- Local-first default comparison base selection for `Committed` changes on branches and worktrees without a valid Subfleet-recorded creation base (revising the remote-default fallback in `web-workbench-git-operations/prd.md` `FRQ.02`), preserving valid recorded managed-worktree creation bases, manual per-checkout base overrides, and remote-targeted Hosted Review.
- Interactive [Target UI mockup](mockup.html) specifying Chat View and Project View checkout switching, unified Inspector context strip, Worktrees tab unregistered section, error/disappearance recovery, single-checkout quiet default, and responsive layouts in dark and light themes.

### Out of Scope

- Changing how agents or subagents create Git worktrees or adding new MCP worktree-creation tools.
- Deleting unregistered or imported external worktrees from disk or removing their Git branches from Subfleet.
- Automatically registering unregistered live worktrees in the project's durable worktree list, **New chat -> Existing worktree**, sidebar checkout filters, or recent folder choices.
- Multi-repository composite workspaces or automated Git merge, rebase, or push workflows.
- Replacing managed worktree provisioning, project setup scripts, or branch-creation flows in **New chat**.

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Live discovery of repository linked worktrees without manual import):** For any Git repository inspected in Chat view or Project View, discover all live linked Git worktrees attached to that repository on disk alongside the main checkout and registered (managed and imported) worktrees:
  - Exclude the main checkout from the linked list in Project View and in main-checkout chats (where it is already displayed separately as the main or chat root checkout); when a chat itself runs in a linked worktree, include the repository's main checkout under **Other worktrees** so the operator can inspect it as well. Exclude bare entries, prunable (missing on disk) entries, managed worktrees still being provisioned or undergoing removal/cleanup, and known CLI-agent internal scratch locations (such as `.claude/worktrees`, `.codex/worktrees`, `.cursor/worktrees`, `.opencode/worktrees`, and `.gemini/worktrees`) unless a delegated subagent of the active chat was launched in that directory.
  - Include live linked worktrees on a detached `HEAD`, displaying `Detached HEAD` alongside their abbreviated path.
  - Deduplicate entries by canonical checkout root path so the same worktree never appears more than once across switcher sections.
  - Never automatically register unregistered live worktrees into the project's persisted worktree list, recent directories, sidebar checkout filters, or **New chat -> Existing worktree**.

- [X] **FRQ.02 (Unified active checkout across Chat Inspector's checkout-scoped tabs):** In Chat view, one active checkout governs all three checkout-scoped Inspector tabs (**Changes**, **Files**, and **Terminal**) together while leaving **Activity** and the active chat conversation unchanged:
  - **Changes** shows Git status, diffs, commits, branch operations, Git actions, and Hosted Review for the active checkout.
  - **Files** in **Project** mode browses, searches, decorates with Git markers, opens, edits/saves, shows Git blame, and runs code navigation (definitions and references) against the active checkout; **Show in Files** and **Open in Files** target the active checkout; in **File system** mode, the jump-to-working-directory shortcut targets the active checkout.
  - **Terminal** lists and launches interactive shells in the active checkout's directory using the shared checkout-scoped terminal pool for that directory.
  - Drilling into a **Subagent Detail** transcript whose subagent ran in a different live linked worktree of the same repository defaults the active checkout to that subagent's worktree across all three tabs when no explicit Inspector checkout override is set (and returns to the chat checkout on exiting Subagent Detail unless an explicit override was selected). An explicit selection in the checkout switcher persists across **Changes**, **Files**, and **Terminal** until changed or returned to the chat checkout.

- [X] **FRQ.03 (Shared Inspector checkout context bar and switcher in Chat view):** In Chat view, display one compact checkout context bar directly above the content of **Changes**, **Files**, and **Terminal** (never on **Activity**):
  - Omit the bar completely when the repository has no alternate live worktrees and the chat's own checkout is active, preserving full vertical height for single-checkout chats.
  - When alternate live worktrees exist or an alternate checkout is active, display:
    - a leading `26×26px` `←` ghost icon button (`Back to <chat checkout>`) while inspecting an alternate checkout for 1-click return;
    - the active checkout's entity icon (project folder for main checkout, linked-worktree icon for linked worktrees) and branch label (or `Detached HEAD`), with its full path in the tooltip and a distinct subtle worktree tint while inspecting an alternate checkout;
    - a trailing worktree switcher button (worktree icon, total count of alternate live worktrees, and disclosure caret, highlighted when an alternate checkout is selected) that opens an in-place popover sized to the available viewport space below the trigger (without an artificial fixed pixel cap, scrolling internally only when items exceed available viewport height).
  - Inside the popover, show a checkmark on the active checkout, an inline branch/path filter input when 5 or more alternate checkouts exist, and clear grouped sections:
    1. **Chat checkout** (the chat's own checkout).
    2. **Subagent checkouts** (live linked worktrees used by subagents of the current chat, showing a `×N` session count badge when shared across multiple sessions of that chat).
    3. **Other worktrees** (remaining live linked worktrees of the repository not in the sections above).
    4. Collapsed **Removed subagent checkouts** disclosure at the bottom when removed subagent worktrees exist (showing a count badge only when more than 1 removed checkout exists, and retained below the **Changes** list when zero active alternate checkouts remain).
  - Remove the duplicate checkout switcher button and return link from inside the **Changes** panel header so **Changes** contains only checkout-local Git controls (branch picker using a neutral branch icon when the unified checkout bar is visible above it, refresh, checkout path, Git actions, comparison/scope controls, and file tree). When the selected checkout is missing or encounters an error, omit any duplicate branch heading inside **Changes** and keep the unified checkout bar visible and interactive above the contextual recovery message.

- [X] **FRQ.04 (Live unregistered worktrees in Project View and Project settings -> Worktrees):** In **Project View**, make all live linked worktrees of the Git repository (managed, imported, and unregistered live worktrees) inspectable without prior import:
  - Include unregistered live worktrees in the Project View header checkout switcher under clear grouping (**Main checkout**, **Registered worktrees** with `External` marker on imported worktrees, and **Unregistered worktrees** with abbreviated paths preserving distinguishing directory suffixes) with search filtering when the list grows, sizing the trigger wide enough for typical branch names when header space permits before compacting, sizing its open popover to available viewport height without an artificial fixed pixel cap, and switching **Changes**, **Files**, **Terminal**, and **Open in <Editor>** together on selection. Omit the Chat-style Inspector checkout bar in Project View because Project View's header switcher already owns checkout selection.
  - Display the active chat count in Project View header metadata only for the selected checkout when non-zero (attributing unbound active root chats matching an unregistered worktree's path to that worktree, and never displaying a project-wide total as though it belonged to a zero-chat worktree).
  - In **Project settings -> Worktrees**, display unregistered live worktrees in a separate **Unregistered worktrees** section below registered worktrees (with manual refresh), where each row supports clicking to select it as Project View's active checkout, copying its path (aligned vertically with registered row actions), and a quiet-chrome inline **Import** action (when eligible, i.e., checked out on a named branch) to register it as an `External` worktree without disk deletion controls. Importing the currently selected unregistered worktree keeps it selected seamlessly as it transitions into the registered section.
  - While an unregistered live worktree is selected in Project View, **Open in <Editor>** opens its host directory, and **New chat** opens chat creation for the project (labeled `New chat`) without presenting the unregistered worktree as a registered `Existing worktree`.

- [X] **FRQ.05 (Clean checkout switching, disappearance recovery, and live updates):**
  - Switching the active checkout in Chat Inspector or Project View runs unsaved-edit confirmation when an open editor has unsaved edits, closes any open diff, checkout-scoped file preview, or Hosted Review belonging to the previous checkout, and leaves the underlying conversation or project overview untouched.
  - When an unregistered live worktree disappears from disk while selected, display a clear contextual unavailable state in **Changes**, **Files**, and **Terminal**, mark any retained preview or diff out of date/unavailable, and keep the checkout switcher and 1-click return to the chat/main checkout functional without mutating Git or disk state.
  - Live filesystem and Git monitoring tracks the active checkout (including unregistered live worktrees) so file changes, Git decorations, diffs, and committed history update automatically.

- [X] **FRQ.06 (Retire misleading shared-worktree warning):** Remove the `Shared worktree · Includes changes by others.` notice from **Changes** completely (superseding `web-workbench/prd.md` `FRQ.18`'s shared-worktree warning). Keep the factual `×N` session count indicator on multi-session subagent worktree entries inside the checkout switcher popover.

- [X] **FRQ.07 (Local-first default comparison base for committed changes):** Revise default `Committed` comparison base resolution (revising `web-workbench-git-operations/prd.md` `FRQ.02`) when no valid manual operator override is active for the checkout and branch:
  1. If the checkout is a managed worktree with a valid Subfleet-recorded creation base that does not refer to the current checked-out local branch itself (for example, excluding an implicit self-reference created by direct local checkout), use that recorded creation base.
  2. Otherwise, if the active checkout is on a non-default branch or detached `HEAD`, prefer the repository's **local default branch** (matching the primary remote's default branch name when a remote exists, else `main` then `master`), falling back to the **remote default branch** only when no local default branch exists, and then to the first available local branch.
  3. Otherwise, when the active checkout is on the **local default branch itself**, prefer the **remote default branch** when a remote exists (so unpushed local commits remain visible under `Committed`), falling back to the local default branch in repositories without a remote.
  - Preserve manual comparison-base selection (`Compare to ...`) remembered per `(checkout root, branch)`, and keep Hosted Review (PR/MR) target resolution aligned with the remote tracking branch.

### Non-Functional Requirements

- [X] **NRQ.01 (Host safety and non-destructive boundary for unregistered worktrees):** Permit inspection, file browsing, editing, Git operations, and terminals on unregistered checkouts strictly when verified as live linked Git worktrees belonging to the active repository's Git common directory and passing existing protected-path checks. Never offer or execute disk deletion or Git worktree removal on unregistered or imported external worktrees.
- [X] **NRQ.02 (UI consistency, spatial stability, and responsive behavior):** Conform to `docs/guidelines/web-ui.md`, `docs/guidelines/ui-controls-and-navigation.md`, and `docs/guidelines/ui-time-and-metadata.md`: preserve single-checkout quiet default height, `26×26px` ghost icon conventions, viewport-fitted popovers without artificial fixed-height clipping, clear dark/light theme contrast, and full usability at desktop (`>= 920px`), narrow (`< 920px` overlay Inspector), and mobile (`390px`) widths.
- [X] **NRQ.03 (Resilient read degradation and responsiveness):** Live worktree discovery must not noticeably delay tab switching or single-checkout views; when a background refresh fails, keep the last usable checkout list visible with compact stale/retry recovery so checkout navigation remains usable.

## Justification of Requirements

- **FRQ.01, FRQ.04, NRQ.01**: Directly eliminate `PRM.01` / `PRB.01` by exposing unregistered live linked Git worktrees across both Chat Inspector and Project View without forcing manual import, while preserving registry cleanliness (`New chat -> Existing worktree`, sidebar filters) and non-destructive safety for external directories.
- **FRQ.02, FRQ.03, FRQ.05, NRQ.02, NRQ.03**: Directly eliminate `PRM.01` / `PRB.02` by unifying **Changes**, **Files**, and **Terminal** under one active checkout with a persistent, space-conscious Inspector context bar, synchronized center-stage inspections, live monitoring, and safe disappearance recovery.
- **FRQ.06**: Directly eliminates `PRM.01` / `PRB.03` by retiring the misleading `Shared worktree · Includes changes by others.` banner while preserving factual `×N` session counts in the switcher popover.
- **FRQ.07**: Directly eliminates `PRM.02` / `PRB.04` by defaulting branches and worktrees without a recorded creation base to compare against the local default branch while keeping unpushed local commits visible on the default branch itself and preserving Hosted Review remote targeting.

## Critical Scenarios

Detailed end-to-end verification scenarios will be formalized in `scenarios.md` once requirements and the mockup are approved. Core scenario coverage includes:

- **SCN.01 (Zero-import discovery of agent-created worktree in Chat and Project View):** Operator starts a chat on `master`; an agent creates `/tmp/subfleet-iss60-nav-history` (`fix/iss60-navigation-history`) and writes untracked files without launching a child subagent there. Both the Chat Inspector checkout switcher (`Other worktrees`) and Project View's header switcher and **Worktrees** tab show the worktree immediately without manual import, while **New chat -> Existing worktree** stays clean.
- **SCN.02 (Unified switching across Changes, Files, and Terminal):** Operator selects `/tmp/subfleet-iss60-nav-history` in Chat Inspector; **Changes** displays its 3 untracked files, **Files** displays its project tree with `U` markers and opens/edits a file from that worktree, **Show in Files** / **Open in Files** reveal the file in that worktree, **Terminal** opens a shell in `/tmp/subfleet-iss60-nav-history`, and the unified checkout bar keeps branch identity and `← Back to master` visible across all three tabs. Clicking `←` returns all three tabs to `master` and closes worktree-scoped diffs/previews.
- **SCN.03 (Subagent transcript drill-down vs explicit checkout override):** Operator on a `master` chat drills into a subagent transcript that ran in `/tmp/subfleet-rm26-exec-refactor`; all three checkout-scoped tabs default to that worktree, and clicking `←` in the Inspector checkout bar switches to `master` without leaving the transcript.
- **SCN.04 (No misleading shared-worktree warning):** Operator selects a clean subagent worktree used by 2 read-only subagent sessions (`×2` in popover); **Changes** displays no `Shared worktree · Includes changes by others.` banner.
- **SCN.05 (Local-first default comparison base):** With local `master` 1 unpushed commit ahead of `origin/master`, opening **Changes** on an untouched unregistered worktree branched from local `master` defaults to `All changes · master` with 0 committed changes; opening **Changes** on `master` itself defaults to `All changes · origin/master` showing the 1 unpushed commit; manual selection of `origin/master` on the branch is remembered per checkout/branch; Hosted Review still targets `origin/master`.
- **SCN.06 (Unregistered worktree disappears on disk while selected):** While the operator is inspecting an unregistered worktree across **Changes**, **Files**, or **Terminal**, an external `git worktree remove` deletes it; the active pane displays a clear unavailable state, retained previews are marked unavailable, and the unified checkout bar / switcher returns cleanly to `master` in 1 click.
- **SCN.07 (Single-checkout quiet default and responsive viewports):** On a repository with no alternate worktrees, the Chat Inspector renders no checkout context bar (`0px` extra height) and Project View omits the header checkout switcher; with multiple worktrees (including `>= 5` triggering inline search), dark/light themes and desktop/narrow/mobile layouts keep all controls reachable without clipping.
- **NRQ.01**: Covered by negative verification attempting path traversal or out-of-repo directories and confirming no disk deletion action is exposed or permitted for unregistered worktrees.
- **NRQ.03**: Covered by verifying transient read failure retains last navigable worktree entries with stale/retry recovery.

## Open Questions

None.

## Technical Supplement

- **Co-deployed Operator Web API boundary:** Embedded Web Workbench assets and the Go daemon ship inside one binary with no independent external consumers of `/api/v1/web/...`. Backward compatibility for internal Web API fields (such as `WebReviewWorkspace.shared`) and checkout selector query/body parameters is not required; contracts may evolve cleanly without legacy dual-mode adapters. Existing browser `localStorage` comparison-base memory keys (`subfleet.git.base:[root, branch]`) remain naturally compatible.

## References

- [Problem Statement](problem.md)
- [Unified Checkout Control Terminology](terms.md)
- [Interactive Target UI Mockup](mockup.html)
- [Web Workbench UI Guidelines](../../../guidelines/web-ui.md)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
- Related baseline feature specifications partially revised by this feature:
  - [Web Workbench PRD](../web-workbench/prd.md) (`FRQ.18`)
  - [Web Workbench Worktrees PRD](../web-workbench-worktrees/prd.md)
  - [Web Workbench Project Workspace PRD](../web-workbench-project-workspace/prd.md)
  - [Web Workbench Git Operations PRD](../web-workbench-git-operations/prd.md) (`FRQ.02`)
  - [Web Workbench Terminal Panel PRD](../web-workbench-terminal-panel/prd.md)
  - [Web Workbench Changes Checkout Switcher Proposal](../web-workbench-changes-checkout-switcher/proposal.md)
