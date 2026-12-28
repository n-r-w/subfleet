# Analysis Results: Live Files and Git state in Subfleet

Decide how to pick up external edits in Web Workbench without turning idle browser tabs into recurring server jobs.

## Scope

Project Files (including plain folders), search, current file and diff, Changes, local branch and checkout indicators, and the worktree list. Includes changes from agents, editors, external shells and Subfleet. Focus: local Linux filesystems. Not covered: crawling the host browser, discovering un-fetched remote changes, or changing immutable commit views.

## Key definitions and abbreviations

- Worktree: one checkout, not the repository shared by multiple branches and not a chat.
- Watch: a kernel registration for a directory. An inotify instance can carry many watches. Limits are shared with other processes of the same user.
- Invalidation: a hint to read authoritative state again, not a replayable history of edits.
- Overflow: evidence that events were lost. ENOSPC during watch registration instead means coverage could not be established; a fresh snapshot does not repair it.

## Executive Summary

Choose OPT.03: shared, demand-driven observation with no scheduled scans on healthy local filesystems. Observe visible directory listings narrowly. Add recursive coverage when a visible Git status or search depends on the whole checkout, including visible worktree rows within a shared resource budget. Observe Git control paths separately. Coalesce before sending notifications and before expensive reads. Reconcile on subscription, known loss, reconnect and return to visibility. Keep manual refresh. The cost is one initial traversal per newly covered tree, memory proportional to covered directories, and possible staleness after silent misses. Do not promise continuous coverage for every registered checkout.

## Background and Context

Subfleet [5ac3dea1] intentionally used explicit disk refresh in `docs/specs/features/web-workbench-file-browser/solution.md`. `docs/specs/features/web-workbench-project-workspace/prd.md` excluded arbitrary shell events. Live refresh is a new requirement, not just a missing React timer. The requested scope includes all related views. Whether every off-screen checkout must be monitored continuously is a separate decision.

## Method and Data Sources

Read the upstream snapshots linked below and local Subfleet sources. Measured Linux primitives and Git commands, not the running Orca or t3code products. Used Python os.walk with directory exclusions, one nonblocking inotify instance, one add per directory and close, no symlink traversal. Six trials per tree; medians below exclude the first. Measured elapsed time and child CPU via getrusage. Git 2.53.0, ext4, separate mounts for Subfleet and temporary shallow clones. No cache eviction, kernel tuning, dependency installation or changes to the Subfleet checkout. The live working copy was not frozen. No physical I/O, kernel memory, power, network, cold-cache or full HTTP latency measurements. Do not extrapolate absolute timings to another server.

## Observations

### Orca: Linux runtime path

1. `src/main/runtime/files/watch/file-watches.ts` resolves authorized roots. `file-watcher-host.ts:227-303` shares a root across subscribers, waits for teardown before replacement, releases after the last subscriber, and isolates native work in a child. `src/main/filesystem/watcher-process/child-lifecycle/rust-sidecar-discovery.ts` distinguishes standalone Bun orcad (Rust only) from packages that can also use Node/Parcel. A Parcel fallback is not a universal Linux guarantee.
2. `native/orca-sidecar/src/linux_inotify.rs:265-436,645-945` registers directories and crawls descendants. It filters before descent, avoids following replacement symlinks, handles dynamically introduced directories and directory moves. Watch exhaustion and root registration failures are fatal to the crawl; other child failures can be skipped. This is not a guarantee of total coverage. No proactive per-tree watch count ceiling was evident in this crawl.
3. `src/shared/file-watch/watcher-ignore-dirs.ts` excludes `.git`, `node_modules`, `dist`, `build`, `.next`, `.cache`, `target`, `.venv`, `__pycache__`, `.dart_tool`, `.gradle`, `.turbo`, `.jj`, `.pytest_cache`, `.codegraph`, `.worktrees`. These names are not Git ignore semantics. Matching them against tracked paths would exclude 3 Subfleet files, 27 Orca files and 9 t3code files. Subfleet tracks `web/build/startupBudget.ts`, its test and `startupPolicy.ts`.
4. The Rust watcher defaults to 5,000 events per batch. Deferred crawls are bounded at 256 directories; saturation escalates to rescan. Kernel overflow requests re-registration/reconciliation. The shared UI event buffer also collapses excessive input into overflow. `file-explorer-watch-reconcile.ts` targets cached parents, including rename sources, with broader recovery when needed. A directory moved in with existing files cannot be recovered by registering future watches alone.
5. Runtime setup has a 60 s crawl deadline and two setup attempts. `runtime-root-watch-limit-retry.ts` recognizes a watch-limit failure and uses a separate exponential cooldown (5, 10, 20, 40, then 60 minutes maximum); a new subscriber can wake retry. Recovery emits overflow. This avoids immediately rewalking the same tree. A scheduled retry is not a scheduled Git status scan.
6. `use-worktree-git-status-observation.ts` and `git-status-refresh-scheduler.ts` distinguish consumer visibility, activity and safety. Baselines: 125 ms coalescing, 3 s activity gap, 60 s safety check, slow-task backoff up to 5 min. Huge status suppresses ordinary polling. Safety reads can reuse line statistics. The configured Rust delivery canary also writes a probe file with a 15 s interval when armed (`canary.rs`); that tests event delivery, not repo cleanliness. Orca is not a zero-idle-I/O design.

