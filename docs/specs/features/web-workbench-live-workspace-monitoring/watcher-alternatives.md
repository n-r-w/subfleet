# Analysis Results: Alternatives to ironpark/fswatch for Subfleet

Choose between a ready-made recursive Go watcher, platform bindings, a separate daemon and selective reuse of the v0.6.0 source. The goal is timely Files and Git updates without scheduled filesystem or Git scans.

## Scope

Local Linux and macOS, Intel and ARM64, unprivileged user, live edits from any process. Includes handling of exclusions, resource use, coverage loss and shipping implications. No changes to Subfleet, its dependencies, release jobs or host settings. This is a comparative screen, not a second full library audit.

## Key definitions and abbreviations

- **Registration**: a kernel subscription. Suppressing delivery after registration does not reduce the number of Linux watches.
- **Binding**: library exposing OS events. A binding need not maintain recursive coverage or know about Git.
- **Rebind**: stop observing an obsolete directory and attach to the directory now at the relevant path.

## Executive Summary

None of the examined embedded cross-platform watchers meets the criteria unchanged. Prefer a small internal component using existing bindings rather than maintaining a second cross-platform library. On Linux, retain fsnotify as the first choice with explicit directory lifecycle management. On macOS, evaluate the native FSEvents binding with CGO first, not kqueue for whole trees. A narrow adaptation of ironpark's Darwin code is a fallback if native validation or packaging fails. The Linux backend is not the part to copy.

## Background and Context

The [previous audit](fswatch-assessment.md) established concrete failures after child replacement, restored permissions and live additions. A delayed or coalesced hint is acceptable; indefinite loss of subsequent updates is not. Known loss calls for a recovery read after coverage is restored, not permanent polling. The current release workflow (`.github/workflows/release.yml:44–60`, local revision `98d07f0c`) builds four archives on Ubuntu with CGO disabled. `go.mod` already lists fsnotify v1.9.0 indirectly and x/sys v0.50.0 directly.

## Method and Data Sources

Source inspection of tagged versions and pinned revisions below. Linux amd64, ext4, Go 1.27.5. Probes ran in temporary copies with their own declared module versions, not a modified Subfleet build. No native macOS host was available. External probe test files and logs collected during the comparison are sufficient to repeat the focused tests inside the corresponding upstream source exports. Probe expectations are Subfleet requirements, not necessarily promises in library contracts.

## Observations

### Ready-made Go options

| Candidate | Relevant evidence | Consequence |
|---|---|---|
| `sgtdi/fswatcher/v2` v2.1.0 | Recursive inotify and native FSEvents with CGO; no-CGO Darwin uses kqueue. Path events, ready channel, dynamic addition, overload counters. Linux probes below. | Nearest complete API, but native coverage and filtering do not satisfy the server requirement. |
| `rjeczalik/notify` 6f12d56 and `syncthing/notify` c7027d4 | Linux event loops explicitly discard `IN_Q_OVERFLOW`; watchpoint delivery drops when the channel is full. Syncthing adds its own full-buffer handling. | A larger channel does not restore lost kernel information. Neither directly supplies the required recovery signal. |
| Mutagen 6ccfeaa | Its native recursive Linux option is behind `mutagensspl && mutagenfanotify` and checks `CAP_SYS_ADMIN` and `CAP_DAC_READ_SEARCH`. Its Mac implementation uses `fsnotify/fsevents` v0.2.0. | No reason to grant additional process capabilities. The Mac integration is a useful reference. This is a property of Mutagen's implementation, not a claim about all fanotify modes. |
| `bduffany/godemon` 5a7142b | Its module selects `fsnotify/fsevents` v0.2.0. | No independent Mac binding advantage over taking the binding directly. Not benchmarked. |
| `iafan/go-fsevents` 59156e0 | CGO callback sends paths, nonblocking default drops when full. | Inadequate for explicit loss recovery without changes. |
| Watchman | Subscriptions, recovery recrawls and OS-level Linux exclusions. Requires separately managed software and project-specific local configuration for `ignore_dirs`. | Viable if a second service is acceptable. Not installed or executed. |

### Linux probes

**sgtdi v2.1.0.** Hidden paths enabled, default filename ignores replaced with an empty set, `node_modules` excluded by regex. Two CGO-disabled runs plus one run under the race detector. Checked a later, distinct file write, not just the parent change. In each run:

