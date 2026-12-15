# Idea: Codex CLI Orchestrator Integration and Client-Scoped Orchestrator Config

## Definitions

See [terms.md](terms.md) for feature-specific terminology and `docs/terms.md` for project-wide terms.

## Context and Problem

See [problem.md](problem.md).

## Goal

- Bring Codex CLI to parity with Antigravity CLI as a first-class managed Subfleet orchestrator (`subfleet setup codex` and `subfleet hook codex <event>`).
- Separate shared orchestrator settings from client-specific settings under `orchestrator.clients.<client>` in `config.yaml` with strict validation across both `subfleet serve` and `subfleet setup <client>`.
- Preserve existing Codex user configuration, third-party hooks, and delegated Codex subagent isolation while keeping all documentation accurate.

## Affected Scenarios

- Configuring a shared `~/.config/subfleet/config.yaml` for Antigravity and Codex orchestrators.
- Installing, previewing (`--dry-run`), re-running, and uninstalling (`--uninstall`) Codex CLI integration via `subfleet setup codex`.
- Starting, clearing, forking, compacting, and resuming top-level Codex orchestrator sessions with automatic context injection and restoration.
- Capturing `orchestrator_token` on `PostToolUse` when the daemon was unavailable at startup.
- Running delegated Codex subagents (`SUBFLEET_SESSION_ID` set) under the same global `$CODEX_HOME/hooks.json`.

## Scope and Non-Scope

In scope:
- Redesigning `orchestrator:` in `config.yaml` into shared root fields plus strictly validated `orchestrator.clients.<client>` subsections (`antigravity`, `codex`), and migrating Antigravity setup to the new contract.
- Adding the `codex` setup adapter (`subfleet setup codex`) with `--dry-run`, `--uninstall`, `--config-dir`, and `--config`.
- Adding the `codex` hook adapter (`subfleet hook codex session-start` and `subfleet hook codex post-tool`).
- Updating user, example, architecture, and roadmap documentation (including fixing existing Antigravity drift in `docs/operation.md`).

Out of scope:
- Changing delegated Codex subagent execution semantics in `internal/driver/codex`.
- Supporting deprecated legacy `[profiles.<name>]` sections in `$CODEX_HOME/config.toml`.
- Implementing `Stop` blocking or new daemon-side workflow/hook semantics beyond existing `/api/v1/hooks/{session-start,restore}` endpoints.
- Preserving backwards compatibility with legacy top-level `orchestrator.tools` and `orchestrator.description`.

## Requirements

### Functional Requirements

- [X] FRQ.01: Redesign `orchestrator:` in `config.yaml` into shared root fields (`agents`/`workflows` permissions, `agent_name`, `instructions`, `instructions_file`) and strictly validated client-specific subsections under `orchestrator.clients.<client>` (no per-client overrides of `agent_name`, `instructions`, or `instructions_file`):
  - `orchestrator.clients.antigravity`: optional `description` (non-empty string, default `"Subfleet orchestrator agent."`) and `tools` (`[]string`).
  - `orchestrator.clients.codex`: optional `sandbox_mode` (`read-only` | `workspace-write` | `danger-full-access`), `approval_policy` (`untrusted` | `on-request` | `never`), `web_search` (`disabled` | `cached` | `live`), and `shell_tool` (`bool`).
  - Both `subfleet serve` and `subfleet setup <client>` reject unknown client names under `orchestrator.clients` and unknown keys inside any client block (including legacy top-level `orchestrator.description` and `orchestrator.tools`).
- [X] FRQ.02: `subfleet setup codex` registers `[mcp_servers.subfleet]` in global `$CODEX_HOME/config.toml` with the resolved `subfleet` binary path, `args = ["mcp", "--managed-by-hooks"]`, `env_vars = ["SUBFLEET_SESSION_ID"]`, and `tool_timeout_sec = 3600`, preserving unrelated TOML sections and comments.
- [X] FRQ.03: `subfleet setup codex` idempotently registers global Subfleet command hooks in `$CODEX_HOME/hooks.json` while preserving all non-Subfleet entries:
  - `SessionStart`: `<quoted-subfleet> hook codex session-start --managed-by-hooks`, `type: "command"`, `timeout: 10`, `additionalContextLimit: 0`.
  - `PostToolUse`: `matcher: "^mcp__subfleet__"`, `<quoted-subfleet> hook codex post-tool`, `type: "command"`, `timeout: 10`.
