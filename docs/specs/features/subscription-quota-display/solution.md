# Technical Solution: RM34 Subscription Quota Display

## Problem Statement

See [problem.md](problem.md) (`PRM.01`, `PRB.01`, `PRB.02`), [terms.md](terms.md), approved requirements [prd.md](prd.md) (`FRQ.01`–`FRQ.12`, `NRQ.01`–`NRQ.04`), critical scenarios [scenarios.md](scenarios.md) (`SCN.01`–`SCN.06`), approved conceptual UI [mockup.html](mockup.html), and approved system architecture [architecture.md](architecture.md) (`DEC.01`–`DEC.05`).

## Proposed Solution

Implement subscription quota telemetry in four cohesive layers matching [architecture.md](architecture.md):

1. **Core domain and `RM50` list extension (`DEC.02`):** Add provider-agnostic quota domain models and normalization/summarization rules in `internal/domain/quota`, and extend `RM50` (`internal/domain/settings`, `internal/repository/settings`, `internal/controller/web/settings.go`, `api/operator/main.tsp`) with `KindStringList` (`[]string`) so `quota.display_mode` and `quota.disabled_subscriptions` persist natively in existing SQLite `shared_settings` without new tables, migrations, or generic collection caps.
2. **Provider quota adapters and current CLI compatibility floors (`DEC.01`, `DEC.04`):** Raise driver CLI compatibility floors directly to the current verified releases (`codex >= 0.179.0` in `internal/infra/driver/codex/service.go`, `agy >= 1.6.6` in `internal/infra/driver/acp/antigravity/profile.go` and `internal/infra/driver/tmux/antigravity/compatibility.go`) with zero legacy-version branching or fallbacks. Implement standard Antigravity CLI quota collection (`agy usage --json`) and effective lexical CLI-state identity in `internal/infra/antigravity/quota/`, wired into optional `QuotaProfile` hooks for `acp/antigravity` (via `reg.Profile`) and `tmux/antigravity` (via `Compatibility.Default()` and decoded `launchSnapshot` selectors, excluding observation-only `data_dir`). Implement Codex quota collection (`initialize`/`initialized` + `account/read` + `account/rateLimits/read` with `{"excludeResetCreditDetails": true}`, without `thread/start`) and sparse `account/rateLimits/updated` parsing in `internal/infra/driver/codex/quota/`, wired into `codex.Service` and both managed and delegated Codex handles.
3. **Daemon coordinator, Operator API, and SSE (`DEC.02`, `DEC.03`, `DEC.05`):** Add `internal/usecase/quota` owning candidate discovery, post-classification labeling, snapshot/error caching, `live.RegistryState()` preference sync (with revision-fenced admission so disables take effect before any queued/manual probe), single-owner probe retirement without overlap, active-slot push-vs-pull fencing, frozen-launch turn routing, client-gated periodic polling, and summary/detail projections. Expose `GET /api/v1/web/quota` (`?detail=1`), `POST /api/v1/web/quota/refresh` (`202 Accepted`), and `quota_changed` SSE frames via `api/operator/main.tsp` and `internal/controller/web`.
4. **Web Workbench UI:** Extend `web/src/utils/time.ts`, `web/src/api/settings.ts`, `web/src/state/fleetRefresh.ts`, and `web/src/state/useWebStream.ts`; add `web/src/api/quota.ts`, `web/src/state/useQuota.ts` (single active query depth, TanStack Query `scope.id` intent serialization, shared `useLiveTick` countdown leaves), `TopBarQuota.tsx`, and lazy `QuotaSettingsSection.tsx` inside `SettingsModal.tsx` (`General` tab), with responsive header width budgeting matching [mockup.html](mockup.html).

### Folder structure

```text
- api/operator/ (existing)
  - main.tsp — Add WebSettingValueKind.string_list, WebQuota* schemas, GET /api/v1/web/quota (?detail), POST /api/v1/web/quota/refresh (202), WebStreamQuotaChanged; regenerate openapi.yaml, types.gen.go, client.gen.go, webapi/server.gen.go, and web/src/api/schema.gen.ts via `task generate`.
- internal/domain/
  - quota/ (new) — Pure domain types (DisplayMode, Credits, Window, Group, Snapshot), PercentFromFraction, PercentFromUsed, CloneGroups, NormalizeGroups, CompareWindows, CompareRemaining, SettingsNamespaceSpec, DecodePreferences, ValidateSettings.
  - settings/ (existing) — Add KindStringList, Value.StringList, StringListValue, ResolvedNamespace.StringList, ValidatePatch list checks; update equality checks in settings_test.go and usecase/settings/service_test.go (no Value.Equal production method).
- internal/repository/
  - settings/ (existing) — Encode/decode native JSON string arrays for KindStringList in shared_settings.payload_json, rejecting null or non-string array elements on read.
- internal/usecase/
  - quota/ (new) — Service (New returning (*Service, error), Start, BeginShutdown, Close), interfaces.go (Collector, PushCollector, SettingsReader, PreferenceWakeSource, ChangeNotifier), discovery/classification/labeling, cache and active-slot push merge, probe admission/retirement/debounce/polling, summary/detail projections.
  - live/ (existing) — Initialize and rotate quotaRev/quotaWake; expose QuotaState() and NotifyQuotaChanged().
  - webmonitor/ (existing) — Add QuotaClientTracker interface and extend SessionSource with QuotaState(); attach/detach on non-monitor-only OpenStream/Close; handle quotaWake in both idle waitForWake and busy nextInterleaved lanes.
  - execution/ (existing) — Add optional QuotaTurnNotifier interface configured via ConfigureQuotaNotifier; invoke post-commit on settled managed turns (chat_actor.go before adopting Following) and settled delegated turns (actor.go via RecordsResult across batches).
  - daemon/ (existing) — Add optional QuotaConfigSync interface; invoke ApplyConfig(cfg) after catalog.Publish during Reload (before the memory early-return branch).
- internal/infra/
  - antigravity/quota/ (new) — Shared effective lexical CLI-state identity helper (from env + ExtraArgs, excluding tmux observation data_dir), `agy usage --json` subprocess runner (via proc.RunWithStdout), JSON parser, and domain Snapshot builder.
  - driver/acp/ (existing) — Add optional QuotaProfile in interfaces.go; implement quota.Collector on acp.Service decoding ACP LaunchSnapshot in the driver root; implement QuotaProfile on *antigravity.profile and raise its compatibility floor (`minimumCLIVersion`, `verifiedCLIVersion`) to `"1.6.6"`.
  - driver/tmux/ (existing) — Add optional QuotaProfile in interfaces.go; implement quota.Collector on tmux.Service via Compatibility.Default(), direct executable/merged-env/ExtraArgs selector forwarding (without reading observation-only data_dir), and root-decoded launchSnapshot; implement QuotaProfile on tmux/antigravity profile and raise its compatibility route (`Since`, `Verified`) to `"1.6.6"`.
  - driver/codex/ (existing) — Raise defaultCompatibility (`minimum`, `verified`) in service.go to `"0.179.0"`; extract session.Initialize(ctx, *Transport, clientVersion) from Acquire; add non-fatal Transport.OnRateLimits dispatch for account/rateLimits/updated on both managed and delegated handles (outside plan.Bridge.IsSome()); implement quota.Collector and quota.PushCollector on codex.Service routing to codex/quota/.
  - driver/codex/quota/ (new) — Effective CODEX_HOME identity helper (preserving exact CLI semantics without shell-expanding raw env ~), isolated short-lived app-server probe (shared unbound proc/framing primitives, explicit single-owner Close and scanner drain on cancel, account/read + account/rateLimits/read with excludeResetCreditDetails: true), and sparse account/rateLimits/updated parser.
- internal/controller/web/ (existing) — Add QuotaUsecase consumer interface and projection types (QuotaView, QuotaSubscriptionView) in interfaces.go; add quota.go handlers (GetWebQuota, RefreshWebQuota); add StreamEventQuotaChanged framing in types.go/stream.go; extend settings.go for string_list_value and strict single-arm validation across all kinds.
- internal/app/ (existing) — Linear assembly (drivers/live -> settings -> quota -> execution -> daemon/webmonitor -> webCtrl), startup Start/unwind, and Serve shutdown choreography (BeginShutdown alongside CloseReloadAdmission; Close after daemon.Close and before db.Close).
- web/src/ (existing)
  - utils/time.ts — Add formatQuotaCountdownShort, formatQuotaCountdownFull, computePacePercent, formatQuotaCredits.
  - api/settings.ts — Consume regenerated string_list_value arm.
  - api/quota.ts (new) — Typed fetchQuota(detail, signal) and triggerQuotaRefresh().
  - state/fleetRefresh.ts — Add `quota: ['quota']` to REFRESH_MATRIX and trackedFamilies.
  - state/useWebStream.ts — Listen for `quota_changed` and trigger `'quota'` once per non-monitor stream opening/replacement and reconnect.
  - state/useQuota.ts (new) — Single active query depth (summary when closed, detail when popover open), TanStack Query `scope: { id: 'quota-preferences' }` intent serialization with optimistic overlay, async refresh trigger.
  - components/shell/TopBarQuota.tsx (new) — Desktop strip, narrow (<920px) pill, phone (<=480px) 26x26 ring, unified breakdown Popover, leaf subscriptions to existing useLiveTick.
  - components/shell/TopBar.tsx & MonitorShell.tsx — Mount single useQuota owner above TopBar/Settings split; render TopBarQuota after TopBarStatus.
  - components/settings/QuotaSettingsSection.tsx (new), QuotaSettingsSection.css (new, lazy-loaded with SettingsModal), SettingsModal.tsx — Render Subscription quota section in General tab below SendingPreferences.
  - styles.css & workbench.css — Quota dark/light tokens, `.sf-topbar-right { flex: none }`, <=600px brand text/gap compaction, <=480px ring-only trigger, and Popover styling.
- tests/ (existing) — Add E2E JSONC suite under tests/cases/workbench/subscription_quota.jsonc and isolated one-shot fixture branches in tests/internal/.
```

