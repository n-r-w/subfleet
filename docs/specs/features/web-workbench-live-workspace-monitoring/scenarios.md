# Test scenarios for Web Workbench Live Workspace Monitoring

These are acceptance criteria for a future implementation. They are not test results. Requirement identifiers refer to [the PRD](prd.md). Use local disposable fixtures and observable signals, not production checkouts, real provider credentials, or modified host limits. Verify later independent changes, not just the first notification.

## SCN.01: Git state, not recent writes (FRQ.01, 05, 06, 10; NRQ.02)

### Scenario
**Actor:** Workbench. **Pre-conditions:** a Git project is open without any chats. The tree has collapsed parents. **Triggers:** external add, stage, edit, restore, rename and commit. **Shall:** names, markers, ancestor indicators, Changes and visible checkout status converge for the same checkout without navigation. Historical comparison selection does not change Files colours.

### How to test
Create a file outside the UI. Expand the green parent, stage it, modify it again, restore its working copy, then commit. Move a tracked file across existing folders, stage the rename and delete another file. Resolve an actual merge conflict. Repeat in chat view, light and dark themes, wide and narrow layouts, including a long path, selected row, search and keyboard focus.

### Examples
`src/new.go`: U green, A green, M yellow, A green, then no marker. Recognized rename: R at destination, both parents yellow. Deletion: no ghost file. Conflict: red ! dominates; resolving recomputes remaining priority. A staged deletion with a new untracked replacement shows U on the file, yellow on its parent.

## SCN.02: All permitted files remain discoverable (FRQ.03–06, 11; NRQ.01)

### Scenario
**Actor:** developer browsing Project or Host. **Pre-conditions:** tracked, ignored and untracked entries coexist in a synthetic provider directory. **Triggers:** generate an artifact, update ignore rules, search, expand a folder or switch to Host. **Shall:** expose permitted ignored entries without an opt-in. Git-only exclusions cannot conceal them. Host observation remains local to requested entries.

### How to test
Open `dist`, create an ignored file and edit it. Repeat in a collapsed ignored folder during a visible project search. Create a file matching a pre-existing query in a new nested folder. Change a rule to match an already tracked file, remove the rule, and test plain registered folders. Test a capped search separately from reduced watch coverage. Verify no unrelated recursive Host demand and no change to `@` completion defaults.

### Examples
`dist/debug.log` is muted, inspectable and searchable; its creation alone does not dirty the Git row. `web/build/startupBudget.ts` remains eligible for M. A plain folder has no fabricated Git state. Returning from search restores the expanded tree. Host hidden-file preferences remain effective.

## SCN.03: Reading continuity and recovery (FRQ.07–08, 12; NRQ.02)

### Scenario
**Actor:** developer reading a live file or diff. **Pre-conditions:** a file is already modified. **Triggers:** save again with the same status, replace atomically, change the index, commit, delete or restore a file. **Shall:** update live content without losing the reading context, and retain a visibly stale snapshot only for a still-authorized target that disappeared.

### How to test
Change text twice with identical line counts. Exercise source, Markdown, HTML, image, initially unloaded file and standalone `/files/:token`. Verify a scroll anchor, text selection, mode and focus. Stage while reading unstaged changes; then commit while reading staged changes. Check a fixed commit versus a moving base. Recreate a removed path, revoke access, switch worktrees and navigate back. Test an error during an existing download.

### Examples
A vanished unstaged patch does not switch silently to staged. A stale patch cannot stage or discard. HTML interaction survives a write until Reload; a second edit during reload keeps the notice. Selecting source shows the newest version. A revoked grant is not treated as ordinary deletion. No prior checkout contents leak into the next selection.

## SCN.04: Scope and tab lifetime (FRQ.01–02, 12; NRQ.01, 04)

### Scenario
**Actor:** two browser pages. **Pre-conditions:** a project main checkout and a linked worktree, two chats on one checkout and a member session on the other. **Triggers:** expand Files, select a session comparison, switch Project checkout, hide and restore pages, go back in history, close the stream. **Shall:** share physical observation without conflating UI targets. Hidden pages cause no data reads by themselves.

### How to test
Use independent page contexts and a controllable clock. Hide one; verify another still updates. Hide the last one, edit during the grace period, return at 59 seconds; hide again for 60 seconds and verify release. Reconnect after a daemon restart with initially invalid grants. Simulate a delayed old demand and delayed old response. Remove a checkout from the registry, separately mark its directory missing and then restore it. Exercise standalone file routing without a task.

### Examples
A task's Files can remain at its own cwd while Changes follows a member. A zero-chat Project uses the project target without a fake task. A terminal's cwd does not retarget Files. A confirmed registry removal purges scopes and navigation as today; a temporarily missing registered directory does not delete the registration. No update steals focus or clears a launch, commit or hosted review draft.

## SCN.05: Recovery is followed by actual coverage (FRQ.09, 12; NRQ.03–04)

