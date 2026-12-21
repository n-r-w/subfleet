# Technical Solution: Web Workbench Launch Model Controls, Per-Orchestrator Defaults, Catalog Refresh, and Workflow Descriptions (Preliminary)

> **Status:** Preliminary technical design capturing ideas, architecture boundaries, API shape, and trade-offs prior to formal review and implementation planning.

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

Core challenges addressed by this design:
- **No pre-launch model/thinking visibility or override:** `GET /api/v1/web/launch-options` returns only orchestrator names, and `POST /api/v1/web/tasks` accepts no model or thinking selection.
- **No durable per-orchestrator defaults:** Runtime selections live only in per-chat records (`managed_chats.controls`) and ephemeral React refs; static `config.yaml` defaults are never exposed to **New chat** or updated from usage.
- **Session-coupled model discovery:** All managed drivers currently discover models and thinking tiers only when opening a chat session, with no durable cache or on-demand refresh path.
- **Dropped workflow descriptions:** Mandatory `Definition.Description` values are stripped in `catalog.Service.LaunchOptions` before reaching `Launch.tsx` and `WorkflowPicker.tsx`.

## Proposed Solution

The design introduces four coordinated layers while preserving Clean Architecture and optional driver capabilities:

1. **Durable per-orchestrator state in SQLite** storing both the latest discovered model catalog (with freshness timestamp and backend tag) and the remembered default `(model, thinking)` selection per named orchestrator configuration.
2. **Optional driver capabilities for catalog refresh** (`ModelCatalogProber` for stateless pre-session probing and live-handle rediscovery for active chats), combined with passive cache updates from every `CapabilitiesChanged` event.
3. **Extended Operator Web API (`api/operator/main.tsp`)** exposing structured orchestrator launch metadata (cached models, resolved default, static default, refresh capability), workflow `{ id, description }` objects, optional `(model, thinking)` overrides on `CreateTask`, and explicit refresh endpoints for **New chat** and active chats.
4. **Spatially stable Web UI updates** placing `Model` / `Thinking` / `Refresh` beneath **Orchestrator** in **New chat**, adding a matching `Refresh` button to the active chat composer, and upgrading both workflow pickers to the two-column Skills pattern.

### 1. Persistence Model (SQLite)

Add a dedicated table (for example, `managed_orchestrator_state`) keyed by named `configuration` (`TEXT PRIMARY KEY`):

- `configuration`: named entry under `orchestrator.managed`.
- `backend`: backend name at the time the catalog was written (if `config.yaml` changes the backend for an existing configuration name, cached models are treated as invalid/empty instead of showing mismatched models).
- `models_json`: JSON-serialized `[]chat.Model` (model name, supported thinking tiers, `model_only` flag) from the last observed session or probe.
- `catalog_updated_at`: UTC timestamp of the last successful catalog update (nullable when no catalog has been observed yet).
- `default_model`: last-used model name (nullable/empty if never remembered).
- `default_thinking`: last-used thinking level (nullable/empty).
- `default_updated_at`: UTC timestamp of the last remembered-default update.

**Default resolution precedence** (computed server-side when serving `launch-options`):
1. If `default_model` is non-empty and valid (either no cached catalog exists yet, or the cached catalog contains `default_model` and supports `default_thinking` / model-only), use `(default_model, default_thinking)`.
   - If `default_model` exists in the catalog but `default_thinking` is no longer supported, keep `default_model` and fall back to a valid level or empty thinking depending on `ModelOnly`.