### Data Models

#### 1. `internal/domain/quota` (pure Go types, zero serialization tags)

```go
package quota

type DisplayMode string

const (
	DisplayModeRemaining DisplayMode = "remaining"
	DisplayModeUsed      DisplayMode = "used"
)

type Credits struct {
	Unlimited bool
	Balance   mo.Option[string] // Raw numeric balance string from provider (unitless).
}

type Window struct {
	Key              string               // Short stable key ("5h", "wk", or unique fallback).
	Label            string               // Human label ("5h", "Weekly", "24h", "Window").
	Duration         time.Duration        // Zero when unknown/omitted by provider.
	RemainingPercent int                  // Clamped 0..100.
	ResetAt          mo.Option[time.Time] // Absent when unused with no reset scheduled.
}

type Group struct {
	ID          string            // Matching key for sparse push updates; empty for pull-only providers when unneeded.
	Name        string            // Human group title; empty for single unnamed bucket.
	Description mo.Option[string] // Optional provider model list or group description for hover tooltip.
	Windows     []Window          // Sorted shortest-to-longest Duration via NormalizeGroups.
}

type Snapshot struct {
	UpdatedAt time.Time
	Plan      mo.Option[string]
	Credits   mo.Option[Credits]
	Groups    []Group
}
```

Core pure rules in `internal/domain/quota`:
- `PercentFromFraction(fraction float64) int`: rejects/clamps NaN or `<= 0` to `0`, `>= 1` to `100`, strictly positive `fraction < 0.005` to `1` (preventing non-exhausted fractions from falsely triggering `0%` critical exhaustion), otherwise `int(math.Round(fraction * 100))` clamped to `[1, 99]`. Integer rounded percentages drive health thresholds (`> 25`, `<= 25`, `<= 10`, `0`).
- `PercentFromUsed(usedPercent int) int`: clamps `100 - usedPercent` to `[0, 100]`.
- `CloneGroups(groups []Group) []Group` / `NormalizeGroups(groups []Group) []Group`: deep-clones groups and windows; `NormalizeGroups` additionally sorts each group's windows via `CompareWindows` (ascending positive `Duration`, `Duration == 0` last, tie-breaking by `Key`, then `Label`).
- `CompareWindows(a, b Window) int` / `CompareRemaining(a, b Window) int`: pure domain orderings for window duration/key/label sorting and bottleneck ranking (lowest `RemainingPercent`, earliest `ResetAt` tie-break).
- `SettingsNamespaceSpec() settings.NamespaceSpec` (`Namespace: "quota"`):
  - `display_mode`: `KindString`, default `"remaining"`, `AllowProjectOverride: false`, `AllowEmpty: false`, `MaxLength: 0` (exact allowlist enforced by `ValidateSettings`).
  - `disabled_subscriptions`: `KindStringList`, default `[]string{}`, `AllowProjectOverride: false`, `AllowEmpty: true`, `MaxLength: 0` (item and uniqueness rules enforced by `ValidateSettings`).
- `ValidateSettings(_ context.Context, _ settings.Scope, effective, _ map[string]settings.Value) []settings.FieldError`: verifies `display_mode` is `"remaining"` or `"used"`, and every entry in `disabled_subscriptions` is non-empty without surrounding whitespace or duplicates (no arbitrary 128-item cap that could reject valid disables when old absent IDs are preserved).

#### 2. `internal/domain/settings` (`RM50` extension)

- Add `KindStringList ValueKind = "string_list"`.
- Extend `Value` with `StringList []string` and constructor `StringListValue(values []string) Value` (cloning input; normalizing `nil` to `[]string{}`).
- Add `(r ResolvedNamespace) StringList(key string) []string` returning a defensive clone so callers never mutate stored defaults.
- Update `ValidatePatch` / `validateSetValue` for `KindStringList` (`AllowEmpty` check when list empty; optional `MaxLength` per element when non-zero; no generic `MaxItems`).
- Because `Value` now contains a slice, replace direct `==`/`!=` assertions in `internal/domain/settings/settings_test.go` and `internal/usecase/settings/service_test.go:88` with `require.Equal` / `require.NotEqual` (no production `Value.Equal` method needed).
- Update `internal/repository/settings/service.go` to marshal `KindStringList` as a native JSON string array in `shared_settings.payload_json` and unmarshal strictly via `jsontext`/element kind inspection so JSON `null` or non-string array elements fail cleanly instead of decoding as empty strings.

#### 3. Private coordinator state (`internal/usecase/quota`, unexported)

- `candidateState`: `candidateUnclassified`, `candidateEligible`, `candidateUnavailable`.
- `probeSlot`:
  - `generation uint64` (copied from `entry.generation` at admission)
  - `cancel context.CancelFunc`
  - `pushedWindows map[string][]domainquota.Window` (accumulated pushed window deltas per group ID while this pull was in flight)
  - `pushedPlan bool`, `pushedCredits bool` (metadata updated by a push while this pull was in flight)
  - `completePush bool` (records a verified complete sole-group push received while this pull was in flight)
  - `offlineSettlement bool` (prevents a pre-turn pull from re-warming freshness after an offline turn settlement)