### Scenario
**Actor:** local daemon and visible Workbench. **Pre-conditions:** an established or starting subscription. **Triggers:** replace an empty child, move in a populated subtree, move an ancestor, rename at the resource limit, restore permissions, exhaust a small application budget or inject event loss. **Shall:** restore coverage and reconcile, or disclose partial monitoring with the cause and automatic retry. Working consumers continue.

### How to test
Replay the [independent Linux cases](fswatch-assessment.md) and [binding controls](watcher-alternatives.md). Write before registration completes and during recovery. After each reported recovery write to a nested file again; require its delivery without another action. Stop with pending events and restart. Use a disposable separate Git directory and linked worktree; test stage, soft reset, commit, packed refs and branch switches. On macOS exercise the adapted native code with CGO disabled, GC, queue pressure, case-sensitive and case-insensitive paths where available, and deletion of watched roots.

### Examples
An exhausted watch budget is not reported as full coverage. A warning clears only on restored coverage and a successful current read. After replacing `dir`, a later independent write to `dir/after` is still observed. Shared refs may affect other rows, but a normal source save does not.

## SCN.06: Bounded work and eventual freshness (FRQ.01, 09, 11; NRQ.01–04)

### Scenario
**Actor:** daemon and remote Workbench. **Pre-conditions:** multiple visible worktrees including a large repository; active and hidden pages. **Triggers:** idle, a single save, sustained writes, bulk checkout, dependency installation, Git operations from Workbench, reconnect during a slow read. **Shall:** no periodic scan, no starvation, no invalidation feedback loop, and bounded refresh with one trailing read when needed.

### How to test
Measure native registrations, active scopes, Git process starts, data requests, bytes and first refresh start. Compare against idle baseline without the feature; exclude existing keepalive traffic. During a stream of writes verify intermediate refresh and a final read containing the last write. Hold a slow response while another edit occurs and release it. Ensure old task replay cursors still work and the page handles a second edit while a file is already dirty. Compare results with direct authoritative reads. Use an isolated generated tree and a low injected resource limit rather than host setting changes.

### Examples
A path edit starts an eligible Files read within 1 s and a Git read within 5 s under healthy conditions; a busy reader schedules one follow-up instead of overlapping. Editing ignored generated content outside Files and search demand does not trigger a Changes scan. A Workbench stage, partial delete or commit followed by push preserves immediate feedback without refreshing unrelated checkout rows, even alongside a registry change. One worktree save never fans out to a project-wide status read. A new search match after an earlier truncated result is subject to existing caps; the UI still states truncation.

## SCN.07: Center Stage and standalone review (FRQ.07, 12–13; NRQ.04)

### Scenario
**Actor:** developer reviewing the same checkout in two tabs. **Pre-conditions:** a center diff with expanded context and a standalone diff with a filtered list. **Triggers:** switch Inspector to Terminal, edit externally, expand Terminal, restore, change filter and stage a file. **Shall:** refresh exposed views independently of Inspector selection, preserve navigation, layout preferences and draft state, and never hydrate another revision.

### How to test
Hold the first context reply while replacing the patch. Separately edit a side before requesting context, withholding the watcher hint. Test combined local sections independently. Repeat with a nested file, external-session grant, narrow layout, a PR draft and a hidden standalone page. Send an outcome, fleet event and reconnect while hidden. Test a branch switch with delayed inventory, count sibling discovery calls and delay ignore checks.

### Examples
Old context cannot mutate the replacement; a version mismatch keeps coherent hunks with a retry. Split and wrap survive. The filtered position changes without jumping files. A terminal expansion keeps one PTY; restore reconciles once. A cold invalid URL shows diagnostics, not another tab's snapshot. A hidden tab starts no workspace read. Forget a linked checkout from a peer after grace expiry and verify retained content is purged without an inventory read. Compare an ambiguous stale response after root replacement with a vanished patch on the same authorized root. Branch and availability update in all relevant labels with zero unrelated probes; Files names appear before ignore checks complete.

## FRQ.12: Failure and access boundaries

### Scenario
**Actor:** an already connected client. **Pre-conditions:** valid and invalid scopes coexist. **Triggers:** duplicate requests, changed ownership, invalid target combinations, revoked or expired grant, Host symlink retargeting, invalid path, disconnection or slow receiver. **Shall:** never expand an owner's authority or lose unrelated coverage. No client-provided path establishes a recursive host watch.

### How to test
Through generated HTTP contracts and a real SSE connection, submit invalid task/project combinations, unknown members, stale worktree identities, revoked file grants and an over-limit update. Verify current connection registration, no raw path leakage from other interests, no cursor advancement by monitor events, release on close and successful retry with valid demand. Test a client that never opts in.

### Examples
Redirect `core.worktree` away from a registered project. The row omits status, no redirected target is observed and discard remains stale without touching either edit. A late subscription request for a previous connection cannot change the new one. Host `/` does not cause a recursive volume subscription. An access denial clears retained content. Existing non-monitoring clients keep earlier response and filtering defaults.
