# Idea: Web Workbench Launch Controls, Starting-State Continuity, Catalog Refresh, and Workflow Descriptions

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context and Problem

See [problem.md](problem.md) for the observed problems (`PRM.01`: `PRB.01`, `PRB.01.1`, `PRB.02`, `PRB.03`; `PRM.02`: `PRB.04`, `PRB.05`), evidence, impact, and boundaries.

## Goal

1. Allow operators to view and choose the initial model and thinking level directly inside **New chat** before starting a managed chat.
2. Eliminate waiting during the chat startup period by letting operators view or adjust the model and thinking level and submit their first prompt (plus follow-ups) immediately while the assistant initializes.
3. Durably remember the operator's last-used model and thinking level per orchestrator configuration across browsers and devices, while honoring explicit updates to static configuration.
4. Keep model catalogs fresh without delaying **New chat** or shifting controls under the pointer, combining session-observed caching, non-disruptive background refresh for future opens, and on-demand **Refresh** controls.
5. Present human-readable workflow descriptions alongside workflow identifiers in both **New chat** and `/workflow`.

## Affected Scenarios

- Opening **New chat** for an orchestrator configuration with a cached model catalog, reviewing or overriding the pre-selected model and thinking level, and starting the chat.
- Switching between orchestrator configurations in **New chat** and seeing each configuration's own model catalog and default selection immediately.
- Opening **New chat** for a newly configured orchestrator that has never been launched before (cold start) and optionally loading its model catalog on demand.
- Creating a new chat and immediately adjusting the model or thinking level in the composer while the assistant is still starting.
- Creating a new chat and submitting the first prompt (and optional follow-up messages) immediately while the assistant is still starting, with automatic dispatch once initialization completes.
- Recovering safely when a cached model or thinking selection made before readiness turns out to be unsupported by the live assistant session.
- Changing model or thinking level inside a chat and seeing that choice pre-selected on the next **New chat** for the same orchestrator configuration.
- Editing the static model or thinking default for an orchestrator configuration in Subfleet's configuration file, reloading configuration, and seeing the updated static default supersede the older remembered selection.
- Explicitly refreshing available models from **New chat** or from a chat composer (whether the chat is starting, ready, or idle-released).
- Choosing an optional initial workflow in **New chat** or activating/replacing a workflow via `/workflow` inside a chat.

## Scope and Non-Scope

### In Scope

- Searchable model selector and thinking-level selector inside **New chat**, placed directly beneath **Orchestrator**, with launch-time model and thinking override support.
- Durable per-orchestrator model catalog caching and remembered default `(model, thinking)` persistence across sessions and browsers, with static configuration override semantics and backend-change invalidation.
- Starting-state composer continuity: showing and changing `(model, thinking)` from the cached catalog during the chat startup period, submitting the first prompt and queueing follow-ups immediately during startup, and safe reconciliation if live session capabilities reject a stale cached selection.
- Passive catalog updates from every live managed chat capability discovery, non-disruptive background refresh for subsequent **New chat** opens, and explicit **Refresh** controls in **New chat** and the chat composer for assistants that support catalog refresh.
- Two-column workflow options (identifier and human-readable description) in both **New chat** and `/workflow`.
- Technology-agnostic conceptual UI mockup ([mockup.html](mockup.html)) fixing user flows, hierarchy, key states, and spatial stability.

### Out of Scope

- Cold-start speed optimizations of underlying assistant CLIs or pre-warmed CLI process pools.
- Periodic background polling while Web Workbench is idle.
- Pre-session model discovery that creates throwaway or persisted conversations on assistants lacking a side-effect-free catalog query.
- Per-project (rather than per-orchestrator-configuration) remembered model defaults.
- Changes to external read-only CLI sessions, the terminal monitor (`sfw`), or MCP tool contracts.

## Requirements

### Functional Requirements

- [ ] **FRQ.01 (Model and thinking selection in New chat):**
  - When a cached model catalog exists for the selected orchestrator configuration, **New chat** displays a searchable model selector and a thinking-level selector directly beneath the **Orchestrator** control.
  - Switching orchestrators immediately displays that orchestrator's own cached catalog and pre-selected `(model, thinking)` pair.
  - When the selected model has no supported thinking levels, the thinking selector is hidden.
  - When switching to a model whose supported thinking levels do not include the previous level, the selector picks a valid supported level if a matching remembered or static level exists for that model, or prompts the operator to choose a thinking level before launching (matching composer behavior).
  - Submitting **Start chat** launches the new chat directly with the chosen launch selection rather than starting with defaults and reconfiguring afterward.
