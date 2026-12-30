# Test Scenarios for RM34 Subscription Quota Display

For domain definitions see [terms.md](terms.md) and [docs/terms.md](../../../terms.md). For approved requirements and visual layout see [prd.md](prd.md) and [mockup.html](mockup.html).

## SCN.01: Configuration-driven discovery, deduplication, auth filtering, and live reload

Verifies `FRQ.01`, `FRQ.02`, `FRQ.03`, and `NRQ.01`: subscriptions are discovered strictly from active backend configuration, duplicate backend entries sharing an account consolidate into one subscription while distinct accounts stay separate, non-subscription auth modes are silently omitted, and live reload reconciles the subscription list without restarting the daemon or accessing Antigravity auth tokens outside `agy`.

### Scenario

**Actor:** Daemon and Web Workbench

**Pre-conditions:**
- WHILE active configuration defines two Antigravity backends sharing the same CLI home/state roots (`antigravity` ACP and `antigravity_tmux`), one Codex ChatGPT backend using default `codex_home` (`codex`), one Codex API-key backend using a separate `codex_home` (`codex_api`), and one non-quota backend (`pi`), while an unrelated unconfigured CLI binary also exists on `PATH`.

**Triggers:**
- WHEN Web Workbench connects and initial quota discovery completes.
- WHEN active configuration is edited to add a second Codex ChatGPT backend with a distinct `codex_home` (`codex_work`) or remove a backend and `POST /api/v1/reload` succeeds.

**Shall:**
- THE daemon SHALL probe only configured quota-capable backends and SHALL NOT invoke unconfigured executables on `PATH`.
- THE daemon SHALL consolidate `antigravity` and `antigravity_tmux` into one `Antigravity` subscription entry.
- THE daemon SHALL silently omit `codex_api` (explicit non-subscription auth mode) and `pi` (no quota capability) without surfacing errors or placeholder entries.
- THE daemon SHALL retrieve Antigravity quota solely through standard `agy usage --json` invocations without reading, copying, mounting, or passing Antigravity authentication token files.
- THE daemon SHALL reconcile discovered subscriptions automatically on live configuration reload, labeling multiple distinct CLI homes of the same provider with their configured backend names (for example, `codex` and `codex_work`) without invented abbreviations, and updating connected Workbench clients.

### How to test
- Configure a daemon with the mixed backend setup above (using fake/stub CLI binaries for Antigravity and Codex plus an unconfigured sentinel executable on `PATH`).
- Connect Web Workbench and query the Operator quota endpoint and UI TopBar/popover/Settings.
- Trigger a live configuration reload adding `codex_work` (distinct `codex_home`) and then removing it, verifying subscriptions update in TopBar, popover, and `Settings > General`.

### Examples
- Input: `antigravity` + `antigravity_tmux` (same default home), `codex` (`chatgpt`, default home), `codex_api` (`apiKey`, separate home), `pi`.
- Output: Exactly 2 subscriptions (`Antigravity`, `Codex`); sentinel binary on `PATH` has 0 invocations; `codex_api` and `pi` produce no UI entries and no errors. Adding `codex_work` on reload surfaces `codex` and `codex_work` under their configured names.

## SCN.02: Provider-agnostic rendering, window ordering, pace, credits, and responsive collapse

Verifies `FRQ.04`, `FRQ.05`, `FRQ.06`, `FRQ.07`, `NRQ.02`, and `NRQ.03`: heterogeneous provider payloads normalize cleanly into ordered windows and groups, render accurately in the redesigned TopBar and unified popover in both themes, and degrade smoothly across desktop, narrow (`< 920px`), and phone (`<= 480px`) viewports.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE Workbench is `live` with enabled Antigravity (returning `weekly` before `5h` across `Gemini Models` and `Claude and GPT models`, where `Claude and GPT models` is 100% unused with no reset time) and Codex `Prolite` (returning a single `primary` window with `windowDurationMins: 10080` and unitless `credits.balance: "62238.3570750000"`).

