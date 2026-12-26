# Idea: First-Class Projects and Project-Scoped Git Worktrees in Web Workbench

> **Status:** Approved requirements and conceptual UI mockup. Ready for critical scenarios and technical design.

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context and Problem

See [problem.md](problem.md) for the observed problem (`PRM.01`, `PRB.01`-`PRB.04`), evidence, impact, and boundaries.

## Goal

1. Elevate projects to lightweight first-class persisted entities in Subfleet so operators can add, configure (worktrees and default setup script), and retain access to projects even at zero active chats, cleanly separating project configuration from chat creation.
2. Enable operators to create, initialize, reuse, and safely retire isolated Git worktrees within a project directly from Web Workbench, starting from up-to-date remote branches, remote-only branches, or local branches without manually selecting filesystem directories for each chat.
3. Keep project-level navigation clean and readable by preserving single-level project grouping (`Project -> Chat`) with clear per-chat branch visibility while strictly isolating ephemeral agent-created worktrees from operator worktree lists and recent project choices.
4. Support sharing one worktree across multiple chats (and explicitly importing user-created external worktrees) with clear safety boundaries protecting active work, uncommitted files, main checkouts, external directories, and read-only historical chat transcripts.

## Affected Scenarios

- Adding a host repository or directory explicitly as a registered project (or opening a new folder on the fly), retaining access to it in the sidebar even when it has zero active chats, configuring its project settings, and removing an unused project from Subfleet without touching files on disk.
- Starting a managed chat cleanly in **New chat** (without mixing project setup or worktree management into chat creation): in a Git project's main checkout, in a newly provisioned managed worktree (new branch from remote or local base, or direct checkout of an existing remote-only or local branch), or in an already-registered worktree.
- Refreshing remote Git references and handling stale local branches, already-checked-out branch conflicts, local-only repositories with no remote, and offline fetch failures during chat launch.
- Automatically initializing newly created managed worktrees via the project's multiline shell setup script configured in **Project settings -> Setup script** (with an optional toggle to skip running it on a specific launch).
- Explicitly importing a user-created external Git worktree inside **Project settings -> Worktrees** while keeping ephemeral agent and delegated-subagent worktrees invisible in project worktree lists and recent project directories.
- Identifying each chat's branch in the sidebar and header, filtering chats by checkout/worktree, and launching a second chat (for example, an independent review) in the same worktree.
- Inspecting changes of a worktree chat and its delegated subagents' temporary checkouts in the **Changes** panel without hardcoded `"Main repo"` labels or duplicate checkout entries.
- Managing a project's worktrees in **Project settings -> Worktrees** (inspecting dirty/unpushed/merged/running state, forgetting external worktrees, and safely removing finished managed worktrees from disk) while keeping historical chats readable.

## Scope and Non-Scope

### In Scope

- Lightweight first-class persisted project registry in SQLite: explicit **Add project** action in the sidebar, automatic project registration when launching a chat for an unregistered external CLI project, keeping explicitly added or worktree-bearing projects visible in the sidebar at zero active chats (while keeping ephemeral ad-hoc external CLI folders from cluttering the sidebar once their chats are archived/deleted), and explicit **Remove project** without touching repository files on disk.
- Clear role separation across three distinct, non-overlapping dialogs with zero cross-dialog jumps:
  - **Add project**: pick a host folder to register a project.
  - **Project settings** (`Worktrees` | `Setup script` tabs, opened from the project menu): inspect/import/forget/remove worktrees and edit the project's multiline shell **Setup script**.
  - **New chat**: pure chat launcher (`Main checkout`, `New worktree`, `Existing`) with no worktree management, no external import, and no script editor.
