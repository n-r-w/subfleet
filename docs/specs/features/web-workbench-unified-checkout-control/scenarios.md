# Test scenarios for Unified Live Worktree Control and Local-First Diff Baselines

References: [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), [mockup.html](mockup.html).

## FRQ.01: Live discovery, filtering, deduplication, and registry isolation

All live linked Git worktrees of the active repository become discoverable in Chat Inspector and Project View without manual import, while excluding non-eligible directories and keeping durable project registries clean.

### Scenario

**Actor:** Subfleet Web Workbench and daemon.

**Pre-conditions:**
- WHILE a Git repository is inspected in a chat or in Project View.
- WHILE one or more linked Git worktrees exist on disk for that repository (including worktrees created after chat launch via Git, a detached-`HEAD` linked worktree, a prunable/missing worktree entry, and a CLI-agent scratch directory such as `.claude/worktrees/...`).

**Triggers:**
- WHEN the operator opens the checkout switcher in Chat Inspector, opens the checkout switcher in Project View, inspects **Project settings -> Worktrees**, or opens **New chat -> Existing worktree** and sidebar checkout filters.

**Shall:**
- The system SHALL list every live, non-bare, non-prunable linked worktree sharing the repository's Git common directory, including detached-`HEAD` worktrees labeled `Detached HEAD` with their abbreviated path.
- The system SHALL exclude bare entries, prunable entries, managed worktrees still being provisioned or undergoing removal/cleanup, and known CLI-agent internal scratch directories unless a delegated subagent of the active chat was launched in that directory; it SHALL exclude the main checkout from **Other worktrees** only when it is already represented as the chat or project root (allowing a chat running in a linked worktree to reach the repository's main checkout).
- The system SHALL deduplicate entries by canonical checkout root path so no worktree appears in more than one section.
- The system SHALL NOT add unregistered live worktrees to the project's durable worktree registry, **New chat -> Existing worktree**, sidebar checkout filters, or recent folder lists.

### How to test
- Create a Git repository with `master`, one managed worktree (`terminal`), two unregistered worktrees created via `git worktree add` (`/tmp/wt-feature` on branch `fix/iss60` and `/tmp/wt-detached` on detached `HEAD`), one prunable worktree whose directory was deleted, and one worktree under `.claude/worktrees/scratch-1`.
- Launch a chat on `master` with a subagent running in `/tmp/wt-feature` (and verify a second case with a subagent in `.claude/worktrees/scratch-2`).
- Open the Chat Inspector checkout switcher, Project View header switcher, **Project settings -> Worktrees**, **New chat -> Existing worktree**, and sidebar checkout filters.
- Verify exact inclusion, exclusion, deduplication, and registry isolation.

### Examples
- Input: Repository has `master`, managed `terminal`, unregistered `/tmp/wt-feature` (also occupied by 1 subagent of the current chat), unregistered `/tmp/wt-detached` (detached `HEAD`), prunable `/tmp/wt-gone`, and scratch `.claude/worktrees/scratch-1` (no subagent).
- Expected:
  - Chat switcher shows `master` under **Chat checkout**, `/tmp/wt-feature` once under **Subagent checkouts**, and `terminal` + `Detached HEAD` (`/tmp/wt-detached`) under **Other worktrees**; `/tmp/wt-gone` and `scratch-1` are absent.
  - Project View switcher shows `master`, `terminal` (registered), and `/tmp/wt-feature` + `Detached HEAD` (unregistered).
  - **New chat -> Existing worktree** and sidebar checkout filters show only `terminal` (zero unregistered worktrees).

---

## FRQ.02: Unified active checkout across Changes, Files, Terminal, and Subagent Detail

Selecting a checkout in Chat view switches **Changes**, **Files**, and **Terminal** together while keeping **Activity** untouched and respecting Subagent Detail default versus explicit override rules.

### Scenario

**Actor:** Subfleet Web Workbench and daemon.

**Pre-conditions:**
- WHILE an operator is viewing a chat on a Git repository with at least one other live linked worktree containing distinct files and untracked changes.

**Triggers:**
- WHEN the operator selects an alternate worktree (subagent, registered, or unregistered) in the Chat Inspector checkout switcher and moves across **Changes**, **Files**, **Terminal**, and **Activity**.
- WHEN the operator triggers **Show in Files** from **Changes** or **Open in Files** from Diff View while inspecting that alternate worktree.
- WHEN the operator opens a Subagent Detail transcript for a subagent that ran in a separate live linked worktree (both with and without an explicit checkout override active).

**Shall:**
- **Changes** SHALL display Git status, diffs, commits, branch picker, Git actions, and Hosted Review for the active checkout.
- **Files** in **Project** mode SHALL browse, search, decorate with Git status markers, preview, edit/save, show Git blame, and run code navigation (definitions and references) against the active checkout; in **File system** mode, the jump-to-working-directory shortcut SHALL target the active checkout.
- **Show in Files** SHALL reveal the file inside the active checkout's **Files > Project** tree without opening a new File Viewer preview (preserving the existing outside-CWD boundary for subdirectory subagent origins), and **Open in Files** (from Diff View) SHALL open the file in File Viewer and reveal it in the active checkout's **Files > Project** tree.
- **Terminal** SHALL list and launch interactive shell tabs in the active checkout's directory using the shared checkout-scoped terminal pool.
- **Activity** and the underlying chat conversation SHALL remain unchanged.
- Opening Subagent Detail with no explicit Inspector override SHALL default all three checkout-scoped tabs to that subagent's worktree (returning to the chat checkout on exiting Subagent Detail); an explicit switcher selection SHALL persist across **Changes**, **Files**, and **Terminal** (and stay in effect while viewing Subagent Detail or after returning) until changed or cleared via `←`.

### How to test
- Create an unregistered worktree `/tmp/wt-iss60` with untracked files (`prd.md`, `solution.md`) and a modified Go/TS source file.
- From a chat on `master`, select `/tmp/wt-iss60` in the Inspector checkout switcher.
- Inspect **Changes**, click **Show in Files**, open a file from **Files > Project**, edit and save it, toggle Git blame, invoke definition lookup, and open **Terminal** verifying `pwd` equals `/tmp/wt-iss60`.
- Switch to **Activity** and verify the conversation and subagent list are unchanged.
- Reset to `master`, drill into a subagent running in `/tmp/wt-rm26`, verify all three checkout tabs default to `/tmp/wt-rm26`, click `←` to return to `master` while staying inside Subagent Detail, then exit Subagent Detail.

### Examples
- Input: Chat on `master` (`/repo`), unregistered `/tmp/wt-iss60` has untracked `docs/prd.md`.
- Expected: Selecting `/tmp/wt-iss60` updates **Changes** (`CHANGES 1: docs/prd.md`), **Files > Project** (shows `docs/prd.md` with green `U`), **Show in Files** reveals `docs/prd.md`, and **Terminal** launches with `cwd=/tmp/wt-iss60`.

---

## FRQ.03: Shared Inspector checkout context bar, quiet single-checkout default, and viewport-fitted popover

Chat Inspector presents one compact checkout bar shared across **Changes**, **Files**, and **Terminal** without duplicating controls inside **Changes** or wasting space on single-checkout repositories.

### Scenario

**Actor:** Subfleet Web Workbench.

**Pre-conditions:**
- WHILE an operator is viewing a chat in Web Workbench.

**Triggers:**
- WHEN the repository has zero alternate live worktrees and the chat's own checkout is active.
- WHEN the repository has one or more alternate live worktrees (including `>= 5` worktrees) or an alternate checkout is active, and the operator switches across **Activity**, **Changes**, **Files**, and **Terminal** or opens the switcher popover.

**Shall:**
- The Inspector SHALL omit the checkout context bar completely (`0px` height) when no alternate live worktrees exist and the chat's own checkout is active, and SHALL never render the bar on **Activity**.
- When alternate live worktrees exist or an alternate checkout is active, the Inspector SHALL render one compact checkout context bar directly above **Changes**, **Files**, and **Terminal** containing: a leading `26×26px` `←` ghost back button while on an alternate checkout, the active checkout icon and branch (or `Detached HEAD`) with full path tooltip, and a trailing worktree switcher trigger showing the alternate live worktree count.
- **Changes** SHALL NOT render a duplicate checkout switcher button, duplicate `← Back to ...` link, or duplicate static branch heading in error states; its branch picker SHALL use a neutral branch icon when the unified checkout bar is visible above it.
- Opening the checkout popover SHALL display sections **Chat checkout**, **Subagent checkouts** (with `×N` for `N > 1`), **Other worktrees**, and collapsed **Removed subagent checkouts** (with a numeric count badge only when `> 1` removed worktrees exist), plus a branch/path filter input when `>= 5` alternate checkouts exist.
- The open popover SHALL size dynamically to the available viewport height below the trigger without an artificial fixed pixel cap, scrolling internally only when its content exceeds the available height.

### How to test
- Open a chat in a repository with no other worktrees; verify zero checkout context bar on `Changes`, `Files`, and `Terminal`.
- Add 1, then 7 linked worktrees; verify the bar appears identically on `Changes`, `Files`, and `Terminal`, disappears on `Activity`, omits duplicate controls inside `Changes`, shows inline filter at `>= 5`, and expands to use available viewport height below the trigger.
- Click `←` from `Files` or `Terminal` while on an alternate worktree; verify immediate return to the chat checkout across all three tabs.

### Examples
- Input: Desktop `1400×860` viewport with 7 alternate worktrees (`8` total rows plus collapsed `Removed subagent checkouts`).
- Expected: Open popover expands smoothly to fit all rows within the available space below the trigger without showing an unnecessary scrollbar; on a shorter viewport (for example, `500px` height), the popover caps at the bottom viewport margin and scrolls internally.

---

## FRQ.04: Live unregistered worktrees in Project View and Project settings -> Worktrees

Project View exposes unregistered live worktrees in both its header checkout switcher and the **Worktrees** settings tab with consistent selection, non-destructive inline import, and checkout-accurate metadata.

### Scenario

**Actor:** Subfleet Web Workbench and daemon.

**Pre-conditions:**
- WHILE an operator is viewing a registered Git project in Project View that has registered worktrees and one or more unregistered live linked worktrees (both named-branch and detached-`HEAD`).

**Triggers:**
- WHEN the operator opens the Project View header checkout switcher, selects an unregistered worktree, inspects **Project settings -> Worktrees**, or clicks inline **Import** on an unregistered worktree.

**Shall:**
- The Project View header checkout switcher SHALL list **Main checkout**, **Registered worktrees** (`External` badge on imported worktrees), and **Unregistered worktrees** (with abbreviated paths preserving distinguishing trailing directory segments), sizing wide enough for typical branch names when header space permits and sizing its open popover to available viewport height without an artificial fixed cap.
- Selecting an unregistered live worktree SHALL switch **Changes**, **Files**, **Terminal**, and **Open in <Editor>** together without showing a duplicate checkout bar inside the right Inspector.
- Project View header metadata SHALL display the active chat count only for the selected checkout when non-zero (showing `0`-chat unregistered worktrees without a chat count, while accurately attributing any unbound active external root chats whose directory matches an unregistered worktree rather than displaying the project-wide total).
- While an unregistered worktree is selected, the header **New chat** button SHALL open chat creation for the project (`New chat`) without presenting the unregistered worktree as a registered `Existing worktree`.
- **Project settings -> Worktrees** SHALL display unregistered live worktrees in an inline **Unregistered worktrees** section below registered worktrees, supporting click-to-select, vertically aligned **Copy path**, and quiet-chrome inline **Import** on eligible named-branch rows (omitted on detached `HEAD`), with zero disk-removal controls.
- Clicking inline **Import** on the currently selected unregistered worktree SHALL register it as `External` and keep that worktree selected seamlessly.

### How to test
- Open Project View on a repository with `master` (2 active chats), managed `terminal` (1 active chat), unregistered `fix/iss60-navigation-history`, and unregistered detached `HEAD` (`/tmp/wt-experiment`).
- Select `fix/iss60-navigation-history` from the header switcher and verify `Changes`, `Files`, `Terminal`, `Open in <Editor>`, header metadata (no `2 active chats`), and `+` (`New chat`).
- Verify the **Worktrees** tab highlights `fix/iss60-navigation-history` under **Unregistered worktrees**, omits `Import` on `Detached HEAD`, and shows no delete button on any unregistered row.
- Click `Import` on the selected `fix/iss60-navigation-history` row; verify it moves into the registered section with an `External` badge while staying selected in Project View and appearing in **New chat -> Existing worktree**.

### Examples
- Input: Project `subfleet-go` with `master` (2 active chats) and unregistered `fix/iss60-navigation-history` (0 chats).
- Expected: Header metadata for `fix/iss60-navigation-history` shows `fix/iss60-navigation-history · /tmp/subfleet-iss60-nav-history` (no `· 2 active chats`); clicking `Import` transitions it to `External` without resetting Project View back to `master`.

---

## FRQ.05: Clean checkout switching, unsaved-edit guards, disappearance recovery, and live updates

Switching checkouts cleanly transitions center-stage inspections, protects unsaved edits, recovers gracefully when an unregistered worktree vanishes on disk, and keeps live file/Git refresh active on the selected checkout.

### Scenario

**Actor:** Subfleet Web Workbench and daemon.

**Pre-conditions:**
- WHILE an operator is inspecting an active checkout (including an unregistered live worktree) across **Changes**, **Files**, **Terminal**, or an open center-stage Diff View, File Viewer, or Hosted Review.

**Triggers:**
- WHEN the operator switches to another checkout with an unsaved dirty file buffer open, or with a clean diff/file preview/Hosted Review open.
- WHEN an external process modifies, creates, or commits files inside the active unregistered worktree.
- WHEN an external process removes the active unregistered worktree from disk (`git worktree remove` or `rm -rf`).

**Shall:**
- Switching checkouts with unsaved edits SHALL invoke the existing unsaved-edit confirmation guard before discarding edits or changing checkout.
- Confirming a checkout switch SHALL close any open diff, checkout-scoped file preview, or Hosted Review belonging to the previous checkout while keeping the underlying chat conversation or project overview intact.
- External file edits, creations, and commits inside an active unregistered worktree SHALL automatically refresh **Changes**, **Files** decorations, and open previews via live workspace monitoring.
- External deletion of the active unregistered worktree on disk SHALL display a clear contextual unavailable state in **Changes**, **Files**, and **Terminal**, mark any retained preview or diff out of date/unavailable, keep the unified checkout bar (Chat View) or header switcher (Project View) functional for 1-click return, and never mutate Git or disk state.

### How to test
- Open an editable file from an unregistered worktree in File Viewer, make an unsaved edit, and click another checkout in the switcher; verify unsaved-edit prompt blocks accidental loss, and confirming closes the preview and switches cleanly.
- While inspecting an unregistered worktree on `Changes` and `Files`, write a new file and make a commit from an external shell; verify `Changes` and `Files` update automatically without manual refresh.
- While inspecting that unregistered worktree on `Changes`, `Files`, and `Terminal`, run `git worktree remove --force /tmp/wt-temp` externally; verify unavailable alerts appear in context and clicking `← Back to master` (or choosing `master` in Project View) recovers immediately.

### Examples
- Input: Unregistered `/tmp/wt-temp` selected on `Terminal` and `Changes`; external `git worktree remove --force /tmp/wt-temp`.
- Expected: `Changes` shows `Directory not found` without duplicating the branch heading; `Files` shows `Working directory not found`; `Terminal` shows `Terminal unavailable`; clicking `←` returns all three tabs to `master`.

---

## FRQ.06: Retirement of misleading shared-worktree warning

Multi-session subagent worktrees no longer show false alarms implying external edits leaked into the worktree while retaining factual session counts in the switcher.

### Scenario

**Actor:** Subfleet Web Workbench.

**Pre-conditions:**
- WHILE two or more delegated subagent sessions of the same chat share one linked worktree directory (both when the working tree is clean and when it has local changes).

**Triggers:**
- WHEN the operator opens the checkout switcher popover and selects that worktree to inspect **Changes**.

**Shall:**
- The **Changes** header SHALL NOT display `Shared worktree · Includes changes by others.` or any equivalent warning banner.
- The checkout switcher popover SHALL display the factual `×N` session count badge on that subagent worktree row.

### How to test
- Launch two subagents of one chat in `/tmp/wt-rm26` (one clean state, one with a modified file).
- Open the checkout switcher popover and confirm `×2` appears next to `refactor/rm26-execution`.
- Select `refactor/rm26-execution` and verify no shared-worktree warning banner is rendered in **Changes**.

### Examples
- Input: Two read-only `investigator` sessions in clean `/tmp/wt-rm26`.
- Expected: Popover row shows `refactor/rm26-execution` with `×2`; **Changes** panel displays zero shared-worktree banner text.

---

## FRQ.07: Local-first default comparison base and Hosted Review alignment

Default `Committed` comparisons match the operator's local workflow on branches and worktrees while preserving managed creation bases, unpushed visibility on the default branch itself, manual overrides, and remote PR/MR targets.

### Scenario

**Actor:** Subfleet daemon and Web Workbench.

**Pre-conditions:**
- WHILE a Git repository has a local default branch (`master` or `main`) and optionally a configured remote (`origin/master` or `origin/main`).
- WHILE no valid manual comparison-base override is saved for the active `(checkout root, branch)`.

**Triggers:**
- WHEN the operator opens **Changes** (or a committed diff) on: (a) a managed worktree with a valid recorded creation base, (b) an unregistered or imported worktree branched from local `master` while local `master` is ahead of `origin/master`, (c) a non-default local branch in the main checkout or a detached `HEAD`, (d) local `master` itself while ahead of `origin/master`, (e) a local-only repository with no remote, or (f) after manually selecting `origin/master` as comparison base, or when opening Hosted Review.

**Shall:**
- Case (a): The system SHALL use the managed worktree's valid recorded creation base.
- Cases (b) and (c): The system SHALL default to the repository's **local default branch** (`master`/`main` matching the primary remote's default branch name when a remote exists, else `main` then `master`), falling back to the **remote default branch** only when no local default branch exists, and then to the first available local branch.
- Case (d): The system SHALL default to the **remote default branch** (`origin/master`) when a remote exists so unpushed local commits remain visible under `Committed`, falling back to the local default branch in local-only repositories.
- Case (e): The system SHALL default cleanly to the local default branch (`main` or `master`, or first local branch) with no remote errors.
- Case (f): A valid manual comparison-base override SHALL take precedence and persist per `(checkout root, branch)`, and Hosted Review SHALL continue resolving its target against the remote tracking branch.