- `subscriptionEntry`:
  - `descriptor SubscriptionDescriptor` (`SubscriptionID`, `ProviderLabel`, `ShortProviderLabel`)
  - `backends []string` (sorted configured backend names sharing the subscription ID)
  - `probeBackend config.Backend` (selected representative backend; compared via effective-input equality helper, not `==`, because `Backend` holds maps/slices)
  - `state candidateState`
  - `generation uint64` (monotonically incremented on disable, removal, or effective probe replacement)
  - `snapshot mo.Option[quota.Snapshot]`
  - `lastSuccessAt mo.Option[time.Time]` (timestamp of last successful complete snapshot for `Stale · HH:MM` and `Updated HH:MM`)
  - `lastCompleteAt mo.Option[time.Time]` (freshness timestamp; advanced only on complete pull or verified single-group complete push; cleared to `None` when an offline turn settles so next attach refreshes)
  - `lastProbeFinishedAt mo.Option[time.Time]` (completion timestamp of the latest non-retired CLI probe; drives the 60s automatic CLI probe cooldown and clears on effective backend replacement)
  - `lastError mo.Option[string]`
  - `activeProbe *probeSlot` (at most one running worker per subscription ID)
  - `pendingReason refreshReason` (single ordered queued refresh priority — `refreshNone < refreshFreshness < refreshForced < refreshManual`, with `refreshPeriodic` mapped to `refreshForced` when queued — combined via `max` when re-enabled, manually refreshed, or turn-settled while an active/retiring probe is draining or cooling down)
  - `debounceTimer *time.Timer`, `debounceGen uint64` (rejects late timer callbacks after cancel/reset)
  - `cooldownTimer *time.Timer`, `cooldownGen uint64` (defers automatic CLI probes until `defaultAutoProbeCooldown` expires after `lastProbeFinishedAt`, canceled on detach, retirement, complete push, or manual refresh)

### Programming Interfaces

Every interface lives in its consumer package with compile-time assertions directly below the implementing struct (`golang` skill rule 2). All `exhaustruct_v5` struct literals in modified and new packages initialize every field explicitly.

#### 1. `internal/usecase/quota/interfaces.go` (consumer: `usecase/quota`)

```go
package quota

type SubscriptionDescriptor struct {
	SubscriptionID     string
	ProviderLabel      string
	ShortProviderLabel string
}

type ProbeResult struct {
	Unavailable bool // True strictly for explicit non-subscription auth (apiKey, amazonBedrock, gcp).
	Snapshot    mo.Option[quota.Snapshot]
}

type PushObservation struct {
	SubscriptionID string
	ObservedAt     time.Time
	Group          mo.Option[quota.Group]
	Plan           mo.Option[string]
	Credits        mo.Option[quota.Credits]
}

type Collector interface {
	ResolveSubscription(backend config.Backend) (SubscriptionDescriptor, bool)
	ResolvePreparedSubscription(launchSnapshot []byte) (SubscriptionDescriptor, bool)
	ProbeQuota(ctx context.Context, backend config.Backend) (ProbeResult, error)
}

type PushCollector interface {
	SubscribeQuotaPush(onUpdate func(PushObservation))
}

// Matches internal/usecase/settings.Service.Resolve exact argument order.
type SettingsReader interface {
	Resolve(ctx context.Context, ns settings.Namespace, projectKey mo.Option[string]) (settings.ResolvedNamespace, error)
}

type PreferenceWakeSource interface {
	RegistryState() (revision int64, wake <-chan struct{})
}

type ChangeNotifier interface {
	NotifyQuotaChanged()
}

// PermanentProbeError marks non-retryable probe failures so the coordinator surfaces
// them immediately without automatic retries or wrapper prefixes.
func PermanentProbeError(err error) error
```

Compile-time assertions:
- `acp.Service`, `tmux.Service`, `codex.Service` assert `quotauc.Collector`; `codex.Service` asserts `quotauc.PushCollector`.
- `settings.Service` asserts `quotauc.SettingsReader`.
- `live.Service` asserts `quotauc.PreferenceWakeSource` and `quotauc.ChangeNotifier`.

#### 2. Optional driver profile hooks (`internal/infra/driver/{acp,tmux}/interfaces.go`)

```go
// Shared minimal selector decoded by each driver root so Antigravity's quota package
// stays independent of driver-private launch envelopes.
type QuotaSelectors struct {
	Executable string
	Env        map[string]string
	ExtraArgs  []string
}

type QuotaProfile interface {
	ResolveQuota(selectors QuotaSelectors) (quotauc.SubscriptionDescriptor, bool)
	ProbeQuota(ctx context.Context, selectors QuotaSelectors) (quotauc.ProbeResult, error)
}
```

- `acp.Service`: looks up `reg.Profile.(QuotaProfile)` (asserted on `*antigravity.profile`), decodes `acp.LaunchSnapshot` in the driver root (`ResolvePreparedSubscription`), merges profile default env, and delegates selectors to `QuotaProfile`. `acp/generic` does not implement `QuotaProfile`.
- `tmux.Service`: inspects `reg.Compatibility.Default()` (asserted on `tmux/antigravity` profile), forwards effective executable, merged environment, and `ExtraArgs` directly (excluding observation-only `data_dir`), decodes private `tmux.launchSnapshot` in the driver root (`ResolvePreparedSubscription`), and delegates `QuotaSelectors` to `QuotaProfile`. (Does not require a running tmux server for quota probing.)

#### 3. Consumer interfaces implemented by `usecase/quota`

- `internal/controller/web/interfaces.go`:
  ```go
  type QuotaSubscriptionView struct {
  	ID             string
  	Name           string
  	ShortName      string
  	Enabled        bool
  	Plan           mo.Option[string]
  	UpdatedAt      mo.Option[time.Time]
  	HasError       bool
  	SummaryWindows []quota.Window
  	// Populated only when detail == true.
  	Credits mo.Option[quota.Credits]
  	Error   mo.Option[string]
  	Groups  []quota.Group
  }

  type QuotaView struct {
  	DisplayMode           quota.DisplayMode
  	UpdatedAt             mo.Option[time.Time]
  	Refreshing            bool
  	DisabledSubscriptions []string
  	Subscriptions         []QuotaSubscriptionView
  }

  type QuotaUsecase interface {
  	GetQuota(ctx context.Context, detail bool) (QuotaView, error)
  	RefreshQuota(ctx context.Context) error
  }
  ```
- `internal/usecase/webmonitor/interfaces.go`:
  - Add `QuotaClientTracker` (`AttachClient() (release func())`).
  - Extend existing `SessionSource` (not a new interface) with `QuotaState() (revision int64, wake <-chan struct{})` (asserted on `*live.Service`).
- `internal/usecase/execution/interfaces.go`:
  ```go
  type QuotaTurnNotifier interface {
  	NotifyTurnSettled(driverKind driver.Kind, launchSnapshot []byte)
  }
  ```
- `internal/usecase/daemon/interfaces.go`:
  ```go
  type QuotaConfigSync interface {
  	ApplyConfig(cfg config.Config)
  }
  ```

### Contracts

#### 1. TypeSpec Operator API (`api/operator/main.tsp`)

```tsp
enum WebSettingValueKind { string, bool, string_list }

model WebSettingValue {
  kind: WebSettingValueKind;
  string_value?: string;
  bool_value?: boolean;
  string_list_value?: string[];
}

enum WebQuotaDisplayMode { remaining, used }

model WebQuotaWindow {
  key: string;
  label: string;
  duration_seconds?: int64;
  @minValue(0) @maxValue(100) remaining_percent: int32;
  reset_at?: string;
}

model WebQuotaGroup {
  name: string;
  description?: string;
  windows: WebQuotaWindow[];
}

model WebQuotaCredits {
  unlimited: boolean;
  balance?: string;
}

model WebQuotaSubscription {
  id: string;
  name: string;
  short_name: string;
  enabled: boolean;
  plan?: string;
  updated_at?: string;
  has_error: boolean;
  summary_windows: WebQuotaWindow[];
  // Populated strictly when detail=true.
  credits?: WebQuotaCredits;
  error?: string;
  groups?: WebQuotaGroup[];
}

model WebQuotaResponse {
  display_mode: WebQuotaDisplayMode;
  updated_at?: string;
  refreshing: boolean;
  disabled_subscriptions: string[];
  subscriptions: WebQuotaSubscription[];
}

model WebStreamQuotaChanged {
  quota_rev: int64;
}

@get
@route("/api/v1/web/quota")
@operationId("GetWebQuota")
@tag("web")
op getWebQuota(@query detail?: boolean = false):
  WebQuotaResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@post
@route("/api/v1/web/quota/refresh")
@operationId("RefreshWebQuota")
@tag("web")
op refreshWebQuota():
  { @statusCode status: 202; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };
```

