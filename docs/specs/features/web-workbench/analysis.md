# Analysis Results: Evolving Subfleet into a Unified Web Workbench for Orchestrator Execution and Fleet Management

This analysis investigates how to close Subfleet's visibility and control gap for top-level orchestrators and evaluates evolving Subfleet from a subagent-only Web Monitor into a unified browser-based workbench for launching, conversing with, and supervising orchestrators across multiple CLI backends (`codex`, `pi`, and `acp`). Its purpose is to establish a verified baseline of existing daemon/driver/UI capabilities, align product and UI boundaries, identify cross-backend architectural seams, and define concrete technical checks and open questions before writing formal requirements and phase designs.

## Scope

- **In scope**:
  - Current daemon tracking of top-level orchestrators and standalone workflow runs vs. what the embedded Web Monitor currently surfaces.
  - Trade-offs between read-only Web Monitor parity, passive external orchestrator telemetry (client hooks / native log tailing), and Subfleet-hosted interactive orchestrator sessions.
  - Static capability audit of Subfleet's existing backend drivers (`pi`, `codex`, `acp/generic`, `acp/antigravity`, and `tmux/antigravity`) against the requirements of a universal interactive orchestrator UI.
  - Desktop-first Web UI architecture, navigation, worktree-aware read-only Git `Changes`, subagent inspection, and operator-initiated subagent stop semantics.
  - Identification of live protocol probes and architectural open questions required prior to specification.
- **Out of scope**:
  - Adding an execution driver wrapping the Claude Code CLI. Claude Code explicitly prohibits wrapping its CLI; official integrations require its dedicated SDK libraries and are a separate concern. Claude Code remains supported only as an external MCP orchestrator client (`subfleet setup claude` / `subfleet hook claude`).
  - Automatic Git worktree creation/deletion, Git commit/push operations, or IDE-level code editing inside Subfleet.
  - Authentication or multi-tenant access control for LAN access (Subfleet operates as a single-owner local/trusted-LAN tool).
  - Detailed mobile/phone UX redesign beyond preserving existing narrow-viewport drawer responsiveness.
  - Formal PRD requirements, OpenAPI schemas, SQLite migrations, or implementation steps (deferred to subsequent specification work).

## Key definitions and abbreviations

- **External orchestrator**: A top-level coding assistant running outside Subfleet (for example, in Claude Code CLI or an external IDE) that connects to Subfleet via MCP (`subfleet mcp`) and optional lifecycle hooks (`subfleet hook`).
- **Managed web orchestrator**: A top-level interactive session launched and owned directly by the Subfleet daemon (depth `0`, top-level orchestrator permissions) and operated through the browser UI.
- **Web Monitor**: Subfleet's existing read-only embedded browser SPA (`web/`, served by `internal/controller/web`) displaying subagent sessions, transcripts, and transcript-linked files across projects.
- **Web Workbench**: The proposed evolution of the Web Monitor into a desktop-first workspace combining interactive orchestrator chat with live workflow and subagent fleet supervision.
- **Optional driver capability**: A backend-specific interactive feature (for example, dynamic model/thinking switching, live slash-command catalog discovery, mid-turn steering, or image attachments) exposed behind an optional contract so the shared core and UI adapt dynamically without hardcoding CLI assumptions.
- **Follow-up queue vs. Steer**: A follow-up queue holds a user message until the active turn settles and dispatches it next; steering injects guidance into an active running turn immediately.
- **Auto-mode**: Running backend CLIs without mid-turn interactive permission prompts or structured tool-question modals; clarifying questions are asked as ordinary assistant chat text and answered by the user in the composer.
- **Lineage**: The tree/list of delegated subagent sessions launched under an orchestrator session.
- **Worktree-scoped Changes**: Read-only Git status and file diffs computed against a specific session's recorded `physical_cwd` rather than the repository root.

## Executive Summary

- **Problem**: Subfleet monitors delegated subagents well, but the Web Monitor currently hides top-level orchestrators and their standalone workflows, and cannot observe or control an external orchestrator's own conversation.
- **Conclusion**:
  1. Standalone workflow runs and orchestrator workspace origins are already persisted in SQLite (`orchestrators`, `workflow_runs`) and visible in `sfw`, so exposing them in the web UI is immediately viable for external clients (including Claude Code).
  2. However, passive observation of external orchestrators (via hooks or native transcript files) remains inherently read-only, lacks token-level streaming/thinking across shell-hook clients, and splits workflow ergonomics across separate IDE/CLI windows.
  3. Evolving Subfleet into a **unified desktop-first Web Workbench (`OPT.03`)** built on top of Subfleet's existing `usecase/session` runtime and structured drivers (`codex`, `pi`, `acp`) reuses the majority of the existing daemon, storage, SSE, transcript, and file-viewer stack while eliminating reliance on external client UIs for supported backends.
- **Impact**: High strategic leverage. No new backend drivers are required (`claude` is explicitly excluded as a driver), but existing `codex`, `pi`, and `acp` drivers require targeted upgrades for incremental delta streaming, dynamic session configuration, command-catalog exposure, and image attachments, modeled strictly as optional capabilities alongside a universal Subfleet core.
- **Recommended next step**: Run focused live protocol probes against installed `codex`, `pi`, and `agy acp` binaries to confirm upstream RPC fields for streaming deltas, mid-session model/thinking changes, image inputs, and MCP/compaction behavior, then author the formal feature specification and phased delivery plan based on this report.

