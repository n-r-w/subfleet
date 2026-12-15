# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `orchestrator`, `backend`, `driver`, `subagent`, `session`, `stdio bridge`), see `docs/terms.md`. For feature-specific terms (`orchestrator client`, `delegated session`, `hook trust`, `profile config`, `CODEX_HOME`, `client-scoped orchestrator config`), see [terms.md](terms.md).

## Context

Subfleet runs as a local MCP daemon that manages heterogeneous CLI coding subagents and portable workflows. It already supports Codex CLI as a delegated subagent backend and supports Antigravity CLI as a managed orchestrator client via `subfleet setup antigravity` and `subfleet hook antigravity <event>`. Users who operate Codex CLI as their top-level orchestrator currently have no managed setup command, no lifecycle hook integration, and no isolated place in `config.yaml` to configure client-specific orchestrator settings alongside Antigravity.

## Observed Problem

- PRM.01: Users who run Codex CLI as a top-level Subfleet orchestrator have no automated setup, hook lifecycle integration, or managed orchestrator profile, making Codex orchestration manual, error-prone, and fragile across context compaction and session resume.
  - PRB.01: Manual MCP registration and timeout/environment misconfiguration. Users must hand-edit `$CODEX_HOME/config.toml` to register `[mcp_servers.subfleet]`. Omitting `env_vars = ["SUBFLEET_SESSION_ID"]` breaks delegated session binding for Codex subagents, and omitting a sufficiently large `tool_timeout_sec` causes long-running `subagent_wait` calls to time out.
  - PRB.02: No automated startup injection or compaction/resume restoration. Without managed `SessionStart` and `PostToolUse` hooks in `$CODEX_HOME/hooks.json` and matching trust entries in `$CODEX_HOME/config.toml` (`[hooks.state]`), every Codex orchestrator session must manually call `init`, loses active workflow and subagent state after context compaction or session resume, and cannot execute hooks without manual approval prompts.
  - PRB.03: No isolated orchestrator profile to deliver instructions and suppress competing built-in subagent tools. Placing orchestrator instructions in `~/.codex/AGENTS.md` leaks them into delegated Codex subagents, while running Codex without a managed profile leaves Codex's built-in multi-agent tools enabled alongside Subfleet's delegation tools.

- PRM.02: Shared `config.yaml` mixes client-agnostic orchestrator settings with Antigravity-specific settings (`description`, `tools`) at the top level of `orchestrator:`, preventing users from configuring multiple orchestrator clients cleanly in one configuration file.
  - PRB.04: Semantic conflict across orchestrator clients. Antigravity built-in tool names under `orchestrator.tools` have no meaning in Codex CLI, while Codex profile settings (`sandbox_mode`, `approval_policy`, `web_search`, `shell_tool`) have no meaning in Antigravity CLI. Sharing one `config.yaml` across both clients either forces silent ignoring of incompatible keys or blocks one client from loading the file.

- PRM.03: Existing Antigravity setup documentation in `docs/operation.md` has drifted from implemented behavior, omitting `--config` and inaccurately stating that `subfleet setup antigravity` leaves `agents/` untouched.

## Affected Audience

- Developers using Codex CLI as their primary top-level Subfleet orchestrator.
- Developers sharing a single `~/.config/subfleet/config.yaml` across both Antigravity CLI and Codex CLI orchestrators.
- Operators relying on `docs/operation.md` and `README.md` to configure and uninstall orchestrator clients.

## Evidence

- `README.md` only documents manual `[mcp_servers.subfleet]` TOML editing for Codex CLI and provides `subfleet setup` exclusively for Antigravity.
- `cmd/subfleet/setup.go` and `cmd/subfleet/hook.go` register only the `antigravity` adapter.
- `internal/config/orchestrator_agent.go` parses `description` and `tools` directly at the root of `orchestrator:`.
- `docs/operation.md` states under `Antigravity setup and hooks` that `subfleet setup antigravity` leaves `agents/` untouched and omits `--config`, contradicting `README.md` and `internal/controller/setup/antigravity/setup_agent.go`.

## Impact

- **HIGH** for Codex orchestrator users: manual configuration frequently misses `SUBFLEET_SESSION_ID` forwarding or tool timeouts, and compaction or session resume drops active workflow and child-session context.
- **MEDIUM** for multi-client users: inability to express Antigravity and Codex orchestrator settings cleanly in a shared `config.yaml` causes configuration friction and validation conflicts.
- **LOW** for documentation readers: inaccurate Antigravity setup and uninstall documentation in `docs/operation.md` misleads operators about managed agent files.

## Current State

- `subfleet setup antigravity` and `subfleet hook antigravity <event>` provide automated MCP registration, hook installation, startup injection, fallback token capture, compaction restoration, and managed orchestrator agent files for Antigravity CLI.
- Codex CLI is supported only as a delegated subagent backend (`backends.<name>.type: codex`), with manual MCP setup instructions in `README.md` and `docs/operation.md`.
- `orchestrator:` in `config.yaml` places Antigravity-specific `description` and `tools` directly beside shared `agent_name`, `instructions`, and `instructions_file`.

## Desired State

A user can configure shared and client-specific orchestrator settings cleanly under `orchestrator:` and `orchestrator.clients.<client>` in one `config.yaml`, run `subfleet setup codex` (with `--dry-run`, `--config`, `--config-dir`, and `--uninstall`) to idempotently configure Codex CLI MCP registration, trusted lifecycle hooks, and an ownership-protected orchestrator profile, and rely on automatic startup injection, compaction/resume restoration, fallback token capture, and delegated subagent isolation across Codex sessions.

## Problem Boundary

Covered:
- Top-level Codex CLI orchestrator setup, uninstall, dry-run, lifecycle hooks, and managed profile generation.
- Separation of shared and client-specific orchestrator configuration in `config.yaml` for Antigravity and Codex.
- User and architecture documentation alignment for both Antigravity and Codex orchestrator setup.

Not covered:
- Changing delegated Codex subagent execution semantics in the Codex backend driver.
- Supporting deprecated legacy `[profiles.<name>]` tables inside `config.toml`.
- Adding new daemon-side workflow or `Stop`-blocking hook semantics.

## Assumptions

No unverified assumptions remain; Codex CLI `0.177.4` hook schemas, `hooks/list` and `config/batchWrite` RPC behavior, and `<name>.config.toml` profile layering were verified directly against the installed CLI.

## Open Questions

No open questions.