### How to test
- Prepare a repository where `origin/master` is at commit `A`, local `master` has unpushed commit `B`, unregistered worktree `refactor/rm26` branches from `B` (0 new commits), managed worktree `feat/from-origin` was created from `origin/master`, and managed worktree `feat/from-parent` was created from `feat/parent`.
- Inspect **Changes** on each checkout without manual overrides and verify `default_base_ref`, `base_ref`, and `Committed` file list.
- Manually switch `refactor/rm26` to `origin/master`, switch away and back, and verify `origin/master` is remembered and shows commit `B`.
- Open Hosted Review on a branch with commits ahead of `master` and verify its target branch resolves against `origin/master`.
- Repeat on a repository with no remote and on a repository where the local default branch was deleted (only `origin/master` exists).

### Examples
- Input: `origin/master = A`, local `master = B` (`docs(rm68)`), unregistered `/tmp/wt-rm26` at `B` (`refactor/rm26-execution`).
- Expected:
  - Inspecting `/tmp/wt-rm26`: default base is `master`, `Committed` shows `0` files.
  - Inspecting main checkout (`master`): default base is `origin/master`, `Committed` shows `1` file (`docs(rm68)`).
  - Inspecting managed `feat/from-parent` (recorded base `feat/parent`): default base is `feat/parent`.