- [X] FRQ.04: `subfleet setup codex` registers hook trust (`[hooks.state."<key>"]` with `enabled = true` and `trusted_hash = "<currentHash>"`) via `codex app-server --stdio` (`hooks/list` + `config/batchWrite`) so Codex executes Subfleet hooks without manual approval prompts.
- [X] FRQ.05: `subfleet setup codex` always creates or updates `$CODEX_HOME/<agent_name>.config.toml` (default `subfleet.config.toml`) with ownership marker `# managed by subfleet setup; do not edit manually`, `[agents]\nenabled = false`, optional `developer_instructions` (when shared `instructions` / `instructions_file` resolve to non-empty text), and any optional Codex profile keys configured in `orchestrator.clients.codex` (`sandbox_mode`, `approval_policy`, `web_search`, `[features]\nshell_tool = ...`). It validates `agent_name` against Codex `--profile` rules (`^[A-Za-z0-9_-]+$`, rejecting dots, whitespace, and path separators) and refuses to overwrite or delete any file lacking the ownership marker (checked via `os.Lstat` before mutating any files).
- [X] FRQ.06: `subfleet setup codex --dry-run` validates inputs, `agent_name`, ownership markers, and `codex app-server` reachability, and prints planned actions (`create`, `update`, `remove`, `unchanged`) without modifying any files or invoking mutating RPCs.
- [X] FRQ.07: `subfleet setup codex --uninstall` removes `[mcp_servers.subfleet]`, Subfleet hook entries from `hooks.json`, Subfleet `[hooks.state]` entries from `config.toml`, and all ownership-marked `$CODEX_HOME/*.config.toml` files (validating the target profile first and skipping `config.toml`). When removing a non-last Subfleet hook shifts indices of subsequent third-party hooks, `--uninstall` re-keys those shifted third-party `[hooks.state."..."]` entries via before/after `hooks/list` + `config/batchWrite`, preserving their original `enabled` and `trusted_hash`.
- [X] FRQ.08: `subfleet setup codex` accepts `--config-dir` (defaulting to `$CODEX_HOME`, then `~/.codex`, with `~/` expansion) and `--config` (matching `subfleet setup antigravity`).
- [X] FRQ.09: `subfleet hook codex session-start [--managed-by-hooks]` reads Codex stdin JSON (`session_id`, `cwd`, `source`):
  - `startup`, `clear`, `fork`: calls `Daemon.SessionStart`, saves the returned token in `StateStore`, and formats via `FormatSessionStart`.
  - `compact`, `resume`: loads the token from `StateStore`, calls `Daemon.Restore`, and formats via `FormatRestore`. For top-level sessions (`SUBFLEET_SESSION_ID` unset), if no token is saved or `Daemon.Restore` returns empty, it falls back to `Daemon.SessionStart`, saves the new token in `StateStore`, and formats via `FormatSessionStart`.
  - Returns `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"..."}}` when non-empty, else `{}\n`.
- [X] FRQ.10: `subfleet hook codex post-tool` matches `tool_name` with prefix `mcp__subfleet__`, recursively extracts `orchestrator_token` from `tool_input` (for all `mcp__subfleet__*` tools) and from `tool_response` (including JSON-encoded strings inside MCP `CallToolResult.content[].text`, only for `mcp__subfleet__init`), updates `StateStore` for `session_id`, and returns `{}\n`.
- [X] FRQ.11: Delegated Codex subagents (`SUBFLEET_SESSION_ID` set) pass `BoundSession` to `Daemon.SessionStart` / `Daemon.Restore` so leaf roles receive `{}\n` and orchestrating subagents receive only their permitted catalogs and child token without duplicating `initial_workflow`.
- [X] FRQ.12: Update user, example, architecture, and roadmap documentation (`README.md`, `docs/operation.md` including fixing existing Antigravity drift, `docs/examples/config.full.yaml`, `docs/arch.md`, `docs/roadmap.md`).

