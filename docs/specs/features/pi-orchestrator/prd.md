# Idea: Pi CLI Orchestrator Integration

## Definitions

See [terms.md](terms.md) for feature-specific terminology and [docs/terms.md](../../../terms.md) for project-wide terms.

## Context and Problem

See [problem.md](problem.md).

## Goal

- Bring vanilla Pi CLI 1.10.0 (`@earendil-works/pi-coding-agent`) to parity with Antigravity CLI and Codex CLI as a first-class managed Subfleet orchestrator (`subfleet setup pi` and `subfleet hook pi <event>`).
- Add strictly validated `orchestrator.clients.pi` configuration (`tools`, `exclude_tools`, `replace_system_prompt`) in `config.yaml`.
- Preserve plain `pi` usability, existing `mcp.json` entries, ownership-protected extension files, and strict isolation of delegated `pi` subagents across all Pi run modes.

## Affected Scenarios

- Configuring `orchestrator.clients.pi` alongside existing clients in `~/.config/subfleet/config.yaml`.
- Installing, previewing (`--dry-run`), re-running, and uninstalling (`--uninstall`) Pi CLI integration via `subfleet setup pi`.
- Running plain `pi` (without `--<agent_name>`) with Subfleet MCP and lifecycle hooks active, versus launching an orchestrator session with `pi --<agent_name>` (default `pi --subfleet`).
- Starting, reloading (`/reload`), forking, compacting (including overflow auto-compaction retries), and resuming top-level Pi orchestrator sessions with automatic context injection and restoration.
- Capturing `orchestrator_token` on `tool_result` when the daemon was unavailable at startup.
- Running delegated Pi subagents (`SUBFLEET_SESSION_ID` set) across `tui`, `rpc`, `json`, and `print` modes under the same `<config-dir>`.

## Scope and Non-Scope

In scope:
- Adding `orchestrator.clients.pi` config decoding (`tools`, `exclude_tools`, `replace_system_prompt`) with strict unknown-key validation.
- Adding the `pi` setup usecase and infrastructure adapter (`subfleet setup pi`) with `--dry-run`, `--uninstall`, `--config-dir`, and `--config`.
- Generating the managed TypeScript extension at `<config-dir>/extensions/subfleet.ts` with zero third-party extension assumptions.
- Adding the `pi` hook controller adapter (`subfleet hook pi {session-start,compact,post-tool}`).
- Updating user, example, architecture, and roadmap documentation (`README.md`, `docs/operation.md`, `docs/examples/config.full.yaml`, `docs/arch.md`, `docs/roadmap.md`).

Out of scope:
- Modifying `internal/infra/driver/pi/` or delegated Pi subagent execution semantics.
- Supporting or assuming third-party Pi extensions (such as `pi-agent-suite` or `agents/` directories).
- Adding new daemon-side workflow or hook endpoints beyond existing session-start, restore, and token-recording semantics.

## Requirements

### Functional Requirements

- [X] FRQ.01: Support `orchestrator.clients.pi` in `config.yaml` with optional fields:
  - `tools`: optional `[]string` allowlist of exact tool names or `*` glob patterns; trims and rejects blank entries; distinguishes omitted (`None`) from explicit empty `[]`.
  - `exclude_tools`: optional `[]string` denylist of exact tool names or `*` glob patterns; trims and rejects blank entries; empty `[]` is a no-op at runtime.
  - `replace_system_prompt`: optional `bool` (default `false`).
  - Reject unknown keys inside `orchestrator.clients.pi` in both `subfleet serve` and `subfleet setup pi`.