---

## NRQ.01: Host path boundary enforcement and non-destructive external protection

Unregistered checkout inspection strictly enforces repository membership and host path protections and never deletes external directories or branches.

### Scenario

**Actor:** Subfleet daemon.

**Pre-conditions:**
- WHILE a chat or registered project is associated with Git repository `R1`.
- WHILE another Git repository `R2`, an arbitrary non-Git directory `/tmp/other`, a protected host directory, and a bare/prunable worktree exist on the host.

**Triggers:**
- WHEN a client sends **Changes**, **Diff**, **Save**, **Git operations**, **Files**, **Code navigation**, **Terminal**, or **Live monitoring** requests targeting a path outside `R1`'s live linked worktree inventory, or attempts a worktree removal endpoint against an unregistered worktree.

**Shall:**
- The daemon SHALL reject any target directory that is not a verified live linked Git worktree sharing `R1`'s Git common directory (or authorized root/subagent origin) or that fails host-directory protection checks.
- The daemon and UI SHALL provide no disk-removal or Git-worktree-unregistration path for unregistered or imported external worktrees.

### How to test
- Send API requests for `Changes`, `Files`, `Terminal`, `GitOps`, and live monitor demand against `R1` supplying paths to `R2`, `/tmp/other`, a symlink escaping to a protected path, and a prunable worktree path; verify every request is rejected with structured errors and zero file/shell access.
- Verify no delete/remove action is rendered or accepted for unregistered worktrees.