- First-class durable worktree registry per Git project distinguishing `managed` worktrees (created by Subfleet inside a configured storage root outside the repository) from `external` (explicitly imported) worktrees, supporting N chats per worktree.
- Automatic managed worktree directory placement under a configurable daemon root (defaulting under the daemon's state directory) with unique path suffixes so external coding CLIs never inherit another deleted worktree's path-keyed conversation history.
- Streamlined, spatially stable **New chat** launch flow for Git projects:
  - Static project identity in the header, with a single workspace mode selector (`Main checkout`, `New worktree`, `Existing`) for Git projects.
  - Searchable grouped branch picker (`Remote` branches above `Local` branches, including remote-only branches without local counterparts), defaulting to the remote default branch when a remote exists, with automatic bounded remote refresh and a quiet manual refresh (`↻`) trigger.
  - Non-tracking branch creation by default (optional custom branch name, auto-generated when blank), stale-local-base warning with one-click remote switch, optional direct-checkout toggle for non-default branches (automatically creating local tracking branches for remote-only refs), upfront conflict handling with shortcuts when a branch is already checked out elsewhere, and a single `Run project setup script` toggle when the project has a setup script configured.
  - Clean `Existing` picker listing ready registered worktrees for the project.
- Asynchronous worktree creation and one-time initialization via the project's multiline shell **Setup script** configured in **Project settings -> Setup script** (with environment variables exposing main checkout path, new worktree path, branch, and project name), run directly without multi-user trust-approval dialogs.
- On-demand **Import external worktree** discovery inside **Project settings -> Worktrees** scanning current Git worktrees while filtering out main checkouts, bare/prunable entries, detached HEADs, already-registered checkouts, and known agent scratch locations.
- Single-level `Project -> Chat` sidebar cards with a dedicated full-width branch line on linked-worktree cards (omitted on main-checkout cards), branch-aware search, checkout/worktree filter in **Filters**, quick **New chat in this worktree** actions, and **Project settings** access from project menus.
- Clean **Changes** panel checkout labeling (returning to the chat's actual checkout label instead of hardcoded `"Main repo"`) and deduplicated **Subagent checkouts** / **Removed subagent checkouts** sections; exclusion of deleted directories and delegated subagent paths from recent project lists.
- Guarded managed-worktree removal in **Project settings -> Worktrees** (blocking on main/external checkouts and active chats/subagents, requiring explicit confirmation for uncommitted changes, preserving local branches by default with opt-in deletion only for merged branches, targeted Git worktree unregistration without global `git worktree prune`) and read-only historical chat presentation after disk removal with a `New chat on <branch>` shortcut.
- Real-time synchronization of project, worktree list, and status updates across open Web Workbench tabs.
- Conceptual interactive mockup ([mockup.html](mockup.html)) illustrating the new project and worktree flows, visual hierarchy, and spatial stability (conceptual reference only; implementation preserves the live Web Workbench chrome, UI guidelines, and compatibility with `RM20` launch controls and `RM31` work stages).

### Out of Scope

- Multi-repository composite worktree containers spanning multiple Git repositories.
- Automated background disk reclamation ("parking") or in-place recreation of deleted worktree directories to resume old chats.
- Hosted Git PR/MR creation, review, or merging, or automated local branch merging/rebasing into the main checkout.
- Automatic branch switching inside the main checkout when launching a chat, or migrating an existing chat between worktrees.
- Per-chat customization/editing of setup scripts inside **New chat** (setup scripts are a project-level attribute owned by **Project settings**).
- Nested `Project -> Worktree -> Chat` sidebar trees or background scanning/inbox banners for external worktrees.
- Multi-user script-trust approval dialogs or hash-pinning workflows.
- Repository-local configuration files (such as `.worktreeinclude` or `.subfleet/worktree-setup.sh`) and pre-removal cleanup scripts.
- Global libraries of reusable predefined worktree setup script templates (deferred to user-managed Web Workbench configuration in [RM33](../web-workbench-configuration/problem.md)).
- Changes to MCP tool contracts for agent delegation.

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Explicit per-project worktree registry, live branch sync, and storage root):**
  - The daemon maintains a durable registry of explicit linked worktrees per Git project, recording immutable worktree identity, project association, canonical path, ownership (`managed` vs. `external`), creation base reference, and lifecycle state (`creating`, `ready`, `removed`).
  - A registered worktree's identity is anchored to its immutable ID and canonical directory path rather than a frozen branch name. Its displayed branch reflects the directory's current Git `HEAD`, so renaming or switching branches via Git (for example, `git branch -m` before pushing a pull or merge request) updates Web Workbench automatically without breaking the directory path or chat history.
  - A single registered worktree may be shared by zero, one, or multiple concurrent or historical chats (N:1).
  - Managed worktrees are created automatically under a configured storage root outside the repository (defaulting under the daemon's state directory, overridable once in daemon configuration) using unique collision-safe directory names so deleted worktree paths are never reused by subsequent worktrees. Operators are never asked to choose a directory path when creating a worktree.
  - Ephemeral worktrees created by coding agents or delegated subagents are never added to the worktree registry and never appear in project worktree lists.

- [X] **FRQ.02 (Streamlined New chat workspace and branch selection):**
  - When **New chat** opens for a Git project, the dialog presents a single workspace mode selector with three choices: **Main checkout**, **New worktree**, and **Existing** (displaying the count of ready registered worktrees when non-zero). For non-Git directories, the workspace selector and worktree controls are omitted entirely.
  - Open **New chat** from a project or checkout. Its static header shows `New chat · <folder icon> <project name>` with no project selector or folder browser. Register new folders through **Add project**.
  - **Main checkout** starts the chat in the project's primary directory on its currently checked-out branch without modifying or switching branches.
  - **New worktree** provides:
    1. A bounded, searchable grouped branch picker displaying **Remote** branches (including remote-only branches that have no local branch) above **Local** branches, defaulting to the repository's remote default branch when a remote is configured (or the local default branch in repositories with no remote).
    2. Automatic remote refresh when creating from a remote reference (plus a quiet on-demand refresh icon `↻` beside the picker to discover newly pushed remote branches without closing the modal). In repositories with no remote, remote groups, refresh controls, and remote hints are omitted. If a remote fetch fails (for example, offline or authentication error), the real error is shown clearly with a retry option while still allowing creation from cached references.
    3. Creating a new branch (default behavior) with an optional **New branch name** input (operators enter their target PR/MR branch name immediately when publishing, or leave it blank to auto-generate a short local branch name such as `wt/<short-id>` with an optional prefix in daemon configuration) and non-tracking branch creation (`--no-track`) when branching off a remote reference so pushing the new branch does not target the base branch.
    4. A calm non-blocking warning with a one-click switch to the corresponding remote reference whenever the operator explicitly selects a local base branch that is behind its upstream.
    5. A single optional direct-checkout checkbox (`Check out <branch> directly`) for non-default branches: when checked, remote-only branches create a matching local tracking branch in the new worktree, local unattached branches are checked out directly, and branches already checked out elsewhere block broken creation upfront with direct shortcuts to use the main checkout, use an already-registered worktree, or create a new branch instead (and when occupied by an unregistered external worktree, display its path with guidance to import it via **Project settings -> Worktrees** without mutating worktrees or leaving **New chat**).
    6. When the selected project has a saved setup script, a single quiet `Run project setup script` checkbox (checked by default so operators can skip it for a one-off worktree without modifying project settings; omitted when the project has no setup script). **New chat** contains no script editor.
  - **Existing** presents a clean selectable list of the project's ready registered worktrees (searchable when large) showing branch, path, `External` badge when imported, chat count, and running count, with no worktree management or external import controls inside **New chat**.

- [X] **FRQ.03 (Asynchronous worktree provisioning and project setup scripts):**
  - Creating a managed worktree (including remote fetch, Git checkout, and optional setup script execution) runs asynchronously without blocking unrelated daemon requests, reports progress, and cleans up partial directories/registrations if creation fails.
  - Each Git project may define an optional default multiline shell **Setup script** exclusively inside **Project settings -> Setup script** (persisted per project in Subfleet's database, without adding any Subfleet files to the repository).
  - Unless unchecked during launch, the project's setup script executes directly in the new managed worktree directory without a trust-approval prompt, with environment variables providing the main checkout path (`SUBFLEET_ROOT_PATH`), new worktree directory (`SUBFLEET_WORKTREE_PATH`), branch name (`SUBFLEET_BRANCH`), and project name (`SUBFLEET_PROJECT_NAME`) so operators can copy untracked local files (such as `.env`, `.pi`, `.vscode`) and run build or dependency commands in one script, surfacing complete error output on failure.

- [X] **FRQ.04 (On-demand import of external worktrees and clean recent directory choices):**
  - Triggering **Import external worktree** inside **Project settings -> Worktrees** runs an on-demand inspection of the repository's linked Git worktrees and lists only candidate worktrees that are not the main checkout, not bare or prunable, not detached HEAD, not already registered in Subfleet, and not under known agent scratch directories (for example, `.claude/worktrees`).
  - Importing registers the chosen checkout with `external` ownership so operators can start chats in it while Subfleet guarantees it will never remove that directory from disk.
  - Recent folder choices in **Add project** exclude directories that no longer exist on disk and exclude working directories originating only from delegated subagent sessions.

- [X] **FRQ.05 (Worktree visibility, filtering, and multi-chat navigation in Web Workbench):**
  - **Chats** and **Archive** always group chats by project, without nested worktree sections. **Sort projects** selects **Projects: Latest chat** (default; newest matching creation first, then visible empty projects) or **Projects: A–Z**. The choice is saved in browser preferences.
  - The active sidebar's top row contains only **Search chats** and **Add project**. Project header `+` and `⋮` actions stay visible at rest in quiet ghost styling, without moving names or status indicators on hover.
  - Within each project, chats sort by creation time descending (chat ID descending on ties). Cards show only creation date and time, with seconds in the tooltip; subagent timing is unchanged (see [UI timing guidelines](../../../guidelines/ui-time-and-metadata.md)).
  - Chat cards running in a linked worktree render the worktree's branch name on its own dedicated full-width line below the title (never sharing a line with work stage chips or active MCP workflow badges), with full branch and path in the hover tooltip. Main-checkout chats omit redundant checkout tags.
  - Chat text search matches worktree branch names in addition to chat titles and project names; the collapsible **Filters** drawer adds a checkout/worktree filter (`All checkouts`, `Main checkout only`, or a specific project worktree).
  - Open chat headers show linked-worktree branch text as non-interactive metadata with a full branch and path tooltip. The branch is struck through when the worktree is removed, with no chat count. The header `+` and chat card overflow menu open the launcher with the same target: **New chat** for the project folder or **New chat in this worktree** for a registered linked worktree. Project header overflow menus provide **Project settings**.

- [X] **FRQ.06 (Accurate Review panel checkout labeling and subagent checkout deduplication):**
  - The **Changes** panel displays the active chat's checkout branch and path accurately for both main-checkout and linked-worktree chats.
  - Ephemeral checkouts created by delegated subagents appear only within the owning chat's **Changes** panel under **Subagent checkouts** (deduplicated by checkout root rather than repeated per subagent session) and collapsible **Removed subagent checkouts** once deleted on disk.
  - Navigating back from an inspected subagent checkout to the root chat's checkout displays the root chat's actual branch/checkout label rather than hardcoding `"Main repo"`.

- [X] **FRQ.07 (Project settings, guarded worktree removal, and read-only historical chats):**
  - **Project settings** provides two focused tabs without cross-dialog links back to **New chat**:
    1. **Worktrees** tab: displays the project's main checkout (pinned first, without any deletion control) and all ready registered managed and imported worktrees with branch, path, ownership (`External` badge only on imported checkouts), chat count, active running count, merged state, and working-tree status (`Clean` or modified/untracked/unpushed counts), plus inline **Import external worktree**, **Remove** (managed), and **Forget** (external) actions.
    2. **Setup script** tab: dedicated multiline shell script editor for the project's default worktree setup script with documented environment variables and explicit save.
  - Archiving a chat or project (including background auto-archiving under `RM32`) and permanently deleting a project (**Delete project permanently**) remain strictly Subfleet database operations and never remove worktree directories or Git branches on disk. Permanently deleting a chat (**Delete permanently**) also defaults to database-only deletion, except that when the deleted chat is the last chat (active or archived) in a present **managed** worktree, the confirmation modal offers an opt-in checkbox (unchecked by default) to also remove that managed worktree from disk using the same Git safety checks and merged-branch opt-in as **Project settings -> Worktrees**; shared worktrees, external worktrees, and main checkouts retain the existing database-only confirmation.
  - Removing a **managed** worktree from disk enforces all of the following guards:
    1. Main checkouts and `external` (imported) worktrees cannot be removed from disk; `external` worktrees offer only **Forget**, which removes the registry entry without modifying files or Git state.
    2. Removal is blocked whenever any chat or delegated subagent is actively running in that worktree, directing the operator to stop active work first.
    3. Preflight cleanliness checks detect modified tracked files, untracked non-ignored files, dirty submodules, and unpushed commits; when uncommitted tracked/untracked files or dirty submodules exist, explicit operator acknowledgment is required before discarding them (ignored local files such as copied `.env` or build outputs are deleted with the directory as in standard Git, accompanied by a quiet informational reminder in the confirmation dialog).
    4. The local Git branch is preserved by default; an explicit opt-in checkbox to delete the branch is offered only when the branch is verified merged into its base/default branch (never deleting protected default branches).
    5. Git worktree unregistration targets only the removed worktree without invoking global `git worktree prune`.
  - When a chat's worktree directory has been removed (via Subfleet or externally on disk), the chat remains readable in Web Workbench with message submission disabled, a calm inline notice explaining that the directory was removed, and a **New chat on `<branch>`** shortcut when the local branch still exists (without attempting in-place worktree recreation).

- [X] **FRQ.08 (Live multi-tab synchronization):**
  - Adding, updating, or removing a project and creating, importing, removing, or forgetting a worktree updates all open Web Workbench tabs in real time without manual refresh.

- [X] **FRQ.09 (First-class persisted projects and zero-chat sidebar persistence):**
  - Subfleet persists registered projects as first-class records keyed by canonical project identity (`project_key`), storing display name, root path, Git metadata, setup script, and registration status; existing chats backfill project records automatically on upgrade.
  - Operators can register a host directory explicitly through **Add project** in the **Chats** sidebar without first starting a chat, or register an unregistered external CLI project automatically by starting a managed chat in it.
  - Explicitly registered projects and any project with ready registered worktrees remain visible in the **Chats** sidebar under either sort even when they have zero active chats, keeping their `+` new-chat trigger and **Project settings** accessible after archiving or deleting chats (including under `RM32` auto-archiving). Ad-hoc external CLI folders that were not explicitly registered and have no registered worktrees or saved setup script disappear from the active sidebar once they have no active chats.
  - Operators can remove an unused project from Subfleet via **Remove project** (or **Delete project permanently** when chats exist) without touching repository files on disk; removal is blocked while managed worktrees remain on disk so managed worktrees are never orphaned out of UI reach.

### Non-Functional Requirements

- [X] **NRQ.01 (Spatial stability and control uniformity across modals):**
  - **New chat** is top-anchored and grows to fit its contents. Switching modes does not move its header, Orchestrator controls, or mode tabs. **Main checkout** and non-Git folders leave no reserved workspace void; **New branch name** stays in place but disabled during direct checkout.
  - **Project settings** keeps its top anchor and stable tab/sub-view geometry.
  - Scrollable sidebar and dialog lists use thin scrollbars with transparent tracks and rounded thumbs in both themes.
  - All form inputs, selectors, and segmented controls maintain consistent control height and visual alignment.

- [X] **NRQ.02 (Scale resilience and visual consistency):**
  - Branch pickers, existing-worktree pickers, checkout filters, and **Project settings -> Worktrees** use bounded heights with instant search so navigation remains usable with 20+ worktrees and 100+ remote branches.
  - All new UI surfaces follow [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) and [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md). [mockup.html](mockup.html) is a conceptual reference for worktree flows and spatial stability; implementation adapts cleanly to the live Web Workbench chrome and remains compatible with `RM20` launch controls and `RM31` work stages.

- [X] **NRQ.03 (Filesystem safety boundary and contract verification):**
  - Disk deletion of managed worktrees verifies both linked-worktree Git registration and canonical containment inside the configured worktree storage root, refusing any deletion outside that boundary.
  - All new or modified daemon HTTP endpoints and live-stream payloads are specified in the project's API contract and covered by unit, integration, and end-to-end tests.

## Justification of Requirements

- `FRQ.09` eliminates `PRM.01 / PRB.04` by giving projects a durable persisted identity, explicit `Add project`, zero-chat sidebar persistence for registered/worktree-bearing projects, and a dedicated **Project settings** home decoupled from **New chat**.
- `FRQ.01`, `FRQ.02`, and `FRQ.03` eliminate `PRM.01 / PRB.01` by providing one-step, automatic-path worktree provisioning from up-to-date remote or local branches with a direct project-level multiline setup script (handling local file copies and build commands via environment variables) and no manual directory picking.
- `FRQ.05` and `FRQ.06` eliminate `PRM.01 / PRB.02` by giving every linked-worktree chat an unobstructed branch line in the single-level sidebar, checkout filtering, one-click multi-chat launch inside an existing worktree, and accurate checkout labeling in **Changes**.
- `FRQ.01`, `FRQ.04`, `FRQ.06`, and `FRQ.07` eliminate `PRM.01 / PRB.03` by strictly separating managed, imported, and ephemeral agent worktrees, keeping recent lists clean, guarding disk cleanup, and keeping removed-worktree chats readable.
- `FRQ.08` and `NRQ.01`-`NRQ.03` guarantee predictable multi-tab behavior, zero-jump modal ergonomics, scale resilience, and filesystem safety.

## Critical Scenarios

Detailed end-to-end verification scenarios will be formalized in `scenarios.md` once these requirements are approved. Core verification coverage includes:

- **SCN.01:** Adding a new Git repository via **Add project**, configuring its multiline setup script in **Project settings -> Setup script** before any chat exists, and creating a managed worktree from `origin/<default>` when local default is behind (running the setup script with `SUBFLEET_ROOT_PATH`/`SUBFLEET_WORKTREE_PATH` and starting a chat with `--no-track`).
- **SCN.02:** Checking out a remote-only branch (`origin/feat/...`) directly into a new managed worktree (creating a local tracking branch) and handling an already-checked-out branch conflict upfront.
- **SCN.03:** Starting a second chat inside an existing managed worktree and confirming N:1 sharing, dedicated branch display in the sidebar, and active-work blocking on removal.
- **SCN.04:** Ephemeral subagent worktree creation and cleanup staying invisible in project worktree lists and recent directories while appearing deduplicated under **Changes -> Subagent checkouts** and **Removed subagent checkouts**.
- **SCN.05:** On-demand import of an external user worktree inside **Project settings -> Worktrees** (filtering out agent scratch and detached checkouts) and verifying **Forget** leaves disk and Git untouched.
- **SCN.06:** Archiving or deleting all chats in a project while managed worktrees remain on disk (project stays reachable in the sidebar and blocks project removal until managed worktrees are removed), followed by guarded managed-worktree removal transitioning historical chats cleanly into read-only mode with `New chat on <branch>`.
- **SCN.07:** Non-Git directory and local-only Git repository (no remote) omitting inapplicable controls while preserving zero-jump **New chat** and **Project settings** geometry.

## Open Questions

No open questions.

## Technical Supplement

- Storage & schema: introduce durable `projects` and `worktrees` tables in SQLite (with an index on `git_common_dir` / `project_key`), backfill `projects` from existing `orchestrators`, and link top-level `orchestrators` to optional `worktree_id`, while preserving existing `projectid.Key` grouping.
- API & live updates: extend `api/operator/main.tsp` (and regenerate Go/TS contracts via `task generate`) for project registration/settings/removal, project worktree listing, async provisioning/import/removal/forget, repository ref discovery/fetch, and SSE notifications; coordinate with planned `RM20` extensions to `WebLaunchOptions` and `WebCreateTask`.
- Git execution: run Git commands via `internal/infra/projectdir` (or dedicated worktree Git adapter) with stripped `GIT_*` environment variables, `GIT_OPTIONAL_LOCKS=0`, `LC_ALL=C`, `--no-track`, and targeted worktree unregistration.

## References

- [Problem Statement](problem.md)
- [Glossary](terms.md)
- [Interactive UI Mockup](mockup.html) (conceptual reference for worktree flows and spatial stability; preserve live Web Workbench chrome and guidelines during implementation)
- [Web Workbench PRD](../web-workbench/prd.md)
- [Web Workbench Chat Archive and Delete PRD](../web-workbench-chat-archive-delete/prd.md)
- [Web Workbench Launch Controls PRD (RM20)](../web-workbench-launch-controls-and-workflow-descriptions/prd.md)
- [Web Workbench Work Stages PRD (RM31)](../web-workbench-work-stages/prd.md)
- [Web Workbench Configuration Problem Statement (RM33)](../web-workbench-configuration/problem.md)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