- [X] FRQ.02: `subfleet setup pi` idempotently registers `mcpServers.subfleet` in `<config-dir>/mcp.json` with the resolved `subfleet` binary path, `args: ["mcp", "--managed-by-hooks"]`, `exposure: "direct"`, and `timeout: 3600`, preserving `$schema`, unrelated top-level keys, and other `mcpServers` entries, while rejecting malformed JSON, JSON `null` or non-object roots, and non-object `mcpServers` values.
- [X] FRQ.03: `subfleet setup pi` always creates or updates the fixed file `<config-dir>/extensions/subfleet.ts` (even when `orchestrator:` is absent from `config.yaml`) with ownership marker `// managed by subfleet setup; do not edit manually` on its first line and Go-marshaled configuration embedded as a JSON constant.
- [X] FRQ.04: `subfleet setup pi` validates `orchestrator.agent_name` (default `"subfleet"`) pre-flight before any disk write against generic syntax (`^[A-Za-z0-9][A-Za-z0-9_-]*$`) and rejects collisions with any of the 42 Pi 1.10.0 built-in CLI long flags (`agent-dir`, `api-key`, `append-system-prompt`, `approve`, `continue`, `exclude-tools`, `export`, `extension`, `fork`, `help`, `list-models`, `mode`, `model`, `models`, `name`, `no-approve`, `no-builtin-tools`, `no-context-files`, `no-extensions`, `no-mcp`, `no-prompt-templates`, `no-session`, `no-skills`, `no-themes`, `no-tools`, `offline`, `print`, `prompt-template`, `provider`, `resume`, `session`, `session-dir`, `session-id`, `skill`, `system-prompt`, `theme`, `thinking`, `tools`, `tui-mode`, `use-theme`, `verbose`, `version`).
- [X] FRQ.05: Before mutating any file, `subfleet setup pi` verifies ownership of only the fixed path `<config-dir>/extensions/subfleet.ts` via `os.Lstat` (no `extensions/*.ts` directory scanning), rejecting symlinks, non-regular files, and regular files whose first line does not match `// managed by subfleet setup; do not edit manually`.
- [X] FRQ.06: The managed extension registers `--<agent_name>` via `pi.registerFlag(flagName, { description, type: "boolean", default: false })`:
  - Plain `pi` without `--<agent_name>` still receives Subfleet MCP (`exposure: "direct"`, `timeout: 3600`) and lifecycle hooks (`session_start`, `session_compact`, `tool_result`).
  - Orchestrator instructions and `orchestrator.clients.pi` tool settings apply only when `!process.env.SUBFLEET_SESSION_ID && Boolean(pi.getFlag(flagName))`.
  - Delegated `pi` subagents (`SUBFLEET_SESSION_ID` set) are always isolated from orchestrator instructions and tool filtering across all modes (`tui`, `rpc`, `json`, `print`), while `subfleet hook pi` still serves delegated roles with nested grants and returns `{}` for leaf subagents.
- [X] FRQ.07: When orchestrator mode is active in `extensions/subfleet.ts`:
  - When `replace_system_prompt` is `true` and instructions are non-empty, `event.systemPromptOptions.customPrompt = instructions` replaces Pi's default prompt preamble while preserving project `AGENTS.md`, `skills`, `model`, `cwd`, `addendum`, and custom `sections` (no-op when instructions are empty); otherwise non-empty orchestrator instructions are injected into `event.systemPromptOptions.sections["subfleet_orchestrator"]`.
  - Tool filtering (`tools`, `exclude_tools`) updates active tools via `pi.setActiveTools(...)` without mutating `event.systemPromptOptions.selectedTools`, blocks disallowed calls in `tool_call`, and treats `tools: []` as disabling non-MCP tools while keeping active MCP tools (including `mcp__subfleet__*`).
  - Hook context from `session_start` / `session_compact` is delivered via `before_agent_start` (`{ message: { customType: "subfleet", content, display: false } }`) or via `context` (`messages` append) on compaction retries where `before_agent_start` does not fire, and cleared on `agent_end` once injected.
- [X] FRQ.08: `subfleet setup pi --dry-run` validates inputs, `agent_name`, ownership of `extensions/subfleet.ts`, and `mcp.json` structure, and reports planned actions (`create`, `update`, `remove`, `unchanged`) without modifying any files.
- [X] FRQ.09: `subfleet setup pi --uninstall` skips `agent_name` and `DecodeSettings` validation, removes only `mcpServers.subfleet` from `<config-dir>/mcp.json` (reporting `unchanged` if missing or absent), and removes `<config-dir>/extensions/subfleet.ts` after verifying its ownership marker.
- [X] FRQ.10: `subfleet setup pi` accepts `--config-dir` (defaulting to `$PI_CODING_AGENT_DIR`, then `~/.pi/agent`, with `~/` expansion) and `--config` (matching existing setup commands).
- [X] FRQ.11: `subfleet hook pi` handles `session-start` and `compact`:
  - `session-start` (`{session_id, cwd, reason}`): dispatches `"startup"`, `"new"`, `"fork"` to `SessionStart`; dispatches `"resume"` to `Restore` (`RequireCheckpoint: false`, `FallbackToSessionStart: true`); treats `"reload"` and any unknown or empty reason as a no-op returning `{}`.
  - `compact` (`{session_id, cwd}`): dispatches to `Restore` (`RequireCheckpoint: false`, `FallbackToSessionStart: true`).
  - Returns `{"content":"..."}` when non-empty, otherwise `{}`.