**Triggers:**
- WHEN the operator views the TopBar at desktop (`>= 920px`), narrow (`481-919px`), and phone (`<= 480px`) viewports in both dark and light themes.
- WHEN the operator opens and dismisses (`Escape` and outside click) the unified quota popover.

**Shall:**
- THE Web Workbench SHALL place the quota indicator after the Connection and Global Activity slots separated by a `1px x 16px` vertical divider.
- THE Web Workbench SHALL sort windows shortest-to-longest (`5h` above `Weekly`) regardless of raw provider array order, derive `Weekly` from `windowDurationMins: 10080` for single-window Codex `Prolite`, and render a single vertically centered TopBar micro-bar for single-window subscriptions.
- THE Web Workbench SHALL summarize multi-group Antigravity windows in the TopBar using the lowest remaining share across groups, render pace ticks on active windows with known duration and reset time, show short countdowns (or full countdown when exhausted; window key fallback when unused), and omit percentage numbers in the desktop TopBar.
- THE Web Workbench SHALL render all groups with hover model-list tooltips for multi-group subscriptions, omit the redundant group subheading for single-group subscriptions, format Codex credits cleanly (`Credits: 62,238`, or `Credits: Unlimited` when unlimited) without inventing `$`, format all dates/times/countdowns through the shared time module, and omit any bottom legend strip or internal technical identifiers.
- THE Web Workbench SHALL collapse the TopBar strip below `920px` into a single worst-case bottleneck gauge (ring + `%`, plus reset countdown when exhausted), and at `<= 480px` into a `26x26px` ring-only button (with a red-outlined ring and critical cue at `0%` remaining) with zero horizontal TopBar overflow, opening the same viewport-clamped popover.

### How to test
- Render Workbench against mock Operator API snapshots covering multi-group Antigravity, single-window Codex `Prolite` with numeric credits, and an exhausted `0%` window.
- Verify DOM/visual layout, tooltips, and keyboard/outside-click dismissal at `1280px`, `720px`, and `375px` widths in dark and light themes.

### Examples
- Input: Antigravity `Gemini Models` (`weekly: 0.77`, `5h: 0.87`), `Claude and GPT models` (`weekly: 1.0`, `5h: 1.0` without `reset_time`); Codex `primary` (`usedPercent: 27`, `windowDurationMins: 10080`, `planType: "prolite"`, `credits: {hasCredits: true, balance: "62238.3570750000"}`).
- Output: Desktop TopBar shows `AGY` (`5h` bar 87% above `Weekly` bar 77%) and `Codex` (single centered `Weekly` bar 73%); Popover shows `Codex · Prolite`, `Weekly 73%`, `Credits: 62,238`, and `—` for unused Antigravity windows; at `375px` TopBar has zero horizontal overflow and shows a single green `26x26px` ring representing the `73%` worst-case bottleneck.

## SCN.03: Display mode switching, threshold invariance, and daemon-wide persistence

Verifies `FRQ.07`, `FRQ.08`, and `FRQ.11`: toggling `Remaining | Used` updates every quota surface consistently while keeping health color semantics tied to remaining capacity, persists across reloads and restarts via shared settings (`RM50`), and synchronizes across open tabs.

### Scenario

**Actor:** Operator, Web Workbench, and Daemon

**Pre-conditions:**
- WHILE Workbench is `live` in two browser tabs displaying healthy (`> 25%` remaining), warning (`<= 25%` remaining), exhausted (`0%` remaining), and unused (`100%` remaining) windows, with default display mode `Remaining`.

**Triggers:**
- WHEN the operator clicks `Used` in the quota popover header in Tab 1.
- WHEN Tab 1 reloads and the daemon restarts.