- [ ] **FRQ.02 (Remembered per-orchestrator defaults and static configuration precedence):**
  - Subfleet durably remembers the operator's last-used `(model, thinking)` selection per named orchestrator configuration across browsers and devices.
  - The remembered default updates automatically whenever the operator creates a chat with an explicit launch selection or changes the model or thinking level inside a chat (whether starting, ready, working, or idle-released).
  - Pre-selection precedence for **New chat** is:
    1. Remembered default for that orchestrator configuration, when still valid against the cached catalog (if present) and not superseded by a static configuration edit;
    2. Static default configured for that orchestrator in Subfleet's configuration file;
    3. Assistant native default (when neither is set).
  - When the operator edits the static model or thinking level for an orchestrator configuration in Subfleet's configuration file and reloads configuration (or restarts), the updated static configuration supersedes and resets the previously remembered selection for that orchestrator until the operator explicitly chooses a different selection in Web Workbench again.
  - If an orchestrator configuration is reassigned to a different backend, its previously cached model catalog and remembered default are invalidated immediately so incompatible models are never displayed.
- [ ] **FRQ.03 (Model catalog cache and non-disruptive background refresh):**
  - Subfleet durably caches the latest discovered model catalog (model names, supported thinking tiers, and image support) per orchestrator configuration together with a freshness timestamp.
  - Every live managed chat updates its orchestrator's cached catalog whenever the assistant reports capabilities.
  - Opening **New chat** serves cached model catalogs immediately without blocking on any assistant CLI process.
  - When opening **New chat** for an orchestrator whose assistant supports pre-session catalog refresh and whose cache is missing or stale, Subfleet triggers an asynchronous background refresh that updates durable storage for future opens without mutating the currently open **New chat** dialog.
- [ ] **FRQ.04 (On-demand model catalog refresh in New chat and chat composer):**
  - For orchestrators whose assistant supports on-demand catalog refresh, a compact **Refresh** icon button appears beside the model and thinking controls in both **New chat** and the chat composer.
  - For assistants without refresh support (such as generic assistants without side-effect-free model listing), the **Refresh** button is omitted with no disabled placeholder or notice.
  - Clicking **Refresh** in **New chat** queries available models, updates durable cache storage, and updates the open dialog's model and thinking controls in place while preserving the operator's current choice if still supported (or falling back cleanly and signaling if unavailable).
  - Clicking **Refresh** in the chat composer refreshes the catalog, updates the composer's controls, and updates the orchestrator's cached catalog: on a ready live chat it queries the live assistant session; on a starting or idle-released chat without a ready session it runs a lightweight stateless refresh without spawning or disrupting a full chat session.
  - Refresh errors are shown inline in context without blocking chat creation, typing, or submitting messages using already-known settings.
- [ ] **FRQ.05 (Cold-start presentation in New chat):**
  - When an orchestrator configuration has no cached model catalog yet, **New chat** does not display empty dropdowns.
  - If static configuration provides a default selection or the assistant supports refresh, **New chat** reserves a fixed-height inline bar displaying the static default (or `Default model`) alongside the **Refresh** button when supported, allowing the operator either to start immediately with defaults or to click **Refresh** to load the full selectors in place.
  - If an orchestrator configuration has no cached catalog, no static default, and no refresh capability, the model/thinking row is omitted cleanly.
- [ ] **FRQ.06 (Workflow descriptions in New chat and `/workflow`):**
  - Launch options provide both identifier and configured human-readable description for every permitted workflow.
  - In **New chat**, the workflow selector popup expands wider than its narrow trigger (capped within viewport bounds), supports search/filtering, and renders each workflow as a two-column row matching the `/` skills menu: monospace workflow identifier on the left and muted single-line truncated description on the right, with the full description accessible via tooltip.
  - In a chat, the `/workflow` picker renders permitted workflows as a vertical list of two-column rows using the same identifier-left / muted-description-right pattern, clearly marking the currently active workflow as non-selectable and preserving replacement confirmation when switching active workflows.