### Non-Functional Requirements

- [X] NRQ.01: Fail-open hooks: malformed stdin, unknown event or source, daemon unavailability or timeout (>2s), or internal errors write `{}\n` to stdout and exit with code `0`.
- [X] NRQ.02: Atomic file writes (temporary file in the same directory + `os.Rename`) with preserved permissions or `0o600` default (directories `0o750`).
- [X] NRQ.03: Strict idempotency: running `subfleet setup codex` twice with unchanged inputs reports `unchanged` and makes no file modifications or `config/batchWrite` calls.
- [X] NRQ.04: Repository quality gates pass (`task fmt`, `task fix_dry_run`, `task lint`, `task check` with `-race`, `>= 88%` combined coverage, `ifaceguard`, `nilness`, `govulncheck`, `encoding/json/v2` only, and `task check` wall time within +10% of the pre-change baseline).

## Justification of Requirements

- `FRQ.01` closes `PRM.02` (`PRB.04`) by isolating Antigravity and Codex client settings under `orchestrator.clients.<client>`.
- `FRQ.02`, `FRQ.08` close `PRM.01` (`PRB.01`) by automating `[mcp_servers.subfleet]` registration with `env_vars = ["SUBFLEET_SESSION_ID"]` and `tool_timeout_sec = 3600`.
- `FRQ.03`, `FRQ.04`, `FRQ.09`, `FRQ.10`, `FRQ.11`, `NRQ.01` close `PRM.01` (`PRB.02`) by automating trusted lifecycle hooks, startup injection, compaction/resume restoration, fallback token capture, and delegated subagent isolation.
- `FRQ.05`, `FRQ.06`, `FRQ.07`, `NRQ.02`, `NRQ.03` close `PRM.01` (`PRB.03`) by managing an ownership-protected Codex orchestrator profile with `[agents] enabled = false`, dry-run validation, and collateral-free uninstall.
- `FRQ.12` closes `PRM.03` and keeps all user and architecture documentation aligned with the new behavior.
- `NRQ.04` enforces repository quality and performance invariants across the new code.

## Critical Scenarios

- SCN.01: **Shared multi-client config validation** (`FRQ.01`).
  - Actor: Operator running `subfleet serve`, `subfleet setup antigravity`, or `subfleet setup codex`.
  - Precondition: `config.yaml` defines shared `orchestrator.{agent_name,instructions,instructions_file}` alongside `orchestrator.clients.antigravity` and `orchestrator.clients.codex`.
  - Trigger: Load configuration in `subfleet serve` and run both setup commands; also test loading a config with an unknown client name or legacy top-level `orchestrator.tools` / `orchestrator.description`.
  - Expected behavior: Valid dual-client config loads cleanly in all three commands; unknown client names, unknown client keys, and legacy top-level keys fail validation.
- SCN.02: **Clean install and idempotent re-run** (`FRQ.02`, `FRQ.03`, `FRQ.04`, `FRQ.05`, `FRQ.08`, `NRQ.02`, `NRQ.03`).
  - Actor: Operator running `subfleet setup codex`.
  - Precondition: `$CODEX_HOME` contains existing `config.toml` (comments, `[projects.*]`, third-party `[hooks.state.*]`) and `hooks.json` (third-party hooks).
  - Trigger: Run `subfleet setup codex` twice with unchanged inputs.
  - Expected behavior: First run updates/creates files with `tool_timeout_sec = 3600`, `additionalContextLimit: 0`, `matcher: "^mcp__subfleet__"`, `timeout: 10`, trusted Subfleet hooks, and ownership-marked `<agent_name>.config.toml`, preserving comments and third-party entries. Second run reports `unchanged`, issues no `config/batchWrite`, and leaves files byte-identical.
- SCN.03: **Uninstall with third-party hook index re-keying** (`FRQ.07`, `NRQ.02`).
  - Actor: Operator running `subfleet setup codex --uninstall`.
  - Precondition: Subfleet is installed alongside a third-party hook placed after Subfleet's hook in `hooks.json` with a persisted `[hooks.state."..."]` entry.
  - Trigger: Run `subfleet setup codex --uninstall`.
  - Expected behavior: Removes `[mcp_servers.subfleet]`, Subfleet hooks, Subfleet `[hooks.state]` entries, and all ownership-marked `*.config.toml` profiles; re-keys the shifted third-party `[hooks.state]` entry to its new canonical key while preserving `enabled` and `trusted_hash`.
