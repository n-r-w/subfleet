# Idea: RM34 Subscription Quota Display

## Definitions

See [terms.md](terms.md) and [docs/terms.md](../../../terms.md).

## Context and Problem

See [problem.md](problem.md). Visual layout, states, and interactions are captured in [mockup.html](mockup.html).

## Goal

Give operators continuous, low-noise visibility in Web Workbench (locally and remotely) into remaining or consumed subscription quota, burn pace, and reset schedules across their configured quota-capable Antigravity and Codex subscriptions, with a unified per-group breakdown popover, clear per-subscription staleness and error visibility, and persistent per-subscription visibility controls.

## Affected Scenarios

- Checking subscription headroom and reset countdowns in Web Workbench before starting a new chat or delegating multi-agent work.
- Spotting rapid burn pace or approaching exhaustion on any subscription or model group while parallel chats and subagents are running.
- Inspecting full model-group breakdowns (such as Antigravity `Gemini Models` versus `Claude and GPT models`) and optional plan or credit summaries in either `Remaining` or `Used` orientation.
- Continuing to monitor healthy subscriptions when one subscription's refresh fails or goes stale, and manually triggering an immediate refresh.
- Managing multi-backend and multi-account configurations: consolidating duplicate backend definitions for the same subscription, separating distinct accounts, omitting non-subscription authentication modes, and turning individual subscriptions off or back on in Settings.

## Scope and Non-Scope

In scope:
- Provider-agnostic subscription quota model (`subscription -> quota groups -> quota windows` with usage share, duration, optional reset time, and optional plan and credit summaries) surfaced through the daemon Operator API and live event stream.
- Initial quota collectors for configured Antigravity (`agy usage --json`) and Codex (`codex app-server` `account/read` and `account/rateLimits/*`) backends.
- Automatic discovery strictly from Subfleet's active backend configuration (updated on configuration live reload), subscription deduplication across backends sharing one account, silent omission of explicit non-subscription authentication modes, and error reporting for signed-out or failing subscriptions.
- Daemon-side snapshot caching and refresh lifecycle combining passive provider push updates (where supported), initial Workbench connection refresh, debounced post-turn refresh on daemon-run turns, low-frequency periodic polling while Workbench is connected, and deduplicated manual refresh.
- Persistent daemon-wide operator preferences for display mode (`Remaining` default versus `Used`) and per-subscription enabled state, decoupled from `config.yaml` via SQLite shared settings (`RM50`).
- Web Workbench UI: left TopBar indicator (with narrow-viewport bottleneck summary), unified single-level breakdown popover, and a `Subscription quota` section in `Settings > General`.

Out of scope:
- Scanning or probing unconfigured CLI binaries outside Subfleet's active backend configuration.
- Login flows, credential management, billing or plan upgrades, or enforcing quota budgets or throttling in Subfleet.
- Per-chat, per-subagent, or per-session token and cost accounting (`RM43` and `RM47`).
- Detecting native turn completions of external root orchestrators outside Subfleet.
- Accessing, reading, copying, mounting, or passing Antigravity authentication tokens outside standard `agy` CLI invocations.

## Requirements

### Functional Requirements