- [ ] **FRQ.07 (Model and thinking controls and reconciliation during the chat startup period):**
  - Throughout the chat startup period of a newly created chat, the composer immediately displays the chat's active launch selection and allows choosing or changing the model and thinking level using the orchestrator's cached model catalog (when available).
  - When no cached catalog exists yet for a starting chat, the composer renders a fixed-height static selection indicator (static/launch default or `Default model`) alongside the **Refresh** button when supported; clicking **Refresh** loads selectable controls in place during startup.
  - Any model or thinking change made during startup before the first prompt is submitted is automatically applied once the assistant session becomes ready and before dispatching that prompt; changes made after a prompt is already submitted apply to the following turn (matching active-turn behavior).
  - When the assistant session finishes initializing and reports its authoritative live capabilities, if a previously chosen cached model or thinking level is unsupported by the live session, Subfleet updates the catalog from the live session, surfaces the unavailability inline in the composer, and holds automatic dispatch of any pending first prompt until the operator selects a supported setting rather than silently sending on a different model.
- [ ] **FRQ.08 (Immediate prompt submission and follow-up queueing during the chat startup period):**
  - Throughout the chat startup period of a newly created chat, the operator can submit the first prompt immediately without waiting for assistant initialization to finish.
  - Upon submission during startup, the prompt is durably accepted, displayed in the chat stream alongside the ongoing startup progress indicator, and dispatched automatically once the assistant session becomes ready and any chosen model/thinking override is confirmed.
  - After the first prompt is submitted during startup, the composer switches to follow-up queueing (`Queue`) so additional follow-up messages can be queued in order while startup completes.
  - If startup fails after a prompt was submitted during startup, the prompt is clearly marked as not delivered (never lost or assumed sent) alongside standard launch-recovery actions.
  - Image attachments during startup are permitted when the selected model in the cached catalog advertises image support (and re-verified against live session limits before dispatch, holding with clear inline recovery if live limits are stricter), and omitted when image support is unknown or unsupported. Native slash commands remain omitted until live session capabilities arrive.

### Non-Functional Requirements

- [ ] **NRQ.01 (Spatial and temporal stability across asynchronous updates):**
  - Silent background catalog refreshes never mutate option lists or shift controls while **New chat** is open.
  - Cold-start, refresh-in-progress, and startup-to-ready transitions preserve control-bar height and button alignment so workspace lists, composer layout, and primary actions never shift under the pointer.
  - Transient refresh loading indicators use a brief appearance delay and minimum visible duration so fast completions do not flicker while slower refreshes remain clearly indicated.
- [ ] **NRQ.02 (Side-effect-free catalog refresh and authentication boundaries):**
  - Pre-session and cold-chat catalog refreshes must not create persistent chat sessions, conversation rollouts, or external conversation artifacts, and must use only standard assistant CLI execution without accessing assistant authentication credentials separately.
- [ ] **NRQ.03 (Visual consistency and accessibility):**
  - All new icon-only utility controls (including **Refresh**) follow Web Workbench's borderless quiet-chrome icon button style with clear accessible labels and tooltips, preserving one primary action per dialog or composer and adhering to Web Workbench's UI hierarchy and truncation priority guidelines.

## Justification of Requirements

- `FRQ.01` and `FRQ.05` close `PRM.01 / PRB.01`.
- `FRQ.07` and `FRQ.08` close `PRM.01 / PRB.01.1`.
- `FRQ.02` closes `PRM.01 / PRB.02`.
- `FRQ.03` and `FRQ.04` close `PRM.01 / PRB.03`.
- `FRQ.06` closes `PRM.02 / PRB.04` and `PRB.05`.
- `NRQ.01`, `NRQ.02`, and `NRQ.03` protect spatial/temporal ergonomics, assistant safety boundaries, and visual consistency across Web Workbench.
- Changes relative to the earlier preliminary draft:
  - Added `FRQ.07` and `FRQ.08` to eliminate blocked model selection and blocked prompt submission during the chat startup period (`PRB.01.1`).
  - Settled static configuration precedence inside `FRQ.02` (explicit edits to static model/thinking supersede older remembered UI defaults) and backend-change invalidation.
  - Extended `FRQ.04` to support lightweight stateless refresh while a chat is starting or idle-released.
  - Removed implementation specifics (storage engine, schema filenames, widget library names, and test-harness details) from requirements so this document remains solution-independent.

