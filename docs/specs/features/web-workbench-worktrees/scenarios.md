# Test scenarios for First-Class Projects and Project-Scoped Git Worktrees in Web Workbench

[Problem Statement](problem.md) · [Requirements](prd.md) · [Glossary](terms.md) · [Conceptual Mockup](mockup.html)

Each section identifies the primary requirement it verifies (`FRQ.NN` or `NRQ.NN`); related IDs note secondary coverage. Scenarios define observable end-to-end behavior across the daemon API, filesystem/Git state, and Web Workbench UI without prescribing internal implementation details. Examples illustrate expected outcomes rather than mandatory UI wording. Use the running product with local Git repositories and controlled remote bare repositories (no external network calls or real LLM provider keys) for acceptance.

## FRQ.09: Register, persist at zero chats, and safely remove first-class projects

Also covers FRQ.08.

Projects exist as durable entities independent of individual chats, stay reachable in the sidebar when registered or holding worktrees, and never strand managed worktrees on disk during removal.

### Scenario

**Actor:** Operator using Web Workbench (with an optional pre-existing database containing historical chats).

**Pre-conditions:**
- WHILE the daemon is running against a host filesystem containing Git repositories and plain non-Git directories, some already associated with historical chats and others not yet opened in Subfleet.

**Triggers:**
- WHEN the operator opens **Add project** from the **Chats** sidebar, selects a new Git repository not yet in Subfleet, and confirms registration.
- WHEN the operator launches a chat in a second previously unseen directory through **New chat**.
- WHEN an external CLI creates a session in a temporary ad-hoc directory with no registered worktrees or setup script, and that session is later archived or deleted.
- WHEN the operator archives or permanently deletes all active chats in a registered project (first with zero managed worktrees, and separately while a managed worktree still exists on disk).
- WHEN the operator triggers **Remove project** (or **Delete project permanently**) on an empty registered project and on a project that still has a managed worktree on disk.

**Shall:**
- Backfill project records automatically from pre-existing chats on upgrade so existing sidebar groups remain intact.
- Register the chosen folder via **Add project** immediately without creating a chat, display it in the **Chats** sidebar at zero chats with `+` and **Project settings** accessible, and mark already-added folders as added inside **Add project**.
- Register a previously unseen folder opened via **New chat** automatically as a project.
- Keep explicitly registered projects and projects with ready registered worktrees visible in the **Chats** sidebar under either project sort even at zero active chats, including after archiving all chats.
- Hide ad-hoc external CLI folders that were not explicitly registered and have no registered worktrees or saved setup script once they have no active chats.
- Allow removing an unused project from Subfleet without modifying or deleting any repository files on disk, and block project removal while any managed worktree remains on disk so managed worktrees cannot become unreachable.

### How to test
- Start a daemon with pre-existing chats in Repo A and verify Repo A appears as a registered project after upgrade.
- Click **Add project**, browse to Repo B, confirm `git` badge appears, register Repo B, and verify Repo B appears in the sidebar with zero chats and opens **Project settings** cleanly; reopen **Add project** and confirm Repo B is marked as already added and cannot be added twice.
- Archive all chats in Repo A (with one managed worktree present) and verify Repo A stays visible in the sidebar and refuses project removal until the managed worktree is removed.
- Remove the managed worktree in **Project settings -> Worktrees**, then remove Repo A from Subfleet and confirm Repo A disappears from the sidebar while Repo A's directory on disk remains untouched.
- Record an external session in a temporary directory without registering it or creating worktrees, archive it, and verify the temporary directory disappears from the active sidebar.

### Examples
- Input: Operator adds `~/dev/gamepult-back` via **Add project** before creating any chat. Expected: `gamepult-back` appears in the sidebar with `No chats yet`, **Project settings** opens `Worktrees` and `Setup script` tabs immediately, and files in `~/dev/gamepult-back` are untouched.
- Input: Operator attempts **Remove project** on `subfleet-go` while managed worktree `feat/worktree-ui` is still on disk. Expected: Removal is blocked with an explanation directing the operator to remove the managed worktree in **Project settings -> Worktrees** first.