### t3code: separate signals for separate consumers

- `apps/server/src/vcs/VcsStatusBroadcaster.ts:392-415,574-596,745-764,1433-1656` shares channels and watches by working directory, serializes local refresh and distinguishes compact and detailed readers. It watches the containing directory because Git replaces files atomically. HEAD, index, HEAD.lock removal and reftable changes are meaningful; a plain folder can become a repository. The remote poller has its own cadence and idle backoff. Its five-minute idle cap is not a local tree scan interval.
- `apps/web/src/hooks/useWorkspaceRevision.ts` and `components/files/FileBrowserPanel.tsx` use completed tool activity and Git HEAD as refresh inputs. `useDirectoryEntries.ts:163-242` refreshes the root, marks cached folders stale and revalidates visible ancestors. A read in flight can have a single trailing read. `WorkspaceSearchIndex.ts` has its own watcher; finding it does not prove arbitrary editor saves update Files. No equivalent end-to-end guarantee for external edits was established from the Files path.

### Subfleet: where cost multiplies

- `web/src/components/files/ProjectTree.tsx` caches per folder and ignore mode. `internal/infra/projectdir/mentions.go` can walk recursively for ignored-inclusive search. Re-running search on every content write is unnecessary for path matching.
- `web/src/components/changes/Changes.tsx` refreshes on focus and outcome changes. `web/src/state/fleetRefresh.ts` includes both worktrees and changes in workspace refresh. `web/src/state/useProjectWorkspace.ts` separates counts from status. `internal/usecase/workspace/worktrees.go:58-177` with status inspects the main checkout and eligible linked checkouts with up to four linked workers. A single global workspace event per save can therefore fan out to unrelated checkouts. Four workers bound concurrency, not total work.
- `internal/infra/projectdir/status.go`, `diff.go`, `review.go` and `internal/infra/gitworktree/status.go` do different work (exclusions, status, ignored entries, per-file checks, line counts and commit information). Reuse signals, not necessarily the same response. Subfleet disables optional Git locks. A second save can change a file and its diff without changing the branch, status code or line counts.
- `api/operator/main.tsp` already provides a web SSE stream. Its current workspace event is broad. `go.mod` already lists fsnotify v1.9.0 indirectly. Its ordinary directory watches are nonrecursive; the library alone does not solve dynamic registration, resource budgets or recovery.

### Local experiments

| Tree | Registered directories | Files after exclusions | Register + close, ms | Status wall / CPU, ms | ls-files wall, ms | diff wall, ms |
|---|---:|---:|---:|---:|---:|---:|
| Subfleet, live | 345 | 2,258 | 2.1 | 5.6 / 8.4 | 1.2 | 6.4 |
| Orca, refreshed index | 5,029 | 50,149 | 42.6 | 60.3 / 140.7 | 6.9 | 10.7 |
| t3code, refreshed index | 6,018 | 41,645 | 46.9 | 58.7 / 129.0 | 6.1 | 10.7 |

Commands under `git --no-optional-locks`: `status --porcelain=v2 -z --branch --untracked-files=all --find-renames --`, `ls-files -z --cached`, `diff --numstat -z --no-ext-diff`. These are component probes, not a model that adds three commands to every request. CPU can exceed elapsed time because Git uses threads. The name exclusions apply to the watch probe only.

