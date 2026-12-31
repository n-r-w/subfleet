# Idea: Web Workbench Launch Controls, Starting-State Continuity, Catalog Refresh, and Workflow Descriptions

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context and Problem

See [problem.md](problem.md) for the observed problems (`PRM.01`: `PRB.01`, `PRB.01.1`, `PRB.02`, `PRB.03`; `PRM.02`: `PRB.04`, `PRB.05`), evidence, impact, and boundaries.

## Goal

1. Allow operators to view and choose the initial model and thinking level directly inside **New chat** before starting a managed chat.
2. Provide full starting-state continuity by letting operators view or adjust the model and thinking level during the chat startup period alongside immediate first-prompt submission and follow-up queueing, with safe pre-write holds on stale selections or incompatible attachments and clear `Retry launch` recovery on startup failure.
3. Durably remember the operator's last-used model and thinking level per orchestrator configuration across browsers and devices, while honoring explicit updates to static configuration and invalidating on backend reassignment.
4. Keep model catalogs fresh without delaying **New chat** or shifting controls under the pointer, combining session-observed caching, non-disruptive background refresh for future opens, and on-demand **Refresh** controls.
5. Present human-readable workflow descriptions alongside workflow identifiers in both **New chat** and the chat header's **Choose workflow** modal.

## Affected Scenarios

- Opening **New chat** for an orchestrator configuration with a cached model catalog, reviewing or overriding the pre-selected model and thinking level, and starting the chat.
- Switching between orchestrator configurations in **New chat** and seeing each configuration's own model catalog and default selection immediately.
- Opening **New chat** for a newly configured orchestrator that has never been launched before (cold start) and optionally loading its model catalog on demand.
- Creating a new chat and immediately adjusting the model or thinking level in the composer while the assistant is still starting.
- Creating a new chat and submitting the first prompt (and optional follow-up messages) immediately while the assistant is still starting, with automatic dispatch once initialization completes.
- Recovering safely when a cached model, thinking selection, or startup attachment turns out to be unsupported or stricter under the live assistant session.
- Changing model or thinking level inside a chat and seeing that choice pre-selected on the next **New chat** for the same orchestrator configuration.
- Editing the static model or thinking default for an orchestrator configuration in Subfleet's configuration file, reloading configuration, and seeing the updated static default supersede the older remembered selection.
- Explicitly refreshing available models from **New chat** or from a chat composer (whether the chat is starting, ready, or idle-released).
- Choosing an optional initial workflow in **New chat** or activating/replacing a workflow via the chat header's **Choose workflow** modal inside a chat.

## Scope and Non-Scope

### In Scope

- Searchable model selector and thinking-level selector inside **New chat**, placed directly beneath **Orchestrator**, with launch-time model and thinking override support.
- Durable per-orchestrator model catalog caching and remembered default `(model, thinking)` persistence across sessions and browsers, with static configuration override semantics and backend-change invalidation.
- Starting-state composer continuity: showing and changing `(model, thinking)` from the cached catalog during the chat startup period, preserving immediate first-prompt submission and follow-up queueing during startup, explicit `Retry launch` recovery on startup failure, and safe pre-write holding if live session capabilities reject a stale cached selection or incompatible attachment.
- Passive catalog updates from every live managed chat capability discovery, non-disruptive background refresh for subsequent **New chat** opens, and explicit **Refresh** controls in **New chat** and the chat composer for assistants that support catalog refresh.
- Two-column workflow options (identifier and human-readable description) in both **New chat** and the **Choose workflow** modal, with probe-free workflow-options loading and standardized replacement confirmation.

### Out of Scope

- Cold-start speed optimizations of underlying assistant CLIs or pre-warmed CLI process pools.
- Periodic background polling while Web Workbench is idle.
- Pre-session model discovery that creates throwaway or persisted conversations on assistants lacking a side-effect-free catalog query.
- Per-project (rather than per-orchestrator-configuration) remembered model defaults.
- Artificial Subfleet image count, byte, pixel, or format ceilings (removed in ISS.41).
- Changes to external read-only CLI sessions, the terminal monitor (`sfw`), or MCP tool contracts.

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Model and thinking selection in New chat):**
  - When a cached model catalog exists for the selected orchestrator configuration, **New chat** displays a searchable model selector and a thinking-level selector directly beneath the **Orchestrator** control.
  - Switching orchestrators immediately displays that orchestrator's own cached catalog and pre-selected `(model, thinking)` pair.
  - When the selected model has no supported thinking levels, the thinking selector is hidden.
  - When switching to a model whose supported thinking levels do not include the previous level, the selector picks a valid supported level if a matching remembered or static level exists for that model, or prompts the operator to choose a thinking level before launching (matching composer behavior).
  - Submitting **Start chat** launches the new chat directly with the chosen launch selection rather than starting with defaults and reconfiguring afterward.