- [X] FRQ.12: `subfleet hook pi post-tool` (`{session_id, tool_name, tool_input, tool_response}`) requires non-empty `session_id` and `strings.HasPrefix(tool_name, "mcp__subfleet__")`, extracts `orchestrator_token` from `tool_input` for any `mcp__subfleet__*` tool and from `tool_response` only for `mcp__subfleet__init`, records the token, and returns `{}`.
- [X] FRQ.13: Update `docs/roadmap.md`, `docs/arch.md`, `README.md`, `docs/operation.md`, and `docs/examples/config.full.yaml` to document Pi orchestrator support and `orchestrator.clients.pi`.

### Non-Functional Requirements

- [X] NRQ.01: Fail-open hooks: Go hook handlers return `{}` with exit code `0` on malformed stdin, unknown event/reason, daemon unavailability/timeout, or internal errors; `extensions/subfleet.ts` `runHook` enforces timeouts (`5000`ms for `session-start`/`compact`, `3000`ms for `post-tool`), calls `child.kill()` on timeout, attaches `'error'` listeners on both `child` and `child.stdin`, and guards settlement so it never throws or hangs.
- [X] NRQ.02: Atomic file writes (temporary file in the same directory + `os.Rename`) with preserved permissions or `0o600` default (directories `0o750`).
- [X] NRQ.03: Strict idempotency: running `subfleet setup pi` twice with unchanged inputs reports `unchanged` and performs no file writes.
- [X] NRQ.04: Repository quality gates pass (`task fmt`, `task fix_dry_run`, `task lint`, `task check` with `-race`, `>= 88%` combined coverage, `ifaceguard`, `encoding/json/v2` only, and `task check` wall time within +10% of the pre-change baseline).

## Justification of Requirements

- `FRQ.01` closes multi-client configuration gaps by isolating Pi-specific settings under `orchestrator.clients.pi`.
- `FRQ.02`, `FRQ.10` close `PRM.01` (`PRB.01`) by automating `mcp.json` registration with `exposure: "direct"` and `timeout: 3600`.
- `FRQ.03`, `FRQ.11`, `FRQ.12`, `NRQ.01` close `PRM.01` (`PRB.02`) by installing a self-contained TypeScript extension and Pi hook adapter covering startup, compaction (including overflow retries), resume, reload no-op, and `post-tool` token capture.
- `FRQ.04`–`FRQ.09`, `NRQ.02`, `NRQ.03` close `PRM.01` (`PRB.03`) by providing opt-in `--<agent_name>` activation, reserved-flag collision prevention, delegated subagent isolation, client-scoped tool/prompt control, ownership-protected fixed-path extension management, dry-run validation, and clean uninstall.
- `FRQ.13` and `NRQ.04` ensure documentation accuracy and repository quality gates.

## Critical Scenarios

- SCN.01: **Pi client config validation** (`FRQ.01`).
  - Actor: Operator running `subfleet serve` or `subfleet setup pi`.
  - Precondition: `config.yaml` defines `orchestrator.clients.pi` with `tools`, `exclude_tools`, and `replace_system_prompt`, or includes an unknown key or blank tool entry.
  - Trigger: Load configuration.
  - Expected behavior: Valid `orchestrator.clients.pi` (including explicit `tools: []`) decodes cleanly; unknown keys or blank entries fail validation.
- SCN.02: **Clean install, idempotent re-run, and dry-run** (`FRQ.02`, `FRQ.03`, `FRQ.08`, `FRQ.10`, `NRQ.02`, `NRQ.03`).
  - Actor: Operator running `subfleet setup pi`.
  - Precondition: `<config-dir>/mcp.json` contains `$schema`, unrelated top-level keys, and another `mcpServers` entry.
  - Trigger: Run `subfleet setup pi --dry-run`, then `subfleet setup pi` twice.
  - Expected behavior: `--dry-run` reports planned `update`/`create` without mutating disk; first real run writes `mcpServers.subfleet` (`exposure: "direct"`, `timeout: 3600`, `args: ["mcp", "--managed-by-hooks"]`) preserving existing keys and writes ownership-marked `extensions/subfleet.ts`; second run reports `unchanged` and leaves files byte-identical.
- SCN.03: **Pre-flight flag collision and foreign extension protection** (`FRQ.04`, `FRQ.05`).
  - Actor: Operator running `subfleet setup pi` or `subfleet setup pi --dry-run`.
  - Precondition: `orchestrator.agent_name` is a reserved Pi built-in flag (for example `"tools"` or `"agent-dir"`) or invalid syntax, OR `<config-dir>/extensions/subfleet.ts` exists without the ownership marker (or is a symlink).
  - Trigger: Run `subfleet setup pi`.
  - Expected behavior: Fails pre-flight with a non-zero exit code before modifying `mcp.json` or `extensions/subfleet.ts`.