## FRQ.01: Provision managed worktrees under configured storage root with unique paths and live branch sync

Also covers NRQ.03.

Managed worktrees are provisioned automatically under a configured storage root outside the repository with collision-free paths that are never reused after deletion, and displayed branch names track live Git `HEAD` changes.

### Scenario

**Actor:** Operator and Git CLI operating on a registered Git project.

**Pre-conditions:**
- WHILE a Git project is registered and the daemon uses either the default worktree storage root (under the daemon state directory) or a custom configured worktree storage root outside the repository.

**Triggers:**
- WHEN the operator creates a managed worktree on branch `feat/alpha` via **New chat -> New worktree**, removes that managed worktree cleanly, and later creates a second managed worktree also named `feat/alpha`.
- WHEN the operator or an agent renames the checked-out branch inside a ready worktree via `git branch -m feat/alpha feat/alpha-ready` (or switches branches inside that worktree).

**Shall:**
- Create each managed worktree automatically inside the configured worktree storage root outside the repository without prompting the operator to pick a directory path.
- Assign a distinct canonical directory path to the second `feat/alpha` worktree that differs from the deleted first worktree's path so external CLI path-keyed session history is never inherited across deleted worktrees.
- Preserve the worktree's identity (ID and directory path) and update its displayed branch name across sidebar cards, open chat header, checkout filter, **Changes** panel, and **Project settings -> Worktrees** to reflect `feat/alpha-ready` after `git branch -m`.

### How to test
- Configure a custom worktree storage root in daemon configuration (and repeat with default unset to verify fallback under daemon state dir).
- Create a worktree on `feat/alpha`, record its canonical filesystem path, verify it is strictly inside the storage root and outside the main checkout, remove it, and create a new worktree on `feat/alpha`; verify the new path is different and exists on disk.
- Run `git -C <worktree_path> branch -m feat/alpha feat/alpha-ready`, refresh or observe Web Workbench, and verify sidebar cards, chat header branch text, checkout filter, **Changes**, and **Project settings -> Worktrees** all display `feat/alpha-ready` while chat history remains intact.

### Examples
- First worktree on `feat/alpha`: `<worktrees_root>/subfleet-go/feat-alpha-a1b2c3`. After removal, second worktree on `feat/alpha`: `<worktrees_root>/subfleet-go/feat-alpha-d4e5f6` (distinct directory).
- Running `git branch -m wt/8f2a feat/oauth-refresh` updates the displayed branch from `wt/8f2a` to `feat/oauth-refresh` everywhere while preserving `<worktree_path>`.

## FRQ.02: Launch chats across Main checkout, New worktree, and Existing worktrees

Also covers NRQ.01.

**New chat** separates pure chat launching from project administration while supporting remote-first branching, direct checkout of remote-only or local branches, stale-local warnings, occupied-branch conflict guards, offline fallback, and repository-type adaptation.

### Scenario

**Actor:** Operator launching chats from Web Workbench.

**Pre-conditions:**
- WHILE the workspace contains:
  - a Git project with a configured remote (`origin`) whose remote default branch is ahead of local default, a remote-only feature branch not present locally, a local-only branch, and an already-checked-out branch;
  - a local-only Git project with no configured remote;
  - a non-Git plain directory project.

**Triggers:**
- WHEN the operator opens **New chat** on the remote Git project and launches:
  1. in **Main checkout**;
  2. in **New worktree** using the default remote base (`origin/<default>`) with blank **New branch name**, and separately with an explicit PR/MR branch name;
  3. after clicking the quiet manual refresh (`↻`) trigger to pick up a newly pushed remote-only branch, selecting it, and toggling `Check out <branch> directly`;
  4. after selecting a stale local base branch behind its remote upstream;
  5. after selecting a branch already checked out in the main checkout, in a registered worktree, or in an unregistered external worktree with `Check out <branch> directly` enabled;
  6. while the remote is unreachable (offline / fetch error);
  7. in **Existing** selecting an already-registered worktree.