- Ordinary saves, an in-tree rename and an immediate write after live `AddPath` passed.
- Replacing an existing empty child with a staged directory via Linux rename, restoring access to a mode-000 child, and replacing the observed root did not yield the later file event within one second. Partial and lost counters remained zero. Root replacement can be handled explicitly by the consumer; these results do not imply all three are violations of the library contract.
- The excluded test write was suppressed, but `/proc/self/fdinfo` showed 1,003 watches: root, source, node_modules and 1,000 descendants. In `watcher_linux_inotify.go:407–438`, initial recursive registration walks despite the regex and silently skips several errors. Directory teardown at lines 215–244 and 470–478 removes by path, which allows stale teardown to affect a replacement. Event ordering was not instrumented to prove the exact kernel sequence.

**fsnotify v1.9.0 and v1.10.1.** Both expose nonrecursive registrations; recursive mode is test-only. We supplied lifecycle actions explicitly. These are binding probes, not a finished recursive watcher or a like-for-like feature comparison.

- Both passed closed and held-open child replacement with an explicit re-add on parent creation, registration after restored access, fresh creation and rename with retirement of the old watch before adding the new one. Four repetitions each without CGO and twenty repetitions of those positive paths per version under race. Caller-side pruning of the same excluded tree left two kernel registrations. The probes did not test a whole moved subtree, concurrent registration churn, or a full recovery cycle.
- Negative control: simply adding the new name after receiving creation without retiring the old name missed a subsequent create in all four trials per version. `backend_inotify.go` can reuse a known watch descriptor and removes watches on `IN_MOVE_SELF`. This is a consumer ordering constraint, not proof of a defect in the nonrecursive API. A rename of an entire subtree also requires handling descendants, not just its top directory.
- Linux `ErrEventOverflow` is exposed to the caller. Real kernel queue exhaustion was not forced. No advantage from upgrading solely for these cases. The temporary upstream modules use x/sys v0.13.0; repeat against the selected Subfleet module graph before relying on the result.

### Darwin choices

`fsnotify/fsevents` v0.2.0 supports stream lifecycle, file paths, `WatchRoot` and `MustScanSubDirs`. It is a small binding, not a guarantee of application-level recovery. Its README explicitly warns about maintenance and testing. The callback sends synchronously to `Events` (`wrap.go:259–282`), so slow readers and shutdown under load need native testing. The stream creation path (`wrap.go:401–447`) passes a created stream to the dispatch API before checking start success. Inspect native startup failure behavior, not just compilation. A native macOS CI job with CGO for the Darwin artifacts is the straightforward packaging route; Linux can remain unchanged. No requirement for end users to install a separate watcher daemon with this option.

The `ironpark` alternative is source reuse, not a free-standing small Darwin package. `notify_darwin.go` is 568 lines and depends on shared queue, filtering, path resolution and stream ownership plus purego v0.11.1. The Linux, Darwin, common notify and Tree files together are 2,800 lines before ignore helpers and tests. These are source counts, not implementation estimates. The previous findings involve Linux and shared logic; copying those files unmodified reproduces the problem. A Darwin-only adaptation would retain responsibility for callback lifetime, ABI, loss flags, path spelling, cancellation and Go runtime updates. Preserve the Apache-2.0 license, applicable notices and prominent change notices on modified files if code is reused. No separate published module is required.

## Analysis and Interpretations

- **Prefer owning policy over kernel interop.** The Linux tests demonstrate that explicit lifecycle ownership changes the result even with the same binding. They do not prove a complete implementation will be small. A ready-made watcher that needs a second independent coverage tracker duplicates the hardest part.
- **Prefer one active subscription per checkout, shared by its consumers.** Keep visible Files demand distinct from recursive Git demand. Apply exclusions before walking when possible; a fixed name blacklist is not equivalent to tracked-file semantics. Private Git metadata and shared references need their own coverage. Preserve current views during recovery and expose unavailable live updates instead of pretending partial coverage is current.
- **Avoid importing an entire watcher for a single OS.** Native bindings minimize the amount of copied code but move Mac builds to native tooling. Source adaptation trades this packaging work for continued maintenance of low-level calls. GitHub popularity was not used as a correctness criterion.

## Hypotheses and Tests

- Linux: a bounded registration component can correctly handle subtree moves, rapid replacements, root disappearance/recreation and overflow. Test on nested trees with a write after each transition and with a forced small budget; invalidate the option if a healthy-looking subscription stops delivering. The existing probes only validate primitives.
- Darwin: a native CGO binding can survive churn without hangs, stale callbacks or missed recovery. On Intel and Apple Silicon exercise repeated start/stop during writes, stalled receivers, moved roots, APFS case and Unicode names, failed starts, and loss handling. Validate both release archives. A failed native trial should trigger comparison with the narrow purego alternative, not a regression to kqueue for full trees.

## Options and Trade-offs