- SCN.04: **Foreign profile protection and invalid profile name pre-flight** (`FRQ.05`, `FRQ.06`).
  - Actor: Operator running `subfleet setup codex --dry-run` or `subfleet setup codex`.
  - Precondition: `$CODEX_HOME/<agent_name>.config.toml` exists without the ownership marker (or is a symlink), or `orchestrator.agent_name` contains an invalid Codex profile character (for example, `my.agent`).
  - Trigger: Run setup with or without `--dry-run`.
  - Expected behavior: Fails during pre-flight with a non-zero exit code before touching `config.toml` or `hooks.json`.
- SCN.05: **Top-level startup, compaction/resume, and empty-restore fallback** (`FRQ.09`, `NRQ.01`).
  - Actor: Top-level Codex CLI (`SUBFLEET_SESSION_ID` unset).
  - Precondition: Subfleet daemon is running and hooks are installed.
  - Trigger: Invoke `subfleet hook codex session-start --managed-by-hooks` with `source: "startup"`, `"clear"`, `"fork"`, then `"compact"` / `"resume"` (both with a saved token and with a missing or stale token).
  - Expected behavior: `startup`/`clear`/`fork` call `Daemon.SessionStart`, persist token, and return `<subfleet>` in `hookSpecificOutput.additionalContext`. `compact`/`resume` call `Daemon.Restore` with the saved token and return `<subfleet_restored>`; when no token is saved or restore returns empty for a top-level session, it falls back to `Daemon.SessionStart` and persists the new token.
- SCN.06: **Fallback token capture on PostToolUse** (`FRQ.10`, `NRQ.01`).
  - Actor: Codex CLI.
  - Precondition: Daemon was unavailable at `SessionStart` and became available before a Subfleet MCP tool call.
  - Trigger: Invoke `subfleet hook codex post-tool` with `mcp__subfleet__init` (token in `tool_response.content[].text` JSON), another `mcp__subfleet__*` tool (token in `tool_input`), and a non-Subfleet tool.
  - Expected behavior: Persists `orchestrator_token` for `session_id` from `mcp__subfleet__*` `tool_input` and `mcp__subfleet__init` `tool_response`, ignores non-Subfleet tools, and returns `{}\n`.
- SCN.07: **Delegated Codex subagent isolation** (`FRQ.11`, `NRQ.01`).
  - Actor: Codex CLI spawned by Subfleet (`SUBFLEET_SESSION_ID` set).
  - Precondition: Global `$CODEX_HOME/hooks.json` contains Subfleet hooks.
  - Trigger: Delegated Codex session triggers `SessionStart`.
  - Expected behavior: Hook passes `SUBFLEET_SESSION_ID` to `Daemon.SessionStart`. Leaf subagent receives `{}\n`; orchestrating subagent receives only its permitted catalogs and child token without duplicating `initial_workflow`.
- SCN.08: **Daemon unreachable fail-open** (`NRQ.01`).
  - Actor: Codex CLI.
  - Precondition: Subfleet daemon is stopped or unreachable.
  - Trigger: Invoke `subfleet hook codex session-start` or `post-tool`.
  - Expected behavior: Returns `{}\n` with exit code `0` within the 2-second timeout.
- `FRQ.12`: no automated runtime scenario; verified by parsing `docs/examples/config.full.yaml` with the configuration loader and reviewing updated documentation against implemented code.
- `NRQ.04`: verified by running the repository quality gates (`task fmt`, `task fix_dry_run`, `task lint`, `task check`).

## Open Questions

No open questions.

## Technical Supplement

None; technical design details are documented in [solution.md](solution.md).

## References

- [problem.md](problem.md) - Problem statement.
- [terms.md](terms.md) - Feature terminology.
- [solution.md](solution.md) - Technical solution.
- [plan.md](plan.md) - Delivery plan.