- WHEN the operator opens **New chat** separately from the local-only Git project and the non-Git directory project.

**Shall:**
- Show a static project name in the **New chat** header without project switching or folder browsing.
- In **Main checkout**, launch the chat in the main checkout directory on its currently checked-out branch without modifying or switching branches.
- In **New worktree**, display a bounded searchable branch picker grouping **Remote** branches above **Local** branches, defaulting to `origin/<default>` when a remote exists.
- Create new branches with `--no-track` (no upstream pointing at the base branch), using the operator's typed name when provided or auto-generating a short local branch name (such as `wt/<short-id>`) when blank, based on the freshly fetched remote commit even when local default is behind.
- Discover newly pushed remote branches via manual refresh (`↻`) without closing **New chat**; when `Check out <branch> directly` is checked on a remote-only branch, create a matching local tracking branch in the new worktree.
- Show a calm non-blocking warning with a one-click switch to the remote ref when a stale local base branch is selected.
- Block direct checkout upfront when the target branch is already checked out elsewhere and offer direct shortcuts to use Main checkout, use an already-registered worktree, or create a new branch instead (and when occupied by an unregistered external checkout, display its path with guidance to import it via **Project settings -> Worktrees** without mutating or leaving **New chat**).
- Surface the real fetch error with a retry action when the remote is unreachable while still allowing creation from cached refs.
- For the local-only Git project, default to the local default branch and omit remote groups, refresh controls, and remote hints; for the non-Git project, omit the workspace mode selector and all worktree controls completely.
- In **Existing**, render only the selectable list of ready registered worktrees with zero worktree deletion, external import, or script editing controls inside **New chat**.

### How to test
- Use a local bare Git repo as `origin`, push a new commit to `origin/master` while leaving local `master` behind, and push a remote-only branch `origin/feat/pr-214`.
- Launch a chat in **Main checkout** and verify `git branch --show-current` and commit hash in the main checkout are unchanged.
- Launch a chat in **New worktree** with default `origin/master` and blank branch name; verify new branch starts at the newer `origin/master` commit, has an auto-generated `wt/...` name, and `git config branch.<name>.remote` is unset (`--no-track`). Repeat with explicit name `feat/oauth-refresh`.
- Push a new remote branch `origin/feat/just-pushed` while **New chat** is open, click `↻`, select `origin/feat/just-pushed`, check `Check out feat/just-pushed directly`, launch, and verify local branch `feat/just-pushed` tracks `origin/feat/just-pushed`.
- Select stale local `master`, verify the behind warning and one-click switch to `origin/master`.
- Select a branch checked out in an existing worktree with direct checkout enabled, verify **Start chat** is disabled and shortcuts switch to the existing worktree or uncheck direct checkout cleanly.
- Point `origin` to an invalid local path to simulate offline/fetch failure, verify the real Git error and retry appear while cached refs remain launchable.
- Switch to a repo with no remotes and to a non-Git folder and verify inapplicable controls are omitted.

### Examples
- Input: Local `master` is at commit `A`, `origin/master` is at commit `B` (ahead by 2); operator leaves **New branch name** blank and clicks **Start chat**. Expected: Worktree starts at commit `B` on `wt/<short-id>` with no upstream tracking `origin/master`, and local `master` in Main checkout stays untouched at commit `A`.

## FRQ.03: Execute project multiline setup script asynchronously with environment variables and failure cleanup

Also covers FRQ.09.

Project initialization runs the project's multiline shell setup script directly in new managed worktrees without trust gates, remains asynchronous, supports skipping on a single launch, and cleans up cleanly on failure.

