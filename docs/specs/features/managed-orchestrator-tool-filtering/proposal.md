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
   - Add `tools` and `exclude_tools` to `ManagedOrchestrator` (`internal/domain/config/config.go`) and decode them in `readManagedChoice` (`internal/config/managed.go`) with the same validation rules used for `agents.*`.
   - Validate driver support during config decoding so backends without per-session built-in tool filtering (such as Codex) reject `tools` and `exclude_tools` explicitly instead of silently ignoring them.
2. **ACP driver (Antigravity profile)**:
   - Extend managed definition materialization, reference tracking, and pruning (`internal/infra/driver/acp/managed_agents.go`) from `cfg.Agents` to also cover `cfg.ManagedOrchestrators` when `tools` or `exclude_tools` is configured, using a non-colliding key and filename namespace so managed orchestrators do not clash with delegated roles and retained definitions stay protected across resumes and reloads.
   - Pass the materialized managed definition through catalog resolution (`internal/usecase/catalog/managed.go`) into ACP `PrepareManaged` (`internal/infra/driver/acp/launch.go`) so `agy acp` launches with `--agent <managed-name>` and delivers the combined orchestrator instructions in the agent `.md` body (without duplicating them via `_meta.antigravity.systemPrompt.append`).
3. **Pi driver**:
   - Forward `Tools` and `ExcludeTools` in Pi `PrepareManaged` (`internal/infra/driver/pi/launch.go`), matching `PrepareLaunch` behavior.
4. **Documentation and tests**:
   - Update operator configuration documentation (`docs/operation.md`) and examples for `tools` / `exclude_tools` under `orchestrator.managed.*`.
   - Add unit, integration, and end-to-end (`tests/`) coverage for config validation, ACP managed definition materialization/pruning/resume retention, `--agent` launch args, Pi managed tool forwarding, and Codex rejection.
   - Follow-up configuration change outside this repository: configure the `tools:` allowlist on `orchestrator.managed.antigravity` in `~/.config/subfleet/config.yaml`.

## Compatibility Boundary

- Existing `orchestrator.managed.*` entries that omit `tools` and `exclude_tools` keep their current behavior (Antigravity ACP continues to use `_meta.antigravity.systemPrompt.append` without writing managed `.md` files).
- Resuming already-persisted managed chats created before this change continues to work from their saved launch snapshots without requiring data migration.

## Open Questions

Formal requirements (`problem.md`, `terms.md`, `prd.md`, `solution.md`) have not yet been authored. Key decisions to settle during specification:

1. Whether `orchestrator.managed.*` should also support backend/profile role options (for example, `use_agent` or `mode` for Antigravity ACP) or keep scope limited to `tools` and `exclude_tools`.
2. Naming and storage separation for materialized managed definitions (distinct map on `config.Config` vs. namespaced keys in `ManagedAgents`, and filename prefix/slug convention such as `subfleet-acp-orch-<name>-<hash>.md`).
3. Required `description` frontmatter value when rendering an Antigravity `.md` definition for a managed orchestrator (fixed default vs. optional `description` config field).