## Background and Context

Subfleet currently runs as a local Go daemon (`subfleet serve`) serving MCP (`subfleet mcp`), loopback Operator HTTP/SSE APIs (`sfw`), lifecycle hook helpers (`subfleet setup` / `subfleet hook` for Antigravity, Claude Code, Codex, and Pi), and an embedded React 19 + Ant Design 6 Web Monitor (`web/`).

The Web Monitor (roadmap items `RM09` and `RM10`) deliberately scoped out standalone workflow runs, daemon-wide workflow error logs, and interactive session control actions (`docs/specs/features/web-monitor/problem.md`). As a result, operators using the Web Monitor see only delegated subagent sessions grouped by `root_orchestrator_id`, while the main orchestrator conversation remains split across external terminals or IDEs.

Consolidating orchestrator execution and fleet supervision into Subfleet's own browser interface addresses both visibility and multi-CLI fragmentation, provided the design stays strictly backend-agnostic across `codex`, `pi`, and `acp` (matching Subfleet's Clean Architecture principle of keeping provider specifics inside drivers and modeling optional capabilities separately from base contracts).

## Method and Data Sources

- **Static codebase inspection (repository at `master`, commit `2f15f618`, matching `origin/master`)**:
  - Architecture, contracts, and specs: `docs/arch.md`, `docs/roadmap.md`, `docs/terms.md`, `docs/mcp-contract.md`, `docs/operation.md`, `docs/specs/features/web-monitor/problem.md`, `docs/specs/features/{claude,codex,pi}-orchestrator/solution.md`.
  - API and persistence schemas: `api/operator/main.tsp`, `internal/repository/sqlite/migrations/004_workflow_orchestrator.sql`, `internal/repository/sqlite/migrations/005_orchestrator_origin.sql`.
  - Domain and use-case contracts: `internal/domain/config/config.go`, `internal/usecase/session/driver_contract.go`, `internal/usecase/webmonitor/service.go`, `internal/usecase/hook/service.go`, `internal/usecase/orchestrator/service.go`.
  - Backend drivers: `internal/infra/driver/{pi,codex,acp,tmux}` (framing, launch, handshake, submission, updates, settlement, requests, and profiles).
  - Client setup and hooks: `internal/controller/hook/{antigravity,claude,codex,pi}`, `internal/infra/setup/{antigravity,claude,codex,pi}`, `internal/infra/antigravity/checkpoint/reader.go`.
  - Embedded Web Monitor frontend: `web/package.json`, `web/src/App.tsx`, `web/src/styles.css`, `web/src/components/{MonitorShell,TopBar,ProjectsPane,SessionsPane,SessionHeader,TranscriptView,TranscriptEntryBody}.tsx`, `web/src/components/fileviewer/*`, `web/src/state/*`.
- **Upstream protocol documentation review (web search)**:
  - Agent Client Protocol (ACP) specification (`available_commands_update`, `session/set_config_option`, image content blocks).
  - OpenAI Codex app-server and hooks documentation (`turn/start` model/effort/images, `turn/steer`, approvals, `requestUserInput`, lifecycle hooks).
  - Pi Coding Agent RPC mode (`--mode rpc`: `set_model`, `set_thinking_level`, `get_commands`, `steer`, `follow_up`, `images`, `compact`).
  - Claude Code hooks documentation (`SessionStart`, `UserPromptSubmit`, `PreToolUse`, `PostToolUse`, `PostToolUseFailure`, `Stop` with `last_assistant_message`).
- **UI pattern comparison and interactive prototyping**:
  - Visual review of three desktop agent UIs: Codex desktop app (single collapsible project-tree sidebar + minimalist chat composer), Orca (single unified sidebar with `Group by` status/project/none, filter popover, and top tabs), and T3 Code (flat recent list with project/branch badges, pinned `Working` / collapsible `Settled` sections, collapsed inline subagent delegation summary, right `Lineage` inspector, and minimalist `@ files / commands` composer).
  - Consolidated interactive HTML desktop mockup validating the target 3-zone layout, optional backend capability adaptation (`codex`, `pi`, `acp`), `@`-file and `/` slash-command palettes, screenshot attachments, 2-tab right inspector (`Orchestration | Changes`), worktree-scoped subagent inspection, and operator-initiated stop flow: [mockup.html](mockup.html).
- **Limitations**:
  - No live invocations of installed `codex`, `pi`, or `agy` CLIs were executed during this preliminary analysis. Exact wire-level behavior of upstream protocol features not yet used in Subfleet's adapters (delta notifications, mid-session model switching, image blocks, ACP `mcpServers` handling) remains to be verified in live probes.

## Observations

### 1. Current Daemon Observability vs. Web Monitor Coverage

