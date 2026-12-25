# Subfleet roadmap

## RM01[implemented]: Portable MCP workflows
Agents can start workflows manually or by assignment. Operators can follow active and recently closed runs, browse recent workflow errors and inspect session write failures in [Web Workbench](operation.md) or the [Operator HTTP API](operation.md#inspect-work-over-http), even when the catalog is disabled.

## RM02[implemented]: External clients share standalone runs
[One MCP registration for external and delegated work](specs/features/workflows/prd.md). External clients share standalone runs. Each delegated CLI must forward its own session ID to the stdio bridge, including on resume. See [client setup](../README.md#connect-to-an-mcp-client).

## RM03[implemented]: Review and refactor `internal/usecase/session` by responsibility
Separated responsibilities that change independently of session execution into `internal/usecase/orchestrator` (agent authentication and orchestrator management) and `internal/usecase/status` (owner-scoped status and wait queries), leaving a narrowed `internal/usecase/session` as the single owner of session state transitions and consumer-owned driver contracts while preserving public behavior.

## RM04[implemented]: Address cross-layer package boundary mismatches (over-consolidation and over-fragmentation)
Resolved structural boundary issues from [problem.md](specs/features/package-boundaries-refactoring/problem.md) while preserving all public behavior: decomposed `internal/controller/watch` into `watch/{transport,history,theme,render}` plus narrowed `watch` (with `prefs.go` moved from `internal/config`); split `internal/controller/client*` into `internal/controller/setup*` and `internal/controller/hook*`; split `internal/config/{env,fields}` from daemon `internal/config`; decomposed `internal/driver/common` into `driver/{proc,compat,manageddef,common}` and consolidated `internal/driver/acp/antigravity/*` into `internal/driver/acp/antigravity`; extracted stateless Antigravity frontmatter encoding to `internal/infra/antigravity`, relocated `projectdir` to `internal/infra/projectdir` (removing `watch.ProjectDirResolver` so `internal/app` drops transitive TUI dependencies), extracted `internal/repository/visibility` from `internal/repository/sqlite`, moved `SavedLaunch`/`LaunchSelection` to `internal/domain/driver` and `Credentials` to `internal/domain/session`, and decoupled `internal/usecase/hook` from `internal/controller/mcp` via consumer-owned hook DTOs.

## RM05[implemented]: Codex CLI orchestrator integration and client-scoped orchestrator config
[ISS.03](specs/issues/codex-app-server-orchestrator-instructions/solution.md) moved instruction delivery to the shared Codex lifecycle hook for CLI and app-server sessions.

Added first-class Codex CLI orchestrator support (`subfleet setup codex` and `subfleet hook codex <event>`) and separated shared `orchestrator:` settings from strictly validated `orchestrator.clients.<client>` subsections (`antigravity`, `codex`). See [docs/specs/features/codex-orchestrator/](specs/features/codex-orchestrator/problem.md).

## RM06[implemented]: Audit and separate responsibilities across `internal/controller/` subpackages
Separated `controller -> usecase -> infra/repository` boundaries across all CLI and daemon controllers (`controller/{setup,hook,bridge,watch,http,mcp}`) while preserving all public behavior: moved `internal/driver/` to `internal/infra/driver/`; extracted shared `internal/infra/loopbackhttp` and `internal/infra/mcpwire`; moved `initialize` composition into `internal/usecase/orchestrator` and active-stage projection into `internal/domain/workflow`; separated `internal/usecase/{setup,clienthook,bridge,watch}`, `internal/repository/hookstate`, `internal/infra/{setup,hookclient,mcpbridge,operatorclient,antigravity/config,antigravity/checkpoint,codex,codex/config}`, `internal/controller/watch/viewdata`, and `internal/config/watch`; and eliminated `controller/*` imports from `internal/app`. See [solution.md](specs/features/controller-boundaries-refactoring/solution.md).

## RM07[implemented]: Claude Code orchestrator integration
Added first-class Claude Code orchestrator support (`subfleet setup claude`, `subfleet hook claude <event>`, and `orchestrator.clients.claude`) with an ownership-marked `agents/<agent_name>.md` orchestrator agent disabling Claude Code's built-in `Agent` tool, and unified orchestrator client names, `SubfleetServerKey`, and hook event constants into `internal/domain/client` across `antigravity`, `claude`, and `codex`. See [docs/specs/features/claude-orchestrator/](specs/features/claude-orchestrator/problem.md).

## RM08[implemented]: Pi CLI orchestrator integration
Added first-class Pi CLI orchestrator support (`subfleet setup pi` and `subfleet hook pi <event>`), `orchestrator.clients.pi` configuration (`tools`, `exclude_tools`, `replace_system_prompt`), an ownership-protected managed `extensions/subfleet.ts` extension (opt-in `pi --<agent_name>`, system prompt injection, tool filtering, compaction/resume restoration, and delegated subagent isolation), and `mcp.json` registration (`exposure: "direct"`, `timeout: 3600`). See [docs/specs/features/pi-orchestrator/](specs/features/pi-orchestrator/problem.md).

## RM09[implemented]: Web page for monitoring all subagent sessions
Added an embedded browser monitoring SPA (`web/` built into `internal/controller/web/dist/`) displaying all daemon-managed projects, complete paginated and filterable per-project session history, default-collapsed pre-projected transcripts shared with `sfw` via `internal/usecase/transcript`, live updates over a unified per-tab SSE stream (`/api/v1/web/stream`), in-page daemon configuration reload (`POST /api/v1/reload`), and optional fail-closed LAN access via `server.web` without exposing `/mcp` or `/api/v1/hooks/*` beyond loopback. See [docs/specs/features/web-monitor/](specs/features/web-monitor/problem.md).

## RM10[implemented]: Web Monitor transcript file viewer
Added inline and separate-tab previews and streaming downloads for Markdown file links in answers, bare and backticked paths and `file://` URIs in answers and prompts, and tool path arguments. After an asynchronous check confirms a regular file, local links become clickable and embedded images appear directly in agent answers. Opened Markdown documents support one-hop navigation through links and paths, inline local images and Drawer or browser Back. Local and LAN viewers use expiring, session-scoped grants that refresh when a session is reopened after a daemon restart. See [docs/specs/features/web-monitor-file-viewer/](specs/features/web-monitor-file-viewer/problem.md).

## RM11[implemented]: Go backend architectural audit refactoring (Tiers 1 and 2)
Addressed the 14 Tier 1 and Tier 2 findings across HTTP admission, Web SSE payloads, shared packages, setup and hooks, monitoring, and workflow persistence and delivery. External contracts and the SQLite schema remain unchanged. See [audit.md](specs/features/architecture-audit-refactoring/audit.md) and [architecture.md](specs/features/architecture-audit-refactoring/architecture.md).

## RM11.1[implemented]: Separate execution, delegation and activity history before Workbench
Separated delegated policy, execution and live observation. Workflow changes now commit selected history references atomically without invalidating execution writes, fixing [ISS.05](specs/issues/cold-session-workflow-append/problem.md). [RM11.1](specs/features/web-workbench/preliminary-refactoring.md) is accepted.

## RM12[implemented]: Web Workbench

[Workbench](operation.md#web-workbench) combines managed chats, read-only external activity, ordered follow-ups, scoped Stop and worktree review. Managed integrations cover Codex, Pi, Antigravity and other compatible ACP assistants. Optional controls depend on the selected driver route and session capabilities. Unverified CLI versions produce a daemon log warning only.

All 19 [scenarios](specs/features/web-workbench/scenarios.md) have relevant tests. Chromium verification used the embedded UI served by a real daemon with a fixture peer. No real provider calls were made; live CLI and model combinations remain unqualified. See the [solution](specs/features/web-workbench/solution.md) and [delivery plan](specs/features/web-workbench/delivery-plan.md).

## RM13[planned]: Web Workbench embedded bottom terminal panel

Add a collapsible, resizable bottom terminal panel to Web Workbench with multi-tab shell sessions anchored to the active chat or subagent worktree directory, lazy-loaded browser emulation (`@xterm/xterm` + fit/web-links addons), and daemon-managed PTY sessions (`creack/pty`) over Origin-checked WebSockets with ring-buffer replay across tab switches and page reloads. Place the `Terminal` layout toggle inside the right-aligned Top Bar layout control group (`Chats`, `Terminal`, `Activity` in left / bottom / right order) established by [`RM21`](#rm21implemented-web-workbench-unified-visual-interface-rebuild).

## RM14[planned]: Web Workbench project file browser

Start with a read-only `Files` tab alongside `Activity` and `Changes` in the right panel. Show the active project or selected worktree as a lazily expanded tree with filename and path search. Open files in one reusable preview tab beside `Chat` in the center, keeping the tree and message composer available. Reuse the `RM10` viewer, including open in a separate browser tab and download.

Copy a file or directory path or insert it at the draft caret without sending. For plain text and source files only, select a line or range to include `#L12` or `#L31-L45` (use Raw for Markdown and HTML). Offer relative and absolute paths, defaulting to paths relative to the chat's working directory inside it and absolute paths outside it.

**Planned extensions:**

- **RM14.1: File system navigation.** Switch `Files` between the project tree and a folder-by-folder browser on the Subfleet host. Support editable paths with completion, breadcrumbs, navigation history and recent folders. Preserve each view's position independently without changing the chat's working directory.
- **RM14.2: Quick path insertion.** Extend `@` in the composer to navigate directories and complete paths directly, including `@internal/`, `@../`, `@~/` and `@/`, while retaining workspace filename search.

See the [interaction guide and design sketches](specs/features/web-workbench-file-browser/mockup.html) for the complete flow from browsing to inserting a reference, including preview reuse, path choices and open design questions.

## RM15[implemented]: Web Workbench project, chat, and session archiving and deletion

Archive and restore managed chats, external sessions, or entire projects. The read-only Archive supports search, exact Undo for idle archive actions, permanent deletion of individual items or projects, and Empty archive. Confirmed cleanup stops active Subfleet work without closing external CLIs or touching repository files. Renewed external activity automatically restores archived sessions. See the [requirements](specs/features/web-workbench-chat-archive-delete/prd.md) and [technical solution](specs/features/web-workbench-chat-archive-delete/solution.md).

## RM16[implemented]: End-to-end integration test coverage for Web Workbench and MCP/ACP gaps

Add end-to-end `itestkit` coverage in `tests/` for Web Workbench and managed chats (`/api/v1/web/...` endpoints, chat lifecycle, resume and provisional-session recovery, uniform managed `Stop`, steering, controls, and attachments across managed drivers), and close remaining end-to-end fixture gaps in `tests/cases/mcp/` (`ToolAnnotations` in `initialization.jsonc`) and `tests/cases/drivers/acp/` (Antigravity empty model-catalog retries on default-model launch and `session/resume`, and non-poisoning `MODEL_PLACEHOLDER_*` recovery).

**Ordering:** Run after [`RM27`](#rm27implemented-remove-subfleet-watch-sfw-terminal-monitor) to expand E2E coverage from the retained HTTP and MCP surfaces.

## RM17[planned]: Web frontend structural and test refactoring

**Completed (Steps 1–3):**
1. Reorganized `web/src/components/` into feature directories plus shared UI primitives in `components/ui/`. Feature-local hooks stay with their feature; cross-feature state stays in `web/src/state/`.
2. Split oversized shell, composer, workbench, and transcript suites by behavior. Full-shell and full-app integration suites now live in `web/src/integration/`; narrow tests stay colocated and can use pure data fixtures without loading the shell.
3. Moved shared file-link target types to `state/sourceFiles.ts`, removing the reverse dependency from `state/useReview.ts` to `components/`.

**Remaining problem:** `styles.css` and `workbench.css` still rely on global selectors and Ant Design overrides, increasing the risk of collisions and dead CSS. `MonitorShell.tsx` and `state/useWorkbench.ts` still concentrate coordination logic.

**Planned (Step 4):** Incrementally migrate feature styles to scoped CSS Modules and decompose `MonitorShell.tsx` and `state/useWorkbench.ts` (persistence and tab isolation vs. submission and reconciliation), preserving external behavior and API contracts.

**Overlap:** Do not run in parallel with [`RM20`](#rm20planned-web-workbench-launch-model-controls-starting-state-continuity-per-orchestrator-defaults-catalog-refresh-and-workflow-descriptions) (shared `web/src/components/` files and tests); sequence them explicitly.

## RM18[implemented]: Skill discovery and invocation in the Web Workbench slash menu

Show skills advertised by the active assistant alongside slash commands in a unified `/` palette (`Skills` and `Commands` sections with descriptions). Preserve the assistant's native invocation semantics: selecting a skill inserts its driver-published invocation token (for example, Pi's `/skill:<name>`) into the draft as a prompt-bound turn supporting task text and images, isolated in strict FIFO queue order (never merged into ordinary groups) and preflight-checked for skill file availability and catalog freshness. See [ISS.32](specs/issues/web-slash-skill-discovery/solution.md).

## RM19[implemented]: Any-only `subagent_wait` and single-delivery result semantics

Remove the `mode` (`all` / `any`) parameter from `subagent_wait` so callers always receive settled results as soon as any requested active session finishes, and enforce durable single-delivery semantics per settled turn: once a turn result is returned, later `subagent_wait` calls referencing that session do not replay the result and instead return a normal, concise inactive notice (while still waiting for any active sessions in a mixed batch). See the [requirements](specs/features/subagent-wait-any-and-single-delivery/prd.md), [technical solution](specs/features/subagent-wait-any-and-single-delivery/solution.md), and [UI mockup](specs/features/subagent-wait-any-and-single-delivery/mockup.html).

## RM20[planned]: Web Workbench launch model controls, Starting-state continuity, per-orchestrator defaults, catalog refresh, and workflow descriptions

Allow selecting initial `model` and `thinking` directly inside **New chat** beneath **Orchestrator** and adjusting them or submitting/queueing prompts immediately while a new chat is `Starting`, backed by a server-persisted per-orchestrator model catalog cache and remembered default `(model, thinking)` selection (updated on both new chat launch and in-chat changes, reset when static `config.yaml` defaults change or the backend binding changes, and falling back to static and native CLI defaults). Combine passive session-observed catalog updates with silent lazy background refreshes for future opens (freezing the open modal snapshot and reserving fixed row height on cold start to preserve spatial stability), non-failure paused-queue recovery if a cached selection or image limit is rejected before dispatch, and explicit **Refresh** buttons in **New chat** and eligible chat states for drivers supporting lightweight probing or live refresh (Codex, Pi, Antigravity). Expose workflow `{ id, description }` options so both the **New chat** dropdown (decoupled popup width) and the chat header **Choose workflow** modal (with a unified replacement confirmation view) display monospace workflow IDs on the left and muted truncated descriptions on the right. See [terms.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/terms.md), [problem.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/problem.md), [prd.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/prd.md), [solution.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/solution.md), and [mockup.html](specs/features/web-workbench-launch-controls-and-workflow-descriptions/mockup.html).

**Overlap:** Do not run in parallel with [`RM26`](#rm26planned-post-rm12-managed-execution-stop-and-driver-lifecycle-refactoring) (shared managed execution and driver files: `chat_actor.go`, `chat_events.go`, `controls.go`, `pi/*`, `acp/*`) or [`RM17`](#rm17planned-web-frontend-structural-and-test-refactoring) (shared `web/src/components/` files and tests); sequence them explicitly.

## RM21[implemented]: Web Workbench unified visual interface rebuild

Consolidate and deliver the unified Web Workbench visual, navigation, stream-pagination, event-taxonomy, tool-expansion, and queue/attachment rebuild across Main Chat, External Sessions, Subagent Detail, Diff View, File Viewer, Archive, and sidebars (absorbing former `RM22`, `RM23`, `RM28`, `ISS.46`, the visual UI scope of `ISS.41`, and `RM13`'s Top Bar sidebar-toggle relocation), enforcing [`docs/guidelines/ui-controls-and-navigation.md`](guidelines/ui-controls-and-navigation.md) and [`docs/guidelines/ui-time-and-metadata.md`](guidelines/ui-time-and-metadata.md):
1. **Unified quiet-chrome controls, headers, and Top Bar layout:** standardize routine header, toolbar, and row controls on borderless `26×26px` ghost icon buttons (with shared red ghost `Stop` spinner and quiet-to-danger `Delete`), place leading top-left `←` Back across all drilled-in views, use `‹`/`›` Diff chevrons, keep simultaneous `←` + `×` in File Viewer (including query and lazy-chunk fallbacks), consolidate `Chats` and `Activity` toggles into one right-aligned Top Bar group with closed-only count badges, and make Subagent Detail's parent chip compact (`↰ <agent>`) without duplicate initiator metadata.
2. **Symmetrical floating stream navigation and bounded paginated streams:** remove header `↓ Latest` and Subagent Detail's `TRANSCRIPT` sub-toolbar; render shared floating `↑` (mid-stream only, jumping to true beginning via `after=0`) and `↓` (non-bottom, jumping to live tail + auto-follow) controls; migrate Subagent Detail to `<Virtuoso>` with bidirectional cursor pagination (`before`/`after`/`limit`/`has_before`/`has_after`) shared with Main Chat, disjoint head-window SSE protection, zero-refetch metadata overlays via `transcript_cursor`, and stable `(cursor, slot)` paginated file-link grant renewal (`limit=5`).
3. **Strict session boundaries, domain icons, and unified event grammar:** remove child workflow transitions and grandchild leakage from root timelines, journal `subagent_stop` for verified external and managed/nested parity, emit explicit chronological `Finished ·` rows via `WebChildSettlement` across both timelines, keep `Wait · <roles>` visible in both Managed Chats and External Sessions, add dedicated `setup` and `system` icons, render workflow transition `ground` as plain Tier 3 text, and standardize `·` row separators everywhere.
4. **Collapsible intermediate steps and compact bounded tool expansion:** collapse runs of 2+ consecutive intermediate steps (reasoning, succeeded tools, succeeded read-only Subfleet calls, `Setup`) into flattened virtualized step groups with full-membership fold persistence; hide previews on expanded tool headers with lossless subject/result bodies, partition `ToolArgumentsList` into compact scalars vs. full-width blocks, and generalize `~220px` overflow-measured `BoundedPayloadBlock` containers with ghost `Copy` and `Show all`/`Show less` across all large tool, Subfleet, wait, and `Finished` payloads.
5. **Self-contained queue editing and uniform attachment tiles:** make `Queue <N>` collapsible with dynamic scroll bounds and a clean header, move queue editing into a self-contained inline CodeMirror card (`DraftEditor` with `@` file mentions and bounded scroll), standardize `72×54px` attachment tiles with non-overlapping `18×18px` corner `×`, and replace raw MIME validation copy with plain `PNG or JPEG`.

See [problem.md](specs/features/web-workbench-visual-rebuild/problem.md), [terms.md](specs/features/web-workbench-visual-rebuild/terms.md), [prd.md](specs/features/web-workbench-visual-rebuild/prd.md), [solution.md](specs/features/web-workbench-visual-rebuild/solution.md), [delivery-plan.md](specs/features/web-workbench-visual-rebuild/delivery-plan.md), and [mockup.html](specs/features/web-workbench-visual-rebuild/mockup.html).

## RM24[implemented]: Per-agent maximum wait timeout for `subagent_wait`

Add an optional positive integer `max_wait_seconds` setting on delegated roles (`agents.<name>`) and managed Workbench orchestrator profiles (`orchestrator.managed.<name>`) so callers backed by models with short prompt cache TTLs advertise and enforce their own tighter `default` (`min(1800, max)`) and `maximum` in MCP `tools/list` and `subagent_wait` without expiring cached context. Resolve `agents.<name>.max_wait_seconds` dynamically from the active configuration snapshot on every request so live reloads apply immediately to running delegated sessions; pin `orchestrator.managed.<name>.max_wait_seconds` in managed chat launch settings and combine it with any driver host wait limit via `min(driver_limit, configured_limit)` so configuration can only tighten technical protocol ceilings; leave external (unmanaged) orchestrators unchanged with no database migration. See [problem.md](specs/features/per-agent-max-wait-timeout/problem.md), [terms.md](specs/features/per-agent-max-wait-timeout/terms.md), [prd.md](specs/features/per-agent-max-wait-timeout/prd.md), and [solution.md](specs/features/per-agent-max-wait-timeout/solution.md).

## RM25[implemented]: Context window usage telemetry in managed drivers, Operator API, and Web Workbench composer

Propagate optional context window usage and capacity telemetry end to end from managed drivers ([ACP](../internal/infra/driver/acp/controls.go), [Pi](../internal/infra/driver/pi/), [Codex](../internal/infra/driver/codex/)) through [managed chat state](../internal/domain/chat/), SQLite persistence (`managed_conversations`), and the [Operator API](../api/operator/main.tsp) (`WebChat.context_usage`) to the [Web Workbench composer](../web/src/components/composer/Composer.tsx). Persist the latest valid `(used_tokens, limit_tokens)` snapshot per managed chat so reopened sessions show their context fill immediately before the next prompt. When usage and capacity are available, display a compact `26x26px` color-coded circular ring in the composer with the percentage inside and a hover/tap popover showing exact token counts (`<used>/<limit> (<pct>%)`) and a progress bar (without internal estimation notes); omit the indicator when usage is unknown. See [terms.md](specs/features/web-workbench-context-usage/terms.md), [problem.md](specs/features/web-workbench-context-usage/problem.md), [prd.md](specs/features/web-workbench-context-usage/prd.md), and [solution.md](specs/features/web-workbench-context-usage/solution.md).

## RM26[planned]: Post-RM12 managed execution, Stop, and driver lifecycle refactoring

Consolidate and clarify internal boundaries left after `RM12` while preserving external behavior and API contracts:
1. **Share common execution lifecycle (`FND.18`):** unify shared attempt progression, effect permission, worker completion, interruption, and release across [managed execution](../internal/usecase/execution/chat_actor.go), [delegated execution](../internal/usecase/execution/runtime.go), and [turn rules](../internal/domain/execution/turn.go), keeping managed readiness, binding, queue, and delegated identity distinct.
2. **Separate Stop policy from its transaction (`FND.20`):** move active/retained work, cleanup, and completion classification out of [Stop persistence](../internal/repository/execution/stop.go) (alongside [branch scope](../internal/domain/branch/scope.go) and [Fleet](../internal/usecase/fleet/service.go)) while preserving transactional scope revalidation and exclusion installation.
3. **Use the committed managed version for live faults (`FND.28`):** return the committed record from [chat writer](../internal/repository/execution/chat.go) instead of predicting the revision in [managed actor](../internal/usecase/execution/chat_actor.go), and overlay only fault-owned facts in [task reader](../internal/usecase/webmonitor/tasks.go) so a storage fault cannot mask independently updated controls or Stop state.
4. **Consolidate task ancestry lookups (`FND.30`):** unify repeated relational lookups of the top-level task owner across [task query](../internal/repository/inspection/tasks.go), [task members](../internal/repository/inspection/task_activity.go), and [activity attribution](../internal/repository/activity/write.go), verifying query cost on the activity write path first.
5. **Keep queue availability and claim decisions aligned (`FND.31`):** remove duplicated explicit resume availability/claim conditions and Stop rechecks across [queue controls](../internal/domain/chat/controls.go) and [automatic advance](../internal/usecase/execution/chat_events.go).
6. **Propagate managed Stop attribution (`FND.34`):** carry the winning cancellation source explicitly instead of inferring user attribution separately across [settlement](../internal/usecase/execution/stop.go), [chat response](../internal/controller/web/commands.go), and [timeline](../internal/repository/inspection/task_activity.go).
7. **Clarify the managed ACP retry barrier (`FND.37`):** make the contract between [ACP retry](../internal/infra/driver/acp/submission/retry.go) and [execution events](../internal/usecase/execution/chat_events.go) distinguish refreshing evidence from granting replay permission, preserving the prohibition on replay without positive evidence of non-execution.
8. **Implemented: shared verified delegation membership (`FND.38`).** [Delegation](../internal/domain/delegation/action.go) defines the verified operations used by both [MCP recording](../internal/usecase/mcp/call.go) and [activity projection](../internal/repository/inspection/actions.go).
9. **Consolidate repeated Pi identity and idle checks (`FND.41`):** deduplicate ID resolution and cold-qualification checks across [Pi launch](../internal/infra/driver/pi/launch/managed_bridge.go), [managed session](../internal/infra/driver/pi/submission/managed_session.go), and [native state](../internal/infra/driver/pi/submission/get_state.go), keeping the extra saved-history and directory checks.
10. **Clarify ownership of instruction composition (`FND.43`):** unify where frozen instructions and current guidance are combined across [execution guidance](../internal/usecase/execution/chat_actor.go), [Pi refresh](../internal/infra/driver/pi/launch/managed_bridge.go), and [ACP delivery](../internal/infra/driver/acp/submission/managed.go), keeping native delivery adapter-specific.

**Overlap:** Do not run in parallel with [`RM20`](#rm20planned-web-workbench-launch-model-controls-starting-state-continuity-per-orchestrator-defaults-catalog-refresh-and-workflow-descriptions) (shared managed execution and driver files); sequence them explicitly.

## RM27[implemented]: Remove `subfleet watch` (`sfw`) terminal monitor

Web Workbench replaces the retired terminal monitor for live sessions, transcripts, workflow progress, and errors. The CLI command, launcher, monitor-only packages, and dependencies were removed. Driver, recovery, and workflow end-to-end cases now use the public HTTP APIs instead of the terminal harness. The raw Operator HTTP endpoints remain available for local inspection and continue to be exercised by end-to-end tests.

This supersedes [ISS.44](specs/issues/watch-tui-icons-and-labels/problem.md) and Section 6 of [ISS.43](specs/issues/web-ui-time-and-metadata-consistency/solution.md#6-subfleet-watch-tui-unification-omitted).


## RM29[planned]: History-wide consistent stream scrollbar and scrubber

Replace the jumping native viewport scrollbar on paginated Web Workbench streams (Main Chat, External Session, and Subagent Detail) with a consistent history-wide custom scrollbar/scrubber whose thumb position and scale reflect the full committed conversation rather than only the currently loaded page window:
1. Extend `GetTask` and `GetSessionDetail` pagination responses with lightweight index-backed position counts (records before, within, and after the returned window without scanning `payload_json` or projecting unloaded pages).
2. Hide the native stream scrollbar (`scrollbar-width: none`) and render a slim custom overlay scrollbar/scrubber whose thumb tracks overall history position smoothly across page prepends/appends without jumping or abruptly shrinking, optionally supporting click/drag seeking to arbitrary history positions.

## RM30[implemented]: Sandboxed HTML preview in the File Viewer

The File Viewer (`RM10`) opens UTF-8 `.html` and `.htm` files up to 2 MiB as live previews in the drawer and dedicated file tab. **Preview | Raw** switches between the rendered page and syntax-highlighted source. Line references open in **Raw**, and the dedicated file tab can open the rendered page on its own. Copy uses the raw source, and downloads remain attachments.

Rendered pages run in an opaque-origin sandbox isolated from the Subfleet Web UI. Inline scripts and external resources such as CDN libraries are allowed; sibling files on the host are not served as preview assets.

See [problem.md](specs/features/web-file-viewer-html-preview/problem.md), [terms.md](specs/features/web-file-viewer-html-preview/terms.md), [prd.md](specs/features/web-file-viewer-html-preview/prd.md), [solution.md](specs/features/web-file-viewer-html-preview/solution.md), [mockup.html](specs/features/web-file-viewer-html-preview/mockup.html), and [plan.md](specs/features/web-file-viewer-html-preview/plan.md).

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

## RM35[implemented]: First-class projects and project-scoped Git worktrees in Web Workbench

Promote projects to lightweight persisted entities and add project-scoped Git worktree management so operators can run parallel isolated tasks and reviews in the same repository without manual Git setup or workspace clutter:
1. **First-class persisted projects:** store registered projects in SQLite (backfilled from pre-existing chats on upgrade), support explicit **Add project** and automatic registration on new-folder chat launch, keep explicitly added or worktree-bearing projects visible in the sidebar at zero active chats (while ad-hoc external CLI folders disappear once inactive), and separate project administration into **Project settings** (`Worktrees` and `Setup script` tabs) without touching repository files on **Remove project** (blocking project removal while managed worktrees remain on disk).
2. **Managed worktree provisioning and remote-first launch:** keep **New chat** focused on launching chats across `Project folder`, `New worktree`, and `Existing worktree` (omitted for non-Git folders), with automatic unique directory placement under a configurable daemon storage root (`server.worktrees_dir`), grouped remote-first searchable branch selection with bounded remote refresh, non-tracking new branch creation (`--no-track`, optional custom name or configurable `server.worktree_branch_prefix`), direct checkout of remote-only or unoccupied local branches with upfront occupied-branch conflict handling, and asynchronous execution of a per-project multiline shell **Setup script** (with `SUBFLEET_ROOT_PATH`, `SUBFLEET_WORKTREE_PATH`, `SUBFLEET_BRANCH`, and `SUBFLEET_PROJECT_NAME`, plus complete failure output and observed-state rollback).
3. **Strict isolation, live visibility, and guarded removal:** keep ephemeral agent/subagent worktrees out of project worktree lists and recent directories while deduplicating them in **Changes** with dynamic root checkout labels; import user-created external worktrees strictly on demand inside **Project settings -> Worktrees**; preserve single-level `Project -> Chat` sidebar grouping with a dedicated branch line on linked-worktree cards, branch search, checkout filtering, and live `HEAD` branch sync; enforce checkout-scoped active-work, containment, nested-checkout, cleanliness, and merged-branch CAS guards on managed worktree removal while leaving historical chats readable with `New chat on <branch>` recovery and live multi-tab synchronization.

See [problem.md](specs/features/web-workbench-worktrees/problem.md), [terms.md](specs/features/web-workbench-worktrees/terms.md), [prd.md](specs/features/web-workbench-worktrees/prd.md), [mockup.html](specs/features/web-workbench-worktrees/mockup.html) (conceptual reference for project and worktree flows; preserve live Web Workbench chrome and guidelines), [scenarios.md](specs/features/web-workbench-worktrees/scenarios.md), and [solution.md](specs/features/web-workbench-worktrees/solution.md).

## RM36[implemented]: Create and clone projects in Web Workbench

Use **Add project** to select an existing folder, create a new folder with optional Git initialization, or clone a remote repository into a new directory. See [Find and register projects](operation.md#find-and-register-projects) for the controls and authentication requirements.

## RM37[implemented]: Explicit Pi extensions for managed chats

Managed Pi chats can load selected extensions, such as custom compaction and skill restoration, without enabling automatic extension discovery or replacing Subfleet's built-in integration. The default startup remains isolated. See [Start a managed chat](operation.md#start-a-managed-chat).

## RM38[planned]: Support ACP v2 and agent-initiated work in managed chats

Negotiate ACP v2 with compatible backends and use its [foreground and background work states](https://agentclientprotocol.com/protocol/v2/prompt-lifecycle#foreground-and-background-work) to track work started by the agent without a new user prompt. Show that work in chat history, allow the user to stop it, and do not release an active session as idle. Background progress alone must not start a turn.

For backends that only support ACP v1, retain the [current behavior](operation.md#acp-v1-and-background-work). Do not infer autonomous turns from output, usage reports, local files, or silence.

## RM39[planned]: Show background command results in Web Workbench

Distinguish a command starting in the background from the command finishing. When the backend reports a result, show its output and success or failure alongside the original command, even when several commands finish out of order. Keep the result visible in chat history without relying on the agent to repeat it or treating the result as a new turn.

## RM40[implemented]: Copy project and chat paths in Web Workbench

In the sidebar, `Copy path` copies the absolute project root from the project menu or the absolute working directory from the chat menu, including when the chat runs in a Git worktree.

## RM41[planned]: Automatic background results in managed Pi chats

Resume the orchestrator on the first available subagent or background command result without another user message. Show actual waiting and pending work in the chat, keeping Steer and Stop available. See the [requirements](specs/features/managed-pi-delivery/prd.md) and [technical solution](specs/features/managed-pi-delivery/solution.md). RM39 separately covers displaying command output in history.

## RM42[planned]: Manual context compaction in Web Workbench

Let users free up context in the current managed chat on every backend that supports native compaction. Preserve chat history, the active workflow and links to subagents. If the orchestrator is busy, run compaction after the current reply and before queued messages. Never send `/compact` as an ordinary prompt.

- **Command:** list `/compact` in the slash menu. Submitting it runs the action without confirmation. Neither typing nor submitting the command opens the context popover.
- **Pointer:** hovering over or tapping the usage ring opens `Context window`, not compaction. Add a `Compact context` icon button (`CompressOutlined`) to the right of the title. Clicking it opens a [confirmation anchored to the icon](guidelines/ui-controls-and-navigation.md#keep-confirmations-close-to-the-trigger) above it (`Popconfirm`, `topRight`). Keep the usage popover open while the pointer moves to the buttons.
- **Confirmation:** use the same `Compact context?` prompt for idle and busy chats, with `The assistant may forget some details.` and `Cancel` / `Compact`. Omit queue and timing details. Only `Compact` requests compaction and closes both popovers.
- **Result:** update the ring when fresh usage is available without opening or reopening either popover.

Approved design: [dark](artefacts/manual-compaction/dark.png) · [light](artefacts/manual-compaction/light.png).
