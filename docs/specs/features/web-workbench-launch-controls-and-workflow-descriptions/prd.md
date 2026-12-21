# Idea: Web Workbench Launch Model Controls, Per-Orchestrator Defaults, Catalog Refresh, and Workflow Descriptions (Preliminary)

> **Status:** Preliminary ideas, requirements draft, and UI concept. All requirements remain `[ ]` pending final review before implementation.

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context and Problem

See [problem.md](problem.md) for the observed problems (`PRM.01` and `PRM.02`), evidence, and boundaries.

## Goal

1. Allow operators to view and choose the initial model and thinking level directly inside the **New chat** modal.
2. Remember the operator's last-used model and thinking level per orchestrator configuration on the server so every new chat starts with the expected pair across devices and browsers.
3. Keep available model and thinking catalogs fresh without delaying **New chat** startup or shifting UI controls under the pointer, combining session-observed caching, silent lazy background refresh for future opens, and explicit **Refresh** buttons in both **New chat** and active chats.
4. Display workflow descriptions alongside workflow IDs in both the **New chat** workflow dropdown and the in-chat `/workflow` modal using the established two-column Skills pattern.

## Affected Scenarios

- Starting a new chat from **New chat** with an orchestrator whose model catalog is already cached.
- Switching between orchestrators (`antigravity`, `codex`, `pi`, or custom configurations) in **New chat** and seeing each orchestrator's own model catalog and remembered default immediately.
- Starting a new chat for a newly configured orchestrator that has never been launched before (cold start).
- Selecting a model that has no thinking levels (thinking selector hides automatically).
- Explicitly refreshing available models from **New chat** or from an active chat's composer toolbar after new provider models appear or CLI/account settings change.
- Changing model or thinking level inside an active chat and later opening **New chat** for the same orchestrator.
- Selecting an optional initial workflow in **New chat** or activating/replacing a workflow via `/workflow` inside an active chat.

## Scope and Non-Scope

### In Scope

- Model and thinking level controls inside **New chat**, grouped directly beneath **Orchestrator**, plus optional `model` and `thinking` overrides on chat creation.
- Server-persisted per-orchestrator model catalog cache and remembered default `(model, thinking)` selection in SQLite.
- Automatic updates to the remembered default on both **New chat** launch and active chat model/thinking changes.
- Passive catalog cache updates from live session capability discovery across all managed drivers.
- Silent lazy background catalog refresh (stale-while-revalidate for subsequent opens) when opening **New chat** with an empty or expired cache, for drivers supporting pre-session probing.
- Explicit **Refresh** button next to model/thinking controls in both **New chat** and the active chat composer toolbar (shown only when the driver supports catalog refresh).
- Returning workflow `{ id, description }` options from launch options and rendering two-column rows (monospace ID left, muted truncated description right, full text on hover) in both **New chat** and `/workflow`.
- Interactive conceptual mockup ([mockup.html](mockup.html)) fixing layout, states, and spatial stability.

### Out of Scope

- Scheduled/periodic daemon background polling timers when Web Workbench is idle.
- Pre-session probing that creates throwaway chat sessions on generic ACP providers lacking a stateless model-list mechanism.
- Per-project (as opposed to per-orchestrator-configuration) remembered model defaults.
- Changes to external read-only CLI sessions, `sfw` TUI, or MCP tool schemas.

## Requirements

### Functional Requirements

- [ ] **FRQ.01 (Model and thinking selection in New chat):**
  - The **New chat** modal displays `Model` and `Thinking` selectors directly under the **Orchestrator** selector when a cached model catalog exists for the selected orchestrator.
  - Switching orchestrators immediately switches the displayed catalog and pre-selected `(model, thinking)` pair to that orchestrator's values.
  - When the selected model has no supported thinking levels, the `Thinking` selector is hidden (matching active chat composer behavior).
  - Submitting **Start chat** passes the selected model and thinking level to the daemon so the new chat opens with that override instead of waiting for post-open reconfiguration.
- [ ] **FRQ.02 (Per-orchestrator remembered defaults on server):**
  - The daemon persists the last-used `(model, thinking)` pair per named orchestrator configuration in durable storage (shared across browsers and devices).
  - Pre-selection precedence for **New chat** is:
    1. Remembered per-orchestrator default (when still valid against the known catalog, if a catalog is present);
    2. Static `config.yaml` default (`orchestrator.managed.<name>.model` / `thinking`);
    3. Provider/CLI native default (when neither is set).
  - The remembered default for an orchestrator updates automatically both when creating a new chat with a selected model/thinking and when changing model/thinking inside an active chat of that orchestrator.