- Before one ordinary index-refreshing status in each disposable clone, median no-lock status was 602.5 ms (686 ms CPU) and 436.5 ms (511 ms CPU), respectively. The slow readings persisted through repeated calls. After that intervention the table above applied. Cache state and index freshness matter; this does not prove a specific internal Git cause. Do not enable optional writes in Subfleet to improve this benchmark.
- 5,029 actual registrations confirmed via `/proc/self/fdinfo`. Blocking for two seconds returned no events and used about 0.045 ms of process CPU. This is a short idle primitive check, not a measurement of kernel memory or the whole daemon. Host limits: 4,194,304 watches, 65,536 instances, 8,388,608 queued events. These are limits, not free capacity or portable defaults.
- In a disposable directory 1,000 temp-file writes plus atomic replacements generated 5,000 raw events in about 18 ms with the selected event mask. Exact counts vary. The kernel queue was not forced to overflow. Neither ENOSPC nor application crash recovery was injected.
- In a disposable linked checkout, `git add` touched the private Git index, commit touched the private index and shared branch ref, and `git reset --soft HEAD~1` changed the shared ref and removed private HEAD.lock without an index update. No ordinary checkout file event was needed. Watching the working files or HEAD alone misses real operations.

## Analysis and Interpretations

- A periodic read is not free, but neither is it always prohibitive. For five Orca-sized checkouts at the measured 141 ms CPU per status, a 3 s interval implies about 23% of one core, 60 s about 1.2%, before any diff or UI costs. At 686 ms CPU the same estimates are 114% and 5.7%. These are illustrative arithmetic, not measured five-checkout throughput. Warm filesystem calls need not cause physical disk reads.
- Monitoring all visible Git rows requires recursive ordinary-file coverage for each row if external edits must be visible. Metadata-only observation cannot detect an unstaged edit in a collapsed folder. Five Orca-sized trees imply roughly 25,000 directory registrations before exclusions are corrected. Conversely, observing just a displayed Files listing does not require that coverage.
- Copying Orca's ignore list would hide real work. Use repository-aware pruning only where a subtree is known to have no relevant tracked or visible entries. Never blindly omit `build`, `vendor` or all dot directories. Do not run `git check-ignore` once per path. Preserve explicit visible ignored folders/files via narrow watches. Plain folders have no Git-based pruning. A bounded fallback is preferable to an unbounded walk for ignored-inclusive search.
- A timer cannot make remote mounts reliable without actual reads. A healthy local watcher plus explicit reconciliation is a good default only if occasional silent staleness until focus or manual refresh is acceptable. A Git fetch is a separate network operation and must not be caused by a filesystem event.

## Hypotheses and Tests

- Confirm load on representative deployed storage with a cold open, idle tab, concurrent tabs, many linked worktrees, checkout and build. Count watches, elapsed setup, process CPU, RSS, actual disk reads, Git invocations and transferred bytes. Reject if idle work scales with elapsed time, two tabs double native registrations, or one edit scans every checkout. Test effort: short instrumented prototype; no production tuning required.
- Inject a small application budget, lost events and failed registration without changing host sysctls. Verify recovery after a moved-in directory, root replacement and reconnect. Verify a write during a slow refresh triggers one trailing refresh. Reject silent partial coverage. Cost: isolated integration cases, not a system-wide stress test.

## Options and Trade-offs

- OPT.01: Timed status and folder reads. Lowest implementation effort, predictable eventual convergence for the data actually read. Recurring cost, large spikes for many worktrees, and status alone misses same-status content edits. Choose only where reliable filesystem notifications are unavailable and bounded latency is required.
- OPT.02: Git control paths plus application activity and visible directories only. Lower startup cost, works well for agent-driven changes. Misses arbitrary edits outside shown folders, so it cannot fully satisfy live Git indicators. Useful degraded mode.
- OPT.03: Demand-driven recursive observation plus narrow subscriptions and recovery reads. Covers external edits on supported local mounts without a permanent scan. Moderate complexity: dynamic directory coverage, Git metadata and loss handling. Silent misses can persist until the next recovery trigger.
- OPT.04: OPT.03 plus adaptive periodic reconciliation. Highest coverage for silent misses only if all relevant data is actually reread. Extra cost even when nothing changes. Prefer only after observing missed updates on required filesystems or agreeing a maximum stale period.

## Recommendation

Adopt OPT.03 with OPT.02 as an explicitly indicated fallback. This is a proposed decision, not an implementation approval.