### Scenario

**Actor:** Operator configuring a project and creating managed worktrees.

**Pre-conditions:**
- WHILE a registered Git project has an untracked local `.env` file in its main checkout and a multiline shell **Setup script** saved in **Project settings -> Setup script** that copies `.env` using `$SUBFLEET_ROOT_PATH` and `$SUBFLEET_WORKTREE_PATH` and writes a marker recording `$SUBFLEET_BRANCH` and `$SUBFLEET_PROJECT_NAME`.

**Triggers:**
- WHEN the operator creates a new managed worktree with `Run project setup script` checked (default) while simultaneously issuing unrelated daemon requests (such as viewing another chat).
- WHEN the operator creates a second managed worktree with `Run project setup script` unchecked.
- WHEN the project's setup script exits with a non-zero exit code and stderr output during a third worktree creation.

**Shall:**
- Execute the multiline setup script directly inside the new worktree directory with zero trust-approval prompts and with `SUBFLEET_ROOT_PATH`, `SUBFLEET_WORKTREE_PATH`, `SUBFLEET_BRANCH`, and `SUBFLEET_PROJECT_NAME` populated accurately.
- Keep unrelated daemon API requests and other chats responsive while worktree creation and setup script execution run asynchronously.
- Skip setup script execution on the second launch without modifying the project's saved default setup script.
- On setup script failure, fail provisioning with the complete original error and command output surfaced to the operator, and clean up the partial worktree directory, Git worktree registration, and database worktree record so no half-created worktree lingers.

### How to test
- Save a multiline setup script copying `.env` from `$SUBFLEET_ROOT_PATH` to `$SUBFLEET_WORKTREE_PATH`, recording all four env vars, and sleeping briefly (for example 300ms via controlled test script) to verify non-blocking concurrent API reads.
- Create worktree 1 (default checked): verify `.env` was copied, all four env vars matched expected canonical values, and concurrent task-list requests completed without blocking.
- Create worktree 2 with `Run project setup script` unchecked: verify `.env` was not copied and the project's saved setup script in **Project settings -> Setup script** remains intact.
- Update the setup script to print diagnostic stderr and `exit 1`, attempt worktree 3 creation, verify complete error output is returned, and assert neither the partial directory nor a dangling worktree entry remains on disk, in `git worktree list`, or in **Project settings -> Worktrees**.

### Examples
- Setup script:
  ```sh
  for item in .env .pi .vscode; do
    if [ -e "$SUBFLEET_ROOT_PATH/$item" ]; then
      cp -R "$SUBFLEET_ROOT_PATH/$item" "$SUBFLEET_WORKTREE_PATH/$item"
    fi
  done
  ```
  Expected: `.env` from main checkout appears in `$SUBFLEET_WORKTREE_PATH/.env` before the first chat turn starts.

## FRQ.04: Import external user worktrees on demand while isolating ephemeral agent worktrees

Also covers FRQ.01.

Ephemeral agent and delegated-subagent worktrees never leak into project worktree lists or recent directory choices, while user-created external worktrees enter only via filtered on-demand import inside **Project settings -> Worktrees**.

### Scenario

**Actor:** Operator and delegated coding subagents operating on the same Git repository.

**Pre-conditions:**
- WHILE a registered Git repository has:
  - its main checkout;
  - one already-registered managed worktree;
  - one user-created external linked worktree on branch `hotfix/auth-token`;
  - one detached-HEAD linked worktree;
  - one stale prunable linked worktree whose directory was deleted externally;
  - one agent scratch worktree under `.claude/worktrees/temp-check`;
  - one temporary worktree created and later deleted by a delegated subagent session.

**Triggers:**
- WHEN the operator inspects **Project settings -> Worktrees**, **New chat -> Existing**, and **New chat** recent directory choices before importing.
- WHEN the operator opens **Import external worktree** inside **Project settings -> Worktrees** and imports `hotfix/auth-token`.