- [X] FRQ.01: Discover quota-capable subscriptions exclusively from Subfleet's active backend configuration (never scanning unconfigured executables on `PATH`) and reconcile the discovered subscription list automatically when configuration reloads live.
- [X] FRQ.02: Consolidate multiple configured backends targeting the same provider and effective CLI home/state environment into one subscription entry (for example, `antigravity` ACP and `antigravity_tmux` sharing the default CLI home, or multiple Codex backends sharing the same `codex_home`), without cross-home runtime account merging. When a single subscription exists for a provider, display the provider's standard label (`Antigravity`/`AGY`, `Codex`); if distinct CLI homes produce multiple entries for the same provider, label each entry with its configured backend name rather than inventing abbreviations.
- [X] FRQ.03: Silently omit configured backends whose provider has no quota capability or whose active authentication mode is a non-subscription mode (such as Codex `apiKey`, `amazonBedrock`, or `gcp`). When a subscription-eligible backend fails to probe (including signed-out or expired authentication, timeout, or CLI/RPC failure), surface that subscription's failure without suppressing healthy subscriptions.
- [X] FRQ.04: Model quota data in a provider-agnostic hierarchy (`subscription -> quota groups -> quota windows` plus optional plan label and credit summary), ordering windows within each group from shortest duration to longest (for example, `5h` above `Weekly`) regardless of raw provider order, and deriving window labels and durations from reported provider metadata rather than assuming fixed slot meanings.
- [X] FRQ.05: Render the subscription quota indicator in the left side of the 34px TopBar after the Connection and Global Activity status slots, separated by a standard `1px x 16px` vertical divider, matching [mockup.html](mockup.html). Omit the indicator and its divider completely when no enabled subscription has reported data or an error, or while the Workbench live stream is disconnected or reconnecting.
- [X] FRQ.06: Encode each enabled subscription in the desktop (`>= 920px`) TopBar as a short label paired with 1 or 2 stacked horizontal micro-bars (single vertically centered bar when only one window exists) and a short relative reset countdown (`42m`, `3h`, `4d`, `6d`; full countdown such as `1h:12m` when exhausted; window key fallback when unused without a reset time), without displaying percentage numbers at rest. For multi-group subscriptions, summarize each window duration in the TopBar using the lowest remaining share across all groups (breaking ties by earliest reset time). Show a crisp pace tick on every active window with known duration and reset time. Below `920px`, collapse the desktop strip into a single compact bottleneck gauge (mini-ring + worst-case percentage across all enabled subscriptions and groups, plus reset countdown when exhausted, a compact error marker when all enabled subscriptions have only probe errors, and a subtle `!` cue when any subscription is stale or errored alongside healthy windows); at `<= 480px`, collapse the gauge further into a `26x26px` ring-only icon button (or `!` error icon) that fits within the existing TopBar without horizontal overflow and opens the same viewport-clamped breakdown popover.
- [X] FRQ.07: Clicking or activating the TopBar quota indicator opens one unified single-level breakdown popover (dismissible via outside click or `Escape`, closing automatically on disconnect) containing:
  - Header with title `Subscription quota`, freshness subtitle (`Updated HH:MM` with full-precision tooltip), segmented `Remaining | Used` mode toggle (default `Remaining`, kept solely in the popover header while persisting across reloads), and a quiet `26x26px` manual refresh (`↻`) button with in-flight spinner feedback.
  - Per-subscription sections showing subscription name, optional plan label, optional human-readable credit summary (displaying `Credits: Unlimited` when unlimited or formatting numeric balances cleanly without inventing a currency symbol unless the provider reports one), group subheadings (omitted when only one group exists; exposing provider model lists in hover tooltips), and aligned window rows (window label, horizontal bar with pace tick, tabular percentage, and relative reset countdown or `—`, with exact reset date/time and pace explanation in row tooltips and no bottom legend strip).
- [X] FRQ.08: Keep health color thresholds identical in both display modes based on remaining share: healthy (`> 25%` remaining), warning (`<= 25%` remaining), critical or exhausted (`<= 10%` remaining / `0%`). In `Remaining` mode bars drain from `100%` toward `0%` (empty red-bordered track at `0%`, and a red-outlined ring with critical cue in the compact/phone gauge so `0%` never looks neutral) and the pace tick shows remaining window time share; in `Used` mode bars fill from `0%` toward `100%` (full red bar at `100%`, calm empty track at `0%`) and the pace tick shows elapsed window time share. Toggling `Remaining | Used` updates the popover, desktop TopBar micro-bars, and narrow/phone gauge in sync.
- [X] FRQ.09: Preserve last known quota data on partial refresh failures: when refreshing a subscription with an existing cached snapshot fails, keep its last cached groups and windows marked `Stale · HH:MM` in the popover, display the full original error message inside that subscription's section, and show a muted stale indicator (`!`) in the TopBar without affecting healthy subscriptions. When a subscription's initial probe fails with no cached snapshot yet, display its muted label with an error marker (`!`) in the TopBar and its full original error message inside the popover with no fabricated bars.
- [X] FRQ.10: Cache latest quota snapshots in the daemon so Workbench loads and reloads render immediately, and keep data fresh via:
  - Passive push notifications from active backend sessions where supported (Codex `account/rateLimits/updated`).
  - Automatic refresh on Workbench connection when enabled subscriptions lack fresh cached data.
  - Debounced refresh for the affected subscription after a managed chat or delegated subagent turn settles on a quota-capable backend.
  - Low-frequency periodic polling (around every 5 minutes) only while at least one Workbench client is connected, pausing when no Workbench clients are connected.
  - Deduplicated manual refresh from the popover (`↻`) that coalesces concurrent in-flight probes per subscription.
  - Live push invalidation/updates to connected Workbench clients when cached quota state changes.
- [X] FRQ.11: Persist operator quota preferences (display mode `Remaining | Used` and per-subscription enabled/disabled state, enabled by default) daemon-wide via shared settings (`RM50`) independently of `config.yaml`, synchronizing changes across open browser tabs.
- [X] FRQ.12: Render a `Subscription quota` section inside `Settings > General` (below `Sending while working`) listing discovered quota-capable subscriptions with switches enabled by default. Disabling a subscription immediately stops quota probing/polling for it and hides it from both TopBar and the quota popover; re-enabling restores it and triggers a fresh probe if needed. Keep this Settings section available even when all subscriptions are disabled so the operator can always re-enable them, and omit the section completely when no quota-capable backends are configured.

