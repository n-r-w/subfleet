# Idea: Claude Code Orchestrator Integration

## Definitions

See [terms.md](terms.md) for feature-specific terminology and [docs/terms.md](../../../terms.md) for project-wide terms.

## Context and Problem

See [problem.md](problem.md).

## Goal

- Bring Claude Code to parity with Antigravity CLI and Codex CLI as a first-class managed Subfleet orchestrator (`subfleet setup claude`, `subfleet hook claude <event>`, and `orchestrator.clients.claude`).
- Automate `.claude.json` MCP registration, `settings.json` lifecycle hooks, and an ownership-protected `agents/<agent_name>.md` orchestrator agent that disables Claude Code's competing built-in `Agent` tool without modifying plain `claude` defaults.
- Unify orchestrator client, MCP server key, and hook event identifiers in `internal/domain/client` so `internal/controller/hook/*` has zero `internal/infra/*` dependencies.

## Affected Scenarios

- Configuring a shared `~/.config/subfleet/config.yaml` across Antigravity, Codex, and Claude Code orchestrators.
- Installing, previewing (`--dry-run`), re-running, and uninstalling (`--uninstall`) Claude Code integration via `subfleet setup claude` (with default paths, `CLAUDE_CONFIG_DIR`, or `--config-dir`).
- Launching Claude Code as a Subfleet orchestrator via `claude --agent <agent_name>`.
- Starting, clearing, forking, compacting, and resuming top-level Claude Code orchestrator sessions with automatic context injection and restoration.
- Capturing `orchestrator_token` on `PostToolUse` in main sessions while ignoring built-in Claude Code subagent tool calls (`agent_id != ""`).
- Handling delegated sessions (`SUBFLEET_SESSION_ID` set) and daemon-unreachable fail-open conditions.

## Scope and Non-Scope

In scope:
- Adding `orchestrator.clients.claude` decoding and strict validation in both `subfleet serve` and `subfleet setup claude`.
- Adding Claude Code Markdown agent rendering (`internal/infra/claude/definition.go`) with line-1 YAML frontmatter and `Agent` ensured in `disallowedTools`.
- Adding the `claude` setup use case and filesystem/JSON store (`subfleet setup claude`) supporting `--dry-run`, `--uninstall`, `--config-dir`, `--config`, and `CLAUDE_CONFIG_DIR`.
- Adding the `claude` hook adapter (`subfleet hook claude session-start` and `subfleet hook claude post-tool`).
- Unifying orchestrator client, MCP server key, and hook event constants into `internal/domain/client` across `antigravity`, `claude`, and `codex`.
- Updating user, example, architecture, and roadmap documentation (`README.md`, `docs/operation.md`, `docs/examples/config.full.yaml`, `docs/arch.md`, `docs/roadmap.md`).

Out of scope:
- Adding a delegated Claude Code subagent backend driver under `internal/infra/driver/`.
- Setting `"agent"` in `<config-dir>/settings.json` (which would change default `claude` sessions globally).
- Spawning the `claude` binary during `subfleet setup claude`.

## Requirements

### Functional Requirements

- [X] FRQ.01: Register `claude` under `orchestrator.clients.claude` in `app.OrchestratorClientDecoders()` so both `subfleet serve` and `subfleet setup claude` validate optional Claude Code settings and reject unknown keys:
  - `description`: optional non-empty string (default `"Subfleet orchestrator agent."`).
  - `tools`: optional `[]string` of allowed Claude Code tool names (trimmed, non-empty items).
  - `disallowed_tools`: optional `[]string` of disallowed Claude Code tool names (trimmed, non-empty items).
  - `model`: optional non-empty string.
  - `effort`: optional enum (`low` | `medium` | `high` | `xhigh` | `max`).
  - `permission_mode`: optional enum (`default` | `acceptEdits` | `auto` | `dontAsk` | `bypassPermissions` | `plan`).
  - Null or empty `claude:` blocks decode to defaults cleanly.
- [X] FRQ.02: `subfleet setup claude` resolves Claude Code paths matching Claude Code `2.1.348`:
  - When `--config-dir` is passed (highest precedence) or `CLAUDE_CONFIG_DIR` is set (with `~/` expansion): `.claude.json`, `settings.json`, and `agents/` all resolve inside `<config-dir>/`.
  - When neither is set: `settings.json` and `agents/` resolve under `~/.claude/`, while `.claude.json` resolves at `~/.claude.json`.