2. Otherwise, fall back to static `config.yaml` values (`ManagedOrchestrator.Model`, `ManagedOrchestrator.Thinking`).
3. Otherwise, return no pre-selected default (leaving selection to the provider's native default on open).

**Write triggers:**
- **Catalog cache update**:
  - Passively on every managed chat `CapabilitiesChanged` event (when `len(caps.Models) > 0`), mapping the chat's `configuration` name to `managed_orchestrator_state`.
  - Actively on completion of a silent lazy refresh or explicit **Refresh** probe.
- **Remembered default update**:
  - On `CreateTask` when an explicit `model` (and optional `thinking`) is submitted.
  - On active chat `ChangeSettings` when the settings command is admitted/persisted (updating the chat's owning `configuration` default in the same flow or immediately after admission).

### 2. Driver Catalog Probing (Optional Capability)

Define an optional consumer-owned interface in the execution/catalog usecase layer (keeping base `ManagedDriver` minimal per project architecture principles):

```go
// CatalogProber discovers available models and thinking levels without creating a persisted chat session.
type CatalogProber interface {
    ProbeModelCatalog(ctx context.Context, settings ManagedSettings) ([]chat.Model, error)
}
```

And for live active chats, an optional live-handle rediscovery hook (or method on `ManagedHandle`) so clicking **Refresh** in an active chat refreshes both the live session's `Capabilities` (models, thinking tiers, image limits, commands) and the orchestrator's cached catalog.

**Per-driver implementation strategy:**

- **Codex (`internal/infra/driver/codex`)**:
  - Implements `CatalogProber` by starting a short-lived `app-server` stdio process, performing `initialize`, paging `model/list` (reusing existing `Transport.models` logic and credential-redacting `modelDiagnostic`), and closing cleanly without creating any rollout or user turn.
  - In an active idle chat, live refresh calls `model/list` on the existing transport and emits `CapabilitiesChanged`.
- **Pi (`internal/infra/driver/pi`)**:
  - Implements `CatalogProber` by spawning `pi --mode rpc --no-session` (preventing any session file creation), invoking `get_available_models`, mapping `nativeModel` descriptors to `[]chat.Model` via existing `nativeModel.thinking()` rules, and terminating cleanly.
  - In an active idle chat, live refresh re-runs `Transport.discover` on the live RPC transport and emits `CapabilitiesChanged`.
- **Antigravity ACP (`internal/infra/driver/acp` + `antigravity` profile)**:
  - Profile implements a standalone catalog probe via standard `agy models` execution (`modelsSubcommand`, bounded by timeout, respecting the Antigravity authentication rule — never accessing auth tokens directly).
  - Parses TSV model IDs (`<id>\t<display name>`), strips canonical thinking suffixes (`none`, `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`) to group base models with their ordered thinking levels, and keeps entries without a canonical suffix as models with empty thinking levels.
  - Live ACP sessions continue to refine and confirm the exact ACP `ConfigOptions` catalog whenever a chat opens, and active-chat refresh invalidates the in-memory `thinking_cache` probe TTL before re-probing and republishing `CapabilitiesChanged`.
- **Generic ACP (`internal/infra/driver/acp/generic`)**:
  - Does **not** implement `CatalogProber` because generic ACP defines no side-effect-free `models/list` RPC outside `session/new`.
  - Reports `can_refresh_models: false`; its catalog populates passively from live sessions via `CapabilitiesChanged`.

### 3. Refresh Orchestration and Single-Flight Deduplication

A small coordinator in `internal/usecase/workbench` (or `execution`) manages catalog probes with **per-configuration single-flight deduplication** and bounded probe timeouts:

- **Silent lazy refresh (stale-while-revalidate for future opens)**:
  - When `GET /api/v1/web/launch-options` runs, it reads persisted state from SQLite and returns immediately.
  - For any configured orchestrator where `can_refresh_models == true` and (`catalog_updated_at` is nil or `now - catalog_updated_at > catalogTTL`), the coordinator schedules a background probe (deduplicated per configuration name so rapid modal opens or multiple browser tabs spawn at most one probe per orchestrator).
  - Completion writes only to SQLite; it does **not** push hot-swapping mutations into already-open **New chat** dropdowns.
- **Explicit manual Refresh**:
  - **From New chat**: `POST /api/v1/web/orchestrators/{configuration}/models/refresh` triggers (or joins an in-flight deduplicated) probe, persists the result to SQLite, and returns the updated orchestrator catalog + resolved default so the open modal updates immediately upon the user's explicit request.
  - **From active chat**: `POST /api/v1/web/tasks/{id}/models/refresh` triggers live rediscovery on the chat's ready handle (emitting `CapabilitiesChanged` over the existing SSE stream and updating `managed_orchestrator_state`), or falls back to stateless `CatalogProber` if the handle is cold (subject to `QST.03` in [prd.md](prd.md)).

### 4. Operator API Contract (`api/operator/main.tsp`)

All changes are defined in TypeSpec and generated via `task generate` (no backwards-compatibility shims per project rules):

- **`GET /api/v1/web/launch-options` (`WebLaunchOptions`)**:
  - `revision: string`
  - `directories: string[]`
  - `orchestrators: WebLaunchOrchestrator[]` (replacing flat `configurations: string[]`):
    - `name: string`
    - `models: WebModelChoice[]` (reusing existing `{ model, thinking[], images }` shape)
    - `default_selection?: WebSelection` (resolved remembered/configured default)
    - `configured_selection?: WebSelection` (static `config.yaml` default for cold-start display)
    - `can_refresh_models: boolean`
    - `catalog_updated_at?: utcDateTime`
  - `workflows: WebWorkflowOption[]` (replacing flat `workflows: string[]`):
    - `id: string`
    - `description: string`
- **`POST /api/v1/web/tasks` (`WebCreateTask`)**:
  - Add optional `model?: string` and `thinking?: string`.
  - Validation: reject blank/whitespace-only values when explicitly supplied; reject `thinking` without `model` unless explicitly allowed (TBD — clean rule: when `model` is sent, `thinking` is optional; if `model` is omitted, `thinking` must also be omitted).
  - Backend propagation: `workbench.Create` -> `execution.CreateChat` merges explicit launch overrides on top of `ManagedLaunch` settings before `ReserveChat` and `PrepareManaged`, so the very first driver open uses the chosen `(model, thinking)`.
- **`POST /api/v1/web/orchestrators/{configuration}/models/refresh`**:
  - Returns updated `WebLaunchOrchestrator` (or structured `WebCommandError` on unknown configuration, unsupported driver, or probe failure with credential-redacted message).
- **`POST /api/v1/web/tasks/{id}/models/refresh`**:
  - Asynchronous or bounded command refreshing the chat's model catalog and updating the orchestrator cache.

### 5. Web UI Design and Spatial Stability

See the interactive conceptual mockup in [mockup.html](mockup.html).

- **`New chat` (`web/src/components/Launch.tsx`)**:
  - Fetch `launch-options` once on modal open and hold a **frozen snapshot** of orchestrator catalogs for that modal open (so background refreshes or focus refetches never rearrange options while the modal is open).
  - Place a fixed-height (`28px`) settings row directly beneath **Orchestrator**:
    - When `models.length > 0`: render searchable `Model` (`SearchSelect`), non-searchable `Thinking` (`SearchSelect`, hidden when the selected model has no levels), and compact `Refresh` icon button (only when `can_refresh_models` is true).
    - On cold start (`models.length == 0`): when `can_refresh_models` or `configured_selection` is present, render a fixed-height static slot (`<model> · <thinking>` or `Default model`) plus the `Refresh` icon button so clicking **Refresh** swaps in the selectors at the exact same height without shifting the **Recent / Browse** project list below.
    - When neither catalog, static default, nor refresh capability exists: omit the row cleanly.
  - Keep `Start chat` usable even if a refresh fails or is in progress (using defaults/currently chosen pair), showing any refresh failure inline without clearing the workspace selection.
  - Upgrade the footer **Workflow** selector from plain Ant Design `Select` to `SearchSelect` (with `allowClear`, `popupMatchSelectWidth={false}`, popup width capped at `min(520px, 90vw)`), rendering each option via a shared two-column row component matching Skills (`.sf-command-item` style: monospace ID left, muted single-line truncated `description` right, full `title` tooltip).
- **Active chat composer (`web/src/components/Settings.tsx`)**:
  - Render the same compact `Refresh` icon button beside `Model` / `Thinking` when the chat's orchestrator supports refresh.
  - Disable `Refresh` while a refresh is in flight or when controls are unavailable; apply anti-flicker spinner delay/minimum duration so fast completions do not flash.
- **Active chat `/workflow` modal (`web/src/components/WorkflowPicker.tsx`)**:
  - Consume `data.workflows` (`WebWorkflowOption[]`) from `launch-options` and render a vertical list of two-column rows (monospace ID left, muted truncated description right, full text on hover, active badge on the currently running workflow), preserving the existing replacement confirmation step and stale-revision guards.

## Performance and Resource Considerations

- **Modal open latency:** Opening **New chat** reads only SQLite + in-memory catalog; latency remains sub-10ms regardless of CLI speed.
- **Process overhead:** Silent lazy refreshes are gated by TTL and deduplicated per orchestrator via single-flight; idle daemons spawn zero probe processes.
- **Probe timeouts:** Every driver probe runs with a strict context timeout (for example, 5-15 seconds) and terminates its child process cleanly on completion or cancellation.
- **Storage:** One small JSON row per configured managed orchestrator in SQLite (kilobytes total); negligible footprint.

## Rollout and Data Migration

- Add a standard additive SQLite schema migration creating `managed_orchestrator_state`.
- No data backfill is required: existing installations start with empty cache rows that populate automatically on the first `New chat` silent refresh, explicit `Refresh`, or live chat session open.
- Because Subfleet has no backwards-compatibility requirement for internal Operator API shapes, `WebLaunchOptions` and `WebCreateTask` are updated directly in `api/operator/main.tsp` and regenerated across Go and TypeScript together.

## Security Considerations

- **Antigravity authentication:** Probing uses only standard `agy models` / `agy acp` process execution; Subfleet never reads, copies, or passes Antigravity auth token files separately.
- **Error redaction:** Probe stderr/RPC error messages must pass through driver credential redaction (such as Codex's `modelDiagnostic`) before being logged or returned in API errors.
- **Origin & access boundaries:** New refresh endpoints live under `/api/v1/web/` and inherit existing Operator Web API authentication/Origin protections.

## Overengineering and Overspecification Considerations

- **Justified additions:**
  - Single-flight deduplication on probes prevents spawning multiple redundant CLI processes when switching tabs or opening multiple browser windows.
  - Storing `backend` alongside `models_json` is a 1-column guard against stale cross-backend models if an operator reassigns a configuration name to a different backend.
  - Frozen modal snapshots and fixed cold-start row height directly prevent misclicks caused by async UI shifts.
- **Deliberately omitted:**
  - No daemon-wide periodic polling scheduler while idle (lazy stale-while-revalidate + explicit Refresh covers both freshness and cold start at lower resource cost).
  - No custom generic ACP `session/new` probe (avoids creating orphan sessions on third-party ACP backends).
- **Left to implementer:**
  - Exact SQLite migration numbering and helper method naming.
  - Exact CSS class names and Ant Design icon choices (e.g., `ReloadOutlined`), provided visual hierarchy and spatial stability match [mockup.html](mockup.html).
  - Exact probe subprocess timeout constants per driver.

## Open Questions

See `QST.01` through `QST.04` in [prd.md](prd.md), plus:

### QST.05: Async (202 + SSE) vs. bounded synchronous HTTP for manual Refresh endpoints
- Should manual `Refresh` endpoints return directly after a bounded probe timeout (for example, 10s, simple request/response in TanStack Query mutation) or follow the 202 `WebReceipt` + operation/SSE pattern used by chat commands?
- Impact: MEDIUM. Synchronous bounded HTTP is much simpler for `New chat` (which has no task/chat stream ID) and keeps probe errors immediately inline, whereas active-chat refresh already has a chat SSE stream for `CapabilitiesChanged`.
- Expected answer: Decide whether `New chat` refresh uses a bounded direct HTTP response while active-chat refresh updates via `CapabilitiesChanged` (or both use bounded direct responses).
- What has been done: Reviewed `api/operator/main.tsp` patterns (`ResolveWorkspace` is direct HTTP; chat mutations return 202 `WebReceipt`).
- Resolution: Settle before final implementation planning.

## References

- [Problem Statement](problem.md) - observed problems and evidence
- [Glossary](terms.md) - feature terminology
- [Preliminary PRD](prd.md) - draft requirements, scenarios, and open questions
- [Interactive UI Mockup](mockup.html) - conceptual layout and states for `New chat`, composer `Refresh`, and `/workflow`
- `api/operator/main.tsp` - Operator Web HTTP API specification
- `internal/usecase/catalog/managed.go` - managed launch options and workflow projection
- `internal/infra/driver/{codex,pi,acp}` - driver capability discovery and Antigravity `agy models` parsing
- `web/src/components/{Launch,Settings,WorkflowPicker,SearchSelect,DraftEditor}.tsx` - affected Web UI components