### Non-Functional Requirements

- [X] NRQ.01: Strictly use standard provider CLI and protocol interfaces (`agy usage --json`, `codex app-server` `account/read` and `account/rateLimits/*`) and never access, read, copy, mount, or pass Antigravity authentication tokens outside standard `agy` invocations.
- [X] NRQ.02: Format all visible dates, times, tooltips, and reset countdowns consistently through Web Workbench's shared time-formatting module (locale-independent English short months and 24-hour `HH:MM` clock, full timestamp with seconds in tooltips, and canonical countdown units), and satisfy both dark and light Workbench themes and existing TopBar/Settings quiet-chrome visual conventions.
- [X] NRQ.03: Keep initial quota API payloads compact and bounded, preserve complete original error messages and causes in Operator API responses and UI error cards, and keep internal technical identifiers or protocol wrappers out of Web Workbench views.
- [X] NRQ.04: Keep daemon probe failures, timeouts, and slow provider CLI calls isolated from chat execution, live stream delivery, and unrelated subscriptions, bounding each probe with a timeout and never blocking Workbench startup or reload on a live probe.

## Justification of Requirements

- `FRQ.01`, `FRQ.02`, `FRQ.03`, and `FRQ.12` prevent duplicate entries, non-subscription noise, and unwanted polling so quota telemetry remains accurate and unobtrusive across multi-backend configurations (`PRM.01`).
- `FRQ.04`, `FRQ.05`, `FRQ.06`, `FRQ.07`, `FRQ.08`, and `NRQ.02` directly eliminate `PRB.01` and `PRB.02` by giving operators at-a-glance bottleneck, pace, and reset visibility in the TopBar plus full per-group breakdowns in one popover without leaving Web Workbench or requiring host shell access.
- `FRQ.09`, `FRQ.10`, `FRQ.11`, and `NRQ.04` ensure quota telemetry stays fresh across remote reloads, parallel subagent turns, and transient provider failures without blocking active work or running idle background probes when Workbench is closed.
- `NRQ.01` and `NRQ.03` enforce Subfleet's authentication boundary, Operator API visibility rules, and remote-link efficiency constraints.
- Changes from [proposal.md](proposal.md):
  - Updated TopBar anchor from after the retired `Live` pill to after the redesigned Connection and Global Activity slots (`FRQ.05`), and aligned disconnected-state hiding with Global Activity (`FRQ.05`).
  - Updated Settings placement from the retired TopBar Settings popover to `Settings > General` inside the tabbed Settings modal (`FRQ.12`).
  - Replaced fabricated USD credit formatting in the earlier mockup with unit-safe credit formatting matching observed Codex `CreditsSnapshot` responses (`FRQ.07`).
  - Specified explicit initial-error behavior when a subscription fails before any cached snapshot exists (`FRQ.09`).

## Critical Scenarios

See [scenarios.md](scenarios.md) for detailed EARS scenarios:
- `SCN.01`: Configuration-driven discovery, deduplication, auth filtering, and live reload (`FRQ.01`, `FRQ.02`, `FRQ.03`, `NRQ.01`).
- `SCN.02`: Provider-agnostic rendering, window ordering, pace, credits, and responsive collapse (`FRQ.04`, `FRQ.05`, `FRQ.06`, `FRQ.07`, `NRQ.02`, `NRQ.03`).
- `SCN.03`: Display mode switching, threshold invariance, and daemon-wide persistence (`FRQ.07`, `FRQ.08`, `FRQ.11`).
- `SCN.04`: Partial refresh failure (`Stale`), initial uncached error, and coalesced manual refresh (`FRQ.03`, `FRQ.09`, `FRQ.10`, `NRQ.03`, `NRQ.04`).
- `SCN.05`: Caching, passive push, post-turn debounce, periodic polling, and disconnect lifecycle (`FRQ.05`, `FRQ.10`, `NRQ.04`).
- `SCN.06`: Per-subscription visibility toggles in `Settings > General` and zero-clutter omission (`FRQ.05`, `FRQ.11`, `FRQ.12`).

## Open Questions

None.

## Technical Supplement

None. Implementation architecture and contracts belong in `architecture.md` and `solution.md`.

## References

- [problem.md](problem.md)
- [terms.md](terms.md)
- [mockup.html](mockup.html)
- [proposal.md](proposal.md)
- [RM50 Shared Settings PRD](../shared-settings/prd.md)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