- [X] FRQ.03: `subfleet setup claude` idempotently registers `mcpServers.subfleet` in `.claude.json` with `{"type": "stdio", "command": "<binaryPath>", "args": ["mcp", "--managed-by-hooks"], "timeout": 3600000, "alwaysLoad": true}` while preserving all unrelated top-level keys and other MCP servers.
- [X] FRQ.04: `subfleet setup claude` idempotently registers Subfleet command hooks in `<config-dir>/settings.json` while preserving all unrelated settings, hook events, and non-Subfleet hook entries:
  - `hooks.SessionStart`: matcher omitted, `type: "command"`, `command: "<quotedBin> hook claude session-start --managed-by-hooks"`, `timeout: 10`.
  - `hooks.PostToolUse`: `matcher: "^mcp__subfleet__.*"`, `type: "command"`, `command: "<quotedBin> hook claude post-tool"`, `timeout: 10`.
- [X] FRQ.05: `subfleet setup claude` always creates or updates `<config-dir>/agents/<agent_name>.md` (default `subfleet.md`) with:
  - Opening `---` on line 1 (required by Claude Code) and YAML frontmatter (`name`, `description`, optional `tools`, `disallowedTools` always containing `"Agent"` deduplicated in first-seen order, optional `model`, `effort`, `permissionMode`).
  - Ownership marker `<!-- managed by subfleet setup; do not edit manually -->` on the line immediately after the closing `---`.
  - Optional body from shared `orchestrator.instructions` / `orchestrator.instructions_file`.
  - Pre-flight validation of `agent_name` (non-empty valid UTF-8, length `<= 256` bytes, not `.` or `..`, must not start with `-`, must not contain `:`, `/`, `\`, or whitespace, single path segment) and `os.Lstat` ownership check (refusing to overwrite or delete symlinks or foreign files lacking the ownership marker before mutating any file).
  - Never modifies `"agent"` in `settings.json`.
- [X] FRQ.06: `subfleet setup claude --dry-run` performs full pre-flight validation (binary path, client settings, `agent_name`, target file ownership, and JSON parsing) and prints planned actions (`create`, `update`, `remove`, `unchanged`) without creating or modifying any files.
- [X] FRQ.07: `subfleet setup claude --uninstall` validates `agent_name` and target agent ownership, removes `mcpServers.subfleet` from `.claude.json` (reporting `update` when modified, preserving unrelated keys), removes Subfleet hook entries from `settings.json` (reporting `update` when modified, preserving unrelated settings and third-party hooks), and removes all ownership-marked `agents/*.md` files (reporting `remove` per file, leaving foreign files and symlinks untouched).
- [X] FRQ.08: `subfleet hook claude session-start [--managed-by-hooks]` reads bounded stdin JSON (`session_id`, `cwd`, `source`):
  - `startup`, `clear`, `fork`: calls `Runner.SessionStart` and emits `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"..."}}` when non-empty.
  - `compact`, `resume`: calls `Runner.Restore` (`RequireCheckpoint: false`, `FallbackToSessionStart: true`) and emits the same `hookSpecificOutput` envelope when non-empty.
  - Unknown source, empty `session_id`, or empty reply emits `{}\n`.
  - Passes `BoundSession` (`SUBFLEET_SESSION_ID`) through `controller/hook` + `usecase/clienthook` so future delegated Claude Code subagents are isolated automatically.
- [X] FRQ.09: `subfleet hook claude post-tool` reads bounded stdin JSON (`session_id`, `agent_id`, `tool_name`, `tool_input`, `tool_response`), ignores invocations with empty `session_id`, non-empty `agent_id` (built-in Claude Code subagent), or `tool_name` without prefix `mcp__subfleet__`, extracts `orchestrator_token` from `[tool_input, tool_response]` for `mcp__subfleet__init` and `[tool_input]` for other `mcp__subfleet__*` tools, persists it via `Runner.RecordToken`, and returns `{}\n`.
- [X] FRQ.10: Unify orchestrator client names (`Antigravity`, `Claude`, `Codex`), `SubfleetServerKey`, and hook event constants (`EventSessionStart`, `EventPostTool`, `EventPreInvocation`) in `internal/domain/client`, removing duplicate constants from `internal/infra/{antigravity,codex}` and eliminating `internal/infra/*` imports from `internal/controller/hook/*` production code.
- [X] FRQ.11: Update user, example, architecture, and roadmap documentation (`README.md`, `docs/operation.md`, `docs/examples/config.full.yaml`, `docs/arch.md`, `docs/roadmap.md`) and add feature specification documents under `docs/specs/features/claude-orchestrator/`.

### Non-Functional Requirements

- [X] NRQ.01: Fail-open hooks: malformed stdin, unknown event or source, daemon unavailability or timeout (>2s), or internal errors write `{}\n` to stdout and exit with code `0`.
- [X] NRQ.02: Atomic file writes (`infrasetup.AtomicWriteFile`: temporary file in the same directory + `os.Rename`, preserving existing file mode or `0o600` default, directories `0o750`).
- [X] NRQ.03: Strict idempotency: running `subfleet setup claude` twice with unchanged inputs reports `unchanged` for all three targets and makes no file writes.
- [X] NRQ.04: Repository quality gates pass (`task fmt`, `task fix_dry_run`, `task lint`, `task check` with `-race`, `>= 88%` combined coverage, `ifaceguard`, `encoding/json/v2` only, and `task check` wall time within +10% of the pre-change baseline).

## Justification of Requirements

- `FRQ.01` closes `PRM.01` (`PRB.04`) by validating `orchestrator.clients.claude` alongside `antigravity` and `codex`.
- `FRQ.02`, `FRQ.03` close `PRM.01` (`PRB.01`) by automating `.claude.json` registration with `timeout: 3600000`, `alwaysLoad: true`, `--managed-by-hooks`, and accurate `CLAUDE_CONFIG_DIR` vs default `$HOME` path resolution.
- `FRQ.04`, `FRQ.08`, `FRQ.09`, `NRQ.01` close `PRM.01` (`PRB.02`) by automating `settings.json` hooks, startup injection, compaction/resume restoration, fallback token capture, and built-in subagent `agent_id` filtering.
- `FRQ.05`, `FRQ.06`, `FRQ.07`, `NRQ.02`, `NRQ.03` close `PRM.01` (`PRB.03`) by managing an ownership-protected `agents/<agent_name>.md` agent with line-1 `---` and `disallowedTools: [Agent]`, dry-run validation, and collateral-free uninstall.
- `FRQ.10` closes `PRM.02` by centralizing shared client and hook identifiers in `internal/domain/client`.
- `FRQ.11` keeps all user, example, architecture, and roadmap documentation aligned with the implemented behavior.
- `NRQ.04` enforces repository quality, Clean Architecture, and test performance invariants.

## Critical Scenarios

- SCN.01: **Multi-client config validation** (`FRQ.01`).
  - Actor: Operator running `subfleet serve` or `subfleet setup claude`.
  - Precondition: `config.yaml` defines `orchestrator.clients.{antigravity,codex,claude}` (including null/empty `claude:` blocks and full field coverage); also invalid `effort`, invalid `permission_mode`, empty `description`/`model`, or unknown keys.
  - Trigger: Load config via `app.LoadConfig` and `subfleet setup claude`.
  - Expected behavior: Valid configs load cleanly; invalid enum values, empty required-non-empty strings, or unknown keys fail validation.
- SCN.02: **Path resolution for default vs override** (`FRQ.02`).
  - Actor: Operator running `subfleet setup claude` with no flags (`CLAUDE_CONFIG_DIR` unset), with `CLAUDE_CONFIG_DIR` set, and with `--config-dir` set.
  - Precondition: Clean home and override directories.
  - Trigger: Run `subfleet setup claude`.
  - Expected behavior: Default mode writes `$HOME/.claude.json`, `$HOME/.claude/settings.json`, and `$HOME/.claude/agents/subfleet.md`; `CLAUDE_CONFIG_DIR` and `--config-dir` (taking precedence over `CLAUDE_CONFIG_DIR`) place all three under `<override>/`.
- SCN.03: **Clean install and idempotent re-run** (`FRQ.03`, `FRQ.04`, `FRQ.05`, `NRQ.02`, `NRQ.03`).
  - Actor: Operator running `subfleet setup claude`.
  - Precondition: Existing `.claude.json` (other top-level keys and MCP servers) and `settings.json` (unrelated settings and third-party hooks).
  - Trigger: Run `subfleet setup claude` twice with unchanged inputs.
  - Expected behavior: First run updates `.claude.json` (`timeout: 3600000`, `alwaysLoad: true`), updates `settings.json` (`SessionStart` + `PostToolUse` with `^mcp__subfleet__.*` matcher), and creates `agents/<agent_name>.md` (line-1 `---`, `disallowedTools` containing `Agent`, post-frontmatter ownership marker) while preserving unrelated data. Second run reports `unchanged` and leaves files byte-identical.
- SCN.04: **Dry-run and pre-flight protection** (`FRQ.05`, `FRQ.06`).
  - Actor: Operator running `subfleet setup claude --dry-run` or `subfleet setup claude`.
  - Precondition: Target `agents/<agent_name>.md` lacks ownership marker (or is a symlink), or `agent_name` violates Claude Code rules (e.g., `-bad`, `bad:name`, whitespace, `>256` bytes).
  - Trigger: Run setup with or without `--dry-run`.
  - Expected behavior: Fails during pre-flight with non-zero exit code before touching `.claude.json` or `settings.json`; valid `--dry-run` prints planned actions without creating or modifying files.
- SCN.05: **Uninstall preserving unrelated config and foreign files** (`FRQ.07`, `NRQ.02`).
  - Actor: Operator running `subfleet setup claude --uninstall`.
  - Precondition: Subfleet is installed alongside other MCP servers, unrelated settings, third-party hooks, and a user-authored `agents/custom.md` without the ownership marker.
  - Trigger: Run `subfleet setup claude --uninstall`.
  - Expected behavior: Removes `mcpServers.subfleet` (`update`), removes Subfleet hook entries (`update`), deletes only ownership-marked `agents/*.md` files (`remove`), and preserves all unrelated keys, third-party hooks, and user-authored agent files.
- SCN.06: **SessionStart lifecycle and compaction/resume fallback** (`FRQ.08`, `NRQ.01`).
  - Actor: Top-level Claude Code session (`SUBFLEET_SESSION_ID` unset).
  - Precondition: Subfleet daemon is running.
  - Trigger: Invoke `subfleet hook claude session-start --managed-by-hooks` with `source` values `startup`, `clear`, `fork`, `compact`, `resume`, and an unknown source.
  - Expected behavior: `startup`/`clear`/`fork` call `SessionStart` and return `hookSpecificOutput.additionalContext`; `compact`/`resume` call `Restore` with fallback to `SessionStart` when no token is saved or restore is empty; unknown source returns `{}\n`.
- SCN.07: **PostToolUse token capture and `agent_id` subagent filtering** (`FRQ.09`, `NRQ.01`).
  - Actor: Claude Code main session and built-in Claude Code subagent.
  - Precondition: Hook state store is writable.
  - Trigger: Invoke `subfleet hook claude post-tool` with `mcp__subfleet__init` (token in `tool_response`), another `mcp__subfleet__*` tool (token in `tool_input`), a non-Subfleet tool, and a `mcp__subfleet__*` tool with non-empty `agent_id`.
  - Expected behavior: Main-session `mcp__subfleet__*` `tool_input` and `mcp__subfleet__init` `tool_response` persist `orchestrator_token`; non-Subfleet tools and events with `agent_id != ""` are ignored; all return `{}\n`.
- SCN.08: **Delegated session forwarding and daemon-unreachable fail-open** (`FRQ.08`, `NRQ.01`).
  - Actor: Claude Code with `SUBFLEET_SESSION_ID` set, and Claude Code with daemon stopped.
  - Trigger: Invoke `subfleet hook claude session-start` and `post-tool`.
  - Expected behavior: `SUBFLEET_SESSION_ID` is forwarded as `BoundSession` to `usecase/clienthook`; unreachable daemon or malformed stdin returns `{}\n` with exit code `0`.
- SCN.09: **Empirical Claude Code CLI compatibility** (`FRQ.02`, `FRQ.03`, `FRQ.05`).
  - Actor: Operator verifying generated artifacts with local Claude Code `2.1.348`.
  - Trigger: Run `subfleet setup claude --config-dir <tmp>` and validate with `CLAUDE_CONFIG_DIR=<tmp> claude mcp get subfleet` and `claude plugin validate`.
  - Expected behavior: Claude Code recognizes the `subfleet` stdio MCP registration and validates the rendered agent Markdown file cleanly.
- `FRQ.10`, `FRQ.11`, `NRQ.04`: verified by `ifaceguard` / `task lint`, `go test -race` across unit/integration suites (including `docs/examples/config.full.yaml`), and `task check`.

## Open Questions

No open questions.

## Technical Supplement

None; technical design details are documented in [solution.md](solution.md).

## References

- [problem.md](problem.md) - Problem statement.
- [terms.md](terms.md) - Feature terminology.
- [solution.md](solution.md) - Technical solution.
- [plan.md](plan.md) - Delivery plan.