- SQLite already stores top-level orchestrators (`orchestrators` with `cwd`, `physical_cwd`, `git_common_dir`, `initialized_at_ms`) and standalone workflow runs (`workflow_runs` with `orchestrator_id`, `description`, `stage_id`, `status`, `revision`, and lifecycle `events`) (`004_workflow_orchestrator.sql`, `005_orchestrator_origin.sql`, `docs/arch.md`).
- The loopback Operator API already exposes `GET /api/v1/workflow-runs` and `GET /api/v1/workflow-errors` (`api/operator/main.tsp:271-348`), and `sfw` (`subfleet watch`) renders standalone runs attributed to `orch-N` (`internal/controller/watch/runs_test.go`, `render/runs.go`).
- The Web Monitoring API (`GET /api/v1/projects`, `GET /api/v1/projects/{projectKey}/sessions`, `GET /api/v1/sessions/{id}`, `GET /api/v1/web/stream`) queries only `sessions` and does not expose standalone workflow runs, daemon-wide workflow errors, or orchestrators that have not launched subagents (`api/operator/main.tsp:646-914`, `internal/usecase/webmonitor/service.go`, `docs/specs/features/web-monitor/problem.md:53-57`).
- Every session persists both `git_common_dir` (used to group all worktrees of one Git repository into one project) and its own `physical_cwd` (`internal/usecase/webmonitor/service.go:99,176,210`).

### 2. Current Subfleet Driver Capability Matrix (Implemented Adapters)

All paths are under `internal/infra/driver/` unless noted.

| Capability | `pi` (`pi_rpc`) | `codex` (`codex_app_server`) | `acp/generic` | `acp/antigravity` | `tmux/antigravity` |
|---|---|---|---|---|---|
| Transport | JSONL RPC over stdio (`--mode rpc`) | JSON-RPC over stdio (`app-server --stdio`) | ACP JSON-RPC 2.0 over stdio | ACP JSON-RPC 2.0 over stdio | `tmux` pane + native JSONL/SQLite polling |
| Live text/thinking granularity | Completed `message_end` blocks only (`pi/framing/lf_jsonl.go:30`, `pi/settlement/agent_settled.go:108`) | Completed `item/completed` items only (`codex/framing/lf_jsonrpc.go:30`, `codex/settlement/turn_settled.go:348`) | Streaming chunks coalesced (`acp/updates/updates.go:132-162`) | Streaming chunks coalesced (`acp/updates/updates.go:132-162`) | Polling native `transcript_full.jsonl` (`tmux/antigravity/observation/full_jsonl.go`) |
| Input during active turn | Native `steer` (`streamingBehavior: "steer"`) | Native `turn/steer` against active turn ID | Rejected during active turn (`acp/generic/profile.go:172-175`) | Concurrent `session/prompt` (1 pending steer) | Interrupt previous turn, wait idle, resubmit |
| Interrupt / Stop | RPC `abort` | `turn/interrupt` | `session/cancel` | `session/cancel` | Terminal `Escape` |
| Native slash-command discovery | Implemented internally via `get_commands` (`pi/submission/correlated_steer.go:89-147`) | Not implemented (`input.Message(false)`) | Implemented internally via `available_commands_update` (`acp/updates/updates.go:191-223`) | Implemented (`available_commands_update` + `/compact`) | Static list; no RPC |
| Model / thinking selection | Launch-only CLI flags `--model`, `--thinking` | Per-turn `turn/start` fields, populated only from saved launch settings | `session/set_config_option` (or legacy `session/set_model`) at init/resume only | Same + vendor `thinking_level` fallback at init/resume only | Launch flags + raw slash passthrough |
| Permission / interactive requests | `--approve` | `approvalPolicy: "never"`; declines approvals, refuses `requestUserInput` (`codex/requests/server_requests.go:5-52`) | Auto-selects `allow_once` / `allow_always` (`acp/generic/profile.go:187-210`) | `--dangerously-skip-permissions` + safe `allow_once`; cancels questions | `--dangerously-skip-permissions` |
| Image / file attachments | Not implemented in adapter | Not implemented in adapter | Not implemented in adapter | Not implemented in adapter | Not implemented |
| Shared `AgentHandle` contract | `ConfirmResume`, `Submit(ctx, input, followUp)`, `Interrupt`, `Close` (`internal/usecase/session/driver_contract.go:69-74`). No live config setter, command-catalog reader, attachment input, or numeric token-usage interface. | Same | Same | Same | Same |

### 3. Upstream Protocol Support Beyond Current Subfleet Adapters

- **Pi RPC (`--mode rpc`)**: upstream protocol documents `set_model`, `set_thinking_level`, `get_commands`, `steer`, `follow_up`, `images` (base64 `ImageContent` on `prompt`), `compact`, and incremental `message_update` events.
- **Codex app-server**: upstream protocol documents per-turn `model` and `effort` overrides on `turn/start`, `turn/steer`, image inputs on `turn/start.input`, and streaming item delta notifications alongside `item/completed`.
- **ACP**: upstream specification documents `available_commands_update`, generic `session/set_config_option` (superseding deprecated `session/set_model`), and capability-negotiated `image` content blocks in `session/prompt`.

### 4. MCP Injection, Hooks, and Stop Semantics

