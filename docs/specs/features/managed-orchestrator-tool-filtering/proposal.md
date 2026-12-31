# RM66 Proposal: Managed Orchestrator Tool Filtering

## Problem

Delegated roles (`agents.<role>`) and external CLI orchestrator setup (`orchestrator.clients.<client>`) already support restricting built-in backend tools via `tools` and `exclude_tools`. Managed orchestrator profiles (`orchestrator.managed.<name>`) do not.

Because `orchestrator.managed.*` has no tool-filtering fields and ACP `PrepareManaged` launches `agy acp` without `--agent` (delivering instructions through `_meta.antigravity.systemPrompt.append`), managed Antigravity orchestrators receive the entire default Antigravity toolset, including tools that conflict with Subfleet orchestration and UI flows:

- `ask_question`
- `update_steps`
- `swarm`
- `run_workflow`
- `define_subagent`, `invoke_subagent`, `manage_subagents`, `send_message`

### Verified Evidence (`agy 1.6.6` ACP Probe)

A live probe against `agy 1.6.6` (`agy acp`, `gemini-helium-medium`) confirmed:

- **Without `--agent`** (current managed orchestrator launch): all eight conflicting built-in tools above are declared to the model alongside standard workspace and MCP tools.
- **With `--agent <name>` using YAML `tools:` frontmatter** (without `excludeDefaultComponents: true`): all eight conflicting built-in tools are removed from the model's tool declarations, leaving strictly the listed built-in tools plus MCP tools (`call_mcp_tool`, `list_resources`, `read_resource`, and configured MCP server tools). The existing Antigravity definition renderer (`internal/infra/antigravity/definition.go`) already produces the required frontmatter format.

## Planned Scope

1. **Configuration and domain model (`orchestrator.managed.*`)**:
   - Add `tools` and `exclude_tools` (`mo.Option[[]string]`) to `ManagedOrchestrator` (`internal/domain/config/config.go`) and decode them in `readManagedChoice` (`internal/config/managed.go`) with the same YAML semantics used for `agents.*` (preserving omitted `None` vs. explicit empty `[]`, including across `encoding/json/v2` persistence).
   - Keep `orchestrator.managed.*` scope limited to `tools` and `exclude_tools` without adding backend/profile role options (`use_agent`, `mode`, etc.) or a custom `description` field.
   - Extend `ManagedConfigDecoder` (`internal/config/interfaces.go`) so each managed-capable driver (and within ACP, the selected profile) validates `ManagedOrchestrator` against its backend during config decoding while keeping backend- and profile-specific rules out of `internal/config`:
     - Codex rejects `tools` and `exclude_tools` (when present).
     - ACP `generic` profile rejects `tools` and `exclude_tools` (when present, including explicit empty `[]`).
     - ACP `antigravity` profile accepts `tools` and `exclude_tools` and rejects conflicting `extra_args --agent` when either is set (matching `DecodeAgent`).
     - Pi accepts `tools` and `exclude_tools` (rejecting blank entries).
2. **Materialized definitions, namespace separation, and retention**:
   - Keep materialized definitions for delegated roles (`cfg.Agents`) and managed orchestrators (`cfg.ManagedOrchestrators`) in separate typed maps/namespaces instead of mixing them with key prefixes in `cfg.ManagedAgents`, preventing key collisions and keeping non-managed drivers (such as `tmux`) isolated.
   - Extend ACP `Materialize` and `Prune` (`internal/infra/driver/acp/managed_agents.go`) to also cover `cfg.ManagedOrchestrators` when `tools` or `exclude_tools` is configured (`!= nil`), reusing `manageddef` with a disjoint filename namespace (`subfleet-acp-orch-<name>-<hash>.md`, compatible with the existing `subfleet-acp-` prefix validation) and a fixed default frontmatter description (`"Subfleet managed orchestrator."`).
   - Pass the materialized managed definition from catalog resolution (`internal/usecase/catalog/managed.go`) through `execution.ManagedSettings` into `PrepareManaged`.
   - Protect active, in-flight, and persisted managed-chat definitions during `Reload` / `SweepManagedAgents` / `Prune`:
     - Extend `ReadSavedAgentReferences` (`internal/repository/execution/managed_agents.go`) to also collect references from `managed_conversations` by decoding the repository-owned `settings` and `prepared` JSON envelopes in Go (keeping a single source of truth without a SQLite schema migration or driver-payload inspection), covering both already-prepared chats (`prepared`) and reserved-but-unopened chats (`settings`).
     - Synchronize `SweepManagedAgents` (`internal/usecase/execution/managed_agents.go`) with managed chat creation (`CreateChat`) so a concurrent `Reload` cannot prune a definition selected between catalog lookup and database reservation.
