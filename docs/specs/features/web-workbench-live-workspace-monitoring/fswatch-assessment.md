# Assessment Results: ironpark/fswatch v0.6.0 for event-driven worktree refresh

Scope: the published module, with emphasis on `Tree` for local Linux and macOS, CGO disabled. The intended consumer updates Git and file views after external edits without scheduled reconciliation. No Subfleet integration or library patch was applied. Separate source reviews covered Linux, Darwin, common delivery and the rest of the module. Source findings were checked against the pinned copy; distinguish local reproductions from deductions. This is not a line-by-line proof, an audit of every transitive dependency or a native Mac run.

## Key definitions and abbreviations

- `Tree` emits invalidations for registered roots. `Watcher` is a separate scanning API.
- `Lost` tells consumers to distrust incremental observations. `ErrUnwatched` ends the run when coverage cannot be supplied.
- A root is an explicitly requested directory. A child is an implicitly watched descendant. The distinction matters for failure handling.

## Summary

Counts: 1 strongly recommended (0 rare), 5 recommended (5 rare), 1 optional, 5 limitations and rare risks.

- FND.01: adding a worktree to a running subscription does not establish a safe point for taking a snapshot.
- FND.02–05: Linux can lose coverage silently or end an otherwise valid subscription. A later write, not just the first change notification, is essential to test.
- FND.06: a kernel overflow notification is not a completion signal for watch repair. FND.07 concerns native macOS verification.

## Issues Overview

- 🔴 Strongly recommended FND.01: A user switching projects may miss the first edit. This is an API constraint, not a broken synchronous guarantee.
- 🟠 Recommended FND.02 (rare condition): Replacing an existing empty child directory can leave its new contents invisible to the monitor.
- 🟠 Recommended FND.03 (rare condition): Restoring read access does not restore skipped subtree monitoring.
- 🟠 Recommended FND.04 (rare condition): Moving a parent can silently remove a separate nested subscription.
- 🟠 Recommended FND.05 (rare condition): A rename at the directory budget can terminate the stream without actual growth.
- 🟠 Recommended FND.06 (rare condition): A recovery read can finish before the missing watches have been restored.
- ℹ️ Optional FND.07: The published CI does not explicitly combine no-CGO and callback stress on both Mac architectures.

## Verification and coverage