- [X] **FRQ.02 (Remembered per-orchestrator defaults and static configuration precedence):**
  - Subfleet durably remembers the operator's last-used `(model, thinking)` selection per named orchestrator configuration across browsers and devices.
  - The remembered default updates automatically whenever the operator creates a chat with an explicit launch selection or changes the model or thinking level inside a chat (whether starting, ready, working, or idle-released).
  - Pre-selection precedence for **New chat** is:
    1. Remembered default for that orchestrator configuration, when still valid against the cached catalog (if present) and not superseded by a static configuration edit;
    2. Static default configured for that orchestrator in Subfleet's configuration file;
    3. Assistant native default (when neither is set).
  - When the operator edits the static model or thinking level for an orchestrator configuration in Subfleet's configuration file and reloads configuration (or restarts), the updated static configuration supersedes and resets the previously remembered selection for that orchestrator until the operator explicitly chooses a different selection in Web Workbench again.
  - If an orchestrator configuration is reassigned to a different backend, its previously cached model catalog and remembered default are invalidated immediately so incompatible models are never displayed.
- [X] **FRQ.03 (Model catalog cache and non-disruptive background refresh):**
  - Subfleet durably caches the latest discovered model catalog (model names, supported thinking tiers, and known image support with optional published count ceilings) per orchestrator configuration together with a freshness timestamp.
  - Every live managed chat updates its orchestrator's cached catalog whenever the assistant reports a non-empty model inventory.
  - Opening **New chat** serves cached model catalogs immediately without blocking on any assistant CLI process.
  - When opening **New chat** for an orchestrator whose assistant supports pre-session catalog refresh and whose cache is missing or stale, Subfleet triggers an asynchronous background refresh that updates durable storage for future opens without mutating the currently open **New chat** dialog.
- [X] **FRQ.04 (On-demand model catalog refresh in New chat and chat composer):**
  - For orchestrators whose assistant supports on-demand catalog refresh, a compact **Refresh** icon button appears beside the model and thinking controls in both **New chat** and the chat composer.
  - For assistants without refresh support (such as generic assistants without side-effect-free model listing, or live ACP sessions that lack a live model-list refresh), the **Refresh** button is omitted with no disabled placeholder or notice.
  - Clicking **Refresh** in **New chat** queries available models, updates durable cache storage, and updates the open dialog's model and thinking controls in place while preserving the operator's current choice if still supported (or falling back cleanly and signaling if unavailable).
  - Clicking **Refresh** in the chat composer refreshes the catalog, updates the composer's controls, and updates the orchestrator's cached catalog: on a ready live chat it queries the live assistant session; on a starting or idle-released chat without a ready session it runs a lightweight stateless refresh without spawning or disrupting a full chat session.
  - Refresh errors are shown inline in context without blocking chat creation, typing, or submitting messages using already-known settings.
- [X] **FRQ.05 (Cold-start presentation in New chat):**
  - When an orchestrator configuration has no cached model catalog yet, **New chat** does not display empty dropdowns.
  - If static configuration or remembered selection provides a default selection or the assistant supports refresh, **New chat** reserves a fixed-height inline bar displaying the static default (or `Default model`) alongside the **Refresh** button when supported, allowing the operator either to start immediately with defaults or to click **Refresh** to load the full selectors in place.
  - If an orchestrator configuration has no cached catalog, no static/remembered default, and no refresh capability, the model/thinking row is omitted cleanly.