3. **ACP driver launch and instruction delivery (Antigravity profile)**:
   - Capture the materialized definition in ACP `PrepareManaged` (`internal/infra/driver/acp/launch.go`) into both `PreparedLaunch.ManagedAgent` and `LaunchSnapshot.ManagedAgent` so `startResolved` verifies or restores the `.md` file via `ensureManagedDefinition` on launch and resume.
   - Forward `s.ctx.Snapshot.ManagedAgent` in Antigravity `launchSession.ManagedLaunchArgs()` (`internal/infra/driver/acp/antigravity/session.go`) so `agy acp` launches with `--agent <managed-name>` when configured and omits `--agent` otherwise.
   - Deliver the combined static orchestrator instructions (`orchestrator.instructions` + `orchestrator.managed.<name>.instructions` / `instructions_file`) in the agent `.md` body without duplicating them via `_meta.antigravity.systemPrompt.append` or prompt prefixing: update `protocol.openManaged` (`internal/infra/driver/acp/managed.go`) so `p.sub.NativePrompt` is `true` whenever `p.snapshot.ManagedAgent != ""` (on both fresh open and resume), while dynamic per-turn workflow and memory guidance continues to be sent per prompt.
4. **Pi driver**:
   - Snapshot `HasTools`, `Tools`, and `ExcludeTools` in Pi `PrepareManaged` (`internal/infra/driver/pi/launch.go`) and pass them into the managed Pi bridge extension (`internal/infra/driver/pi/launch/managed_bridge.go`, `managed_extension.js`) rather than CLI `--tools` / `--exclude-tools` (passing `--tools` on the CLI deactivates directly-exposed `mcp__subfleet__*` tools and `tool_search`, breaking managed qualification and deferred memory discovery).
   - Enforce `tools` (allowlist, including explicit `tools: []`) and `exclude_tools` (denylist) inside `managed_extension.js` with exact/glob matching and `tool_call` blocking matching `orchestrator.clients.pi`: preserve active MCP tools and `tool_search` (when allowed deferred tools exist) unless an MCP pattern is explicitly listed or matched by `exclude_tools`, and report filtered Subfleet inventory so excluding required Subfleet tools fails managed qualification fast.
5. **Documentation and tests**:
   - Update user documentation (`docs/operation.md`, `docs/setup-prompt.md`, `docs/examples/config.full.yaml`) and mark RM66 implemented in `docs/roadmap.md` upon code completion. No separate `problem.md`, `terms.md`, `prd.md`, or `solution.md` specification pack is required.
   - Add unit, integration, and end-to-end (`tests/`) coverage for config validation (Antigravity, Pi, Codex, ACP `generic`, `extra_args --agent` conflict, explicit `tools: []`), ACP managed definition materialization/pruning/reload-and-resume retention (including `managed_conversations` and `CreateChat` concurrency), `--agent` launch args and non-duplicated instructions on fresh open and resume, and Pi managed tool filtering (unit, JSONC, and real scripted Pi CLI fresh/cold-reopen/empty-allowlist checks).
   - Follow-up configuration change outside this repository: configure the `tools:` allowlist on `orchestrator.managed.antigravity` in `~/.config/subfleet/config.yaml`.

## Compatibility Boundary

- Existing `orchestrator.managed.*` entries that omit `tools` and `exclude_tools` keep their current behavior (Antigravity ACP continues to use `_meta.antigravity.systemPrompt.append` without writing managed `.md` files).
- Resuming already-persisted managed chats created before this change continues to work from their saved `settings` and `prepared` records (where `ManagedAgent` is empty) without requiring schema or data migration.

## Settled Decisions

1. **Managed YAML scope**: Limit `orchestrator.managed.*` additions to `tools` and `exclude_tools`; do not add backend/profile role options (`use_agent`, `mode`, etc.).
2. **Definition separation and naming**: Store materialized delegated-role definitions and managed-orchestrator definitions in separate typed maps/namespaces rather than key-prefixed entries in `ManagedAgents`, and use the disjoint `subfleet-acp-orch-<name>-<hash>.md` filename prefix on disk.
3. **Antigravity frontmatter `description`**: Use a fixed default description (`"Subfleet managed orchestrator."`) without adding a `description` YAML field under `orchestrator.managed.*`.
4. **Database retention lookup**: Keep `managed_conversations` schema unchanged (single source of truth in existing `settings` and `prepared` JSON columns) and decode those repository-owned envelopes in Go inside `ReadSavedAgentReferences` during `Reload` pruning rather than adding denormalized SQL columns via migration.
5. **Documentation scope**: Update user-facing configuration docs (`docs/operation.md`, `docs/setup-prompt.md`) and `docs/roadmap.md` alongside implementation; no formal `problem.md`/`terms.md`/`prd.md`/`solution.md` pack.

## Open Questions

None.