**Shall:**
- THE Web Workbench SHALL switch bars in the popover, desktop TopBar, and narrow/phone gauge in sync from draining (`Remaining`) to filling (`Used`) and invert pace ticks from remaining window share to elapsed window share.
- THE Web Workbench SHALL keep health colors identical to remaining capacity thresholds (`0%` remaining / `100%` used renders solid critical red; `100%` remaining / `0%` used renders a calm empty track).
- THE daemon SHALL persist `display_mode = "used"` in SQLite shared settings without rewriting `config.yaml`, synchronize the change live to Tab 2, and preserve `Used` mode after page reload and daemon restart.

### How to test
- Open two browser clients against a running daemon; toggle `Remaining -> Used` in client 1.
- Verify synced bar fill, percentages, pace tick positions, and color classes in client 1 and client 2, reload client 1, restart daemon, and verify `Used` mode remains active and `config.yaml` is unmodified.

### Examples
- Input: Window at `18%` remaining (`14%` time left) and exhausted window at `0%` remaining (`24%` time left).
- Output in `Used` mode: `82%` warning-colored bar with pace tick at `86%`; `100%` solid red bar with pace tick at `76%`; persisted across reload/restart.

## SCN.04: Partial refresh failure (`Stale`), initial uncached error, and coalesced manual refresh

Verifies `FRQ.03`, `FRQ.09`, `FRQ.10`, `NRQ.03`, and `NRQ.04`: failures are isolated per subscription, prior cached snapshots are retained as stale with full diagnostics, initial uncached probe errors render cleanly without fabricated bars, and manual refresh deduplicates concurrent clicks and recovers cleanly.

### Scenario

**Actor:** Daemon and Web Workbench

**Pre-conditions:**
- WHILE `Antigravity` has a cached snapshot from `08:40`, and `Codex` is signed out (`account: null` on initial probe with no prior cache).

**Triggers:**
- WHEN a refresh runs where `Antigravity` times out and `Codex` returns an authentication error (and separately when one subscription is healthy while the other is stale or failing).
- WHEN the operator clicks `↻` in the popover twice rapidly while probes are in flight, and a subsequent retry succeeds after providers recover.

**Shall:**
- THE daemon and Web Workbench SHALL retain `Antigravity`'s last cached groups and windows marked `Stale · 08:40` with its full original timeout error inline and a muted `!` marker in the TopBar, without affecting any healthy subscription.
- THE Web Workbench SHALL display `Codex` with a muted short label and red `!` marker in the TopBar and its full original authentication error in the popover with no fabricated window bars.
- THE Web Workbench SHALL display a `!` alert cue on the narrow/phone compact ring (or a red `!` icon if all enabled subscriptions have only uncached errors).
- THE daemon SHALL bound each probe with a timeout, coalesce overlapping manual refresh requests so each enabled subscription runs at most one concurrent probe, keep active chats and SSE streams unblocked during slow/failing probes, and clear stale/error states automatically once a subsequent probe succeeds.

### How to test
- Use controllable stub CLIs to return cached data first, then simulate an `Antigravity` timeout and a `Codex` unauthenticated response (and also verify healthy `Codex` alongside stale `Antigravity`).
- Issue concurrent manual refresh calls, assert at most one in-flight probe per subscription, verify UI states and preserved error messages across desktop and narrow viewports, then restore healthy stubs and verify recovery.

### Examples
- Input: `Antigravity` cached `08:40` then timed out; `Codex` returns `codex account authentication required to read rate limits` with no prior cache.
- Output: Popover shows `Antigravity` `Stale · 08:40` + cached bars + timeout error, and `Codex` error card with 0 bars; manual double-click triggers 1 probe per subscription.

## SCN.05: Caching, passive push, post-turn debounce, periodic polling, and disconnect lifecycle

Verifies `FRQ.05`, `FRQ.10`, and `NRQ.04`: browser reloads are instant from daemon cache, Codex passive push and post-turn debounced refreshes keep telemetry current without redundant polling, periodic polling runs only while Workbench is connected, and disconnects hide stale browser state cleanly.

### Scenario

**Actor:** Daemon, Active Backend Sessions, and Web Workbench

