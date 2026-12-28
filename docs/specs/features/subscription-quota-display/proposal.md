# RM34 Proposal: Subscription Quota Display

## Overview

Collect and display subscription quota across configured quota-capable backends in Web Workbench, surfacing data through backend-specific driver/profile capabilities and the Operator API.

The initial implementation targets Antigravity (`agy usage --json`) and Codex (`codex app-server` `account/rateLimits/*`), while keeping the UI and API model provider-agnostic (`subscription -> groups/buckets -> time windows with percentage and reset time + optional plan/credits`) so future providers can plug in without redesigning the interface.

## Approved UI Design

Interactive reference: [mockup.html](mockup.html).

### TopBar Indicator (Left Telemetry Zone)

- **Placement:** Render in the left side of the 34px `TopBar` immediately after the `Live` status pill, separated by the standard `1px × 16px` vertical divider. Keeping quota telemetry on the left preserves the right side strictly for actions and panel controls.
- **Zero-clutter omission:** When no enabled configured backend supports subscription quota, omit both the indicator and its divider completely without placeholders.
- **Visual encoding (`Bars + time` with pace tick):**
  - Render one compact segment per enabled subscription: short subscription label followed by 1 or 2 stacked horizontal micro-bars (`5h` on top, `Weekly` below; a single vertically centered bar when only one window exists, such as weekly-only plans) paired with a short relative reset countdown (`42m`, `3h`, `4d`, `6d`; full countdown such as `1h:12m` when exhausted; window key fallback when unused with no reset scheduled).
  - Do not display percentage numbers in the TopBar at rest.
  - Render a crisp vertical **pace tick** on each active bar showing time progress within the window (remaining window share in `Remaining` mode, elapsed window share in `Used` mode), giving an immediate visual burn-rate cue.
  - For multi-group subscriptions (for example, Antigravity `Gemini` and `Claude / GPT`), summarize each window key in the TopBar using the lowest remaining percentage across all groups so any bottleneck is visible immediately without changing TopBar width.
- **Responsive narrow viewport (`< 920px`):** Collapse the multi-subscription strip into a single compact bottleneck gauge (mini-ring + worst-case percentage, plus reset countdown when exhausted); tapping opens the same popover.

### Unified Breakdown Popover

- **Single-level popover:** Clicking the TopBar indicator opens one unified popover showing all enabled subscriptions at once (no nested provider sub-popovers). Dismisses on outside click or `Escape`.
- **Header:** Title (`Subscription quota`), freshness subtitle (`Updated HH:MM`, with full timestamp in tooltip), compact segmented mode switcher (`Remaining | Used`, defaulting to `Remaining`), and a `26×26px` quiet ghost manual refresh button (`↻`).
- **Body:**
  - Grouped by subscription (with optional plan label and optional credits line), then by model/limit group when a subscription reports multiple groups (exposing the group's model list in hover tooltips).
  - Aligned window rows: window label (`5h`, `Weekly`), horizontal bar with pace tick (explained via row tooltip; no bottom legend strip), tabular percentage, and relative time until reset (exact date and time in tooltip; `—` when unused with no reset scheduled).
- **Display mode (`Remaining` vs `Used`):**
  - Switching `Remaining | Used` updates both the popover and the TopBar micro-bars (and narrow-viewport pill) in sync and persists as an operator preference.
  - `Remaining` (default): bars drain from `100%` toward `0%` (empty red-bordered track at `0%`).
  - `Used`: bars fill from `0%` toward `100%` (solid red full bar at `100%`; calm empty track at `0%` unused).
  - Health color thresholds remain identical in both modes: healthy (`> 25%` remaining), warning (`<= 25%` remaining), critical/exhausted (`<= 10%` remaining / `0%`).
- **Per-subscription errors and staleness:** If refreshing one subscription fails, display the inline error inside that subscription's section while retaining its last cached values marked `Stale · HH:MM` (with a muted stale marker in the TopBar) so healthy subscriptions remain unaffected.

## Discovery, Visibility Settings, and Refresh

- **Automatic discovery from configured backends:** Probe only backends registered in Subfleet's active backend configuration (never scanning unconfigured binaries on `PATH`).
- **Deduplication and multi-account support:** Deduplicate multiple configured backends pointing to the same underlying subscription (for example, `antigravity` ACP and `antigravity_tmux`, or Codex backends sharing the same `codex_home` / `accountId`), while showing distinct accounts (for example, separate `codex_home` directories) separately under their configured names. Silently omit backends whose active auth mode has no subscription quota (such as pay-as-you-go API-key auth) rather than surfacing persistent errors.
- **Per-subscription toggle in Settings:** Extend the existing TopBar `Settings` popover (below `Sending while working`, `Memory & Search`, and `Git`) with a `Subscription quota` section listing discovered quota-capable subscriptions with switches enabled by default. Disabling a subscription stops quota polling for it and hides it from both TopBar and the quota popover; keeping toggles in `Settings` guarantees disabled subscriptions can always be re-enabled even when all are turned off and the TopBar strip is hidden. Omit the section when no quota-capable backends are configured.
- **Storage flexibility for planned DB-backed configuration:** Subfleet plans to move most runtime configuration from `config.yaml` into database-backed UI-managed storage, leaving only minimal bootstrap settings (such as server listener settings) in the config file. Requirements and implementation must therefore decouple backend discovery and operator quota preferences (`Remaining | Used` mode and per-subscription enabled flags) from `config.yaml`; the exact storage wiring (for example, integrating with the existing SQLite shared settings store from `RM50` and the database-backed configuration registry) is deferred to implementation time.
- **Refresh lifecycle:** Cache the latest quota snapshots in the daemon so browser reloads display immediately. Combine passive push notifications where supported (Codex `account/rateLimits/updated`) with pull refreshes on initial Workbench connection, debounced refreshes after completed turns on a backend, low-frequency periodic polling (around every 5 minutes) while Workbench is open, and deduplicated manual refresh via `↻`.

## Constraints

- Keep quota retrieval strictly within each backend's standard CLI or protocol surface.
- Never access, read, copy, mount, or pass Antigravity authentication tokens outside standard `agy` invocations.

## Open Questions

- Formal specification documents (`problem.md`, `terms.md`, `prd.md`, `solution.md`) are deferred until implementation begins.
- Exact storage wiring for per-subscription visibility and display mode preferences will be chosen during implementation in alignment with the database-backed configuration migration and `RM50` shared settings.
- Exact Antigravity account deduplication key and Codex API-key vs quota-unavailable error classification will be finalized during technical design.
