# Subfleet roadmap

## RM01[implemented]: Portable MCP workflows
Agents can start workflows manually or by assignment. Operators can follow active and recently closed runs, browse recent workflow errors and inspect session write failures in the Operator API and [`sfw`](operation.md#monitor-sessions-and-workflows), even when the catalog is disabled.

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
Added inline and separate-tab previews and streaming downloads for Markdown file links in answers, bare and backticked paths and `file://` URIs in answers and prompts, and tool path arguments. Local links become clickable only after an asynchronous check confirms a regular file. Opened Markdown documents support one-hop navigation through links and paths, inline local images and Drawer or browser Back. Local and LAN viewers use expiring, session-scoped grants that refresh when a session is reopened after a daemon restart. See [docs/specs/features/web-monitor-file-viewer/](specs/features/web-monitor-file-viewer/problem.md).

## RM11[implemented]: Go backend architectural audit refactoring (Tiers 1 and 2)
Addressed the 14 Tier 1 and Tier 2 findings across HTTP admission, Web SSE payloads, shared packages, setup and hooks, monitoring, and workflow persistence and delivery. External contracts and the SQLite schema remain unchanged. See [audit.md](specs/features/architecture-audit-refactoring/audit.md) and [architecture.md](specs/features/architecture-audit-refactoring/architecture.md).

## RM11.1[implemented]: Separate execution, delegation and activity history before Workbench
Separated delegated policy, execution and live observation. Workflow changes now commit selected history references atomically without invalidating execution writes, fixing [ISS.05](specs/issues/cold-session-workflow-append/problem.md). [RM11.1](specs/features/web-workbench/preliminary-refactoring.md) is accepted.

## RM12[implemented, pending final acceptance]: Web Workbench

[Workbench](operation.md#web-workbench) combines managed chats, read-only external activity, ordered follow-ups, scoped Stop and worktree review. Managed integrations cover Codex, Pi, Antigravity and other compatible ACP assistants. Optional controls depend on the selected driver route and session capabilities. Unverified CLI versions produce a daemon log warning only.

All 19 [scenarios](specs/features/web-workbench/scenarios.md) have relevant tests. Chromium verification used the embedded UI served by a real daemon with a fixture peer. No real provider calls were made; live CLI and model combinations remain unqualified. See the [solution](specs/features/web-workbench/solution.md) and [delivery plan](specs/features/web-workbench/delivery-plan.md).

## RM13[planned]: Web Workbench embedded bottom terminal panel

Add a collapsible, resizable bottom terminal panel to Web Workbench with multi-tab shell sessions anchored to the active chat or subagent worktree directory, lazy-loaded browser emulation (`@xterm/xterm` + fit/web-links addons), and daemon-managed PTY sessions (`creack/pty`) over Origin-checked WebSockets with ring-buffer replay across tab switches and page reloads. Consolidate all top-bar panel toggles (`Chats`, `Terminal`, `Activity` in left / bottom / right order) into a single right-aligned layout control group (VS Code style) after the utility controls divider, keeping collapsed-panel badge spacing readable and defining placement on narrow viewports.

## RM14[planned]: Web Workbench project file browser

Add a read-only `Files` tab to the Web Workbench right panel (alongside `Activity` and `Changes`) anchored to the active project or selected worktree directory, with lazy directory expansion, filename filtering/search, and opening files through the existing file viewer (`RM10` drawer preview, separate tab, and download).

## RM15[implemented]: Web Workbench project, chat, and session archiving and deletion

Archive and restore managed chats, external sessions, or entire projects. The read-only Archive supports search, exact Undo for idle archive actions, permanent deletion of individual items or projects, and Empty archive. Confirmed cleanup stops active Subfleet work without closing external CLIs or touching repository files. Renewed external activity automatically restores archived sessions. See the [requirements](specs/features/web-workbench-chat-archive-delete/prd.md) and [technical solution](specs/features/web-workbench-chat-archive-delete/solution.md).

## RM16[planned]: End-to-end integration test coverage for Web Workbench and MCP/ACP gaps

Add end-to-end `itestkit` coverage in `tests/` for Web Workbench and managed chats (`/api/v1/web/...` endpoints, chat lifecycle, resume and provisional-session recovery, retained-handle `Stop`, steering, controls, and attachments across managed drivers), and close remaining end-to-end fixture gaps in `tests/cases/mcp/` (`ToolAnnotations` in `initialization.jsonc`) and `tests/cases/drivers/acp/` (Antigravity empty model-catalog retries on default-model launch and `session/resume`, and non-poisoning `MODEL_PLACEHOLDER_*` recovery).

## RM17[planned]: Web frontend structural and test refactoring

**Problem:** While the web SPA foundation (strict TypeScript, generated OpenAPI client, TanStack Query + SSE state) is sound, the codebase (~20k handwritten lines) has outgrown its initial flat layout:
- `web/src/components/` holds 45 root files mixing the top-level shell (`MonitorShell.tsx`), reusable UI primitives, multiple domain features, pure non-UI helpers (`commands.ts`), and data-fetching/UI hooks (`useChatList`, `useBranches`, `useCheckout`, `useStop`, `useCopyText`), creating an inconsistent boundary with `web/src/state/` and the already-grouped `components/fileviewer/`.
- Three full-shell UI integration test files have grown far beyond comfortable file sizes (`Composer.test.tsx` 1,275 lines, `Workbench.test.tsx` 1,447 lines, `MonitorShell.test.tsx` 1,715 lines) and are colocated as if they were narrow component unit tests.
- Styling relies on two monolithic global stylesheets (`styles.css` 1,648 lines and `workbench.css` 709 lines) with global Ant Design overrides, increasing the risk of selector collisions and dead CSS.
- Coordination logic is concentrating in `MonitorShell.tsx` (501 lines) and `state/useWorkbench.ts` (512 lines), and `state/useReview.ts` has a reverse type dependency on `components/fileviewer/linkText.tsx`.

**Recommended actions (preserving external behavior and API contracts):**
1. Reorganize `web/src/components/` into feature-based directories (for example `composer`, `chats`, `changes`, `transcript`, `fileviewer`) plus a dedicated shared UI primitives folder (`ui/`), and establish a clear rule for where feature hooks vs. shared state hooks live.
2. Split `Composer.test.tsx`, `Workbench.test.tsx`, and `MonitorShell.test.tsx` into focused domain/scenario test files and separate full-shell integration suites from component unit tests.
3. Move shared file-link target types out of `components/fileviewer/linkText.tsx` so `state/useReview.ts` does not import from `components/`.
4. Incrementally migrate feature styles from monolithic `styles.css`/`workbench.css` to scoped CSS Modules (`*.module.css`) or per-feature stylesheets, and decompose `useWorkbench.ts` (persistence/tab isolation vs. submission/reconciliation) and `MonitorShell.tsx` as these areas are touched.

## RM18[implemented]: Skill discovery and invocation in the Web Workbench slash menu

Show skills advertised by the active assistant alongside slash commands in a unified `/` palette (`Skills` and `Commands` sections with descriptions). Preserve the assistant's native invocation semantics: selecting a skill inserts its driver-published invocation token (for example, Pi's `/skill:<name>`) into the draft as a prompt-bound turn supporting task text and images, isolated in strict FIFO queue order (never merged into ordinary groups) and preflight-checked for skill file availability and catalog freshness. See [ISS.32](specs/issues/web-slash-skill-discovery/solution.md).

## RM19[implemented]: Any-only `subagent_wait` and single-delivery result semantics

Remove the `mode` (`all` / `any`) parameter from `subagent_wait` so callers always receive settled results as soon as any requested active session finishes, and enforce durable single-delivery semantics per settled turn: once a turn result is returned, later `subagent_wait` calls referencing that session do not replay the result and instead return a normal, concise inactive notice (while still waiting for any active sessions in a mixed batch). See the [requirements](specs/features/subagent-wait-any-and-single-delivery/prd.md), [technical solution](specs/features/subagent-wait-any-and-single-delivery/solution.md), and [UI mockup](specs/features/subagent-wait-any-and-single-delivery/mockup.html).

## RM20[planned]: Web Workbench launch model controls, per-orchestrator defaults, catalog refresh, and workflow descriptions

Allow selecting initial `model` and `thinking` directly inside **New chat** beneath **Orchestrator**, backed by a server-persisted per-orchestrator model catalog cache and remembered default `(model, thinking)` selection (updated on both new chat launch and in-chat changes, falling back to `config.yaml` and native CLI defaults). Combine passive session-observed catalog updates with silent lazy background refreshes for future opens (freezing the open modal snapshot and reserving fixed row height on cold start to preserve spatial stability) plus explicit **Refresh** buttons in both **New chat** and the active chat composer for drivers supporting lightweight pre-session probing (Codex, Pi, Antigravity). Expose workflow `{ id, description }` options so both the **New chat** dropdown (decoupled popup width) and the in-chat `/workflow` modal display monospace workflow IDs on the left and muted truncated descriptions on the right. See [problem.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/problem.md), [prd.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/prd.md), [solution.md](specs/features/web-workbench-launch-controls-and-workflow-descriptions/solution.md), and [mockup.html](specs/features/web-workbench-launch-controls-and-workflow-descriptions/mockup.html).

## RM21[planned]: Web Workbench UI consistency audit and unified stream header navigation

Conduct a holistic UI/UX consistency audit of Web Workbench across all views (main chat, subagent detail, diff review, side panels, and modals) to surface and eliminate layout, styling, and control-placement discrepancies inherited from legacy Monitor vs. Workbench divergence rather than user needs. Unify Main Chat (`TaskHeader` + `History`) and Subagent Detail (`SessionHeader` + `TranscriptView`) into one consistent two-row header directly above the scrollable stream: remove the redundant `TRANSCRIPT (<N> ENTRIES)` sub-toolbar from Subagent Detail and place compact fixed-slot icon controls (`↑` jump to top, `↓` jump to latest with subtle highlight while auto-follow is paused, and `⤢` expand/collapse all where applicable; disabled at scroll bounds for spatial stability) in the same header action slot left of the divider, matching `DiffView` (`←` `→` `↻`) and chat header icons (`Archive` / `Delete`), while accounting for paginated history loading on jump-to-top in Main Chat. During implementation, unify the underlying code into shared header/stream-navigation components and shared scroll-tracking/auto-follow logic rather than duplicating parallel implementations across views (aligning with `RM17`). See [mockup.html](specs/features/web-workbench-ui-consistency/mockup.html).
