# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `orchestrator`, `backend`, `driver`, `subagent`, `session`, `stdio bridge`), see [docs/terms.md](../../../terms.md). For feature-specific terms (`Claude Code config directory`, `CLAUDE_CONFIG_DIR`, `.claude.json`, `settings.json hooks`, `managed custom agent`, `disallowedTools: [Agent]`, `agent_id`), see [terms.md](terms.md).

## Context

Subfleet runs as a local MCP daemon that manages heterogeneous CLI coding subagents and portable workflows. Following [codex-orchestrator](../codex-orchestrator/problem.md) and the controller boundary refactoring, Subfleet provides first-class managed setup (`subfleet setup <client>`), lifecycle hooks (`subfleet hook <client> <event>`), and strictly validated client-scoped configuration (`orchestrator.clients.<client>`) for Antigravity CLI and Codex CLI. Users who operate Claude Code as their top-level orchestrator currently have only manual `claude mcp add` instructions, with no managed setup command, no lifecycle hook integration, no managed orchestrator agent definition, and no `orchestrator.clients.claude` configuration support.

## Observed Problem

- PRM.01: Users who run Claude Code as a top-level Subfleet orchestrator have no automated setup, hook lifecycle integration, managed orchestrator agent, or client-scoped configuration, making Claude Code orchestration manual, error-prone, and fragile across context compaction and session resume.
  - PRB.01: Manual MCP registration without required timeout and eager-loading settings. Registering Subfleet via `claude mcp add` omits `--managed-by-hooks`, leaves Claude Code's 30-minute stdio idle timeout in place (which collides with `subagent_wait`'s 1800-second default), and leaves Subfleet tools subject to deferred tool search instead of `alwaysLoad: true`.
  - PRB.02: No automated startup injection, compaction/resume restoration, or fallback token capture. Without managed `SessionStart` and `PostToolUse` hooks in `<config-dir>/settings.json`, every Claude Code orchestrator session must manually call `init`, loses active workflow and child-session state after context compaction or session resume, and cannot recover `orchestrator_token` if the daemon was unavailable at startup.
  - PRB.03: No managed orchestrator agent to deliver shared instructions and disable Claude Code's competing built-in `Agent` subagent tool. Running plain `claude` leaves Claude Code's built-in `Agent` tool enabled alongside Subfleet's delegation tools, and manually authoring `~/.claude/agents/<name>.md` is error-prone (for example, placing an HTML comment before the opening `---` causes Claude Code to silently ignore the agent file).
  - PRB.04: No `orchestrator.clients.claude` configuration block in `config.yaml`. Operators sharing one `config.yaml` across Antigravity, Codex, and Claude Code cannot configure Claude Code agent frontmatter options (`description`, `tools`, `disallowed_tools`, `model`, `effort`, `permission_mode`) with strict validation in `subfleet serve` and `subfleet setup claude`.

- PRM.02: Orchestrator client names (`antigravity`, `codex`), the shared MCP server key (`subfleet`), and hook event names (`session-start`, `post-tool`, `pre-invocation`) are duplicated across `internal/infra/{antigravity,codex}/constants.go`, forcing `internal/controller/hook/*` packages to import `internal/infra/*` just for shared domain identifiers.

## Affected Audience

- Developers using Claude Code as their primary top-level Subfleet orchestrator.
- Developers sharing a single `~/.config/subfleet/config.yaml` across Antigravity CLI, Codex CLI, and Claude Code orchestrators.
- Maintainers working on orchestrator client setup and hook adapters across `internal/controller/hook/*`, `internal/usecase/setup/*`, and `internal/infra/*`.

## Evidence

- `README.md` only documents manual `claude mcp add --transport stdio --scope local subfleet -- /absolute/path/to/subfleet mcp` for Claude Code, while Antigravity and Codex have `subfleet setup <client>`.
- `cmd/subfleet/setup.go`, `cmd/subfleet/hook.go`, and `internal/app/config.go` register only `antigravity` and `codex`.
- `internal/controller/hook/antigravity` and `internal/controller/hook/codex` import `internal/infra/antigravity` and `internal/infra/codex` solely for client and hook event string constants.

## Impact

- **HIGH** for Claude Code orchestrator users: manual MCP registration risks 30-minute `subagent_wait` timeouts and deferred tool loading, compaction or resume drops active workflow and child-session state, and Claude Code's built-in `Agent` tool competes with Subfleet delegation.
- **MEDIUM** for multi-client users: inability to declare `orchestrator.clients.claude` in a shared `config.yaml` prevents unified orchestrator management across all three clients.
- **LOW** for maintainers: duplicating client and hook identifiers across per-client `internal/infra/*` packages weakens Clean Architecture boundaries in `internal/controller/hook/*`.

## Current State

- `subfleet setup {antigravity,codex}` and `subfleet hook {antigravity,codex} <event>` provide automated MCP registration, hook installation, startup injection, fallback token capture, compaction/resume restoration, and managed orchestrator agent/profile files for Antigravity CLI and Codex CLI.
- Claude Code has only manual MCP registration instructions in `README.md` and no `orchestrator.clients.claude` decoder.
- Client and hook identifiers live in per-client `internal/infra/{antigravity,codex}/constants.go` files.

## Desired State

A user can configure `orchestrator.clients.claude` alongside `antigravity` and `codex` in one `config.yaml`, run `subfleet setup claude` (with `--dry-run`, `--config`, `--config-dir`, and `--uninstall`) to idempotently configure Claude Code's `.claude.json`, `settings.json` hooks, and an ownership-protected `agents/<agent_name>.md` agent that disables built-in `Agent`, launch orchestrator sessions with `claude --agent <agent_name>`, and rely on automatic startup injection, compaction/resume restoration, fallback token capture with built-in subagent filtering, and strict fail-open hook execution. Shared client and hook identifiers live in `internal/domain/client` so `internal/controller/hook/*` has zero `internal/infra/*` imports.

## Problem Boundary

Covered:
- Top-level Claude Code orchestrator setup, uninstall, dry-run, lifecycle hooks, managed agent generation, and `orchestrator.clients.claude` configuration decoding.
- Unifying orchestrator client names, `SubfleetServerKey`, and hook event constants into `internal/domain/client` across `antigravity`, `claude`, and `codex`.
- User, example, architecture, and roadmap documentation updates for Claude Code orchestrator support.

Not covered:
- Adding a delegated Claude Code subagent backend driver under `internal/infra/driver/`.
- Modifying Claude Code's `"agent"` setting in `settings.json` (plain `claude` retains its default behavior).
- Spawning the `claude` CLI during `subfleet setup claude`.

## Assumptions

No unverified assumptions remain; Claude Code `2.1.348` path resolution (`~/.claude.json` vs `$CLAUDE_CONFIG_DIR/.claude.json`), `mcpServers.subfleet` (`timeout`, `alwaysLoad`) parsing via `claude mcp get subfleet`, `settings.json` hook format, and `agents/<name>.md` frontmatter validation via `claude plugin validate` were verified directly against the installed CLI.

## Open Questions

No open questions.