### Examples
- Input: Project `R1` request addressing linked worktree path belonging to unrelated repo `R2`.
- Expected: Rejected (checkout not authorized for `R1`); no files, diffs, or terminals exposed.

---

## NRQ.02: UI consistency, spatial stability, and responsive viewport usability

Checkout controls follow Web Workbench visual guidelines across dark/light themes and desktop, narrow, and mobile viewports without clipping or layout shift.

### Scenario

**Actor:** Subfleet Web Workbench.

**Pre-conditions:**
- WHILE Web Workbench is rendered in dark and light themes at desktop (`>= 920px`), narrow (`< 920px`), and mobile (`390px` and `320px`) widths with `1`, `4`, and `7+` worktrees.

**Triggers:**
- WHEN the operator opens and closes checkout popovers, switches tabs (`Activity`, `Changes`, `Files`, `Terminal`), switches checkouts, or resizes the window while a popover is open.

**Shall:**
- All checkout controls, triggers, row actions, and popovers SHALL remain reachable without silent clipping, horizontal overflow, or shifted neighboring controls.
- Linked worktree labels SHALL follow `WorktreeLabel` styling (magenta worktree icon with primary text color) in both themes, and worktree rows in **Project settings -> Worktrees** SHALL maintain aligned trailing icon columns with quiet-chrome inline `Import`.
- Open checkout popovers SHALL recompute available height on resize and fit cleanly within viewport margins.