**Shall:**
- Exclude all unregistered external worktrees, `.claude/worktrees/*` scratch worktrees, and delegated-subagent worktrees from **Project settings -> Worktrees** and **New chat -> Existing** prior to explicit import.
- Exclude deleted directories and working directories originating solely from delegated subagent sessions from recent directory lists.
- Display only `hotfix/auth-token` as an importable candidate inside **Import external worktree**, filtering out the main checkout, already-registered worktrees, detached HEAD, prunable/missing entries, and known agent scratch directories.
- Register `hotfix/auth-token` with `external` ownership upon import so it appears with the `External` badge in **Project settings -> Worktrees** and becomes selectable in **New chat -> Existing**.

### How to test
- Prepare all listed worktree types on a local Git fixture repository plus a completed delegated subagent session whose `physical_cwd` was a temporary worktree later removed from disk.
- Query project worktrees, launch options / recent directories, and open **Project settings -> Worktrees**; verify none of the unregistered or subagent worktrees appear.
- Trigger **Import external worktree**, verify only `hotfix/auth-token` is returned, import it, and verify it appears with `external` ownership and can host a new chat.

### Examples
- Input: Repository has 6 `git worktree list` entries (main, registered managed, `hotfix/auth-token`, detached HEAD, prunable missing, `.claude/worktrees/temp-check`). Expected: **Import external worktree** lists exactly 1 candidate (`hotfix/auth-token`).

## FRQ.05: Distinguish worktree chats in single-level sidebar, filter by checkout, and share a worktree across multiple chats (N:1)

Also covers FRQ.01.

Multiple concurrent chats can share a single worktree while single-level `Project -> Chat` navigation keeps branch identity unobstructed, searchable, and filterable.

### Scenario

**Actor:** Operator working across multiple chats in one repository.

**Pre-conditions:**
- WHILE a Git project has a chat in the main checkout, an active implementation chat with an active workflow in managed worktree `feat/worktree-ui`, and a second external session in imported worktree `fix/sse-reconnect`.

**Triggers:**
- WHEN the operator starts a second managed chat (for example, an independent review) inside `feat/worktree-ui` via the chat header `+` button, chat overflow menu **New chat in this worktree**, or **New chat -> Existing**.
- WHEN the operator searches the sidebar by branch substring (`worktree-ui`) and applies **Filters -> Checkout** (`Main checkout only`, then `feat/worktree-ui`).
- WHEN the operator opens Archive, changes **Sort projects**, or inspects an open worktree chat header.

**Shall:**
- Allow multiple concurrent and historical chats to share `feat/worktree-ui` (N:1) and accurately report the shared chat count and running count.
- Show project sections in **Chats** and **Archive**, with no global new-chat button. Keep project `+` and `⋮` visible without hover where applicable.
- Sort project sections by latest matching chat creation by default, then visible empty projects; offer A–Z and remember the selected sort. In either case, keep cards ordered by creation, newest first, and show only creation date/time.
- Render each linked-worktree chat's branch name on its own dedicated full-width line below the title (separate from active workflow badges and timing), with full branch and path in the hover tooltip, while omitting checkout tags on main-checkout cards.
- Match branch names during sidebar text search and filter accurately by `Main checkout only` or a specific registered worktree in **Filters**.
- Show the worktree branch in the open chat header as plain, non-interactive text with branch and path tooltip, without a chat count. Open **Project settings -> Worktrees** from the project menu.

### How to test
- Create one main-checkout chat and two concurrent chats in `feat/worktree-ui` (one with an active workflow).
- Verify sidebar card hierarchy visually and via DOM assertions: linked-worktree cards render the dedicated branch row without colliding with the workflow row; main-checkout card renders no branch/main tag.
- Type `worktree-ui` in sidebar search and confirm only the two matching chats appear; clear search and test `Filters -> Checkout` for `Main checkout only` and `feat/worktree-ui`.
- Launch a sibling chat via the header `+` button and verify **New chat** pre-selects the current chat's project and checkout.
- Update an older chat's activity and verify that neither its card nor its project jumps. Switch to A–Z and verify the preference in Archive and after reloading.

