# Technical Solution: Claude Code Orchestrator Integration

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

## Proposed Solution

The solution adds first-class Claude Code orchestrator support following Subfleet's Clean Architecture (`cmd/subfleet` -> `controller` -> `usecase` -> `infra`, with consumer-owned interfaces) and unifies shared orchestrator client and hook event identifiers into `internal/domain/client`.

### 1. Unified Client and Hook Identifiers (`internal/domain/client/`)

- Add `internal/domain/client/client.go` defining shared constants with zero external dependencies:
  - Client identifiers: `Antigravity = "antigravity"`, `Claude = "claude"`, `Codex = "codex"`.
  - Shared MCP server key: `SubfleetServerKey = "subfleet"`.
  - Hook event identifiers: `EventSessionStart = "session-start"`, `EventPostTool = "post-tool"`, `EventPreInvocation = "pre-invocation"`.
- Remove duplicate `internal/infra/antigravity/constants.go` and `internal/infra/codex/constants.go`, updating `internal/app/config.go`, `internal/controller/hook/{antigravity,claude,codex}`, `internal/usecase/setup/{antigravity,claude,codex}`, and `internal/infra/setup/{antigravity,claude,codex}` to consume `internal/domain/client`.
- Result: production code under `internal/controller/hook/*` has zero `internal/infra/*` imports.

### 2. Claude Code Config Decoder and Agent Renderer (`internal/infra/claude/`)

- **`internal/infra/claude/config/config.go`**:
  - `Decoder` (`NewConfigDecoder()`) implements `internal/config.OrchestratorClientConfigDecoder` and is registered in `internal/app/config.go` (`OrchestratorClientDecoders()`) under `client.Claude`.
  - Decodes optional `description` (non-empty string, default `"Subfleet orchestrator agent."`), `tools` (`[]string`), `disallowed_tools` (`[]string`), `model` (non-empty string), `effort` (`low` | `medium` | `high` | `xhigh` | `max`), and `permission_mode` (`default` | `acceptEdits` | `auto` | `dontAsk` | `bypassPermissions` | `plan`).
  - Rejects unknown keys via `fields.CheckEmpty()` in both `subfleet serve` and `subfleet setup claude`; treats null/empty `claude:` blocks as default settings.
  - Exports `DecodeSettings(raw mo.Option[[]byte]) (Settings, error)` for `internal/infra/setup/claude`.
- **`internal/infra/claude/definition.go`**:
  - Exports `DefinitionExtension = ".md"`, `BuiltinAgentToolName = "Agent"`, `AgentDefinition`, and `RenderAgentDefinition(def AgentDefinition) (string, error)`.
  - Renders YAML frontmatter with opening `---` on line 1 (verified requirement in Claude Code `2.1.348`), `disallowedTools` normalized to always include `"Agent"` (deduplicated, preserving user order), closing `---`, optional `HeaderComment` on the immediately following line, and optional body separated by a blank line.

### 3. Claude Code Setup Use Case and Store (`internal/usecase/setup/claude/`, `internal/infra/setup/claude/`)