- [X] **FRQ.06 (Workflow descriptions in New chat and Choose workflow):**
  - Launch and workflow options provide both identifier and configured human-readable description for every permitted workflow without triggering model probes or directory scans when opening **Choose workflow**.
  - In **New chat**, the workflow selector popup expands wider than its narrow trigger (capped within viewport bounds), supports search/filtering by identifier or description, and renders each workflow as a two-column row matching the `/` skills menu: monospace workflow identifier on the left and muted single-line truncated description on the right, with the full description accessible via tooltip.
  - In a chat, the **Choose workflow** modal (opened from the chat header's workflow button or overflow menu) renders permitted workflows as a vertical list of two-column rows using the same identifier-left / muted-description-right pattern, clearly marking the currently active workflow as non-selectable (`Active`) and presenting replacement confirmation with standard `[←] Replace workflow [×]` header navigation and a single `Cancel` / `Replace workflow` footer.
- [X] **FRQ.07 (Model and thinking controls and reconciliation during the chat startup period):**
  - Throughout the chat startup period of a newly created or reopened chat, the composer immediately displays the chat's active launch selection and allows choosing or changing the model and thinking level using the orchestrator's cached model catalog (when available).
  - When no cached catalog exists yet for a starting chat, the composer renders a fixed-height static selection indicator (static/launch default or `Default model`) alongside the **Refresh** button when supported; clicking **Refresh** loads selectable controls in place during startup.
  - Any model or thinking change made during startup before the first prompt is submitted is automatically applied once the assistant session becomes ready and before dispatching that prompt; changes made after a prompt is already submitted apply to the following turn (matching active-turn behavior).
  - When the assistant session finishes initializing and reports its authoritative live capabilities, if a previously chosen cached model or thinking level is unsupported by the live session, Subfleet updates the catalog from the live session, surfaces the unavailability inline in the composer, and holds automatic dispatch of any pending first prompt in the paused queue until the operator selects a supported setting and explicitly resumes rather than silently sending on a different model.
- [X] **FRQ.08 (Immediate prompt submission, startup failure recovery, and image reconciliation during the chat startup period):**
  - Throughout the chat startup period, the operator can submit the first prompt immediately and queue follow-ups in order without waiting for assistant initialization to finish (preserving ISS.51 durable outgoing placement and follow-up queueing).
  - If startup fails after a prompt was submitted during startup, the prompt is clearly marked `Not delivered` with original content/image restoration (`Restore draft`), and the chat header surfaces **`Retry launch`** rather than `Resume chat`.
  - Image attachments during startup follow ISS.41 without artificial host ceilings: when the cached catalog has known image capability for the selected model, startup enforces that cached support and any genuine published provider count ceilings (omitting image upload on a known text-only model); when image capability is unknown (cold start without cache or a stateless probe that cannot report image support), startup retains ISS.41's unbounded provisional admission. In all cases, live session capabilities re-verify attachments before dispatch, holding the pending prompt in the paused queue with an inline attachment notice rather than dropping images silently or failing the healthy session if live capabilities are text-only or stricter. Native slash commands and steering remain omitted until live session capabilities arrive.

### Non-Functional Requirements

- [X] **NRQ.01 (Spatial and temporal stability across asynchronous updates):**
  - Silent background catalog refreshes never mutate option lists or shift controls while **New chat** is open.
  - Cold-start, refresh-in-progress, and startup-to-ready transitions preserve control-bar height and button alignment so workspace options, composer layout, and primary actions never shift under the pointer.
  - Transient refresh loading indicators use a brief appearance delay and minimum visible duration so fast completions do not flicker while slower refreshes remain clearly indicated and repeat clicks are blocked while in flight.
- [X] **NRQ.02 (Side-effect-free catalog refresh and authentication boundaries):**
  - Pre-session and cold-chat catalog refreshes must not create persistent chat sessions, conversation rollouts, or external conversation artifacts, and must use only standard assistant CLI execution without accessing assistant authentication credentials separately. Error diagnostics must redact configured secrets and inline API keys.
- [X] **NRQ.03 (Visual consistency, accessibility, and startup bundle budget):**
  - All new icon-only utility controls (including **Refresh**) follow Web Workbench's borderless quiet-chrome `26×26px` icon button style with clear accessible labels and tooltips, preserving one primary action per dialog or composer and adhering to Web Workbench's UI hierarchy, responsive compaction, and truncation priority guidelines.
  - New launch/workflow modal components and their stylesheets stay lazy-loaded within the startup bundle policy (`web/build/startupPolicy.ts`).

## Justification of Requirements

- `FRQ.01` and `FRQ.05` close `PRM.01 / PRB.01`.
- `FRQ.07` and `FRQ.08` close `PRM.01 / PRB.01.1`.
- `FRQ.02` closes `PRM.01 / PRB.02`.
- `FRQ.03` and `FRQ.04` close `PRM.01 / PRB.03`.
- `FRQ.06` closes `PRM.02 / PRB.04` and `PRB.05`.
- `NRQ.01`, `NRQ.02`, and `NRQ.03` protect spatial/temporal ergonomics, assistant safety boundaries, visual consistency, and startup bundle budgets across Web Workbench.
- Reconciliations against current `master` (post-ISS.41, ISS.51, RM55, RM61, RM63, RM66):
  - Aligned `FRQ.03` and `FRQ.08` with ISS.41's removal of artificial image limits and unbounded provisional startup admission when image capability is unknown, while enforcing known cached model image support/published ceilings and safe pre-write holding on stricter live capabilities.
  - Aligned `FRQ.08` with ISS.51's existing durable `ordinary_posted` timeline placement and `OutgoingException` recovery rather than introducing a duplicate pending-input representation.
  - Aligned `FRQ.01`/`FRQ.05`/`NRQ.03` with the current project/checkout-first lazy `LaunchDialog` and `startupPolicy.ts`.

## Critical Scenarios

- **SCN.01 (Launch with remembered default, orchestrator switch, thinking-free model, and override — `FRQ.01`, `FRQ.02`):**
  - *Precondition:* `codex` has cached models `gpt-5.4` (`low`, `medium`, `high`, `xhigh`) and `gpt-5.4-mini` (`low`, `medium`, `high`) with remembered default `gpt-5.4` / `high`; `antigravity` has cached models including `gemini-pro-orchestrator` (no thinking levels) with remembered default `claude-opus-5-5` / `high`.
  - *Trigger & expected outcome:* Opening **New chat** on `codex` pre-selects `gpt-5.4` and `high` immediately. Switching orchestrator to `antigravity` immediately displays `antigravity`'s catalog with `claude-opus-5-5` / `high`; selecting `gemini-pro-orchestrator` hides the thinking selector. Switching back to `codex`, picking `gpt-5.4-mini` / `medium`, and clicking **Start chat** launches the chat directly targeting `gpt-5.4-mini` / `medium` and updates `codex`'s remembered default to `gpt-5.4-mini` / `medium`.
- **SCN.02 (In-chat model change updates future New chat defaults — `FRQ.02`):**
  - *Precondition:* An operator opens an active `antigravity` chat running `claude-opus-5-5` / `medium`.
  - *Trigger & expected outcome:* The operator switches the chat's composer controls to `gemini-4-neon` / `xhigh`. Later opening **New chat** for `antigravity` (including from another browser session) pre-selects `gemini-4-neon` / `xhigh`.
- **SCN.03 (Static configuration edit supersedes remembered default — `FRQ.02`):**
  - *Precondition:* `codex` has a remembered UI default of `gpt-5.4-mini` / `medium` while static configuration had `gpt-5.4` / `high`.
  - *Trigger & expected outcome:* The operator edits `codex`'s static default in Subfleet's configuration file (for example, changing it to `gpt-5.4` / `xhigh`, or clearing static defaults) and reloads configuration. Opening **New chat** on `codex` no longer uses `gpt-5.4-mini` / `medium`; it pre-selects the new static default (`gpt-5.4` / `xhigh`) or falls back to native default if cleared, until the operator explicitly picks a different setting in Web Workbench again.
- **SCN.04 (Adjust model, submit first prompt, and queue follow-up during chat startup — `FRQ.07`, `FRQ.08`, `NRQ.01`):**
  - *Precondition:* `antigravity` has a cached model catalog (`claude-opus-5-5` / `high` and `gemini-4-neon` / `xhigh`). The operator creates a new `antigravity` chat whose assistant CLI takes several seconds to initialize.
  - *Trigger & expected outcome:* Immediately upon entering the starting chat (while startup progress is shown), the composer displays selectable `Model` and `Thinking` controls and an enabled **Send** button once text is entered. The operator changes the selection to `gemini-4-neon` / `xhigh`, enters `"Summarize startup options"`, and clicks **Send**. The prompt appears immediately in the stream above startup progress without a transient "Sending" badge on the prompt bubble, and the composer switches to **Queue**. While still starting, the operator queues a follow-up `"List trade-offs"` and switches the composer selection to `claude-opus-5-5` / `high`. Once initialization completes, Subfleet applies `gemini-4-neon` / `xhigh` and dispatches `"Summarize startup options"` automatically; the queued follow-up then uses `claude-opus-5-5` / `high`.
- **SCN.05 (Stale cached model rejected upon live session readiness — `FRQ.07`, `FRQ.08`):**
  - *Precondition:* `antigravity`'s cached catalog lists `retired-model` / `high`, which the live assistant no longer supports. The operator starts a new chat with `retired-model` / `high` and submits `"Check status"` while the chat is still starting.
  - *Trigger & expected outcome:* When the assistant finishes initializing and reports its live catalog without `retired-model`, Subfleet does not silently dispatch `"Check status"` on a fallback model. Instead, Subfleet updates the orchestrator's cached catalog from the live session, holds `"Check status"` in the paused queue (`Queue paused`), and shows an inline unavailability alert in the composer. Selecting a supported model/thinking pair and resuming dispatches `"Check status"` on the newly chosen setting.
- **SCN.06 (Startup failure after prompt submitted during startup — `FRQ.08`):**
  - *Precondition:* An operator creates a new chat and submits `"Run diagnostics"` during its startup period before assistant initialization finishes.
  - *Trigger & expected outcome:* Assistant startup then fails (for example, CLI exits unexpectedly or times out). The chat transitions to failed startup with **`Retry launch`** in the chat header (not `Resume chat`), clearly marks `"Run diagnostics"` as `Not delivered` (never silently assumed sent), and preserves recovery of the original message text and attachments via `Restore draft`.
- **SCN.07 (Spatial stability and frozen snapshot during stale background refresh — `FRQ.03`, `NRQ.01`):**
  - *Precondition:* `antigravity` has a cached model catalog older than the freshness threshold, while the live CLI now exposes an additional model `gemini-4-carbon`.
  - *Trigger & expected outcome:* The operator opens **New chat** and opens the `Model` dropdown. The cached list renders immediately and remains unchanged while the modal stays open, even after the asynchronous background refresh finishes. Closing and reopening **New chat** then displays `gemini-4-carbon` in the list.
- **SCN.08 (Cold start and explicit Refresh in New chat without vertical shift — `FRQ.04`, `FRQ.05`, `NRQ.01`):**
  - *Precondition:* `pi` has never been launched (empty catalog cache), supports pre-session refresh, and has static configuration `anthropic/claude-sonnet-4` / `medium`.
  - *Trigger & expected outcome:* Selecting `pi` in **New chat** does not show empty dropdowns; it renders a fixed-height inline bar displaying `anthropic/claude-sonnet-4 · medium` beside the **Refresh** icon button, keeping workspace options below at the exact same vertical position. Clicking **Refresh** loads `pi`'s selectable `Model` and `Thinking` dropdowns in place at the same bar height without shifting the workspace section or footer.
- **SCN.09 (On-demand Refresh across ready, starting, and idle-released chats, plus unsupported assistant — `FRQ.03`, `FRQ.04`, `FRQ.05`, `NRQ.02`):**
  - *Precondition:* Operator has a ready `codex` chat, an idle-released `codex` chat (no live CLI process running), a starting `pi` chat, and a `generic` ACP orchestrator without stateless model listing.
  - *Trigger & expected outcome:* Clicking **Refresh** in the ready `codex` chat updates its live picker and cached catalog through the live session. Clicking **Refresh** in the idle-released `codex` chat or starting `pi` chat refreshes available models via lightweight stateless discovery without starting a full chat session or creating persistent conversation rollouts/files. For the `generic` ACP orchestrator, no **Refresh** button is shown in **New chat** or the composer (and its cold-start row is omitted when no static default exists); once a live `generic` ACP chat opens and reports capabilities, subsequent **New chat** opens display its cached catalog.
- **SCN.10 (Workflow descriptions in New chat and chat header Choose workflow modal — `FRQ.06`, `NRQ.03`):**
  - *Precondition:* Multiple workflows (`code-assessment`, `coding`, `git-merge`, `refactoring`, `tech-solution`) are permitted, each with a configured description; an active chat currently runs `coding`.
  - *Trigger & expected outcome:* Opening the workflow selector in **New chat** opens a widened searchable popup showing monospace workflow IDs on the left and muted single-line truncated descriptions on the right (full text on hover), allowing search by ID or description and clearing selection. Clicking the workflow icon button in the active chat header opens the **Choose workflow** modal (fetching workflow options without directory scans or model probes) displaying the same two-column rows with `coding` marked `Active` and disabled; selecting `git-merge` transitions to replacement confirmation with `←` Back top-left in the modal header, `×` Close top-right, plain confirmation copy, and a single footer row (`Cancel`, `Replace workflow`).
- **SCN.11 (Backend reassignment invalidates stale catalog and remembered default — `FRQ.02`):**
  - *Precondition:* An orchestrator configuration named `assistant` was backed by `codex` and has cached Codex models plus remembered default `gpt-5.4` / `high`.
  - *Trigger & expected outcome:* The operator edits Subfleet's configuration file to point `assistant` at an `antigravity` backend and reloads configuration. Opening **New chat** for `assistant` immediately drops the old Codex catalog and `gpt-5.4` / `high` default rather than displaying Codex models under an Antigravity backend.
- **SCN.12 (Refresh failure and removed-model fallback without blocking work — `FRQ.04`, `NRQ.02`):**
  - *Precondition:* An operator opens **New chat** (or a chat composer) with an already-cached catalog where `codex` currently has `gpt-5.4` selected, and triggers **Refresh**.
  - *Trigger & expected outcome:* (a) When the refresh fails (for example, CLI unreachable or gateway auth error), an inline error (with any credential values redacted) appears in context, the previously known models and workspace selection stay intact, and the operator can still start a chat or send a message using known settings. (b) When refresh succeeds and `gpt-5.4` is no longer present in the refreshed catalog, the UI surfaces clearly that the previous selection is unavailable and falls back to a valid available option (or prompts selection) rather than submitting an invalid model silently.
- **SCN.13 (Startup image gating and live image-limit reconciliation — `FRQ.07`, `FRQ.08`):**
  - *Precondition:* Case A: `pi` has a cached text-only model selected (known `Images[model].Supported == false`) vs a cold-start `pi` chat with no cached catalog yet (`ImageKnown == false`). Case B: `codex` or `pi` has a cached model flagged as image-capable (or cold-start provisional) and a new chat is created.
  - *Trigger & expected outcome:* In Case A, a starting chat on a cached text-only model omits image upload immediately while allowing text submission; a cold-start chat with unknown image capability displays the static default indicator beside **Refresh** and keeps ISS.41 provisional image admission (and clicking **Refresh** loads model selectors and known image limits in place during startup). In Case B, during startup the operator attaches an image and clicks **Send**; if the live session later reports no image support or stricter published count limits for that model, Subfleet holds dispatch in the paused queue with an inline attachment-limit notice rather than dropping the image silently or failing the healthy session.
- **NRQ.01, NRQ.02, NRQ.03 (Cross-cutting verification):** Spatial/temporal stability (`NRQ.01`) is verified across `SCN.04`, `SCN.07`, and `SCN.08`; side-effect-free probing and authentication boundaries (`NRQ.02`) are verified in `SCN.09` and `SCN.12`; quiet-chrome button geometry, accessible labels/tooltips, two-column truncation priority, and lazy startup bundle isolation (`NRQ.03`) are verified against Web Workbench UI guidelines and `web/build/startupPolicy.ts`.

## Open Questions

No open questions remain for requirements.

## References

- [Problem Statement](problem.md)
- [Glossary](terms.md)
- [Conceptual UI Mockup](mockup.html) (historical reference for launch bar geometry, workflow rows, and replacement confirmation; superseded on shell/project-first launch/outgoing recovery by current Web Workbench guidelines)
- [UI Buttons, Header Navigation, and Stream Scroll Controls Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [UI Date, Time, Duration, Icons, Status, and Entity Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
- [ISS.41: Remove artificial image attachment limits](../../issues/web-image-limits-and-attachment-ux/prd.md)
- [ISS.51: Outgoing messages](../../issues/web-outgoing-messages/prd.md)