### Examples
- Input: Chat A (`Implement worktree API`, active workflow `coding · implement`) and Chat B (`Review deletion guards`) both run in `feat/worktree-ui`; Chat C runs in main checkout. Expected: Chat A shows title, then full-width `feat/worktree-ui`, then `coding · implement`, then timing; Chat C shows no checkout tag; Chat A's open header shows plain `feat/worktree-ui` metadata with no chat count.

## FRQ.06: Inspect worktree changes and deduplicated subagent checkouts in the Review panel

The **Changes** panel accurately reflects linked-worktree checkouts and deduplicates ephemeral subagent checkouts without hardcoded `"Main repo"` labels.

### Scenario

**Actor:** Operator inspecting code changes for a linked-worktree chat with delegated subagents.

**Pre-conditions:**
- WHILE a managed chat runs in linked worktree `feat/worktree-ui` with local uncommitted edits, two delegated subagent sessions (`coder` and `code-quality`) share one temporary worktree `/tmp/subagent-wt-tsp-gen` with modified files, and a third subagent (`investigator`) previously ran in a temporary worktree that has since been deleted on disk.

**Triggers:**
- WHEN the operator opens the **Changes** tab for the chat, switches into the temporary subagent checkout, and navigates back to the chat's checkout.

**Shall:**
- Display `feat/worktree-ui` (and its modified files) as the root checkout of the **Changes** panel.
- List `/tmp/subagent-wt-tsp-gen` exactly once under **Subagent checkouts** (deduplicated by checkout root rather than repeated for each subagent session) and list the deleted subagent checkout under collapsible **Removed subagent checkouts**.
- Label the return control when viewing `/tmp/subagent-wt-tsp-gen` with the root chat's actual checkout branch/label (such as `Back to feat/worktree-ui`) instead of hardcoded `"Main repo"`.

### How to test
- Create a managed chat in `feat/worktree-ui`, modify a file in `feat/worktree-ui`, record two child sessions pointing at one live temporary Git worktree with a modified file, and record a third child session pointing at a deleted directory.
- Open **Changes**, verify `feat/worktree-ui` files render, verify **Subagent checkouts** shows one entry for the shared temporary worktree, and verify **Removed subagent checkouts** contains the deleted path.
- Click the temporary worktree entry, verify its diff loads and the return button displays `feat/worktree-ui` (not `Main repo`), then click back and confirm return to `feat/worktree-ui`.

### Examples
- Root chat checkout: `feat/worktree-ui`. Two subagents share `/tmp/subagent-wt-tsp-gen`. Expected: **Subagent checkouts** renders 1 button for `/tmp/subagent-wt-tsp-gen`, and its header return button reads `Back to feat/worktree-ui`.

## FRQ.07: Guarded disk removal of managed worktrees, safe Forget for external worktrees, and read-only historical chats

Also covers NRQ.03.

Disk cleanup is restricted to managed worktrees inside the configured storage root, enforces active-work and dirty-tree guards, preserves branches by default, avoids global pruning, and leaves historical chats readable after removal.

### Scenario

**Actor:** Operator retiring worktrees in **Project settings -> Worktrees** and reviewing historical chats afterward.

