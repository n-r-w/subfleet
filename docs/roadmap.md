# Subfleet roadmap

## RM13[planned]: Web Workbench embedded bottom terminal panel

Add a collapsible, resizable bottom terminal panel to Web Workbench with multi-tab shell sessions anchored to the active chat or subagent worktree directory, lazy-loaded browser emulation (`@xterm/xterm` + fit/web-links addons), and daemon-managed PTY sessions (`creack/pty`) over Origin-checked WebSockets with ring-buffer replay across tab switches and page reloads. Place the `Terminal` layout toggle inside the right-aligned Top Bar layout control group (`Chats`, `Terminal`, `Activity` in left / bottom / right order).

## RM14[planned]: Web Workbench project file browser

Start with a read-only `Files` tab alongside `Activity` and `Changes` in the right panel. Show the active project or selected worktree as a lazily expanded tree with filename and path search. Open files in one reusable preview tab beside `Chat` in the center, keeping the tree and message composer available. Reuse the `RM10` viewer, including open in a separate browser tab and download.

Copy a file or directory path or insert it at the draft caret without sending. For plain text and source files only, select a line or range to include `#L12` or `#L31-L45` (use Raw for Markdown and HTML). Offer relative and absolute paths, defaulting to paths relative to the chat's working directory inside it and absolute paths outside it.

**Planned extensions:**

- **RM14.1: File system navigation.** Switch `Files` between the project tree and a folder-by-folder browser on the Subfleet host. Support editable paths with completion, breadcrumbs, navigation history and recent folders. Preserve each view's position independently without changing the chat's working directory.
- **RM14.2: Quick path insertion.** Extend `@` in the composer to navigate directories and complete paths directly, including `@internal/`, `@../`, `@~/` and `@/`, while retaining workspace filename search.

See the [interaction guide and design sketches](specs/features/web-workbench-file-browser/mockup.html) for the complete flow from browsing to inserting a reference, including preview reuse, path choices and open design questions.

## RM17[planned]: Web frontend structural and test refactoring

**Problem:** `styles.css` and `workbench.css` still rely on global selectors and Ant Design overrides, increasing the risk of collisions and dead CSS. `MonitorShell.tsx` and `state/useWorkbench.ts` still concentrate coordination logic.

**Planned:** Incrementally migrate feature styles to scoped CSS Modules and decompose `MonitorShell.tsx` and `state/useWorkbench.ts` (persistence and tab isolation vs. submission and reconciliation), preserving external behavior and API contracts.