- [ ] **FRQ.03 (Model catalog cache and silent lazy refresh):**
  - The daemon persists the latest discovered list of models and supported thinking tiers per orchestrator configuration together with a freshness timestamp.
  - Every live managed chat session updates its orchestrator's cached catalog whenever capabilities are discovered or updated.
  - Opening **New chat** serves the cached catalog immediately without blocking the modal on CLI execution.
  - When the selected orchestrator's driver supports pre-session probing and its cache is missing or older than the freshness TTL, the daemon triggers an asynchronous background refresh to update server storage for future opens without mutating the currently open modal's list.
- [ ] **FRQ.04 (Manual model catalog refresh in New chat and active chat):**
  - For orchestrators whose driver supports catalog refresh, a compact **Refresh** icon button appears directly beside the `Model` / `Thinking` controls in both **New chat** and the active chat composer toolbar.
  - For drivers without refresh support (such as generic ACP without a stateless probe), the **Refresh** button is omitted.
  - Clicking **Refresh** in **New chat** explicitly probes the driver, updates the server cache, and updates the open modal's model/thinking list in place while preserving the user's current choice if still supported (or falling back gracefully and signaling if unavailable).
  - Clicking **Refresh** in an active chat re-discovers available models/thinking for that chat, updates the chat's live picker options, and updates the orchestrator's server catalog cache.
  - Refresh errors are surfaced clearly in context without blocking chat creation or sending messages with already-known settings.
- [ ] **FRQ.05 (Cold-start behavior in New chat):**
  - When an orchestrator has no cached model catalog yet, **New chat** does not display empty dropdowns.
  - If `config.yaml` specifies a static default or the driver supports refresh, **New chat** renders a fixed-height inline row showing the static default (or `Default model`) alongside the **Refresh** button (when supported), allowing the operator either to start immediately with defaults or to click **Refresh** to load the catalog in place.
  - If an orchestrator has neither a cached catalog, nor static defaults, nor refresh capability, the row is omitted.
- [ ] **FRQ.06 (Workflow descriptions in New chat and `/workflow`):**
  - The launch-options catalog returns both `id` and `description` for every permitted workflow.
  - In **New chat**, the workflow selector popup decouples its width from the trigger button (`popupMatchSelectWidth=false`, capped to viewport/modal bounds) and renders each option as a two-column row matching the Skills menu: monospace workflow ID on the left and muted single-line truncated description on the right, with the full description in a native hover tooltip.
  - In an active chat, the `/workflow` modal (`WorkflowPicker`) renders workflows as a vertical list of two-column rows using the same ID-left / muted-description-right pattern, marking the currently active workflow and keeping replacement confirmation when switching active workflows.

### Non-Functional Requirements

- [ ] **NRQ.01 (Spatial stability across async updates):**
  - Background catalog refreshes MUST NOT mutate option lists or shift controls while **New chat** is open.
  - Cold-start and **Refresh** loading states MUST preserve the fixed row height of the model/thinking bar so the workspace list and footer controls below never shift vertically under the pointer.
  - Transient loading indicators on **Refresh** avoid flicker on fast completions while keeping user-triggered feedback clear.
- [ ] **NRQ.02 (Driver isolation and optional capability boundaries):**
  - Pre-session model probing is modeled as an optional driver capability; shared layers do not branch on provider names.
  - Pre-session probes MUST NOT create persistent conversation rollouts, session files, or external chat artifacts, and MUST respect Antigravity authentication rules (standard `agy models` / `agy acp` execution only).
- [ ] **NRQ.03 (API contract and test coverage):**
  - All new or updated Web HTTP endpoints are specified in TypeSpec (`api/operator/main.tsp`) and generated via `task generate`.
  - Behavior is verified across unit, integration, and end-to-end `itestkit` tests (plus visual UI verification against rendered screens).

## Justification of Requirements

- `FRQ.01` directly closes `PRM.01 / PRB.01`.
- `FRQ.02` directly closes `PRM.01 / PRB.02`.
- `FRQ.03`, `FRQ.04`, `FRQ.05`, and `NRQ.01` close `PRM.01 / PRB.03` while preventing mid-interaction misclicks and slow modal opens.
- `FRQ.06` directly closes `PRM.02 / PRB.04` and `PRB.05`.
- `NRQ.02` and `NRQ.03` preserve Subfleet's Clean Architecture and contract discipline.

## Critical Scenarios