### How to test
- Render Chat View and Project View across dark/light themes at `1400px`, `720px`, `390px`, and `320px` widths in Playwright.
- Verify visual alignment, keyboard navigation (`Tab`, `Enter`, `Escape`), resize behavior with open popover, and zero clipping or console errors.

### Examples
- Input: `390px` mobile viewport with Inspector overlay open and 7 worktrees.
- Expected: Unified checkout strip fits on one row (`←`, truncated branch name, `7 ▾`), popover fits inside drawer width and viewport height with filter input pinned at top and internal scrolling.

---

## NRQ.03: Background read failure resilience

Transient failures refreshing worktree inventory or checkout status degrade gracefully without stranding the operator.

### Scenario

**Actor:** Subfleet Web Workbench.

**Pre-conditions:**
- WHILE an operator is viewing a chat or Project View with a previously loaded list of navigable worktrees.

**Triggers:**
- WHEN an automatic background refresh fails (transient daemon/Git read error or exhausted retries).

**Shall:**
- The UI SHALL retain the last usable checkout list and keep the checkout switcher and 1-click return control interactive while surfacing a compact stale indicator with tooltip and manual refresh/retry.
- A subsequent successful read SHALL clear the stale indicator and error state.

### How to test
- Load a multi-worktree repository in Chat View and Project View, simulate a transient background read failure on the worktree/changes refresh endpoint, verify retained navigation and stale cue, then restore success and trigger Refresh.

### Examples
- Input: Background refresh returns HTTP 500 after initial 4-worktree load.
- Expected: Switcher keeps showing the 4 worktrees and allows switching back to `master`; compact stale cue appears and disappears upon successful retry.