## Critical Scenarios

- **SCN.01 (Launch with remembered default and override):** An operator previously used `codex` with `gpt-5.4` / `high`. Opening **New chat** pre-selects `gpt-5.4` / `high` immediately. Switching to `gpt-5.4-mini` / `medium` and clicking **Start chat** opens the chat directly with `gpt-5.4-mini` / `medium` and records that pair as the new remembered default for `codex`.
- **SCN.02 (In-chat change updates future New chat default):** An operator switches an active `antigravity` chat from `claude-opus-5-5` / `medium` to `gemini-4-neon` / `xhigh`. Later opening **New chat** on `antigravity` (even in another browser) pre-selects `gemini-4-neon` / `xhigh`.
- **SCN.03 (Static configuration edit supersedes remembered default):** After `codex` has a remembered UI default of `gpt-5.4-mini` / `medium`, the operator edits the static default for `codex` in Subfleet's configuration file to `gpt-5.4` / `high` and reloads configuration. Opening **New chat** on `codex` now pre-selects `gpt-5.4` / `high` until the operator explicitly picks a different pair again.
- **SCN.04 (Adjust model and send immediately during chat startup):** An operator starts a new `antigravity` chat. While the chat is still in its startup period, the composer immediately shows the cached model/thinking selectors and an enabled **Send** button. The operator changes the model to `gemini-4-neon` / `xhigh`, types a prompt, and clicks **Send**. The prompt appears immediately in the stream alongside the startup progress row, the composer switches to **Queue** for follow-ups, and once initialization finishes, Subfleet applies `gemini-4-neon` / `xhigh` and dispatches the prompt automatically.
- **SCN.05 (Stale cached model rejected upon live session readiness):** An operator picks a cached model in **New chat** or during startup and submits a prompt before initialization finishes. When the assistant finishes opening, the live session reports that the chosen model is no longer available. Subfleet does not silently dispatch the prompt on a fallback model; instead it updates the catalog from the live session, holds dispatch, shows an inline unavailability notice, and sends once the operator picks a supported setting and resumes.
- **SCN.06 (Startup failure after prompt submitted during startup):** An operator submits the first prompt while a newly created chat is starting, and the assistant then fails to initialize. The chat marks the startup failed with recovery actions and clearly marks the prompt as not delivered without losing the message text.
- **SCN.07 (Spatial stability during stale background refresh):** An operator opens **New chat** when the cached catalog for `antigravity` is stale. The cached catalog renders immediately and stays frozen while the modal remains open; the asynchronous background refresh updates only durable storage so the next **New chat** open sees the updated models.
- **SCN.08 (Cold start and explicit Refresh without vertical shift):** An operator switches to `pi`, which has never been launched and has a static default configured. The fixed-height row displays the static default alongside **Refresh** without empty dropdowns; clicking **Refresh** loads `pi`'s models in place without shifting the workspace list below.
- **SCN.09 (Explicit Refresh in active, starting, and idle-released chats):** Clicking **Refresh** beside model and thinking controls updates the picker and cached catalog on a ready chat via live discovery, and on a starting or idle-released chat via lightweight stateless discovery without starting a full chat session. For an assistant without catalog refresh support (such as generic ACP), no **Refresh** button is shown and its catalog populates after its first live session opens.
- **SCN.10 (Workflow descriptions in New chat and `/workflow`):** Opening the workflow selector in **New chat** shows a widened searchable popup with monospace workflow IDs on the left and muted single-line truncated descriptions on the right (full description on hover). Opening `/workflow` inside a chat displays the same two-column layout with the active workflow marked and replacement confirmation preserved.

## Open Questions

No open questions remain for requirements. Technical design choices (such as storage layout, catalog freshness duration, and manual refresh HTTP semantics) belong to the technical solution stage.

## Technical Supplement

None.

## References

- [Problem Statement](problem.md)
- [Glossary](terms.md)
- [Conceptual UI Mockup](mockup.html)
- [UI Buttons, Header Navigation, and Stream Scroll Controls Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [UI Date, Time, Duration, Icons, Status, and Entity Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
- [Web Workbench PRD](../web-workbench/prd.md)