1. Key observation by verified physical checkout, respecting existing access and protected-path rules. Share across chats and tabs. Only subscribe while visible consumers need data. Prioritize active checkout, then visible list rows. Avoid churn on brief switches, and release unused coverage. Never follow arbitrary symlinks or recursively observe the entire common Git directory. Resolve private and common metadata via Git. Watch relevant parent directories for index, HEAD, refs, packed refs and ignore rules; handle repository creation and removal. Do not react to every lock creation, object write or read-generated event.
2. Treat tree membership, content and Git state separately. Update cached parents on rename, create, delete or type replacement. Reopen current file by path after atomic replacement, respecting grant checks. Refresh the current diff even with unchanged status; preserve position where possible. Do not reload immutable comparisons or silently change the target of an already reviewed destructive action. Refresh visible search on names and ignore changes. Keep an existing view visible during reads; show deletion/error rather than stale success.
3. Send bounded scoped hints on the existing stream, not raw filesystem events, full contents or repeated global workspace invalidations. Share Git work per checkout; update one list row without a full status list read. Refresh shared branch metadata for affected consumers, not every checkout's file state. Do not register an active tree twice when Files and Changes overlap.
4. Starting values for measurement, not requirements: coalesce for 150-300 ms without postponing indefinitely; at most one expensive refresh per checkout at once and one pending follow-up; space sustained Git reads by roughly 2-3 s after completion and increase the gap after slow reads. Handle immediate manual reads separately. Narrow file previews need not wait for Git. Bound total simultaneous scans and pending paths; collapse overflow into a single scoped recovery.
5. Subscribe before taking a fresh snapshot, record changes during registration and reconcile once ready. On overflow repair coverage as well as rereading visible state. If the root disappears, stop using its old identity. On ENOSPC, instance exhaustion, access errors or budget exhaustion, retain narrow coverage where possible, expose reduced freshness and the reason, preserve manual refresh and retry with backoff or on regained capacity. Do not raise host limits or repeatedly retry a full crawl. Set a daemon-wide budget from representative measurements, not this machine's unusually high sysctls.
6. No safety polling, synthetic file writes, external Watchman service, custom Rust sidecar or remote fetch by default. Keep recovery on visibility, reconnect and known loss. Revisit only with evidence of a concrete missed-update scenario.

## Action Plan

- First decide the freshness boundary below. The proposed success criterion is that all visible representations of the same checkout converge without a manual action in normal operation.
- Before adopting numeric limits, validate the resource and recovery hypotheses above. Treat existing worktree-list fan-out as a blocker to simply wiring every notification to `workspace_changed`.

## Assumptions

- Primary target is a Linux server with local filesystem semantics. Network mounts, cross-host writers and silent loss require separate validation. The visible worktree list is a consumer; a hidden tab or an unvisited registered project is not.

## Open Questions

### QST.01: Is recovery on a known signal sufficient?
- Purpose and impact: HIGH. An undetected missed update can persist in a continuously visible tab. Neither source inspection nor the local ext4 probe establishes a universal delivery guarantee.
- Decision needed: accept event-driven refresh with explicit recovery by default, or require a maximum stale interval even after silent loss. In the latter case specify the interval and affected surfaces before choosing OPT.04.

## References

- [Orca runtime root lifecycle](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/src/main/runtime/files/watch/file-watcher-host.ts), [limit retry](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/src/main/runtime/files/watch/runtime-root-watch-limit-retry.ts), [cooldown](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/src/main/filesystem/watcher-process/parcel-watcher-crash-fuse.ts).
- [Linux registration and recovery](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/native/orca-sidecar/src/linux_inotify.rs), [batch handling](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/native/orca-sidecar/src/watcher.rs), [exclusions](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/src/shared/file-watch/watcher-ignore-dirs.ts), [canary](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/native/orca-sidecar/src/canary.rs).
- [Orca Git observation](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/src/renderer/src/components/right-sidebar/source-control/sync/use-worktree-git-status-observation.ts), [scheduler](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/src/renderer/src/components/right-sidebar/source-control/sync/git-status-refresh-scheduler.ts), [Files reconciliation](https://github.com/stablyai/orca/blob/aef93ec24c7f938db53bff279cca1f310f4731d1/src/renderer/src/components/right-sidebar/file-explorer/watching/file-explorer-watch-reconcile.ts).
- [t3code broadcaster](https://github.com/pingdotgg/t3code/blob/bb6439df0ee26056011461b015ae968bbb485045/apps/server/src/vcs/VcsStatusBroadcaster.ts), [revision signals](https://github.com/pingdotgg/t3code/blob/bb6439df0ee26056011461b015ae968bbb485045/apps/web/src/hooks/useWorkspaceRevision.ts), [visible directory reads](https://github.com/pingdotgg/t3code/blob/bb6439df0ee26056011461b015ae968bbb485045/apps/web/src/components/files/useDirectoryEntries.ts).
- Subfleet paths above refer to the current workspace at analysis time. [fsnotify v1.9.0](https://github.com/fsnotify/fsnotify/blob/v1.9.0/fsnotify.go) documents nonrecursive watches and overflow.