**Pre-conditions:**
- WHILE a registered Git project contains:
  - Main checkout;
  - Managed worktree `wt-active` hosting an actively running chat (or a chat with an active delegated subagent);
  - Managed worktree `wt-dirty` (unmerged branch, modified tracked file, untracked file, and unpushed commit, no active work);
  - Managed worktree `wt-merged` (clean working tree, branch already merged into default branch, no active work);
  - Imported `external` worktree `wt-ext` (on disk outside Subfleet's worktree root);
  - An unrelated prunable/missing external Git worktree registered in `.git/worktrees/` to verify targeted unregistration.

**Triggers:**
- WHEN the operator archives a chat or project, or permanently deletes a chat (**Delete permanently**).
- WHEN the operator clicks **Forget** on `wt-ext`.
- WHEN the operator attempts to remove `wt-active`, `wt-dirty` (first without dirty acknowledgment, then with acknowledgment), and `wt-merged` (first preserving branch, and separately with opt-in merged-branch deletion).
- WHEN an API request attempts to delete a path outside the configured worktree storage root or the main checkout.
- WHEN the operator opens a historical chat whose worktree directory has been removed (either through Subfleet or externally via `rm -rf`).

**Shall:**
- Leave all worktree directories and Git branches untouched on disk when archiving or permanently deleting chats or projects.
- Offer no removal control on the main checkout, and offer only **Forget** on `wt-ext` (removing its Subfleet registry record while leaving `wt-ext`'s directory and Git branch completely untouched).
- Block removal of `wt-active` while any chat or delegated subagent is active in it.
- Require explicit operator acknowledgment of uncommitted tracked/untracked changes or dirty submodules before removing `wt-dirty` (ignored local files such as copied `.env` or build outputs are removed with the directory as in standard Git with a quiet informational reminder), keep the unmerged branch intact (offering no branch deletion option for unmerged or protected default branches), and remove `wt-dirty` cleanly once acknowledged.
- Keep `wt-merged`'s local branch by default, and delete it only when the operator explicitly opts into deleting the verified-merged branch.
- Unregister only the removed worktree in Git without running global `git worktree prune` (leaving the unrelated prunable external entry in `.git/worktrees/` untouched).
- Reject any removal targeting a path outside the configured worktree storage root or not registered as a linked managed worktree.
- Present historical chats of removed worktrees as readable, read-only history with message submission disabled, a calm inline notice that the directory was removed, and a one-click `New chat on <branch>` shortcut when the local branch still exists (omitting the shortcut if the branch was also deleted, and never recreating the old directory in place).

### How to test
- Archive and permanently delete a chat in a managed worktree; verify the worktree directory and Git branch remain intact on disk.
- Run **Forget** on `wt-ext`; verify `wt-ext` disappears from **Project settings -> Worktrees** while its directory and branch remain intact.
- Attempt removal of `wt-active`; verify HTTP/UI block until active chat and subagent stop.
- Attempt removal of `wt-dirty` without discard confirmation (verify refusal), then confirm discard; verify directory is removed, unmerged branch still exists in `git branch`, and unrelated prunable worktree metadata under `.git/worktrees/` was NOT pruned.
- Remove `wt-merged` with opt-in delete-branch checked; verify directory and merged branch are both removed.
- Submit a crafted removal request against a tampered/outside-root path and assert fail-closed refusal without touching disk.
- Open a historical chat bound to `wt-dirty` (branch still exists) and one bound to `wt-merged` (branch deleted); verify both render full history read-only with disabled composer, the first shows `New chat on <branch>` opening **New chat** pre-filled for that branch, and the second omits that shortcut.

### Examples
- Removing `wt-dirty` (2 modified, 1 untracked, unmerged branch `feat/legacy-api`): confirmation requires checking `Discard uncommitted files`; branch `feat/legacy-api` is kept; historical chat displays `Worktree removed from disk` with `New chat on feat/legacy-api`.

## FRQ.08: Synchronize project and worktree mutations live across multiple open browser tabs

All open Web Workbench tabs reflect project and worktree lifecycle mutations in real time without manual page reload.

### Scenario

**Actor:** Operator with two Web Workbench browser tabs connected to the same daemon.

**Pre-conditions:**
- WHILE Tab A and Tab B are both open on the same project (Tab B viewing a chat in managed worktree `wt-sync`, and separately with **Project settings -> Worktrees** open).

**Triggers:**
- WHEN Tab A adds a new project, updates a project's setup script, provisions a new managed worktree, imports an external worktree, forgets an external worktree, or removes `wt-sync`.

**Shall:**
- Update Tab B automatically over the live event stream without manual reload: new/removed projects update the sidebar, new/imported/forgotten/removed worktrees update **Project settings -> Worktrees** and checkout filters, and removing `wt-sync` transitions Tab B's open chat into the read-only removed-worktree state immediately.

### How to test
- Open two browser contexts (Tab A and Tab B) against one running daemon.
- Perform each mutation (add project, save setup script, create worktree, import external worktree, forget external worktree, remove managed worktree) in Tab A and assert Tab B reflects every state change live via SSE without refreshing.

### Examples
- Tab B has chat `c-1` open in `wt-sync`. Tab A removes `wt-sync` via **Project settings -> Worktrees**. Expected: Tab B disables the composer and displays the removed-worktree notice without reloading the page.

## NRQ.01: Verify zero-jump modal geometry, control uniformity, and high-scale navigation

Also covers NRQ.02.

Modals remain spatially stable across all mode/tab transitions, controls maintain uniform heights, and pickers stay bounded and searchable at high project/branch/worktree counts.

### Scenario

**Actor:** Operator navigating **New chat**, **Project settings**, and sidebar filters in dark and light themes at desktop (`1400px`) and laptop (`1080px`) viewports.

**Pre-conditions:**
- WHILE a registered Git project has 25+ ready worktrees and 120+ remote and local branches, alongside a local-only Git project and a non-Git folder.

**Triggers:**
- WHEN the operator switches across all **New chat** modes (`Main checkout`, `New worktree` with default remote, remote-only direct checkout, stale local warning, and occupied-branch conflict, and `Existing`), switches across project types, and switches across **Project settings** (`Worktrees`, inline `Import external worktree`, and `Setup script`).
- WHEN the operator searches branches in the branch combobox, searches existing worktrees, and filters by checkout in the sidebar **Filters** drawer.

**Shall:**
- Keep **New chat** top-anchored with the header, Orchestrator, and mode tabs pinned while the body fits its contents. Keep the new branch field mounted but disabled for direct checkout. Preserve **Project settings** header and tab position across sub-views and use uniform control heights.
- Keep branch pickers, existing-worktree pickers, checkout filters, and **Project settings -> Worktrees** vertically bounded with responsive search/filtering, thin transparent-track scrollbars with rounded thumbs, and zero horizontal overflow or branch/workflow text overlap at both `1400px` and `1080px`.

### How to test
- Seed a test repository with 120+ remote/local branches and 25+ registered worktrees.
- In a real browser, verify the **New chat** header, Orchestrator, and tabs remain at the same top coordinates and the body shrinks for Main checkout and non-Git projects. Check the direct-checkout checkbox does not move when toggled. Verify **Project settings** tabs and sub-views have no unexpected overflow or header movement.
- Visually inspect rendered dark and light views at `1400px` and `1080px` for live Web Workbench chrome parity, clean branch line separation on sidebar cards, and uncluttered header truncation (branch text preserved before long paths).

### Examples
- Switching **New chat** from `Main checkout` -> `New worktree` (remote default) -> `New worktree` (stale local warning) -> `New worktree` (occupied conflict) -> `Existing`: the modal header, Orchestrator, and mode tabs stay in place while modal height adjusts to content.

## Coverage Note

- **NRQ.03 (API contract & test suite verification):** The filesystem safety boundary portion of `NRQ.03` is verified directly in `FRQ.01` and `FRQ.07`. The contract-generation and automated-suite requirements (`api/operator/main.tsp` + `task generate`, unit, integration, and `itestkit` end-to-end coverage) are verified at implementation and CI check time (`task fmt`, `task lint`, `task check`) rather than as a runtime user scenario.