**Overlap:** Do not run in parallel with [`RM20`](#rm20planned-web-workbench-launch-model-controls-starting-state-continuity-per-orchestrator-defaults-catalog-refresh-and-workflow-descriptions) (shared `web/src/components/` files and tests); sequence them explicitly.

## RM20[planned]: Web Workbench launch model controls, Starting-state continuity, per-orchestrator defaults, catalog refresh, and workflow descriptions

Allow selecting initial `model` and `thinking` directly inside **New chat** beneath **Orchestrator** and adjusting them or submitting/queueing prompts immediately while a new chat is `Starting`, backed by a server-persisted per-orchestrator model catalog cache and remembered default `(model, thinking)` selection (updated on both new chat launch and in-chat changes, reset when static `config.yaml` defaults change or the backend binding changes, and falling back to static and native CLI defaults). Combine passive session-observed catalog updates with silent lazy background refreshes for future opens (freezing the open modal snapshot and reserving fixed row height on cold start to preserve spatial stability), non-failure paused-queue recovery if a cached selection or image limit is rejected before dispatch, and explicit **Refresh** buttons in **New chat** and eligible chat states for drivers supporting lightweight probing or live refresh (Codex, Pi, Antigravity). Expose workflow `{ id, description }` options so both the **New chat** dropdown (decoupled popup width) and the chat header **Choose workflow** modal (with a unified replacement confirmation view) display monospace workflow IDs on the left and muted truncated descriptions on the right. See [terms.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/terms.md), [problem.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/problem.md), [prd.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/prd.md), [solution.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/solution.md), and [mockup.html](specs/features/web-workbench-launch-controls-and-workflow-descriptions/mockup.html).

**Overlap:** Do not run in parallel with [`RM26`](#rm26planned-post-rm12-managed-execution-stop-and-driver-lifecycle-refactoring) (shared managed execution and driver files: `chat_actor.go`, `chat_events.go`, `controls.go`, `pi/*`, `acp/*`) or [`RM17`](#rm17planned-web-frontend-structural-and-test-refactoring) (shared `web/src/components/` files and tests); sequence them explicitly.

## RM26[planned]: Post-RM12 managed execution, Stop, and driver lifecycle refactoring

Consolidate and clarify internal boundaries left after `RM12` while preserving external behavior and API contracts:
1. **Share common execution lifecycle (`FND.18`):** unify shared attempt progression, effect permission, worker completion, interruption, and release across [managed execution](../internal/usecase/execution/chat_actor.go), [delegated execution](../internal/usecase/execution/runtime.go), and [turn rules](../internal/domain/execution/turn.go), keeping managed readiness, binding, queue, and delegated identity distinct.
2. **Separate Stop policy from its transaction (`FND.20`):** move active/retained work, cleanup, and completion classification out of [Stop persistence](../internal/repository/execution/stop.go) (alongside [branch scope](../internal/domain/branch/scope.go) and [Fleet](../internal/usecase/fleet/service.go)) while preserving transactional scope revalidation and exclusion installation.
3. **Use the committed managed version for live faults (`FND.28`):** return the committed record from [chat writer](../internal/repository/execution/chat.go) instead of predicting the revision in [managed actor](../internal/usecase/execution/chat_actor.go), and overlay only fault-owned facts in [task reader](../internal/usecase/webmonitor/tasks.go) so a storage fault cannot mask independently updated controls or Stop state.
4. **Consolidate task ancestry lookups (`FND.30`):** unify repeated relational lookups of the top-level task owner across [task query](../internal/repository/inspection/tasks.go), [task members](../internal/repository/inspection/task_activity.go), and [activity attribution](../internal/repository/activity/write.go), verifying query cost on the activity write path first.
5. **Keep queue availability and claim decisions aligned (`FND.31`):** remove duplicated explicit resume availability/claim conditions and Stop rechecks across [queue controls](../internal/domain/chat/controls.go) and [automatic advance](../internal/usecase/execution/chat_events.go).
6. **Propagate managed Stop attribution (`FND.34`):** carry the winning cancellation source explicitly instead of inferring user attribution separately across [settlement](../internal/usecase/execution/stop.go), [chat response](../internal/controller/web/commands.go), and [timeline](../internal/repository/inspection/task_activity.go).
7. **Clarify the managed ACP retry barrier (`FND.37`):** make the contract between [ACP retry](../internal/infra/driver/acp/submission/retry.go) and [execution events](../internal/usecase/execution/chat_events.go) distinguish refreshing evidence from granting replay permission, preserving the prohibition on replay without positive evidence of non-execution.
8. **Consolidate repeated Pi identity and idle checks (`FND.41`):** deduplicate ID resolution and cold-qualification checks across [Pi launch](../internal/infra/driver/pi/launch/managed_bridge.go), [managed session](../internal/infra/driver/pi/submission/managed_session.go), and [native state](../internal/infra/driver/pi/submission/get_state.go), keeping the extra saved-history and directory checks.
9. **Clarify ownership of instruction composition (`FND.43`):** unify where frozen instructions and current guidance are combined across [execution guidance](../internal/usecase/execution/chat_actor.go), [Pi refresh](../internal/infra/driver/pi/launch/managed_bridge.go), and [ACP delivery](../internal/infra/driver/acp/submission/managed.go), keeping native delivery adapter-specific.

**Overlap:** Do not run in parallel with [`RM20`](#rm20planned-web-workbench-launch-model-controls-starting-state-continuity-per-orchestrator-defaults-catalog-refresh-and-workflow-descriptions) (shared managed execution and driver files); sequence them explicitly.

## RM29[planned]: History-wide consistent stream scrollbar and scrubber

Replace the jumping native viewport scrollbar on paginated Web Workbench streams (Main Chat, External Session, and Subagent Detail) with a consistent history-wide custom scrollbar/scrubber whose thumb position and scale reflect the full committed conversation rather than only the currently loaded page window:
1. Extend `GetTask` and `GetSessionDetail` pagination responses with lightweight index-backed position counts (records before, within, and after the returned window without scanning `payload_json` or projecting unloaded pages).
2. Hide the native stream scrollbar (`scrollbar-width: none`) and render a slim custom overlay scrollbar/scrubber whose thumb tracks overall history position smoothly across page prepends/appends without jumping or abruptly shrinking, optionally supporting click/drag seeking to arbitrary history positions.

## RM31[planned]: Web Workbench chat work stages and 2D workspace board

Add optional, operator-managed work stages to managed chats and external sessions without breaking project-first navigation or crowding the sidebar:
1. **Four fixed categories + custom stages in SQLite:** define four fixed categories (`Research`, `Active`, `Waiting`, `On hold`) with consistent geometric icons, colors, sort priority, and parked behavior (`Waiting` and `On hold`), backed by a global operator-editable list of custom stages (seeded with 4 defaults, managed via **Manage stages** from its single entry point in the **Workspace board** header). Newly created chats start unstaged (`none`), and archiving preserves stage assignments across restore.
2. **Project-first sidebar with scalable filtering and parked folding:** preserve the existing two-row **Chats** sidebar header without inline status filter pills or board triggers, add a bounded searchable multi-select **Stages** filter (with per-category select-all) and `Fold waiting & on hold inside projects` toggle inside **Filters**, and support stage-priority ordering within each project alongside one-click searchable stage pickers in `TaskHeader` and a plain `Set stage` item in card menus.
3. **Temporary full-width Workspace board overlay:** open a temporary full-width **Workspace board** overlay below `TopBar` from a dedicated `26×26px` ghost icon button on the right side of `TopBar` (`[Board] | [Reload] [Settings] [Theme] | [Chats] [Activity]`), dismissed via `×`, `Escape`, or selecting a card without losing the underlying chat or adding `←` Back to `TaskHeader`. Displays all-projects swimlanes × 4 stage categories (plus single-project Kanban via searchable `All projects ▾` selector) with board search, an optional inline leftmost `Unstaged` column inside each project row, clickable stage badges on cards, and zero-layout-shift horizontal drag-and-drop (instant assignment for single-stage categories, compact drop-point picker for multi-stage categories).

See [problem.md](specs/features/web-workbench-work-stages/problem.md), [terms.md](specs/features/web-workbench-work-stages/terms.md), [prd.md](specs/features/web-workbench-work-stages/prd.md), and [mockup.html](specs/features/web-workbench-work-stages/mockup.html) (conceptual reference for the new stage flows only; preserve the live Web Workbench UI where surrounding chrome differs).

## RM32[planned]: Background auto-archiving of inactive chats and sessions

Automatically archive long-inactive items out of the active workspace list on a background schedule so completed and forgotten work does not clutter daily navigation:
1. Run a built-in background sweep in the daemon (on startup and periodically thereafter, for example hourly) that quietly archives idle non-archived managed chats, external sessions, and standalone workflow runs through the existing reversible archive lifecycle, synchronizing open Web Workbench views live without pop-up toasts.
2. Never stop active execution: skip any item with an active/running managed turn or active subagents (while allowing idle abandoned items, including stale workflow runs with no active subagents, to be archived once inactive past the threshold). Preserve existing automatic unarchiving when an archived external session later receives new MCP or hook activity.
3. Protect manually restored items from immediate re-archiving by measuring inactivity from `max(latest_activity, last_manual_restore)` without altering the displayed last-activity timestamp in the UI, giving manually restored items a full fresh inactivity window.
4. Expose a single `server` configuration setting for the inactivity threshold in days (default `30`, with `0` disabling background auto-archiving) supporting live configuration reload (`subfleet reload`), without adding a separate sweep-interval setting.

See [problem.md](specs/features/background-auto-archive/problem.md).

## RM33[planned]: Browser-based daemon and workflow configuration in Web Workbench

Add full system configuration management to Web Workbench so local and remote operators can inspect, edit, validate, and live-reload Subfleet's configuration without host shell or editor access:
1. Keep the active `config.yaml` file on disk as the single source of truth: validate browser edits through the daemon's existing configuration and materialization checks before writing, replace files atomically, and immediately apply changes via live reload (preserving compatibility with `subfleet setup`, manual edits, version control, and daemon restarts) while keeping the configuration UI accessible for recovery even if backends or roles are misconfigured.
2. Expand the Web Workbench settings area to separate browser-local preferences (such as `Queue / Steer` sending mode and theme) from server configuration, displaying startup-bound listener and storage settings (`server.host`, `server.port`, `server.web.*`, `server.state_dir`) as read-only so remote edits cannot disconnect Web Workbench or break startup.
3. Make all remaining configuration sections editable from the browser: live-reloadable `server` runtime settings, log rotation limits (`server.log_max_size_mib`, `server.log_max_archives`, either live-applied or labeled as restart-required), `backends`, `agents`, `workflows_dir`, and `orchestrator` (including `managed` choices and external-CLI `clients.*` / `agent_name` with clear indication that external CLIs require re-running `subfleet setup <client>`).
4. Include viewing and editing of linked external files referenced by the configuration (`instructions_file` documents and workflow definitions plus `{{...}}` prompt includes under `workflows_dir`), enforcing existing Antigravity protected-path restrictions.
5. Defer the editing UX choice to interactive UI prototyping before writing requirements and a technical solution, comparing three candidate options: (A) hybrid structured forms by section plus a raw YAML editor tab, (B) structured forms only, and (C) raw YAML/file editor only with live validation and save-and-apply.

See [problem.md](specs/features/web-workbench-configuration/problem.md).

## RM34[planned]: Remaining subscription quota display for Codex and Antigravity

Collect and display remaining subscription quota for configured Codex and Antigravity backends in Web Workbench, surfacing quota data through backend-specific driver/profile capabilities and the Operator API. Keep quota retrieval within each backend's standard CLI/protocol surface (in particular, never accessing Antigravity authentication tokens outside standard `agy` invocations).

## RM38[planned]: Support ACP v2 and agent-initiated work in managed chats

Negotiate ACP v2 with compatible backends and use its [foreground and background work states](https://agentclientprotocol.com/protocol/v2/prompt-lifecycle#foreground-and-background-work) to track work started by the agent without a new user prompt. Show that work in chat history, allow the user to stop it, and do not release an active session as idle. Background progress alone must not start a turn.

For backends that only support ACP v1, retain the [current behavior](operation.md#acp-v1-and-background-work). Do not infer autonomous turns from output, usage reports, local files, or silence.

## RM39[implemented]: Show background command results in Web Workbench

Distinguish a command starting in the background from the command finishing. When the backend reports a result, show its output and success or failure alongside the original command, even when several commands finish out of order. Keep the result visible in chat history without relying on the agent to repeat it or treating the result as a new turn.

## RM41[implemented]: Automatic background results in managed Pi chats

Resume the orchestrator on the first available subagent or background command result without another user message. Show actual waiting and pending work in the chat, keeping Steer and Stop available. See the [requirements](specs/features/managed-pi-delivery/prd.md) and [technical solution](specs/features/managed-pi-delivery/solution.md). RM39 separately covers displaying command output in history.

## RM42[planned]: Manual context compaction in Web Workbench

Let users free up context in the current managed chat on every backend that supports native compaction. Preserve chat history, the active workflow and links to subagents. If the orchestrator is busy, run compaction after the current reply and before queued messages. Never send `/compact` as an ordinary prompt.

- **Command:** list `/compact` in the slash menu. Submitting it runs the action without confirmation. Neither typing nor submitting the command opens the context popover.
- **Pointer:** hovering over or tapping the usage ring opens `Context window`, not compaction. Add a `Compact context` icon button (`CompressOutlined`) to the right of the title. Clicking it opens a [confirmation anchored to the icon](guidelines/ui-controls-and-navigation.md#keep-confirmations-close-to-the-trigger) above it (`Popconfirm`, `topRight`). Keep the usage popover open while the pointer moves to the buttons.
- **Confirmation:** use the same `Compact context?` prompt for idle and busy chats, with `The assistant may forget some details.` and `Cancel` / `Compact`. Omit queue and timing details. Only `Compact` requests compaction and closes both popovers.
- **Result:** update the ring when fresh usage is available without opening or reopening either popover.

Approved design: [dark](artefacts/manual-compaction/dark.png) · [light](artefacts/manual-compaction/light.png).

## RM43[planned]: Subagent context window usage in Web Workbench

Collect, persist, and display context window utilization for delegated subagents across backends that report structured context telemetry (ACP, Codex, and Pi), exposing optional `context_usage` on `WebSessionSummary` and `WebSessionDetail` and updating open Web Workbench views live without creating synthetic transcript entries.

- **Subagent Detail header:** render a compact mini-ring + rounded integer percentage inline in the `SessionHeader` metadata strip after entity timing (`· ○ 42%`) inside the non-truncating timing slot so the working directory path shrinks first on narrow viewports.
- **Subagents panel cards:** render the same compact mini-ring + percentage right-aligned on the bottom timing row (`.sf-card-time`) of each card in the right `Subagents` list without changing card height.
- **Popover & states:** hovering over or tapping the indicator opens a read-only `Context window` popover (`<used>/<limit> (<pct>%)` + progress bar, without manual compaction actions), using the same thresholds as managed chats (`<70%` accent, `70-89%` warning, `>=90%` danger; visual arc and label clamped to `100%` on overshoot while preserving exact figures in the popover). Persist the latest snapshot in SQLite so completed and reopened subagents retain their last known usage across reloads and daemon restarts, and omit the indicator completely without placeholders when telemetry is unavailable (for example, `tmux`, newly started subagents before their first report, or explicit post-compaction clears).

See [problem.md](specs/features/web-workbench-subagent-context-usage/problem.md) and approved design: [interactive mockup](specs/features/web-workbench-subagent-context-usage/mockup.html) · [dark](specs/features/web-workbench-subagent-context-usage/dark.png) · [light](specs/features/web-workbench-subagent-context-usage/light.png).