- Tag `v0.6.0` points to `14dc36333864be303c12b179b8e5d949ce2b7e30`. All 41 files in the Go proxy archive matched the clean Git export byte for byte. Apache-2.0, Go 1.25 minimum, direct dependency `github.com/ebitengine/purego v0.11.1`. `go mod verify` passed. At inspection the GitHub API listed one contributor (28 contributions), zero stars and one fork. These are maintenance signals, not correctness evidence.
- Go 1.27.5, linux/amd64, local ext4, unprivileged user. Unchanged suite: `CGO_ENABLED=0 go test -count=1 -cover ./...` passed, 86.8% statement coverage of the selected build, not of macOS. `go test -race -shuffle=on -count=1 ./...` and two additional shuffled race runs of Tree/Source passed. Native Linux `CGO_ENABLED=0 FSWATCH_STRESS=3s go test -run '^TestSourceStress$' -v` passed (327,099 writes, 60 streams); reported paths are not a one-to-one count of writes. Linux race checks use a separate CGO-enabled build.
- CGO-disabled test binaries compiled for linux/arm64, darwin/amd64 and darwin/arm64. `go vet` passed on linux/amd64 and both Darwin targets. Upstream [CI run](https://github.com/ironpark/fswatch/actions/runs/48484683162) includes successful no-CGO jobs on macOS and Linux. Compilation and vet do not exercise foreign callbacks.
- Independent probes in `probes/`: 8 of 13 top-level Tree scenarios passed, 5 reproduced the issues below. A separate 14th test uses Watcher only. The failures persisted in the race build without a data-race diagnostic. Deterministic API ordering and watch bookkeeping are different from unsynchronized memory access.
- Positive controls: moving a fresh subtree in, renaming it to a fresh name, atomic file replacement and subsequent edits; replacing an explicit root; 3,000 atomic saves with a slow consumer followed by an independent peer edit; startup and dynamic budget exhaustion signaled; 150 start/write/cancel cycles with zero net FD and goroutine growth in the sample. Registering 5,001 directories took about 30 ms, and one leaf change arrived in about 25 ms with 25 ms coalescing configured. These are warm microprobes, not production bounds or proof of leak freedom.
- A real disposable linked checkout with separate watches for its files, private Git directory and shared refs produced hints on edit, add, commit and soft reset. A no-optional-locks status read emitted no hint in a 150 ms window. This does not imply the checkout alone covers Git metadata.

## Findings

### Strongly recommended

#### 🔴 FND.01: Live additions have no public installation barrier

- Location: `tree.go:178–201,334–359,438–480`; `notify_darwin.go:526–546`.
- Issue: `Add` and `Set` change desired roots. The loop later installs them, without emitting a baseline for newly covered roots. Startup readiness is not repeated. The Darwin stream starts at `SinceNow`.
- Impact: A snapshot immediately after Add can predate an edit that the new subscription never saw. There need not be a later edit to correct it.
- Case: The visible list adds a worktree while a shared Tree is busy. The user or an agent saves between the initial read and installation.
- Evidence: `TestLiveAddition` holds the event loop in a public readiness callback to force that ordering. The first write after Add was missed and the later control write arrived. This demonstrates possibility, not frequency. `tree.go:477` has only a private test hook.
- Recommendation: Use a stable subscription per physical checkout with an initial read after successful `OnReady`, shared by its consumers. If mutating one running set is necessary, require an installation acknowledgement or post-install invalidation of additions. `Ready` alone can also close on failure.
- Verification: Repeat the forced ordering; the current state must be visible after installation without a second write. Check startup error handling separately.

### Recommended

#### 🟠 FND.02: Destination path reused for a different directory (rare condition)

- Location: `notify_linux.go:450–452,537–567,687–698,711–750,1040–1061`.
- Issue: The arrival walk trusts the cached path without comparing the current directory identity. A watch is bound to the old inode. Later teardown forgets it without restoring the implicit child.
- Impact: The initial rename hint arrives but subsequent edits under the replacement can be missed indefinitely. Re-reading Git once does not restore event delivery.
- Case: A tool publishes a staged directory by renaming it over an existing empty subdirectory on the same filesystem. This differs from replacing an ordinary file or renaming to a fresh name.
- Evidence: `TestReplaceChild` uses Linux `rename(2)` via `syscall.Rename` because Go's `os.Rename` rejects an existing destination directory. Both the closed and held-open cases failed in three consecutive paired runs, and again under race. The subscriber saw the arrival, drained teardown notifications, then received no signal within one second for a new file. Ordinary file replacement passed.
- Recommendation: On directory arrival verify that an existing binding still represents the arriving inode. Replace stale aliases without deleting the newly registered binding when stale events drain. This needs a backend correction, not a timer in the UI.
- Verification: Require later writes in both variants, retain fresh-name and alias controls, verify a second replacement and cancellation.

#### 🟠 FND.03: Access restored, coverage not restored (rare condition)

- Location: `notify_linux.go:346–369,450–464,711–750,857–879`.
- Issue: A descendant permission error and non-root listing failure can be skipped. An attribute change alone does not run the directory-arrival walk.
- Impact: The monitor can appear healthy but never see later edits to that subtree.
- Case: Start with a mode-000 child, restore access, then save an unrelated file inside it.
- Evidence: `TestWorktreePermission` got the permission event but not the independent nested write after a quiet interval. Reproduced as a non-root user with and without race instrumentation.
- Recommendation: Surface a persistent coverage failure or re-register the skipped subtree when accessible. Continue to tolerate children that vanish during enumeration.
- Verification: Require either explicit failure or notification of a separate later edit; a chmod hint alone is insufficient.

#### 🟠 FND.04: A nested root disappears behind a parent move (rare condition)

- Location: `notify_linux.go:906–950`; `tree.go:555–573`.
- Issue: Removing descendant aliases after a parent moves out does not report displaced explicitly requested descendants. The move is attributed to the outer root.
- Impact: A consumer refreshing only the named roots can retain a removed or moved checkout as current.
- Case: Register both `R` and `R/group/repo`, move `group` outside `R`.
- Evidence: `TestNestedRoot` received only `R`, with no nested notification or termination within the observation window. The removal loop drops descendants without consulting requested roots.
- Recommendation: Detect displaced explicit roots during prefix removal and notify their owners or signal lost coverage. Do not rely on nested roots for independent routing without this property.
- Verification: Move the parent away and back. Check the nested consumer is informed or explicitly invalidated before a subsequent edit.

#### 🟠 FND.05: Rename fails at MaxDirs (rare condition)

- Location: `notify_linux.go:450–456,555–567,906–936,1040–1061`.
- Issue: Destination admission counts the old name before the source alias is retired. A temporary extra path can fail the entire source.
- Impact: Event delivery stops for the run, although the final tree fits the budget. Unlike FND.02, this failure is visible.
- Case: A watched root and one child fill a configured two-directory budget. Rename the child in place.
- Evidence: `TestRenameBudget` returned `ErrUnwatched` in repeated runs. `TestWorktreeDynamicLimit` confirms true growth also correctly signals the limit. The small cap is artificial, not a claim that the default is often reached.
- Recommendation: Treat this error as a reason to release and retry with backoff after churn settles. If amending the backend, reclaim only a proven stale alias before counting growth.
- Verification: The renamed leaf remains observable within the same cap, while adding a genuinely extra directory still fails explicitly.

#### 🟠 FND.06: Overflow wake precedes asynchronous repair (rare condition)

- Location: `notify_linux.go:634–675,839–893`; `tree.go:519–542`.
- Issue: On kernel overflow the source announces loss before rebuilding. Without Git-aware ignore, processing that batch does not wait for repair. The repair loop has no final invalidation.
- Impact: A consumer can finish its recovery read before a previously missed directory is covered. An edit in the remaining gap can then be invisible.
- Case: A large checkout produces a kernel overflow, a directory arrival is lost, and edits continue during repair.
- Evidence: Source ordering confirmed. The mock with a nil file rebuilds synchronously. Real kernel overflow was not forced; this is a reasoned race, not a measured loss rate. Internal queue coalescing alone is not proof of kernel overflow.
- Recommendation: Emit a final invalidation after healthy coverage returns, or restart affected subscriptions on known loss and reconcile once ready.
- Verification: Hold repair before installing a missing directory, consume the early wake, write there, release repair and verify a second read without another edit.

### Optional

#### ℹ️ FND.07: Exercise native callback churn in the shipping configuration

- Location: `.github/workflows/ci.yml:19–59`; `notify_test.go:15–22,168–250`; `notify_darwin.go:95–140,526–546`.
- Issue: No-CGO tests and Mac stress are separate steps. The latter does not explicitly disable CGO or cover both architectures.
- Evidence: The CI configuration separates those flags. No definite ABI mismatch or callback leak was established by source review.
- Recommendation: On available Intel and Apple Silicon Macs run the stress test with CGO disabled, and record skips and resource trends.
- Verification: Confirm real event delivery during and after subscription changes, cancellation and repeated garbage collection, not just successful compilation.

## Limitations and rare risks

- `tree.go:47–58,555–573`: root-level hints lack changed paths; snapshots must be bounded by visible consumers. [PR 1](https://github.com/ironpark/fswatch/pull/1) is not in this version. No assumption about its adoption.
- `notify.go:155–193`, `notify_darwin.go:312–328,437–465`: differing case in nested paths may route to a parent on case-insensitive APFS. Native spelling is unverified; no global case folding proposed.
- `tree.go:334–359,438–476`, `ignore.go:1191–1210,1246–1284,1381–1383`: setup and optional Git filters can delay cancellation; sibling enumeration precedes trimming. No full lifecycle rewrite justified by the measured simple case.
- `ignore.go:56–69`, `tree.go:555–573`: default exclusions and checkout-only observation cannot represent linked Git control paths or all tracked files. This is a scope constraint, not a library bug.
- `scan.go:78–84,1403–1408`: separate Watcher fingerprint mode panicked at `MaxSize=math.MaxInt64` on a small file (`TestScannerLimit`). Not reachable through Tree; zero already means unlimited. No integration change proposed.

## Assumptions

Local filesystem semantics, an unprivileged daemon, no safety polling, and live edits beyond application-owned actions. Short bounded waits demonstrate missing prompt delivery, not a mathematical guarantee of indefinite loss. The source explains why no follow-up work is scheduled in the reproduced silent cases.

## Open Questions

### QST.01: Native Darwin behavior

- Purpose: determine whether the foreign-thread callback path and nested root routing behave correctly in the actual deployment configuration. Impact: HIGH for a cross-platform release.
- Evidence needed: non-skipped native runs on supported architectures, including APFS case and replacement scenarios. Static review, cross-compilation and upstream CI cannot settle this on Linux. Resolve before selecting a production Darwin backend.

## Outside the scope of the check

No Subfleet source changes, no native Windows/BSD execution, no full purego audit, no forced host quota exhaustion and no long-duration soak. Non-target scanner and backend source review does not certify their behavior. No maintainer contact, patch submission or external issue creation.

## Next Steps

- Use FND.02–06 as regression cases for a corrected release or alternative. Keep FND.01 as a consumer invariant independent of backend. Run FND.07 before relying on native Mac behavior.
- Prefer evidence of repaired coverage rather than changing the agreed no-polling behavior. Evaluate a maintained patch only if ownership of release testing and updates is acceptable.

## References

- [Pinned source](https://github.com/ironpark/fswatch/tree/14dc36333864be303c12b179b8e5d949ce2b7e30), [module archive](https://proxy.golang.org/github.com/ironpark/fswatch/@v/v0.6.0.zip), [published CI](https://github.com/ironpark/fswatch/actions/runs/48484683162).
- Local files next to this report: `run/` clean source; `probes/` same export plus `adoption_test.go`, `limits_test.go`, `readiness_test.go`, `rename_test.go` and `worktree_test.go`. Linux reproduction in `probes/`: `CGO_ENABLED=0 go test -v -count=1 -run '^Test(Adopt|Worktree|LiveAddition|ReplaceChild|RenameBudget|NestedRoot)' .` and separately `CGO_ENABLED=0 go test -v -count=1 -run '^TestScannerLimit$' .`. Failures are the observed counterexamples, not an expected green suite. `linux.log`, `edge-race.log`, `rename.log` and `scanner.log` preserve the evidence.