Contract invariants:
- `controller/web` always initializes `DisabledSubscriptions`, `Subscriptions`, `SummaryWindows`, and (when `detail=true`) `Groups` and `Windows` as non-nil empty slices `[]` so JSON never encodes `null` arrays.
- `controller/web/settings.go` validates that exactly the single value arm matching `kind` is set (rejecting mixed arms across `string`, `bool`, and `string_list`). Malformed JSON transport shapes (for example `[42]` on `string_list_value`) return `400` `ErrorDetail` from the generated binder; domain rule failures (invalid mode, empty/null element bound as `""`, whitespace-padded duplicate) return `400` `WebSettingsValidationError` (`validation_failed`).
- `GET /api/v1/web/quota` returns typed JSON `500` (`ErrorDetail`) on unexpected internal errors; routine provider probe failures are returned inside `200 OK` subscription entries (`has_error: true`, plus `error` when `detail=true`).
- `POST /api/v1/web/quota/refresh` returns an empty `202 Accepted` body (no payload to conflict with concurrent `GET` responses).
- `GET /api/v1/web/stream` adds cursor-free named SSE event `quota_changed` (`WebStreamQuotaChanged`, no SSE `id:` line).
- `task generate` regenerates `api/operator/openapi.yaml`, `api/operator/types.gen.go`, `api/operator/client.gen.go`, `api/operator/webapi/server.gen.go`, and `web/src/api/schema.gen.ts`.

#### 2. Provider Wire Mapping