- SCN.04: **Uninstall resilience** (`FRQ.09`).
  - Actor: Operator running `subfleet setup pi --uninstall`.
  - Precondition: `config.yaml` was edited after install to contain an invalid `agent_name` or invalid `orchestrator.clients.pi` settings, while `mcp.json` and ownership-marked `extensions/subfleet.ts` exist.
  - Trigger: Run `subfleet setup pi --uninstall`.
  - Expected behavior: Skips `agent_name` and `DecodeSettings`, removes only `mcpServers.subfleet` from `mcp.json` and removes `extensions/subfleet.ts`, preserving other `mcpServers` entries; a second `--uninstall` reports `unchanged`.
- SCN.05: **Opt-in activation, plain `pi`, and delegated subagent isolation** (`FRQ.06`, `FRQ.07`).
  - Actor: Operator running `pi`, `pi --subfleet`, and a delegated `pi` subagent (`SUBFLEET_SESSION_ID` set).
  - Precondition: `extensions/subfleet.ts` and `mcp.json` are installed.
  - Trigger: Run `session_start`, `before_agent_start`, and `tool_call` in each mode.
  - Expected behavior: Plain `pi` keeps MCP and hooks active without orchestrator instructions or tool filtering; `pi --subfleet` injects instructions (and sets `customPrompt` if `replace_system_prompt: true` with non-empty instructions), filters tools via `pi.setActiveTools` (keeping active MCP tools when `tools: []`), and blocks disallowed `tool_call`s; delegated `pi` (`SUBFLEET_SESSION_ID` set) is isolated from orchestrator instructions and tool filtering across all modes.
- SCN.06: **Hook `session-start`, `reload` no-op, `compact`, and compaction retry** (`FRQ.07`, `FRQ.11`, `NRQ.01`).
  - Actor: Top-level Pi CLI (`SUBFLEET_SESSION_ID` unset).
  - Precondition: Daemon is running.
  - Trigger: Invoke `subfleet hook pi session-start --managed-by-hooks` with `reason: "startup"`, `"new"`, `"fork"`, `"resume"`, `"reload"`, and `compact`, plus extension `session_compact` -> `context` -> `agent_end` flow.
  - Expected behavior: `"startup"`/`"new"`/`"fork"` call `SessionStart`; `"resume"` and `compact` call `Restore` with fallback to `SessionStart`; `"reload"` returns `{}`; extension delivers pending hook context in `before_agent_start` or via `context` on compaction retry and clears it on `agent_end`.
- SCN.07: **Fallback token capture on `post-tool`** (`FRQ.12`, `NRQ.01`).
  - Actor: Pi CLI.
  - Precondition: Daemon became available after startup.
  - Trigger: Invoke `subfleet hook pi post-tool` with `mcp__subfleet__init` (token in `tool_response`), another `mcp__subfleet__*` tool (token in `tool_input`), and a non-Subfleet tool.
  - Expected behavior: Records token from `mcp__subfleet__*` `tool_input` and `mcp__subfleet__init` `tool_response`, ignores non-Subfleet tools, and returns `{}`.
- SCN.08: **Delegated hook binding and fail-open behavior** (`FRQ.06`, `NRQ.01`).
  - Actor: Pi CLI with `SUBFLEET_SESSION_ID` set or daemon unreachable.
  - Precondition: Subfleet daemon is running (for delegated) or stopped (for fail-open).
  - Trigger: Invoke `subfleet hook pi session-start` / `compact` / `post-tool`.
  - Expected behavior: Delegated leaf sessions receive `{}`; delegated orchestrating sessions receive child context; unreachable daemon or malformed input returns `{}` with exit code `0`.
- `FRQ.13`: no automated runtime scenario; verified by parsing `docs/examples/config.full.yaml` with the configuration loader and reviewing updated documentation against implemented code.
- `NRQ.04`: verified by running repository quality gates (`task fmt`, `task fix_dry_run`, `task lint`, `task check`).

## Open Questions

No open questions.

## Technical Supplement

None; technical design details are documented in [solution.md](solution.md).

## References

- [problem.md](problem.md) - Problem statement.
- [terms.md](terms.md) - Feature terminology.
- [solution.md](solution.md) - Technical solution.
- [plan.md](plan.md) - Delivery plan.