- **`internal/usecase/setup/claude/`**:
  - `interfaces.go`: consumer-owned `Store` interface (`ResolvePaths`, `DecodeSettings`, `RenderAgent`, `PlanMCPInstall`, `PlanMCPUninstall`, `PlanHooksInstall`, `PlanHooksUninstall`, `InspectFile`, `ListAgentFiles`, `WriteFile`, `RemoveFile`) and untagged DTOs (`ResolvedPaths`, `AgentSettings`, `AgentRenderSpec`, `MCPServerSpec`, `HookSpec`, `HooksInstallSpec`, `HookEventMatch`, `HooksUninstallSpec`, `FilePlan`, `FileInspection`, `ManagedAgentFile`) with `mockgen`-generated mocks for unit testing.
  - `service.go`: `Service` implementing `usecase/setup.Installer` (`Name() == client.Claude`):
    - **Pre-flight validation**: resolves paths, validates `agent_name` (non-empty valid UTF-8, `<= 256` bytes, not `.` or `..`, must not start with `-`, must not contain `:`, `/`, `\`, whitespace, or control characters, single path segment), decodes client settings, checks target `agents/<agent_name>.md` via `InspectFile` (`os.Lstat` rejecting symlinks and foreign files lacking `<!-- managed by subfleet setup; do not edit manually -->`), and computes all three `FilePlan`s before writing any file.
    - **Install**: always materializes `agents/<agent_name>.md` (so `Agent` is always disallowed for the orchestrator), plans `mcpServers.subfleet` (`type: "stdio"`, `args: ["mcp", "--managed-by-hooks"]`, `timeout: 3600000`, `alwaysLoad: true`) in `.claude.json`, and plans `SessionStart` (`<quotedBin> hook claude session-start --managed-by-hooks`, `timeout: 10`, matcher omitted) and `PostToolUse` (`matcher: "^mcp__subfleet__.*"`, `<quotedBin> hook claude post-tool`, `timeout: 10`) in `settings.json`. On `--dry-run`, returns planned `create`/`update`/`unchanged` actions without writing.
    - **Uninstall**: validates `agent_name` and target file ownership, plans `mcpServers.subfleet` removal (`update` when changed), plans Subfleet hook removal (`update` when changed), and lists `agents/*.md` to delete only ownership-marked regular files (`remove` per file, skipping symlinks and foreign files). Never modifies `"agent"` in `settings.json`.
- **`internal/infra/setup/claude/`**:
  - `store.go`: `Store` (`NewStore(envConfigDir string)`) implementing `usecase/setup/claude.Store`:
    - `ResolvePaths(configDir)`: `--config-dir` takes precedence over `CLAUDE_CONFIG_DIR` (`ConfigDirEnvVar`), with `~/` expansion via `infrasetup.ExpandHomePath`. When overridden, `.claude.json`, `settings.json`, and `agents/` all live inside `<override>/`. When unset, `settings.json` and `agents/` live under `~/.claude/` and `.claude.json` lives at `~/.claude.json` (empirically verified against Claude Code `2.1.348`).
    - `.claude.json` install/uninstall uses `encoding/json/v2` and `encoding/json/jsontext` with two-space indentation, preserving all unrelated top-level keys and other `mcpServers` entries.
    - `WriteFile` delegates to `infrasetup.AtomicWriteFile` (same-directory temp file + `os.Rename`, preserving file mode or `0o600` default, dirs `0o750`).
  - `hooks.go`: `settings.json` `hooks` install/uninstall using `encoding/json/v2`, shell-quoting binary paths via `infrasetup.ShellQuoteCommand`, upserting Subfleet command entries in-place or appending at the end, and stripping only Subfleet entries on uninstall while preserving unrelated settings, hook events, and third-party hook groups.
- **CLI wiring (`cmd/subfleet/setup.go`)**: wires `claudeuc.New(claudeinfra.NewStore(os.Getenv(claudeinfra.ConfigDirEnvVar)))` into `setupuc.New(...)`.

### 4. Claude Code Hook Controller (`internal/controller/hook/claude/`)

- `adapter.go`: `Adapter` implementing `controller/hook.Adapter` (`Name() == client.Claude`), dispatching `client.EventSessionStart` and `client.EventPostTool`.
- `hook.go`:
  - Reads stdin bounded by `hook.MaxHookPayload` (4 MiB) via `encoding/json/v2`.
  - `session-start`: decodes `{session_id, cwd, source}`. Routes `startup`, `clear`, and `fork` to `runner.SessionStart`, and `compact` and `resume` to `runner.Restore` (`RequireCheckpoint: false`, `FallbackToSessionStart: true`), forwarding `env.BoundSession` (`SUBFLEET_SESSION_ID`) and `env.ManagedByHooks`. Emits `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"..."}}` when non-empty; otherwise returns `nil` (serialized by `controller/hook` as `{}\n`).
  - `post-tool`: decodes `{session_id, agent_id, tool_name, tool_input, tool_response}`. Skips when `session_id` is empty, `agent_id` is non-empty (built-in Claude Code subagent), or `tool_name` does not start with `mcp__subfleet__`. Extracts `orchestrator_token` via `hook.ExtractOrchestratorToken` from `[tool_input, tool_response]` for `mcp__subfleet__init` and `[tool_input]` for other `mcp__subfleet__*` tools, persists via `runner.RecordToken`, and returns `{}\n`.
- **CLI wiring (`cmd/subfleet/hook.go`)**: registers `hookclaude.New()` alongside `hookantigravity.New()` and `hookcodex.New()`.

### 5. Rejected Alternatives

- **Spawning `claude mcp add` during setup**: rejected because direct atomic JSON editing of `.claude.json` works offline without requiring `claude` on `PATH`, avoids `claude`'s backup side effects in `$CONFIG_DIR/backups/`, and preserves unrelated keys deterministically.
- **Setting `"agent": "<agent_name>"` in `settings.json`**: rejected because it would globally alter plain `claude` sessions instead of letting operators opt into orchestration with `claude --agent <agent_name>`.

## Performance and Resource Considerations

- `subfleet setup claude` performs only local JSON/Markdown parsing and atomic file writes (no external process spawning).
- `PostToolUse` registers `"matcher": "^mcp__subfleet__.*"`, avoiding invoking `subfleet` on built-in Claude Code file or shell tools.
- `subfleet hook claude` inherits `controller/hook`'s 2-second loopback HTTP timeout and fail-open behavior.

## Rollout and Data Migration

No backwards compatibility or data migration is required. Users migrating from manual `claude mcp add` registrations can run `subfleet setup claude` to replace `mcpServers.subfleet` with the managed entry (and remove any separate project-local `.mcp.json` or local-scope registration if previously created with `--scope local`).

## Security Considerations

- Managed files (`.claude.json`, `settings.json`, `agents/<agent_name>.md`) are written atomically with preserved permissions or `0o600` default (directories `0o750`).
- Target agent ownership is verified via `os.Lstat` before mutating any file, rejecting symlinks and user-authored files lacking the ownership marker.
- Hooks run strictly fail-open and never leak internal diagnostics beyond the `<subfleet>` / `<subfleet_restored>` contract.

## Overengineering and Overspecification Considerations

- **Justified additions**:
  - `internal/domain/client`: eliminates duplicated client/hook string constants across three clients and removes `internal/infra/*` imports from `internal/controller/hook/*` production code.
  - `agent_id` filtering in `post-tool`: minimal 1-line check preventing built-in Claude Code subagent tool calls (if enabled in another profile/agent) from overwriting the main session's saved `orchestrator_token`.
- **Accepted limitation**: Subfleet does not yet provide a delegated Claude Code subagent driver; `SUBFLEET_SESSION_ID` (`BoundSession`) forwarding in `subfleet hook claude` works automatically through `controller/hook` + `usecase/clienthook` if one is added later.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Problem statement.
- [prd.md](prd.md) - Requirements and critical scenarios.
- [plan.md](plan.md) - Delivery plan.
- `internal/domain/client/client.go` - Unified client, MCP server key, and hook event identifiers.
- `internal/infra/claude/definition.go`, `internal/infra/claude/config/config.go` - Claude agent Markdown renderer and YAML config decoder.
- `internal/usecase/setup/claude/`, `internal/infra/setup/claude/` - Claude setup use case and filesystem/JSON store.
- `internal/controller/hook/claude/` - Claude `session-start` and `post-tool` hook controller.
- `internal/app/config.go`, `cmd/subfleet/setup.go`, `cmd/subfleet/hook.go` - Composition and CLI wiring.