**Pre-conditions:**
- WHILE the daemon has cached quota snapshots for enabled `Antigravity` and `Codex` subscriptions.

**Triggers:**
- WHEN Workbench reloads the page while the daemon cache is warm.
- WHEN an active Codex session emits an `account/rateLimits/updated` notification.
- WHEN three delegated subagent turns on Antigravity settle within a short burst.
- WHEN all Web Workbench clients disconnect, and later a client reconnects.

**Shall:**
- THE daemon SHALL serve cached quota snapshots immediately on Workbench reload without blocking on live CLI probes.
- THE daemon SHALL update the cached Codex subscription snapshot immediately from `account/rateLimits/updated` notifications and push live updates to connected Workbench clients without spawning a separate probe process.
- THE daemon SHALL coalesce the burst of Antigravity turn settlements into one debounced refresh for the affected subscription.
- THE daemon SHALL run periodic polling only while at least one Workbench client is connected and pause periodic polling once the last Workbench client disconnects.
- THE Web Workbench SHALL hide the TopBar quota indicator and divider and close any open quota popover while disconnected or reconnecting, restoring live display upon reconnection and refreshing stale snapshots.

### How to test
- Exercise daemon quota service and E2E stream with stub CLIs and controllable clock/debounce timers: verify instant warm read, live push on Codex notification, single probe after 3 rapid turn settlements, zero periodic probes after last SSE client closes, and TopBar hide/restore across disconnect/reconnect.

### Examples
- Input: 3 Antigravity subagent turns complete within 1 second; then all SSE clients close for > 5 minutes.
- Output: Exactly 1 debounced `agy usage --json` probe runs after the burst; 0 periodic probes run while no Workbench clients are connected.

## SCN.06: Per-subscription visibility toggles in `Settings > General` and zero-clutter omission

Verifies `FRQ.05`, `FRQ.11`, and `FRQ.12`: operators can disable and re-enable individual subscriptions via `Settings > General` with immediate polling and UI effect, recover even when all subscriptions are disabled, and see zero quota UI when no quota-capable backends are configured.

### Scenario

**Actor:** Operator, Web Workbench, and Daemon

**Pre-conditions:**
- WHILE `Antigravity` and `Codex` are configured and enabled by default.

**Triggers:**
- WHEN the operator opens `Settings > General` and turns off `Codex`, then turns off `Antigravity`, and later re-enables `Antigravity`.
- WHEN configuration contains only non-quota backends (such as `pi` or `acp` with `generic` profile).

**Shall:**
- THE Web Workbench SHALL display a `Subscription quota` section inside `Settings > General` below `Sending while working` listing discovered quota-capable subscriptions enabled by default.
- WHEN a subscription is turned off, THE daemon SHALL persist the preference in shared settings (`RM50`), immediately stop probing and periodic polling for that subscription, and hide it from TopBar and the quota popover across all open browser tabs.
- WHEN all subscriptions are turned off, THE Web Workbench SHALL omit the TopBar quota indicator and its divider while keeping `Settings > General > Subscription quota` visible so subscriptions can be re-enabled; re-enabling triggers a fresh probe if no current snapshot is cached.
- WHEN no quota-capable backends are configured, THE Web Workbench SHALL omit the TopBar quota indicator, its divider, and the `Settings > General > Subscription quota` section completely.

### How to test
- Toggle switches in `Settings > General`, verify `RM50` persistence and cross-tab sync, confirm disabled subscriptions receive zero probes on periodic/manual/post-turn triggers, verify recovery from all-disabled state, and verify full UI omission on a `pi`-only configuration.

### Examples
- Input: Toggle `Codex` off, then `Antigravity` off; trigger manual/periodic refresh; toggle `Antigravity` back on.
- Output: TopBar quota strip and divider disappear when both are off; 0 probes run while disabled; `Settings > General` still lists both switches; re-enabling `Antigravity` restores the TopBar strip and fetches fresh quota.
