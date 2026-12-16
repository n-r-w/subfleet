# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `orchestrator`, `backend`, `driver`, `subagent`, `session`, `stdio bridge`), see [docs/terms.md](../../../terms.md). For feature-specific terms (`orchestrator client`, `delegated session`, `Pi agent config directory`, `managed extension`, `opt-in activation flag`, `MCP direct exposure`, `compaction retry`, `client-scoped orchestrator config`), see [terms.md](terms.md).

## Context

Subfleet runs as a local MCP daemon that manages heterogeneous CLI coding subagents and portable workflows. It already supports Antigravity CLI and Codex CLI as managed top-level orchestrator clients via `subfleet setup <client>` and `subfleet hook <client> <event>`, and already supports Pi CLI (`@earendil-works/pi-coding-agent` 1.10.0) as a delegated subagent backend (`internal/infra/driver/pi/`). Users who operate vanilla Pi CLI 1.10.0 as their top-level orchestrator currently have no managed setup command, no lifecycle hook integration, and no `orchestrator.clients.pi` configuration block.

## Observed Problem

- PRM.01: Users who run Pi CLI 1.10.0 as a top-level Subfleet orchestrator have no automated setup, lifecycle hook integration, or isolated orchestrator activation mode, making Pi orchestration manual, error-prone, and fragile across session startup, compaction, and resume.
  - PRB.01: Manual MCP registration and incompatible Pi defaults. Users must hand-edit `<agent-dir>/mcp.json` to register `mcpServers.subfleet`. Pi's default MCP `exposure` is `"codemode"` rather than `"direct"`, which hides `mcp__subfleet__*` tools behind `codemode` instead of declaring them directly to the orchestrator model, and Pi's default MCP tool timeout is `60` seconds, causing long-running `subagent_wait` calls to time out.
  - PRB.02: No automated startup injection, compaction/resume restoration, or fallback token capture. Pi 1.10.0 has no shell `hooks.json` mechanism and does not inject full MCP `initialize` `instructions` into the system prompt for `direct` servers. Without a managed Pi TypeScript extension bridging Pi's extension lifecycle events (`session_start`, `session_compact`, `before_agent_start`, `context`, `agent_end`, `tool_result`) to `subfleet hook pi <event>`, every Pi orchestrator session must manually call `init`, loses active workflow and subagent state after context compaction (including overflow auto-compaction retries) or session resume, and cannot recover `orchestrator_token` if the daemon was unavailable at startup.
  - PRB.03: No isolated opt-in orchestrator mode or client-scoped tool/prompt control. Placing orchestrator instructions in `<agent-dir>/AGENTS.md` or `<agent-dir>/APPEND_SYSTEM.md` leaks them into plain non-orchestrator `pi` sessions and delegated `pi` subagents sharing the same agent config directory. Conversely, vanilla Pi has no built-in mechanism to activate orchestrator instructions and client-scoped tool filtering (`tools`, `exclude_tools`, `replace_system_prompt`) only on explicit opt-in (`pi --<agent_name>`) while keeping delegated subagents (`SUBFLEET_SESSION_ID` set) isolated.

## Affected Audience

- Developers using vanilla Pi CLI 1.10.0 as their primary top-level Subfleet orchestrator.
- Developers sharing one `~/.config/subfleet/config.yaml` across Antigravity CLI, Codex CLI, and Pi CLI orchestrators.
- Developers running plain `pi` sessions or delegated `pi` subagents who must not inherit top-level orchestrator instructions or tool restrictions unintentionally.

## Evidence

- `cmd/subfleet/setup.go` and `cmd/subfleet/hook.go` register only `antigravity` and `codex` adapters; `internal/app/config.go` registers client decoders only for `antigravity` and `codex`.
- Pi 1.10.0 (`@earendil-works/pi-coding-agent`) defaults MCP servers in `mcp.json` to `exposure: "codemode"` and `timeout: 60` seconds, omits full MCP `initialize` `instructions` from the system prompt for `direct` servers, provides no shell hook runner, and shares `<agent-dir>/AGENTS.md` across all sessions using that config directory.
- `README.md`, `docs/operation.md`, `docs/arch.md`, `docs/roadmap.md`, and `docs/examples/config.full.yaml` document managed orchestrator setup only for Antigravity and Codex.

## Impact

- **HIGH** for Pi orchestrator users: manual `mcp.json` editing frequently misses `exposure: "direct"` or a sufficient `timeout`, and compaction or resume drops active workflow and child-session context.
- **MEDIUM** for multi-client users: inability to express `orchestrator.clients.pi` settings alongside `antigravity` and `codex` in `config.yaml` prevents unified configuration.

## Current State

- `subfleet setup` and `subfleet hook` support `antigravity` and `codex`.
- Pi CLI is supported only as a delegated subagent backend (`backends.<name>.type: pi`), with no managed top-level orchestrator setup, hook adapter, or `orchestrator.clients.pi` decoder.

## Desired State

A user can configure optional Pi settings (`tools`, `exclude_tools`, `replace_system_prompt`) under `orchestrator.clients.pi` in `config.yaml`, run `subfleet setup pi` (with `--dry-run`, `--config`, `--config-dir`, and `--uninstall`) to idempotently configure `<config-dir>/mcp.json` and an ownership-protected `<config-dir>/extensions/subfleet.ts`, launch top-level orchestrator sessions with `pi --subfleet` (or `--<agent_name>`), and rely on automatic startup injection, compaction/resume restoration, fallback token capture, tool filtering, and delegated subagent isolation across all Pi run modes.

## Problem Boundary

Covered:
- Top-level vanilla Pi CLI 1.10.0 orchestrator setup, uninstall, dry-run, lifecycle hooks, and managed extension generation.
- Client-scoped `orchestrator.clients.pi` configuration decoding and validation.
- User, example, architecture, and roadmap documentation updates for Pi orchestrator support.

Not covered:
- Changing delegated Pi subagent execution semantics in `internal/infra/driver/pi/`.
- Assumptions about or integration with third-party Pi extensions or suites (such as `pi-agent-suite` or `agents/` directories).
- Adding new daemon-side workflow or hook endpoints beyond existing session-start, restore, and token-recording semantics.

## Assumptions

No unverified assumptions remain; Pi CLI `1.10.0` (`@earendil-works/pi-coding-agent`) CLI flag parsing, `mcp.json` schema/runtime behavior, `before_agent_start` / `systemPromptOptions`, `session_start` / `session_compact` / `tool_result` lifecycle timing, and `jiti` TypeScript extension loading were verified directly against the installed `1.10.0` package.

## Open Questions

No open questions.