- OPT.01: A single unmodified Go watcher. Lowest apparent integration cost; none screened passed the relevant checks for both systems.
- OPT.02: Internal Subfleet component plus fsnotify on Linux and native CGO FSEvents on macOS. Targeted ownership, no extra runtime service. Cost: Linux registration logic and Darwin packaging/testing.
- OPT.03: Same Linux approach, adapt only the Darwin FSEvents portion of ironpark through purego. Keeps CGO-disabled packaging but assumes low-level maintenance. No need for the scanner, fingerprinting, Git workers, polling fallback, full Tree or Linux backend.
- OPT.04: Watchman as a separate service. Lower native implementation burden but additional installation, lifetime, configuration, memory and recovery behavior outside Subfleet. Evaluate if native lifecycle code grows disproportionate.

## Recommendation

Prefer OPT.02 as the candidate for validation, not unconditional dependency approval. Keep OPT.03 as a narrow fallback. There is no measured reason to fork the entire library, copy its Linux backend or publish a separate module. Keep the agreed no-scheduled-scan policy.

## Action Plan

- First resolve QST.01. The deciding evidence for OPT.02 is native Mac behavior and a Linux subtree/coverage trial, not another comparison of star counts.
- Only after that, select the exact dependency versions and release changes. Keep the existing manual refresh and recovery triggers in scope.

## Assumptions

Subfleet remains a single user-installed daemon and runs without additional privileged capabilities. Normal mode does not poll Git or the worktree periodically. Local filesystems only.

## Open Questions

### QST.01: Is a Mac-specific release build preferable to maintaining a native binding?
- Purpose: choose between OPT.02 and OPT.03. Impact: HIGH for the release workflow and long-term ownership.
- Evidence: current builds run on Ubuntu with CGO disabled, while the preferred native binding requires CGO. Neither option has been executed on native Mac hardware in this review.
- Resolve by choosing the acceptable packaging trade-off, followed by native validation before integration.

## References

- [sgtdi Linux](https://github.com/sgtdi/fswatcher/blob/v2.1.0/watcher_linux_inotify.go#L373-L440), [Darwin](https://github.com/sgtdi/fswatcher/blob/v2.1.0/watcher_darwin_fsevents.go#L246-L260), [API](https://github.com/sgtdi/fswatcher/blob/v2.1.0/watcher.go#L304-L345).
- [rjeczalik overflow handling](https://github.com/rjeczalik/notify/blob/6f12d5684fcf4da7cac0c44c1aeae5456e1e0e06/watcher_inotify_amd64.go#L285-L288), [Syncthing fork](https://github.com/syncthing/notify/blob/c7027d4f74656bce61a5f64b48e7283698f31964/watcher_inotify.go#L267-L270), [Syncthing caller](https://github.com/syncthing/syncthing/blob/3660f2d626960b46c4f299bbb63c4edcd0e4e2e1/lib/fs/basicfs_watch.go#L67-L82).
- [Mutagen Linux prerequisites](https://github.com/mutagen-io/mutagen/blob/6ccfeaaf4dfd261e59ef9aac56e3c157b62e605b/sspl/pkg/filesystem/watching/fanotify/fanotify.go#L56-L68), [Mutagen Darwin binding](https://github.com/mutagen-io/mutagen/blob/6ccfeaaf4dfd261e59ef9aac56e3c157b62e605b/pkg/filesystem/watching/watch_recursive_darwin_cgo.go#L108-L116).
- [fsnotify Linux](https://github.com/fsnotify/fsnotify/blob/v1.9.0/backend_inotify.go#L258-L286), [public recursion limitation](https://github.com/fsnotify/fsnotify/blob/v1.10.1/fsnotify.go#L503-L510), [FSEvents binding](https://github.com/fsnotify/fsevents/blob/v0.2.0/wrap.go#L259-L283), [maintenance note](https://github.com/fsnotify/fsevents/blob/v0.2.0/README.md#L25-L28), [iafan delivery](https://github.com/iafan/go-fsevents/blob/59156e069c76d50a3e1b47f1a8c02ba5d2faf07a/fsevents_cgo.go#L112-L117).
- [Watchman subscriptions](https://facebook.github.io/watchman/docs/cmd/subscribe), [exclusions](https://facebook.github.io/watchman/docs/config#ignore_dirs), [recrawls](https://facebook.github.io/watchman/docs/troubleshooting#recrawl).
- [ironpark Darwin](https://github.com/ironpark/fswatch/blob/v0.6.0/notify_darwin.go), [license](https://github.com/ironpark/fswatch/blob/v0.6.0/LICENSE).