- **SCN.01 (Launch with remembered default and override):** Operator has previously used `codex` with `gpt-5.4` / `high`. Opening **New chat** pre-selects `gpt-5.4` and `high`. Switching to `gpt-5.4-mini` / `medium` and clicking **Start chat** launches the new chat directly with `gpt-5.4-mini` / `medium` and persists that pair as the new remembered default for `codex`.
- **SCN.02 (In-chat change updates future New chat default):** Operator changes an active `antigravity` chat from `claude-opus-5-5` / `medium` to `gemini-4-neon` / `xhigh`. Later opening **New chat** on `antigravity` pre-selects `gemini-4-neon` / `xhigh`.
- **SCN.03 (Spatial stability during stale background refresh):** Operator opens **New chat** while the cached catalog for `antigravity` is older than TTL. The cached catalog renders immediately and stays fixed while the user opens the model dropdown; the silent background probe updates only the server DB so the next **New chat** open sees the refreshed list.
- **SCN.04 (Cold start + explicit Refresh without vertical shift):** Operator switches to `pi`, which has never been launched and has static `config.yaml` defaults. The fixed-height row shows `anthropic/claude-sonnet-4 · medium` and a **Refresh** button; clicking **Refresh** loads `pi`'s models in place without shifting the project list below.
- **SCN.05 (Explicit Refresh in active chat):** Operator clicks **Refresh** beside `Model` / `Thinking` in an active chat's composer. The driver re-discovers available models, updates the active chat's dropdown options, and updates the server catalog cache for that orchestrator.
- **SCN.06 (Workflow descriptions in New chat and `/workflow`):** Operator opens the workflow dropdown in **New chat** and sees a widened popup listing each workflow ID on the left and its muted truncated description on the right (with full text on hover). Opening `/workflow` in an active chat presents the same two-column layout with the active workflow clearly marked.
- **SCN.07 (Driver without pre-session probe):** For a generic ACP orchestrator, no **Refresh** button is shown; its **New chat** catalog populates automatically after its first live session reports capabilities.

## Open Questions

### QST.01: Freshness TTL for silent lazy catalog refresh
- What TTL (for example, 6 hours, 12 hours, or 24 hours) best balances freshness against occasional background CLI spawns when opening **New chat**?
- Impact: LOW. Easily tuned via constant or config, does not change API shape.
- Expected answer: Concrete default TTL duration (and whether it should be fixed or configurable).
- What has been done: Surveyed current Antigravity in-memory probe cache (5 minutes positive, 30 seconds empty) vs. cross-restart DB cache expectations.

### QST.02: Interaction between `config.yaml` edits and remembered defaults
- If an operator later edits `orchestrator.managed.<name>.model` or `thinking` in `config.yaml` and reloads config, should the previously remembered default keep winning, or should changing the configured value in `config.yaml` reset/supersede the remembered default?
- Impact: MEDIUM. Determines whether editing `config.yaml` visibly changes **New chat** defaults when a remembered value already exists in SQLite.
- Expected answer: Preferred rule (for example, keep remembered default unless invalid, vs. track a fingerprint of configured `(model, thinking)` and reset remembered default when `config.yaml` changes).
- What has been done: Verified `config.yaml` reload flow in `internal/config/managed.go` and `internal/usecase/catalog/managed.go`.

### QST.03: Active chat Refresh when the chat handle is cold/suspended
- When an active chat is idle-released (no live driver process running) and the operator clicks **Refresh** in the composer, should it run the lightweight stateless driver probe (updating the catalog without spinning up a full chat session) or remain disabled until the chat is active/resumed?
- Impact: LOW. Both options are straightforward; stateless probe gives immediate utility even on resumed/cold chats.
- Expected answer: Confirm whether stateless probe fallback is desired when a chat handle is cold.
- What has been done: Checked `chatActor` idle-handle lifecycle in `internal/usecase/execution/chat_actor.go`.

### QST.04: Cache key scope for model catalogs
- Should the cached model catalog be keyed strictly by orchestrator configuration name (`configuration`), or also record a backend/executable fingerprint so pointing an existing configuration name at a different backend immediately invalidates stale models?
- Impact: MEDIUM. Keying by `configuration` plus storing `backend` (invalidating on backend change) avoids showing Codex models under an Antigravity backend after a config edit.
- Expected answer: Confirm `configuration` primary key with `backend` validity check.
- What has been done: Reviewed `internal/config/managed.go` where a named entry can change `backend` on reload.

## References

- [Problem Statement](problem.md)
- [Glossary](terms.md)
- [Preliminary Technical Solution](solution.md)
- [Interactive UI Mockup](mockup.html)
- [Web Workbench PRD](../web-workbench/prd.md)
- [Web Workbench Technical Solution](../web-workbench/solution.md)