- **Antigravity (`internal/infra/antigravity/quota/`):**
  - *CLI compatibility floor:* Raise `acp/antigravity/profile.go` (`minimumCLIVersion`, `verifiedCLIVersion`) and `tmux/antigravity/compatibility.go` (`Since`, `Verified`) directly to `"1.6.6"` (no legacy CLI version branches).
  - *Identity:* Lexically normalize effective CLI invocation selectors only (`GEMINI_CLI_HOME`, both `--gemini-dir` and `--gemini_dir` flags from `ExtraArgs` supporting attached `=` and separate-arg forms with last value winning and respecting `--`, treating explicit default `".gemini"` identically to absent, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`), comparing merged env against daemon env so an explicit setting equal to daemon default yields the same canonical key (`"antigravity:default"`). Never include tmux observation-only `data_dir`, never infer precedence from `auth_paths.go`, and never stat/read any file on disk (`NRQ.01`). Distinct effective selectors yield `"antigravity:" + sha256HexPrefix(canonicalKey, 12)`. `ProviderLabel = "Antigravity"`, `ShortProviderLabel = "AGY"`.
  - *Invocation:* On verified `agy 1.6.6`, `agy usage` accepts only `-h`, `--help`, `--json`, and `--output-format` (not ACP `--gemini-dir`/`--gemini_dir`). Always run plain `<resolved agy bin> usage --json` via `proc.RunWithStdout` with effective merged env (`AGY_CLI_DISABLE_AUTO_UPDATE=true` preserved) and `probeTimeout` (`20s`). If a backend configures a non-default `--gemini-dir`/`--gemini_dir` override, preserve its distinct hashed `SubscriptionID` and return a clear, actionable per-subscription error marked with `PermanentProbeError` explaining that `agy usage --json` does not support ACP `--gemini-dir`/`--gemini_dir` custom directory overrides (suggesting `GEMINI_CLI_HOME`, `XDG_CONFIG_HOME`, or `XDG_DATA_HOME`) without spawning `agy`.
  - *Parsing:* Decode `command.data.groups[]`:
    - Require `remaining_fraction` to be explicitly present (pointer field during decode; reject missing measurement rather than decoding `0` as `0%` exhausted).
    - Map `"5h"` -> `Key: "5h", Label: "5h", Duration: 5*time.Hour`; `"weekly"` -> `Key: "wk", Label: "Weekly", Duration: 7*24*time.Hour`; unknown `window` -> `Key: window, Label: window, Duration: 0`.
    - Map `group.name` -> `Group.Name`, non-empty `group.description` -> `Group.Description`, optional RFC3339 `reset_time` -> `ResetAt`; leave `Group.ID` empty (Antigravity has no push path). Normalize with `quota.NormalizeGroups`.
  - *Error diagnostics & permanence:* Translate Subfleet/Go runtime timeout and process-kill strings (`context deadline exceeded`, `signal: killed`) into plain user-facing text (for example, `"Antigravity quota check timed out after 20s"`) while preserving verbatim CLI `stderr` (within `proc`'s existing 64 KiB tail cap) and retaining the raw Go cause via `Unwrap()` for daemon logs. Mark non-retryable failures (`--gemini-dir` override, missing `agy` binary via `exec.ErrNotFound`, and output decode failures) with `quotauc.PermanentProbeError`.

- **Codex (`internal/infra/driver/codex/quota/`):**
  - *Identity:* Reuse `codex/launch.Env(backend)` overrides (`codex_home` > `env["CODEX_HOME"]`) plus host `os.LookupEnv("CODEX_HOME")` (distinguishing unset vs empty string) and `~/.codex` default. Do **not** shell-expand raw `~` inside `env["CODEX_HOME"]` (`codex` itself only treats `codex_home` through Subfleet's `ReadPath`, whereas raw `CODEX_HOME` is interpreted as a filesystem path). If the effective `CODEX_HOME` is a relative path (indeterminate outside a task CWD), return a clear actionable error marked with `PermanentProbeError` during probe rather than guessing a home directory. Canonical default home -> `"codex:default"`; distinct absolute home -> `"codex:" + sha256HexPrefix(canonicalPath, 12)`. `ProviderLabel = "Codex"`, `ShortProviderLabel = "Codex"`. Same resolver reads `launch.Snapshot.Env` for frozen settled turns and passive push notifications.
  - *One-shot probe:* Reuse `proc.StartProcess` and `codex/framing` + extracted `session.Initialize(ctx, transport, clientVersion)` (sending `initialize` with `experimentalApi: true` and `initialized`, NO `thread/start`, NO session/task binding, non-nil `observe` and `AnswerRequest` handlers). Enforce a single close owner (`sync.Once`) that kills/reaps the process group on `ctx.Done()` or exit and joins the stdout scanner goroutine so canceled probes cannot leak processes or goroutines.
    1) Call `account/read` with `{"refreshToken": false}`:
       - If `result.account != nil`:
         - `"chatgpt"` -> continue to rate limits read.
         - `"apiKey"`, `"amazonBedrock"`, `"gcp"` -> return `ProbeResult{Unavailable: true, Snapshot: mo.None[quota.Snapshot]()}, nil`.
         - Any other unrecognized/empty `account.type` -> return a permanent error (do not silently hide unknown auth shapes).
       - If `result.account == nil` -> call `account/rateLimits/read` with `{"excludeResetCreditDetails": true}` so Codex's own concrete error (`"codex account authentication required to read rate limits"`) surfaces cleanly, marking RPC errors on this unauthenticated branch with `PermanentProbeError`.
    2) Call `account/rateLimits/read` with **`{"excludeResetCreditDetails": true}`** (targeting current Codex CLI `>= 0.179.0`, matching `codex/service.go`'s `minimum = "0.179.0"` / `verified = "0.179.0"`, skipping unnecessary server-side reset-credit detail lookups with zero legacy-version fallbacks).
       - Select buckets from `rateLimitsByLimitId` when non-empty (sorted with `"codex"` first, then lexical key), else single `rateLimits`.
       - For each bucket: `ID = cmp.Or(mapKey, snap.LimitID, "codex")`; when multiple buckets exist, `Name = cmp.Or(snap.LimitName, snap.NormalModelSlug, humanizeLimitID(ID))`, when single bucket `Name = ""`.
       - For non-null `primary` and `secondary`: require explicit `usedPercent` (pointer decode; reject missing field rather than decoding `0` as `100%` remaining); derive `Duration` from positive `windowDurationMins`, human `Label`/`Key` (`300m` -> `"5h"`/`"5h"`, `10080m` -> `"Weekly"`/`"wk"`, whole days -> `"<N>d"`, whole hours -> `"<N>h"`, minutes -> `"<N>m"`, unknown -> unique slot key `"primary"`/`"secondary"` with label `"Window"` and `Duration: 0`), `RemainingPercent = quota.PercentFromUsed(*usedPercent)`, and `ResetAt = time.Unix(*resetsAt, 0).UTC()` when positive.
       - Select subscription-level `Plan` and `Credits` from the primary `"codex"` bucket (or first bucket providing them, never letting a later empty bucket erase them): humanize `planType` (omit `"unknown"`/empty); populate `Credits` (`Unlimited`, raw trimmed `Balance`) when `credits != null && (credits.unlimited || (credits.hasCredits && balance != ""))`.
       - Translate internal Go runtime/RPC transport errors (`context deadline exceeded`, `await Codex ... response`) into plain user-facing text (for example, `"Codex quota check timed out after 20s"`) while preserving verbatim provider error messages and CLI `stderr` (`NRQ.03`) and retaining the full raw Go error chain (including teardown errors) via `Unwrap()` for daemon logs. Mark non-retryable failures (relative `CODEX_HOME`, env resolution failure, missing `codex` binary, unsupported `account.type`, unauthenticated `account/rateLimits/read` RPC error, and decode failures) with `quotauc.PermanentProbeError`.
  - *Passive push (`account/rateLimits/updated`):* Carry the registered push sink from `codex.Service` through `operations` to `startHandle`/`run`, wiring `Transport.OnRateLimits` for **both** managed and delegated handles (outside `plan.Bridge.IsSome()`). Decode `{ rateLimits: RateLimitSnapshot }` in `codex/quota/`; on decode failure or empty/unusable payload log at `WarnContext` and return `nil` (never interrupting active turns). Keep callback non-blocking (never doing I/O or waiting on SQLite).

### Behavior and Configuration

#### 1. Operational Constants (`internal/usecase/quota`, unexported)

| Constant | Value | Purpose |
| --- | --- | --- |
| `defaultProbeTimeout` | `20 * time.Second` | Per-attempt probe timeout (excludes bounded process-group teardown grace). |
| `defaultProbeMaxAttempts` | `3` | Maximum attempts per probe cycle (1 initial attempt + up to 2 automatic retries on transient failures). |
| `defaultProbeRetryInitial` | `2 * time.Second` | First backoff delay before retrying a transient probe failure (`cenkalti/backoff/v7`). |
| `defaultProbeRetryMax` | `5 * time.Second` | Second/capped backoff delay between transient probe retries. |
| `defaultProbeRetryMult` | `2.5` | Backoff multiplier yielding deterministic `2s` and `5s` retry delays (`RandomizationFactor: 0`). |
| `defaultTurnDebounce` | `5 * time.Second` | Trailing debounce per subscription for settled turns while clients are connected. |
| `defaultFreshnessWindow` | `60 * time.Second` | Complete healthy snapshot freshness window for attach/re-enable checks. |
| `defaultAutoProbeCooldown` | `60 * time.Second` | Minimum cooldown between automatic CLI probes for the same subscription (bypassed by manual refresh). |
| `defaultPollInterval` | `5 * time.Minute` | Periodic polling cadence strictly while `connectedClients > 0`. |

Timing tests in `internal/usecase/quota` use Go's `testing/synctest` with these exact constants rather than injecting production clock/interval override hooks.

#### 2. Coordinator Trigger Matrix and State Rules (`internal/usecase/quota`)

- **Preference sync and strict disable barrier (`FRQ.11`, `FRQ.12`):**
  - `quota.New(ctx, cfg, collectors, settingsReader, prefWake, notifier)` resolves initial `quota` preferences synchronously (subscribing to `RegistryState()` before calling `Resolve`) and returns `(*Service, error)` so an unreadable SQLite database fails startup cleanly via `closeStartup` (never defaulting to probing disabled subscriptions).
  - `lockWithPreferences(ctx)` acquires `mu` and checks `currentRev, _ := prefWake.RegistryState()`; whenever `currentRev > appliedPrefRev` (called from `watchPreferences`, `GetQuota`, `RefreshQuota`, `AttachClient`, `ApplyConfig`, `finishProbe`, and timer callbacks — closing the `PATCH -> immediate POST` race window cleanly without callbacks on `usecase/settings`), it unlocks `mu` to resolve `quota` from `RM50`, re-acquires `mu` and re-verifies the registry revision before applying diffs (canceling probes/timers for newly disabled IDs, scheduling freshness probes for newly enabled IDs when `connectedClients > 0`, and notifying `NotifyQuotaChanged()` if effective preferences changed), returning while still holding `mu`. On transient read error during runtime wakes, it logs `WarnContext`, retains prior effective preferences, leaves `appliedPrefRev` unadvanced for retry, and returns the error so probe admissions fail closed.
- **Trigger matrix:**

| Trigger | Behavior |
| --- | --- |
| **Startup (`New` + `Start`)** | Discover candidates from `cfg.Backends` only; load `RM50` preferences; subscribe to `PushCollector`s and `RegistryState()`. **Zero CLI probes at startup** until a client attaches or manual refresh is requested. |
| **Every non-monitor-only stream attach (`AttachClient`)** | Increment `connectedClients`. On `0 -> 1`, start the single 5-minute periodic ticker loop. On **every** attach (including 2nd tab and reconnect after error), sync preferences and schedule non-forced probes for every enabled non-`Unavailable` candidate that lacks a healthy complete snapshot younger than `60s` (including `Unclassified` and errored entries). |
| **Last detach (`release()`)** | Decrement `connectedClients`. On `1 -> 0`, stop the periodic ticker loop and cancel pending offline debounce and cooldown timers (invalidating freshness if pending turn demand was discarded). Already in-flight probes finish cleanly without churning subprocesses; **zero new automatic pulls** start while `connectedClients == 0`. |
| **Automatic CLI probe cooldown (`60s`)** | Every non-retired CLI probe records `lastProbeFinishedAt` on completion. Subsequent automatic CLI probes (`refreshFreshness`, `refreshPeriodic`, `refreshForced`) arriving within `60s` coalesce into `pendingReason` and defer via `cooldownTimer` until `60s` have elapsed. Canceled on last detach, retirement/replacement, complete sole-group push recovery, or immediate manual refresh. |
| **Transient probe retries (`2s`, `5s`)** | Each admitted probe runs up to 3 attempts (1 initial + 2 retries) via `cenkalti/backoff/v7`, each bounded by `defaultProbeTimeout` (`20s`) under a cancellable `slotCtx`. Stops immediately without retrying on `PermanentProbeError` or slot cancellation/shutdown, unwraps `*backoff.RetryError` so backoff wrapper text never reaches the UI, and logs the full raw Go cause via `slog.WarnContext` while storing the clean user-facing error text on `lastError`. |
| **Periodic 5-minute tick** | Re-checks `connectedClients > 0` under lock (ignoring queued ticks after detach); schedules forced probes for all enabled non-`Unavailable` candidates. |
| **Live config reload (`ApplyConfig`)** | Reconciles candidates from `cfg.Backends`: removes deleted IDs (retiring their probes/timers), updates `driverKind`/`backends`/`probeBackend` on surviving IDs, retires active probe and clears stale cache/cooldown if effective `probeBackend` changed, resets `candidateUnavailable` -> `candidateUnclassified` so auth changes are picked up on reload, notifies `NotifyQuotaChanged()` immediately for structural/label changes, and if `connectedClients > 0` schedules probes for added, changed, or stale enabled candidates. |
| **Turn settlement (`NotifyTurnSettled`)** | Invoked post-commit from `chat_actor.go` (using committed `c.Record.Prepared` before adopting `Following` when `c.FinishInput != ""`) and `actor.go` (when any update in the committed batch has `RecordsResult`). Resolves frozen `SubscriptionID` via `Collector.ResolvePreparedSubscription`; ignores if unknown, disabled, or `Unavailable`. If `connectedClients == 0`, clears `lastCompleteAt = None` (so next Workbench attach refreshes immediately after any active cooldown without running idle background CLIs). If `connectedClients > 0`, clears any superseded queued `refreshForced` and its cooldown timer (preserving `refreshManual`) and resets the 5s trailing `debounceTimer` (which admits `refreshForced` subject to the 60s automatic CLI cooldown; if a probe started before this turn is already in flight, queues `pendingReason = max(pendingReason, refreshForced)`). |
| **Manual refresh (`RefreshQuota`)** | Syncs latest preferences first; schedules `refreshManual` probes immediately (bypassing both the 60s freshness window and the 60s automatic CLI cooldown while coalescing into any active probe) and returns `202 Accepted` without blocking. |
| **Re-enable in `Settings > General`** | Detected via preference sync; if `connectedClients > 0`, schedules non-forced freshness probe (and clears `candidateUnavailable` if any). |
| **Disable / remove / replace while probing** | Calls `slot.cancel()`, increments `entry.generation`, stops `debounceTimer`, clears `pendingReason` (on disable/remove). Worker ALWAYS clears `if entry.activeProbe == slot { entry.activeProbe = nil }` in its completion step under lock — even when retired — and immediately consumes and launches any queued `pendingReason` if still enabled and not closing, guaranteeing zero stranded slots, zero deadlocks, and zero overlapping subprocesses. |
- **Sparse push vs active pull merging:**
  - `observePush(obs)`: ignores if `closing`, unknown `id`, disabled, or `entry.state == candidateUnavailable` (never resurrecting an API-key home from an old handle).
  - Merges `obs.Group` into `entry.snapshot` carefully: match by non-empty `Group.ID`, or sole existing group ONLY when `obs.Group.ID == "" && len(Groups) == 1`; if `obs.Group.ID != ""` and no group matches, append (never overwriting a different group!). Inside the matched group, merge windows by window key/duration so a single-window push preserves untouched sibling windows and existing `Name`/`Description`, then re-normalize via `NormalizeGroups`. Update `Plan`/`Credits` only when `Some`.
  - If `entry.activeProbe != nil`, record accumulated pushed window deltas per group ID in `slot.pushedWindows` alongside `slot.pushedPlan`/`slot.pushedCredits` so when that older pull finishes:
    - On pull success: overlay only the actually pushed window deltas onto matching pulled groups (preserving freshly pulled untouched sibling windows and pulled group `Name`/`Description`), retain full cached groups only when omitted by the pull, and preserve any pushed `Plan`/`Credits`.
    - On pull error or `Unavailable`: if `len(slot.pushedWindows) > 0`, preserve the newer pushed group data (keeping `lastError` if other groups remain unverified).
  - Coverage & recovery rule: a sparse push clears `lastError`, advances `lastSuccessAt` and `lastCompleteAt`, and cancels `debounceTimer` **only** when the subscription ALREADY has a prior complete single-group baseline matching that group ID (`lastCompleteAt.IsSome() && len(Groups) == 1 && Groups[0].ID == obsGroup.ID && len(obsGroup.Windows) > 0`) **and** the incoming push covers every previously known window of that sole group (using the exact same key/duration matching logic as `mergeWindows`, counting distinct matched cached window indices). Partial pushes that omit a known sibling window, cold-cache pushes, or multi-group pushes merge fresh windows immediately while preserving untouched siblings, `lastError`, and `lastSuccessAt`, and letting any pending pull complete full baseline discovery or recovery.
- **Dynamic labeling and `updated_at` / `refreshing` projection (`GetQuota`):**
  - Visible entries: `!enabled` (disabled precedence: always listed in `Settings > General` after restart without probing) OR `entry.state == candidateEligible`.
  - Count visible entries per `providerLabel`: count `== 1` -> `name = providerLabel`, `short_name = shortProviderLabel`; count `> 1` -> `name = backends[0]`, `short_name = backends[0]`.
  - Per-subscription `updated_at`: `entry.lastSuccessAt` (never moved by a failed attempt or a partial push while `lastError` is set, keeping `Stale · HH:MM` truthful!).
  - Aggregate `updated_at`: maximum `lastSuccessAt` across enabled visible entries (`None` when none have succeeded yet).
  - Aggregate `refreshing`: `true` iff any enabled visible entry (or enabled unclassified entry during initial discovery) has `activeProbe != nil`.
  - `summary_windows`: private `summarizeTopBar(snapshot.Groups)` in `internal/usecase/quota/summary.go` when `enabled && snapshot.IsSome()`; empty slice `[]` otherwise. Reduces across all groups by distinct window bucket (`Duration` when `> 0`, else `Key`) via `domainquota.CompareRemaining` / `CompareWindows`, and when `> 2` buckets exist retains slot 1 = global minimum plus slot 2 = worst additional warning (`<= 25%`, shortest duration tie-break) or opposite duration boundary, re-sorted shortest-to-longest.
  - Empty-window / credits-only subscriptions remain visible when `snapshot.IsSome()` (showing plan/credits cleanly in the popover without crashing the gauge).

#### 3. Linear Assembly and Shutdown (`internal/app/service.go`)

1. Construct `terminal`, `acpDriver`, `piAdapter`, `codexAdapter`, `db`, `agents` (`catalog`), `observations` (`live.New()`).
2. Construct `writers` (`piAdapter`, `codexAdapter`) and `validateWriting := gitopsuc.ValidateWritingSettings(agents, writers)` right before `settings`, then construct `settings := settingsuc.New(settingsrepo.New(db), observations, [git.commit, git.review, quota.SettingsNamespaceSpec() with quota.ValidateSettings])`.
3. Construct `quotaSvc, err := quotauc.New(ctx, cfg, collectors, settings, observations, observations)` (registering push sink on `codexAdapter` before any handle runs; unwind via `closeStartup()` on error).
4. Construct `executor` (`executor.ConfigureQuotaNotifier(quotaSvc)`), `daemon.New(..., quotaSvc)` (invoking `quotaSvc.ApplyConfig(cfg)` after `catalog.Publish` during `Reload`, avoiding duplicate discovery during `daemon.New`), `webmonitor.New(..., quotaSvc)`, `webCtrl` (with `quotaSvc`).
5. Start `quotaSvc.Start()` in `Serve` right before starting listeners and `ResumeChats` (using a daemon-lifetime context, never a request context).
6. In `Serve` shutdown: call `s.quota.BeginShutdown()` alongside `s.daemon.CloseReloadAdmission()` (immediately fencing new work and canceling active probes), then call `quotaErr := s.quota.Close(drainCtx)` (with bounded teardown timeout so `WithoutCancel` cannot hang indefinitely) AFTER `s.daemon.Close(ctx)` and BEFORE `s.db.Close()`, joining `quotaErr` into `finalErr`.

#### 4. Web Workbench Implementation (`web/src/`)

- **Shared time & credit helpers (`web/src/utils/time.ts`):**
  - `formatQuotaCountdownShort(ms: number)`: `<= 0` -> `"0m"`, `< 60s` -> `"<1m"`, `< 60m` -> `"<m>m"`, `< 24h` -> `"<h>h"`, `>= 24h` -> `"<d>d"`.
  - `formatQuotaCountdownFull(ms: number)`: `<= 0` -> `"0m"`, `< 60s` -> `"<1m"`, `< 60m` -> `"<m>m"`, `< 24h` -> `"<h>h:<mm>m"`, `>= 24h` -> `"<d>d <h>h"`.
  - `computePacePercent(resetAtIso, durationSeconds, nowMs, mode)`: returns clamped `[0, 100]` remaining (`remaining`) or elapsed (`used`) share, or `null` if `resetAtIso` is invalid/missing or `!durationSeconds || durationSeconds <= 0`.
  - `formatQuotaCredits(credits)`: returns `"Credits: Unlimited"` when `unlimited`; for numeric `balance`, trims noise and formats with English thousands separators: values `>= 100` rounded to whole numbers (`"62238.3570750000"` -> `"Credits: 62,238"`, matching `SCN.02`), values `< 100` formatted with up to 2 trimmed decimals (`"14.50"` -> `"Credits: 14.5"`).
  - Tooltips use `formatFullCalendarDateTime` (second precision, complying with `NRQ.02` and `ui-time-and-metadata.md`); visible `Updated HH:MM` and `Stale · HH:MM` use `formatTime`.
- **Stream reconciliation (`fleetRefresh.ts`, `useWebStream.ts`):**
  - Add `quota: ['quota']` to `REFRESH_MATRIX` and `trackedFamilies` in `web/src/state/fleetRefresh.ts`.
  - In `web/src/state/useWebStream.ts`: register/cleanup `quota_changed` listener -> `refresh.request('quota')`; trigger `refresh.request('quota')` **once** per non-monitor-only stream opening/replacement (`onStreamSynced`, which fires on every initial open, reconnect, and task-switch replacement without double-fetching alongside `onopen`).
- **Single-authority hook (`web/src/state/useQuota.ts`):**
  - Mounted once in `MonitorShell.tsx` above `TopBar` and `SettingsModal`, owning `popoverOpen` state (resetting `popoverOpen = false` whenever `connectionState !== 'live'` or zero enabled items remain).
  - **Single active query depth with cancellation and freshness arbitration:**
    - `summaryQuery`: `queryKey: ['quota', 'summary']`, `enabled: connectionState === 'live' && !popoverOpen`.
    - `detailQuery`: `queryKey: ['quota', 'detail']`, `enabled: connectionState === 'live' && popoverOpen`.
    - Active data follows **latest accepted snapshot, with summary available while detail is pending**: transitioning depths cancels departing queries and guards cache writes against aborted/retired requests so a late response from an older depth cannot overwrite fresher data; accepted detail seeds summary so closing the popover never reverts to stale pre-open data, while reopening shows a newer accepted summary until the fresh `?detail=1` read settles and a detail failure keeps the TopBar strip usable with an inline error retry inside the popover.
  - **Serialized preference writes via TanStack Query `scope: { id: 'quota-preferences' }`:**
    - Track a single lightweight pending intent overlay (`pendingMode`, `pendingToggles`) for immediate optimistic UI across TopBar, popover, and Settings.
    - Inside `mutationFn`, compute the replacement `disabled_subscriptions` list at **execution time** from the latest confirmed `RM50` response (`lastConfirmedDisabled` updated from every `PATCH` return value and write-fenced quota reads — canceling/fencing reads predating a confirmed write so an in-flight stale GET cannot rewind the base list), preserving unrelated absent IDs and ensuring rapid consecutive toggles (`disable A`, `disable B`) apply sequentially without losing `A`. On an ambiguous `PATCH` failure (where persistence outcome is uncertain), reconcile against authoritative `RM50` settings (`GET`) before admitting the next replacement write; on a definite validation/rejection error, roll back the failed intent and surface the error inline without an extra recovery GET.
  - **Manual refresh:** calls `POST /api/v1/web/quota/refresh` (`202`), guarded against repeat clicks while pending or while `data.refreshing` is true; does not overwrite query cache.
- **UI & responsive layout (`TopBarQuota.tsx`, `QuotaSettingsSection.tsx`, `styles.css`):**
  - Live countdown and pace-tick leaves subscribe to the existing shared `useLiveTick` (`web/src/state/useLiveNow.ts`), keeping `MonitorShell` and `useQuota` free of per-second rerenders and automatically refreshing on hidden-tab reveal.
  - `TopBarQuota`: rendered after `<TopBarStatus>` with `.sf-view-header-divider`; uses AntD `Popover` (`trigger="click"`, `placement="bottomLeft"`, `align={{ overflow: { adjustX: false, shiftX: true, adjustY: true } }}`, `destroyOnHidden`, `usePopconfirmEscape`, plus explicit opening click handler matching `TopBarStatus.tsx:354-357` so lazy content always opens on first click).
  - Closed trigger `title` tooltip summarizes `summary_windows` plus a concise `"Refresh failed (click for details)"` / `"Stale (click for details)"` cue (never pulling raw stderr into the summary payload; full error text renders inside the open popover).
  - Exhausted countdown (`formatQuotaCountdownFull`) activates whenever `remaining_percent === 0` (i.e. `0%` in `Remaining` mode AND `100%` in `Used` mode).
  - Responsive CSS:
    - `.sf-topbar-right { flex: none }` and `.sf-topbar-left { min-width: 0; overflow: hidden }` guarantee right-side controls are never overlapped or clipped.
    - `<= 600px`: hide `.sf-brand span` (keeping the logo icon) and tighten `.sf-topbar-left`/`.sf-topbar-right` gaps to `2px`, eliminating the `481–600px` overlap on exhausted narrow pills.
    - `<= 480px`: collapse quota trigger to `26x26px` ring-only icon button (red-outlined ring + center dot at `0%` remaining; corner `!` alert cue on partial error; red `!` icon on error-only). Clamp the popover root/container inside symmetric viewport margins (`max-width: calc(100vw - 8px); padding-inline: 0 8px` on the overlay root, `max-width: 100%` on the bordered container, `width: min(351px, calc(100vw - 18px))` and `max-height: calc(100dvh - 46px)` on `.sf-quota-popover`, non-shrinking header, and scrollable body capped at `min(430px, calc(100dvh - 96px))`), with slightly tighter horizontal spacing under `<= 400px` so narrow phones (`360px`) and short landscape viewports (`720x360`) never clip controls, countdowns, or diagnostics.
    - `>= 920px`: cap `.sf-q-name` at `max-width: 96px; text-overflow: ellipsis` (full name in tooltip/popover). If multiple custom homes still exceed desktop space at `920px`, `.sf-topbar-left` truncates gracefully without shifting right controls.
  - `QuotaSettingsSection`: rendered in `SettingsModal.tsx` `General` tab below `SendingPreferences` with its CSS loaded lazily inside the modal chunk (preserving `web/build/startupPolicy.ts`). Displays `name` + optional `· plan`, AntD `Switch` (disabled while `connectionState !== 'live'`), and explanatory note; omitted when `subscriptions.length === 0` unless an initial quota load error is present (`summaryError`), in which case it renders the inline error with a `Retry` button.

#### 5. Verification & Test Plan

- **Unit tests (`//go:build !integration`):**
  - `internal/domain/quota/`: `CloneGroups`, `NormalizeGroups`, `CompareRemaining`, `PercentFromFraction` (`0`, `0.001`->`1`, `1`), `DecodePreferences`, `ValidateSettings`.
  - `internal/domain/settings/` & `internal/usecase/settings/`: `KindStringList` cloning, validation, empty-list normalization, and updated `require.Equal`/`require.NotEqual` tests.
  - `internal/usecase/quota/` (using **`testing/synctest`** for deterministic timing — no real sleeps, no custom clock hooks): `summarizeTopBar` (including 3-window healthy middle bottleneck `80%/40%/70%` -> keeps `40%`, second warning priority, earliest-reset ties, unknown-duration fallback), discovery/deduplication, post-classification labeling (`codex` + `codex_api` -> `Codex`), disabled precedence on restart, strict `RegistryState` disable barrier before `RefreshQuota`, probe retirement & non-overlapping re-enable drain, active-slot push vs pull conflict preservation, partial-push error preservation, offline settlement freshness invalidation, 5s debounce burst, 5m client-gated polling (`0 <-> 1`), and `BeginShutdown`/`Close` fencing.
  - `internal/infra/antigravity/quota/` & `internal/infra/driver/codex/quota/`: fixture tests covering `weekly`-first `agy` JSON, missing `remaining_fraction` rejection, lexical home identity (ignoring tmux `data_dir`), Codex `{"excludeResetCreditDetails": true}` contract (`0.179.0`), `apiKey`/`amazonBedrock`/`gcp` vs unknown `account.type` vs `account: null`, empty-window/credits-only payloads, relative `CODEX_HOME` error, non-fatal `OnRateLimits` dispatch on managed & delegated handles, and process-group teardown on cancel. Update existing Codex (`codex/routing_integration_test.go`, `tests/fixtures/catalog.yaml`, `tests/internal/fixtures/codex/`, `tests/cases/catalog/operator_discovery.jsonc`, `tests/cases/drivers/codex/`) and Antigravity (`acp/antigravity/*_test.go`, `tmux/antigravity/*_test.go`, `tests/cases/{catalog,drivers,recovery,workbench}/`) compatibility test fixtures to the new `0.179.0` and `1.6.6` floors.
  - `internal/usecase/webmonitor/`, `internal/usecase/daemon/`, `internal/usecase/execution/`, `internal/controller/web/`: stream `quota_changed` idle/busy delivery & early-error detach cleanup, reload `ApplyConfig` before memory return, managed/delegated post-commit turn notification, and in-process HTTP handler tests (`GetWebQuota` summary/detail/400, `RefreshWebQuota` 202, `settings.go` `string_list_value` single-arm rejection).
- **Integration tests (`//go:build integration`):**
  - `internal/repository/settings/`: SQLite round-trip and `[null]`/non-string rejection for `KindStringList`.
  - `internal/app/`: verify linear wiring, `exhaustruct_v5`, and `ifaceguard` across both build tags (`!integration` and `integration`).
- **End-to-end tests (`tests/` via `itestkit`):**
  - `tests/cases/workbench/subscription_quota.jsonc` + isolated one-shot stub CLI branches in `tests/internal/fixtures/`: exercise `SCN.01`–`SCN.06` against the real daemon over HTTP, SSE, `RM50` SQLite persistence, and `POST /api/v1/reload` using gated peers and event counters (deterministic 5m/5s/60s timer intervals are verified in `synctest` coordinator tests rather than sleeping in JSONC).
- **Frontend tests & visual checks (`web/`):**
  - Vitest: `time.ts` countdowns/pace/credits (`62238.3570750000` -> `Credits: 62,238`), `fleetRefresh.ts` `quota` family (in-flight first-GET trailing refetch, stream replacement), `useQuota` single-depth query & `scope.id` rapid double-toggle + rollback + absent-ID preservation, `TopBarQuota.test.tsx`, `SettingsModal` switches.
  - Build & bundle checks: `task generate`, `task build-web` (`startupPolicy.ts` & bundle budget), `task lint` (`ifaceguard`, `exhaustruct_v5`), `task check` (wall-time comparison), and final `task check-race`.
  - Playwright visual check of the real built Workbench at `360px`, `375px`, `480px`, `481px`, `599px`, `600px`, `720px`, `919px`, `920px`, and `1280px` in dark and light themes.

## Performance and Resource Considerations

- **Bounded startup & background network traffic:** Summary `GET /api/v1/web/quota` omits `groups`, `credits`, and `error` text, keeping closed-popover reads strictly bounded per subscription (~0.5–1.5 KiB typical). Only one query depth (`summary` or `detail`) is active at a time, eliminating duplicate concurrent fetches while the popover is open.
- **Frontend bundle budget:** Inline SVG + existing AntD `Popover`/`Switch` primitives + lazy `QuotaSettingsSection.css` keep startup bundle growth minimal and compliant with `web/build/startupPolicy.ts`.
- **Subprocess & CPU usage:** Zero automatic background quota pulls run while `connectedClients == 0` (offline turn settlements only clear freshness for the next attach); active sessions run at most one bounded probe per subscription every 5 minutes plus 5s debounced post-turn pulls when not covered by a passive Codex push.

## Release Process and Data Migration

Releasing this change requires no SQLite schema migrations, no `config.yaml` changes, and no manual rollout steps: existing `shared_settings` (`029_shared_settings.sql`) stores the `quota` namespace JSON natively, and all HTTP/SSE/settings extensions are strictly additive. Driver CLI compatibility floors rise directly to the current verified releases (`codex >= 0.179.0` and `agy >= 1.6.6`) with no legacy-version compatibility mode. Rebuilding (`task generate && task build-web && task build`) deploys backend and embedded Web Workbench atomically.

## Security Considerations

- **Antigravity authentication isolation (`NRQ.01`):** `internal/infra/antigravity/quota/` performs strictly lexical selector normalization and invokes only standard `agy usage --json`. No production or test code reads, stats, copies, mounts, or passes Antigravity token files, and `internal/infra/antigravity/auth_paths.go` remains unchanged.
- **Trusted single-owner boundary:** `/api/v1/web/quota` and `/api/v1/web/quota/refresh` sit behind existing Operator/Web handler protection (`no-store`, loopback/configured web listener). Structured logs omit tokens and personal account identifiers (`email`, `userId`).

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Single-active-depth `summary`/`detail` split on `GET /api/v1/web/quota`:* Keeps closed-popover startup/background reads small even when a failing CLI outputs a 64 KiB diagnostic, without maintaining two simultaneously active polling queries.
  - *`RegistryState` revision check before probe admission (`lockWithPreferences`):* Re-checks the revision around an unlocked `RM50` read and fails closed on read errors, guaranteeing strict `FRQ.12` disable-before-probe ordering without adding reciprocal callbacks on `usecase/settings`.
  - *Active-slot `pushedWindows` delta tracking + single-owner probe drain:* Replaces a long-lived push timestamp map and prevents overlapping subprocesses or stale pull overwrites on rapid toggles/pushes.
- **Rejected proposals and deferred items (recorded per review):**
  - *Generic `FieldSpec.MaxItems` and 128-entry list cap on `RM50`:* Rejected — premature generalization with no second consumer and risked breaking disables when absent IDs accumulate.
  - *Production `settings.Value.Equal` method:* Rejected — only two unit test files compared `Value` with `==`/`!=`, solved directly via `require.Equal`/`require.NotEqual`.
  - *Speculative `Credits.Currency` / USD formatting branch and `PushObservation.Complete` boolean:* Rejected — neither Antigravity nor Codex supplies them today.
  - *Custom 30s countdown timer, custom promise mutation queue, and injected production clock/interval hooks:* Replaced with existing `useLiveTick`, TanStack Query `scope.id`, and Go `testing/synctest`.
  - *Redundant `is_stale`, per-subscription `refreshing`, and `202` response body:* Removed — derived cleanly on client (`has_error && updated_at`) and covered by aggregate `refreshing` + empty `202`.
  - *Parallel unbounded stderr capture for quota probes:* Rejected — retaining `proc`'s existing 64 KiB captured tail with truncation marker avoids duplicating process capture infrastructure for rare oversized failures.
- **Accepted limitations:**
  - *Diagnostic capture bound:* Provider stderr is bounded by Subfleet's shared 64 KiB `proc` capture tail (with truncation marker when exceeded); closed TopBar trigger tooltips show a concise error cue while full captured diagnostics display inside the open popover.
  - *Relative `CODEX_HOME` in raw backend env:* Indeterminate outside a task CWD; surfaces an actionable quota error instead of guessing a directory.
  - *Ultra-narrow screens `< 360px` (e.g. `320px`):* Deferred to the future dedicated mobile Web Workbench redesign.
  - *Simultaneous cross-tab edits of `disabled_subscriptions` and external non-daemon usage:* Last-writer-wins across truly simultaneous tab clicks; non-daemon external CLI usage refreshes on the next 5-minute poll, manual refresh, or active Codex push.
- **Implementation discretion:** Internal file splitting inside `internal/usecase/quota/`, exact CSS class names, helper function decomposition, and fake-CLI fixture structure under `tests/internal/` remain at the implementer's discretion within repository rules.

## Open Questions

None.

## References

- [problem.md](problem.md) — Approved problem statement (`PRM.01`).
- [terms.md](terms.md) — Feature terminology.
- [prd.md](prd.md) — Approved requirements (`FRQ.01`–`FRQ.12`, `NRQ.01`–`NRQ.04`).
- [scenarios.md](scenarios.md) — Approved critical scenarios (`SCN.01`–`SCN.06`).
- [mockup.html](mockup.html) — Approved interactive UI mockup.
- [architecture.md](architecture.md) — Approved architecture (`DEC.01`–`DEC.05`).
- [RM50 Shared Settings Solution](../shared-settings/solution.md) — Existing `shared_settings` implementation conventions.
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md) — TopBar and quiet-chrome rules.
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md) — Shared time formatting rules.