- Subfleet identifies delegated sessions via the `SUBFLEET_SESSION_ID` environment variable forwarded by the client to `subfleet mcp`. Top-level external clients leave `SUBFLEET_SESSION_ID` unset (`docs/arch.md:574`, `docs/operation.md:102`).
- ACP session creation and resume currently pass `mcpServers: []` (`internal/infra/driver/acp/handshake/handshake.go:182,191`), relying on external client-side MCP configuration rather than per-launch protocol injection.
- Existing client hooks (`claude`, `codex`, `antigravity`, `pi`) intentionally filter `PostToolUse` to `mcp__subfleet__*` (or Antigravity's `mcp_subfleet_.*|call_mcp_tool`) to avoid spawning `subfleet` on every built-in file/shell tool call (`docs/specs/features/{claude,codex,pi}-orchestrator/solution.md`).
- In `docs/mcp-contract.md` (lines 96 and 118), `subagent_status` and `subagent_wait` report `outcome: "stopped"` without distinguishing who initiated the stop (the parent orchestrator via `subagent_stop` vs. a human operator via UI).
- `internal/domain/config/config.go` models `Orchestrator` as `Permissions` plus `OrchestratorInstructions` and client-specific hook/setup sections (`orchestrator.clients.*`), whereas launchable backend-bound roles live under `Agents`.

### 5. Existing Web Monitor Frontend Architecture

- `web/` uses React 19, Ant Design 6.7.4 (dark default + light toggle), React Router 8, TanStack Query 5, Marked 18, DOMPurify 3, and highlight.js 11 (`web/package.json`, `web/src/App.tsx`).
- Desktop layout currently splits into three resizable columns (`ProjectsPane` 245px, `SessionsPane` 320px, and main detail `SessionHeader` + `TranscriptView`) plus a right-side slide-over `FileViewerDrawer` (`min(760px, 65vw)`). Narrow viewports (`<=991px`) collapse navigation into drawers (`web/src/components/MonitorShell.tsx`).
- `TranscriptView` and `internal/usecase/transcript` already project `prompt`, `answer` (safe Markdown with file links), `thinking`, `tool`, structured `subagent` calls (24 fields), and `workflow` events with incremental SSE `transcript_patches`.

## Analysis and Interpretations

- **External transcript tailing is high-maintenance and low-leverage compared to structured RPC drivers.**
  - Evidence: Static inspection of `internal/infra/driver/tmux/antigravity/observation/{full_jsonl.go,transcript_sqlite.go}` shows that observing just one native JSONL/SQLite storage format requires directory diffing, byte cursors, prompt-echo heuristics, and CLI version routing, whereas `pi`, `codex`, and `acp` drivers obtain structured events directly over stdio protocols without touching private disk formats.
- **Lifecycle hooks can build a step-by-step external activity log, but cannot deliver unified control or live token streaming across all clients.**
  - Evidence: Review of Claude Code, Codex, Antigravity, and Pi hook surfaces shows discrete lifecycle boundaries (`SessionStart`, `UserPromptSubmit`, `PreToolUse`/`PostToolUse`, `Stop` with `last_assistant_message`) rather than token streaming or thinking blocks (except inside Pi's in-process TypeScript extension), adds process-spawn latency for command-based hooks on every tool call, lacks reliable crash/tab-close signals, and remains strictly read-only.
- **Hosting orchestrators inside Subfleet reuses the majority of the existing runtime while requiring targeted driver upgrades for human-facing UX.**
  - Evidence: `usecase/session` actors, SQLite WAL event storage, SSE `transcript_patches`, `FileViewerDrawer`, and `Input.Message(command bool)` (`driver_contract.go:113-125`) already exist and support recursive delegation. The primary gaps for interactive human chat are: (a) incremental delta streaming in `pi` and `codex` (which currently emit only on `message_end` / `item/completed`), (b) dynamic session option switching (`model`/`thinking`), (c) exposing discovered slash commands from `pi`/`acp` to the UI, (d) image attachment transport, and (e) clean MCP/token/compaction wiring for Subfleet-owned top-level sessions.
- **Separating universal daemon features from optional driver capabilities prevents single-backend lock-in.**
  - Evidence: Comparing `pi`, `codex`, `acp/antigravity`, and `acp/generic` reveals genuine protocol asymmetry (for example, `acp/generic` rejects active-turn input; `codex` lacks command-catalog discovery; `acp/generic` may omit thinking selectors). Implementing a daemon-level **Follow-up Queue** and **Subfleet slash commands** universally in `usecase/session`, while exposing **native Steer**, **live model/thinking selectors**, **backend slash-command catalogs**, and **image attachments** as optional driver capabilities, lets the UI adapt cleanly to every backend without CLI-specific branches.
- **Worktree-scoped Git `Changes` maps directly onto existing session persistence without automatic worktree management.**
  - Evidence: `internal/usecase/webmonitor/service.go` already separates project identity (`git_common_dir`) from per-session workspace (`physical_cwd`). Querying `git status`/`git diff` against any opened session's `physical_cwd` naturally supports both orchestrators and delegated subagents operating in distinct worktrees, while keeping worktree creation strictly manual.
- **Operator-initiated subagent stops require an explicit attribution signal in the MCP contract.**
  - Evidence: `docs/mcp-contract.md` currently returns only `outcome: "stopped"` in `subagent_wait` and `subagent_status`. Without an explicit signal that the human operator stopped a subagent from the UI, the waiting parent orchestrator cannot distinguish an intentional user abort from another stop condition and may attempt to automatically retry against operator intent.
- **A 3-zone desktop workbench solves both multi-project clutter and fleet context-switching.**
  - Evidence: Comparing Codex (static expanded project accordion), Orca (single sidebar with `Group by` + project/status filters), and T3 Code (flat recent list with project/branch badges + pinned `Working` + collapsible `Settled` + right `Lineage` inspector) against Subfleet's current 3-pane `MonitorShell` shows that collapsing `Projects` + `Sessions` into one smart left sidebar (~260px) frees space for a wide central orchestrator chat plus a collapsible 2-tab right inspector (`Orchestration` | `Changes (N)`), with subagents and file diffs opening in a slide-over drawer.

## Hypotheses and Tests

1. **Pi RPC live deltas and mid-session controls**:
   - *Claim*: Installed `pi --mode rpc` supports incremental text/thinking streaming (`message_update`), mid-session `set_model` and `set_thinking_level`, base64 `images` on `prompt`, and `get_commands` returning live command metadata suitable for autocomplete, while respecting Subfleet MCP access and compaction recovery.
   - *If true*: Pi becomes a full-capability interactive orchestrator backend with minimal protocol risk.
   - *If false*: Missing capabilities degrade gracefully via optional capability flags (for example, launch-time-only model selection or non-streaming blocks).
   - *How to test*: Run a bounded stdio probe against the locally installed `pi` binary executing `get_commands`, `set_model`, `set_thinking_level`, an image-bearing `prompt`, and capturing raw JSONL frames during streaming and `/compact`.
   - *Expected / falsification signal*: Confirmed RPC `success` responses and incremental delta envelopes vs. unsupported-method errors or missing delta fields.
   - *Effort*: Low (1-2 hours).

2. **Codex app-server live deltas, per-turn overrides, images, and slash commands**:
   - *Claim*: Installed `codex app-server --stdio` emits incremental assistant/reasoning delta notifications before `item/completed`, accepts changed `model`/`effort` values on subsequent `turn/start` calls within the same thread, accepts image inputs in `turn/start.input`, and exposes (or documents) any native skills/slash-command inventory and compaction behavior.
   - *If true*: Codex supports live token streaming, mid-session model/effort switching, and screenshots without restarting threads.
   - *If false*: Mid-session model switching may require thread reload or stay launch-time; slash commands stay Subfleet-only on Codex.
   - *How to test*: Run a bounded JSON-RPC stdio probe against local `codex app-server --stdio` (`thread/start`, `model/list`, two `turn/start` calls with differing `effort`/image payload) and capture all server notifications.
   - *Expected / falsification signal*: Streaming delta notifications and accepted per-turn overrides/images vs. RPC error or ignored overrides.
   - *Effort*: Low (1-2 hours).

3. **ACP (`agy acp` and generic ACP) live config switching, image blocks, and MCP wiring**:
   - *Claim*: Installed `agy acp` supports calling `session/set_config_option` mid-session (between turns), accepts ACP `image` content blocks (advertised via `promptCapabilities.image`), advertises `available_commands_update`, and either accepts `mcpServers` in `session/new` or reliably connects via client MCP config with `SUBFLEET_SESSION_ID`.
   - *If true*: ACP orchestrators support live model/thinking switching, screenshots, dynamic slash commands, and clean MCP/token bootstrapping without fragile manual setup.
   - *If false*: Image capability or live config changes are gated by handshake capabilities; MCP registration falls back to managed client config/hooks.
   - *How to test*: Run a bounded ACP JSON-RPC probe against `agy acp` (respecting authentication rules by launching `agy acp` normally without touching token files) inspecting `initialize` capabilities, `session/new` `configOptions`, `available_commands_update`, mid-session `session/set_config_option`, and an image prompt block.
   - *Expected / falsification signal*: Advertised capabilities and successful RPC replies vs. capability absent or RPC rejection.
   - *Effort*: Low (1-2 hours).

## Options and Trade-offs

- **OPT.01: Web Monitor Parity Only (Standalone Workflows + Orchestrator Nodes, Read-Only)**:
  - *Pros*: Smallest scope; data already exists in SQLite; preserves read-only LAN posture; works for every external MCP client immediately.
  - *Cons*: External orchestrator conversations remain invisible; operator still switches across disparate CLI/IDE windows for every backend.
  - *Risks*: Does not address the core goal of unified orchestrator execution and supervision.
  - *Cost/effort*: Low.
  - *When to choose*: Only when operators intend to remain inside external IDE/CLI chat UIs permanently.

- **OPT.02: Passive External Orchestrator Telemetry (Client Hooks and/or Native Transcript Tailing)**:
  - *Pros*: Keeps external IDE/CLI UIs; read-only LAN security preserved; lifecycle hooks avoid reading private disk JSONL formats.
  - *Cons*: No interactive control from the browser; shell hooks omit token-level streaming, thinking blocks, and reliable disconnect detection; per-tool command hooks add execution latency; native JSONL tailing is brittle across client updates.
  - *Risks*: High ongoing maintenance across divergent client hook schemas while still delivering a degraded, read-only half-measure.
  - *Cost/effort*: Medium.
  - *When to choose*: Only if interactive web control is explicitly rejected yet step-level read-only visibility into external CLIs is still required.

- **OPT.03: Unified Desktop-First Web Workbench Hosting Orchestrators on Subfleet Drivers (`codex`, `pi`, `acp`)**:
  - *Pros*: True end-to-end visibility (live streaming text/thinking/tools, workflows, subagents, file viewer, worktree-scoped Git `Changes`) and full interactive control in one browser workspace; reuses existing `usecase/session` actors, SQLite WAL, SSE, and `FileViewerDrawer`; avoids maintaining fragile external UI integrations for supported backends; keeps external MCP orchestrators (such as Claude Code) visible alongside as read-only entries; no new backend drivers required.
  - *Cons*: Largest product and UI surface (chat workspace, slash commands, `@`-file autocomplete, image uploads, live delta streaming across drivers, optional capability abstractions, workspace directory selection).
  - *Risks*: Scope creep toward building a full IDE (mitigated by strict non-goals: auto-mode without approval modals, read-only Git `Changes` without commit/worktree automation, read-only + `Stop` for subagents); cross-backend protocol drift (mitigated by optional capabilities and upfront live probes).
  - *Cost/effort*: High (best delivered in vertical phases).
  - *When to choose*: When the primary goal is moving daily orchestrator work out of disparate CLI/IDE apps into Subfleet's unified browser interface.

## Recommendation

Adopt **OPT.03 (Subfleet Web Workbench)** as the target direction, structured around a strict split between a **universal Subfleet core** and **optional driver capabilities**, while preserving read-only visibility for external MCP orchestrators (such as Claude Code) and their standalone workflows.

### Target Product and UI Boundaries

Interactive reference mockup: [mockup.html](mockup.html) (standalone HTML file; open directly in any desktop browser to test layout toggles, backend capability switching, `@`/`/` palettes, attachments, worktree-scoped `Changes`, and operator-initiated subagent stop).

1. **Desktop-first 3-zone layout**:
   - **Left smart sidebar (~260px)**: Single unified navigation replacing the separate `Projects` + `Sessions` columns; search bar, filter/grouping popover (`By status` / `By project` / `Feed`, plus toggles for project scope, external read-only orchestrators, and active workflows), `+ New chat` (workspace picker + orchestrator profile/backend + optional initial workflow), flat recent cards with project/branch/backend badges, pinned `Working` section, and collapsible `Settled` archive.
   - **Center focus chat**: Clean header (`Project · branch / Chat title` + panel toggles), default-collapsed step summaries (`Worked for ...`), compact inline delegation card (`N subagents · M working`) and live `Waiting on ... [Stop]` bar, safe Markdown + `FileViewerDrawer` links, and a minimalist composer supporting image/screenshot attachments, `@`-file path autocomplete, `/` slash-command palette (universal Subfleet commands + backend-advertised commands), dynamic `Model · Thinking` selector, `Stop`, universal Follow-up Queue, and optional native `Steer`.
   - **Right collapsible inspector (2 tabs)**:
     - **`Orchestration`**: Active workflow stage trail + `Lineage` list of delegated subagents (role, backend, timer, and a distinct branch/worktree badge whenever a subagent's `physical_cwd` differs from the orchestrator's).
     - **`Changes (N)`**: Read-only Git status and file diffs for the current session's `physical_cwd` (plus quick jump to subagents running in separate worktrees); clicking a file opens its unified diff in the slide-over drawer.
   - **Slide-over drawer (over chat)**: Displays either a file/diff preview (`FileViewerDrawer`) or a delegated subagent with its own `Transcript | Changes (N)` tabs scoped strictly to that subagent's `physical_cwd` and a `Stop` action (no manual prompt input to subagents).
2. **Interaction semantics**:
   - **Auto-mode**: Backends run without mid-turn system approval modals or structured tool-question cards; clarifying questions are asked as normal assistant messages and answered in the chat composer.
   - **Operator-initiated subagent stop**: Clicking `Stop` on a subagent from the UI must propagate an explicit signal to the parent orchestrator (`subagent_wait` / `subagent_status`) indicating that the session was stopped by the user/operator so the parent does not silently retry against operator intent.
   - **Git worktrees**: Never created or deleted automatically; Subfleet only reads branch and diff state from each session's `physical_cwd`.
   - **Network access**: Open LAN access on the configured web listener without authentication (single-owner trusted LAN model).
3. **Universal core vs. optional driver capabilities**:
   - **Universal (daemon-owned)**: Managed orchestrator session lifecycle (depth `0`), project/workspace registry, Follow-up Queue, Subfleet slash commands (`/workflow`, `/new`, `/stop`), read-only Git `Changes` by `physical_cwd`, `@`-file index by `physical_cwd`, standalone workflow and external MCP orchestrator visibility.
   - **Optional driver capabilities**: Incremental delta streaming (upgraded across `codex`, `pi`, `acp`), live dynamic options (`model`, `thinking`/`effort`), backend slash-command catalog discovery (`pi`, `acp`), native mid-turn `Steer`, and image content blocks.

### Preconditions and Next Steps

- Execute the three bounded live protocol probes (`pi`, `codex`, `agy acp`) listed under Hypotheses and Tests before locking API/driver contracts.
- Author the formal problem statement, glossary, requirements (`prd.md`), and phased `delivery-plan.md` so delivery proceeds incrementally (for example: Phase 1 standalone workflows + managed orchestrator core & streaming; Phase 2 3-zone Workbench UI, slash commands, live model/thinking, follow-up queue/steer; Phase 3 image attachments, `@`-files, worktree-scoped Git `Changes`, and operator-attributed subagent stop).

## Action Plan

1. **Priority 1 (Protocol Verification)**: Execute bounded read-only stdio probes on installed `pi`, `codex`, and `agy acp` to validate streaming deltas, live model/thinking switching, image block formats, slash-command discovery, and MCP/compaction behavior.
   - *Success criteria*: Verified wire frames and confirmed capability matrix for all three target drivers.
2. **Priority 2 (Feature Problem, Terms, and PRD)**: Formalize problem statement, glossary, user stories, functional requirements, and non-goals in `docs/specs/features/web-workbench/{problem.md,terms.md,prd.md}`.
   - *Success criteria*: Approved requirements covering universal core, optional driver capabilities, desktop 3-zone UI, attachments, `@`-files, worktree-scoped `Changes`, and user-stop attribution in `docs/mcp-contract.md`.
3. **Priority 3 (Delivery Plan and Phased Architecture)**: Break work into independently verifiable vertical phases in `docs/specs/features/web-workbench/delivery-plan.md`, settling configuration schema, TypeSpec Operator/Web API additions (`api/operator/main.tsp`), SQLite migrations, and driver capability interfaces before implementation begins.
   - *Success criteria*: Phase dependency graph with clear vertical increments and zero cross-layer contract leakage.

## Assumptions

- **Local Git binary availability**: Read-only branch and `Changes`/diff views assume the `git` CLI is installed and runnable on the daemon host against each session's `physical_cwd`. Verified during technical design and integration testing.
- **Single-owner trusted LAN**: Unauthenticated full orchestrator control over `server.web` in LAN mode assumes the operator's local network is trusted and never exposed to the public internet. Fixed architectural premise matching `docs/specs/features/web-monitor/problem.md` (`ASM.01`).
- **Existing drivers suffice for target orchestrators**: `codex`, `pi`, and `acp` (`antigravity` and `generic`) cover all desired hosted orchestrator backends, while Claude Code stays external-MCP-only. Verified prior to PRD sign-off.
- **No backwards-compatibility constraints**: Per project rules (`AGENTS.md`), APIs, config sections, and Web UI layouts may evolve cleanly without legacy shims.

## Open Questions

### QST.01: Configuration schema for launchable web orchestrator profiles
- Purpose: Determine how `config.yaml` declares runnable orchestrator profiles (backend, default model/thinking, instructions, tool filters) relative to existing `orchestrator:` (grants, shared instructions, `orchestrator.clients.*`) and `agents:`. Without this, `+ New chat` has no unambiguous source of profiles or permission inheritance.
- Impact: HIGH
- Expected answer: A concrete YAML structure (for example, `orchestrator.profiles.<name>` referencing `backends:` and inheriting `orchestrator` grants/instructions, or reusing a unified role model with an orchestrator flag).
- What has been done: Inspected `internal/domain/config/config.go` and verified `orchestrator:` currently defines permissions, shared instructions, and client setup configs, not runnable backend profiles.
- Resolution: Settle during PRD / technical solution design.

### QST.02: MCP connectivity, token bootstrapping, and compaction recovery for Subfleet-hosted orchestrators
- Purpose: Ensure a Subfleet-launched top-level orchestrator automatically gets Subfleet MCP tools, its `orchestrator_token`, permitted catalogs, and post-compaction workflow/subagent restoration without fragile manual `subfleet setup <client>` prerequisites (especially since `acp` currently sends `mcpServers: []`). Missing this causes hosted orchestrators to lose delegation or workflow state on startup or after compaction.
- Impact: CRITICAL
- Expected answer: Per-driver mechanism (direct MCP server config vs. managed stdio bridge + `SUBFLEET_SESSION_ID` / internal orchestrator binding) and compaction-recovery strategy verified against live `pi`, `codex`, and `agy acp` probes.
- What has been done: Inspected `acp/handshake/handshake.go`, `usecase/hook/service.go`, and `docs/specs/features/{codex,pi}-orchestrator/solution.md`.
- Resolution: Resolve via Priority 1 live probes and lock in Phase 1 technical solution.

### QST.03: Exact MCP contract shape for user/operator-initiated subagent stop
- Purpose: Define how `subagent_wait` and `subagent_status` convey that a subagent was stopped manually by the human operator via Web UI rather than by the parent orchestrator, without breaking minimal-sufficiency rules in `docs/mcp-contract.md`. Missing this risks parent orchestrators blindly retrying user-aborted subagents.
- Impact: HIGH
- Expected answer: Concrete JSON field(s) and agent-facing semantics (for example, `stopped_by: "user"` or an explicit `stop_reason` field on `stopped` settlements persisted in SQLite `turn_results`/`sessions` and surfaced in `subagent_wait` and `subagent_status`).
- What has been done: Verified `docs/mcp-contract.md` currently returns only `outcome: "stopped"` without stop-actor attribution.
- Resolution: Settle in PRD and update `docs/mcp-contract.md` during technical design.

### QST.04: Image attachment storage, lifecycle, and transport limits
- Purpose: Define where browser-uploaded images/screenshots are stored (filesystem under `state_dir` vs. SQLite), size/MIME limits, how historical transcripts render past user images in `TranscriptView`, and cleanup/retention policy. Missing this risks bloated SQLite rows or broken historical transcripts on reload.
- Impact: MEDIUM
- Expected answer: Storage layout (for example, content-addressed or session-scoped files under `<state_dir>/attachments/` referenced by `HistoryEvent` and served via existing web file-serving patterns) plus per-image size limits.
- What has been done: Confirmed `pi`, `codex`, and `acp` upstream protocols support image inputs, and Subfleet already has `internal/usecase/webfile` streaming patterns.
- Resolution: Settle during attachment phase technical solution after verifying each driver's exact image payload limits in live probes.

### QST.05: Workspace registration and `@`-file path indexing boundaries
- Purpose: Define how operators add/pick directories for new chats (before any session exists in that directory) and how `@`-file autocomplete enumerates files in `physical_cwd` (respecting `.gitignore`, capping file count/depth, handling non-Git directories and symlinks) without stalling the daemon or LAN browser.
- Impact: MEDIUM
- Expected answer: Persistence model for pinned/known workspaces (DB table vs. config + ad-hoc directory picker) and bounded server-side file-search contract (`git ls-files` with bounded walk fallback).
- What has been done: Verified `webmonitor` currently discovers projects solely from persisted `sessions` rows.
- Resolution: Settle during PRD and UI API design.

### QST.06: Chat naming and auto-title lifecycle
- Purpose: Determine how top-level orchestrator chats get readable titles in the sidebar (first prompt snippet, editable user title, or optional backend title) and how title updates propagate over SSE.
- Impact: LOW
- Expected answer: Default title rule (for example, truncated first user prompt) plus inline rename support persisted on the session/orchestrator record.
- What has been done: Inspected `sessions.description` (currently required on `subagent_start`, optional on `workflow_runs`).
- Resolution: Settle during UI PRD design.

## References
- `mockup.html` - Consolidated standalone interactive desktop UI mockup for Subfleet Web Workbench accompanying this analysis.
- `docs/arch.md` - Current Subfleet architecture, Clean Architecture boundaries, dual-pool SQLite WAL, and Web Monitoring API overview.
- `docs/roadmap.md` - Implemented roadmap items `RM01`-`RM10`, including `RM09` (Web Monitor) and `RM10` (Web Monitor file viewer).
- `docs/mcp-contract.md` - Agent-facing MCP contract for `init`, `subagent_*` (including `stopped` outcomes), and `workflow_*`.
- `docs/specs/features/web-monitor/problem.md` - Original Web Monitor scope and explicitly deferred items (standalone workflows, interactive controls, trusted LAN assumption `ASM.01`).
- `docs/artefacts/antigravity-acp-drivers-analysis.md` - Prior cross-project driver analysis (`cloudroom`, `t3code`, `orca`) and ACP design notes.
- `api/operator/main.tsp` - TypeSpec contract for Operator HTTP API (`/api/v1/workflow-runs`, `/api/v1/workflow-errors`) and Web Monitoring API (`/api/v1/projects`, `/api/v1/sessions/{id}`, `/api/v1/web/stream`).
- `internal/usecase/session/driver_contract.go` - Shared `Driver`, `AgentHandle`, and `Input.Message(command bool)` contracts.
- `internal/domain/config/config.go` - Current runtime configuration model (`Orchestrator`, `Backends`, `Agents`).
- `internal/usecase/webmonitor/service.go` - Project grouping (`git_common_dir`) vs. per-session `physical_cwd` resolution.
- `internal/infra/driver/pi/{framing/lf_jsonl.go,settlement/agent_settled.go,submission/correlated_steer.go,launch/rpc_stdio.go}` - Current `pi_rpc` driver implementation.
- `internal/infra/driver/codex/{framing/lf_jsonrpc.go,settlement/turn_settled.go,submission/turn_submission.go,requests/server_requests.go,session/app_server_session.go}` - Current `codex_app_server` driver implementation.
- `internal/infra/driver/acp/{handshake/handshake.go,updates/updates.go,protocol.go,requests/server_requests.go,generic/profile.go,antigravity/profile.go}` - Current `acp` driver and profile implementations.
- `internal/infra/driver/tmux/antigravity/observation/{full_jsonl.go,transcript_sqlite.go}` - Legacy native JSONL/SQLite transcript observation precedent.
- `web/src/components/{MonitorShell.tsx,TopBar.tsx,ProjectsPane.tsx,SessionsPane.tsx,SessionHeader.tsx,TranscriptView.tsx,fileviewer/FileViewerDrawer.tsx}` - Existing embedded React 19 + Ant Design 6 Web Monitor UI.
