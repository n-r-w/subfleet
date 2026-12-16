# Technical Solution: Pi CLI Orchestrator Integration

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

## Proposed Solution

The solution adds Pi domain client constants, a `orchestrator.clients.pi` configuration decoder, a Clean Architecture Pi hook controller, a Clean Architecture Pi setup usecase and infrastructure adapter, and a self-contained managed TypeScript extension (`extensions/subfleet.ts`) tailored to vanilla Pi CLI 1.10.0 (`@earendil-works/pi-coding-agent`).

### 1. Domain Client Constants (`internal/domain/client/pi.go`)

Create `internal/domain/client/pi.go` (`package client`, separate from any other client files to avoid merge conflicts) exporting only:
- `Pi = "pi"`
- `EventSessionStart = "session-start"`
- `EventCompact = "compact"`
- `EventPostTool = "post-tool"`

`PiMCPServerKey` is intentionally omitted from `internal/domain/client/pi.go`; `"subfleet"` remains an unexported constant in `internal/usecase/setup/pi` and `internal/infra/setup/pi`.

### 2. Pi Client Config Decoder (`internal/infra/pi/config/`)

- Implement `Decoder` (implementing `config.OrchestratorClientConfigDecoder`) and `Settings`:
  - `Tools mo.Option[[]string]` (wire `*[]string` with `omitzero` so explicit empty `[]` is distinguishable from omitted `None`).
  - `ExcludeTools mo.Option[[]string]` (wire `*[]string` with `omitzero`).
  - `ReplaceSystemPrompt bool` (plain `bool`, default `false`).
- Trim and validate non-blank entries in `Tools` and `ExcludeTools` (matching `internal/infra/antigravity/config`), reject unknown keys via `f.CheckEmpty()`, and marshal via `encoding/json/v2`.
- Register `piconfig.NewConfigDecoder()` under `client.Pi` in `internal/app/config.go` (`app.OrchestratorClientDecoders()`).

### 3. Pi Hook Adapter (`internal/controller/hook/pi/`)

`internal/controller/hook/pi` has zero `internal/infra/*` imports and enforces interface implementations via compile-time assertions (`var _ ...` and `ifaceguard.cfg`).

- Events:
  - `session-start` (`{session_id, cwd, reason}`):
    - `"startup"`, `"new"`, `"fork"` -> `runner.SessionStart(...)`
    - `"resume"` -> `runner.Restore(..., RequireCheckpoint: false, FallbackToSessionStart: true)`
    - `"reload"` and any unknown/empty reason -> no-op (`nil, nil` -> `{}`), because `/reload` reloads extensions inside an active uncompacted session with preserved `flagValues`.
  - `compact` (`{session_id, cwd}`):
    - `runner.Restore(..., RequireCheckpoint: false, FallbackToSessionStart: true)`.
  - `post-tool` (`{session_id, tool_name, tool_input, tool_response}`):
    - Requires non-empty `session_id` and `strings.HasPrefix(tool_name, "mcp__subfleet__")`.
    - Extracts token via `hook.ExtractOrchestratorToken(...)` from `tool_input` for any `mcp__subfleet__*` tool, and also from `tool_response` only for `mcp__subfleet__init`.
    - Calls `runner.RecordToken(input.SessionID, token)` and returns `nil, nil` (`{}`).
- Response envelope for `session-start` and `compact` when non-empty: `{"content":"..."}` (strictly fail-open `{}` on empty output, malformed stdin, timeout, or error).
- Register the Pi hook adapter in `cmd/subfleet/hook.go`.

### 4. Pi Setup Usecase (`internal/usecase/setup/pi/`) & Infra (`internal/infra/setup/pi/`)

- **Clean Architecture boundaries**:
  - `internal/usecase/setup/pi` has zero `internal/infra/*` imports, owns its consumer interfaces (`Store`, etc.), and generates test mocks into `interfaces_mock_test.go` via `//go:generate go tool mockgen ...`.
  - Every provider in `internal/infra/setup/pi` implementing an exported consumer interface has a compile-time `var _ ConsumerIface = (*Provider)(nil)` assertion (`ifaceguard.cfg`).
- **Pre-flight validation**:
  - Generic `agent_name` syntax validation (`^[A-Za-z0-9][A-Za-z0-9_-]*$`) runs in `internal/usecase/setup/pi` (default `"subfleet"`).
  - Pi 1.10.0 reserved built-in CLI long flags (**42** flags: `agent-dir`, `api-key`, `append-system-prompt`, `approve`, `continue`, `exclude-tools`, `export`, `extension`, `fork`, `help`, `list-models`, `mode`, `model`, `models`, `name`, `no-approve`, `no-builtin-tools`, `no-context-files`, `no-extensions`, `no-mcp`, `no-prompt-templates`, `no-session`, `no-skills`, `no-themes`, `no-tools`, `offline`, `print`, `prompt-template`, `provider`, `resume`, `session`, `session-dir`, `session-id`, `skill`, `system-prompt`, `theme`, `thinking`, `tools`, `tui-mode`, `use-theme`, `verbose`, `version`) are validated in `internal/infra/setup/pi` inside `Store.RenderExtension`, called pre-flight before any disk write.
  - `--uninstall` skips `agent_name` validation and `DecodeSettings` completely so uninstall always succeeds even if `config.yaml` was edited after installation.
- **Fixed-path extension ownership**:
  - Pre-flight ownership check inspects only the fixed path `<config-dir>/extensions/subfleet.ts` via `Store.InspectFile` (using `os.Lstat`, rejecting symlinks, non-regular files, and regular files whose first line != `// managed by subfleet setup; do not edit manually`). No `extensions/*.ts` directory scanning (`ListExtensionFiles` / `ExtensionFile` are omitted).
  - `subfleet setup pi` always installs `<config-dir>/extensions/subfleet.ts` (even when `orchestrator:` is absent from `config.yaml`).
- **`mcp.json` management**:
  - Entry `mcpServers.subfleet`: `{"command": "<binaryPath>", "args": ["mcp", "--managed-by-hooks"], "exposure": "direct", "timeout": 3600}`.
  - Preserves `$schema`, unrelated top-level keys, and other `mcpServers` entries using `encoding/json/v2`.
  - Rejects malformed JSON, JSON `null` / non-object root, and non-object `mcpServers`.
  - `--uninstall` removes only `mcpServers.subfleet`; if `mcp.json` does not exist or lacks `subfleet`, reports `unchanged`.
- **Config dir & CLI wiring**:
  - Resolves `--config-dir` -> `$PI_CODING_AGENT_DIR` -> `~/.pi/agent` (with `~/` expansion).
  - Atomic writes via temp file in the target directory + `os.Rename` (`0o600` default, dirs `0o750`).
  - Register in `cmd/subfleet/setup.go`.

### 5. Managed Extension Runtime Contract (`extensions/subfleet.ts`)

- First line: `// managed by subfleet setup; do not edit manually`.
- Imports only `"node:child_process"`.
- Config embedded as a JSON constant marshaled by Go `encoding/json/v2`.
- Registers opt-in flag: `pi.registerFlag(flagName, { description: "...", type: "boolean", default: false })`.
- `isOrchestratorActive()`: `!process.env.SUBFLEET_SESSION_ID && Boolean(pi.getFlag(flagName))`.
- Shared async `runHook(args, payload, timeoutMs)` using `spawn(binary, args, { shell: false, stdio: ["pipe", "pipe", "ignore"] })`:
  - Timeout: `5000`ms for `session-start` and `compact`; `3000`ms for `post-tool`; calls `child.kill()` on timeout.
  - Explicit `'error'` listeners on both `child` and `child.stdin`, plus a single `settled` guard so it never throws unhandled errors or hangs (strictly fail-open returning `""`).
- **Tool matching & filtering**:
  - `isMcpTool(name)`: `name.startsWith("mcp__") || name === "list_mcp_resources" || name === "list_mcp_resource_templates" || name === "read_mcp_resource"`.
  - `isMcpToolPattern(p)`: `isMcpTool(p) || p.startsWith("mcp__")`.
  - `allowlistFiltersMcp = CONFIG.hasTools && CONFIG.tools.some((p) => isMcpToolPattern(p))` (so `tools: []` sets `allowlistFiltersMcp = false`, disabling all non-MCP tools while keeping active MCP tools including `mcp__subfleet__*`).
  - `excludeActive = CONFIG.excludeTools.length > 0`.
  - `isToolAllowed(name)`: returns `false` if `excludeActive && matchesExclude(name)`, `true` if `!CONFIG.hasTools`, `true` if `matchesAllow(name)`, otherwise `!allowlistFiltersMcp && isMcpTool(name)`.
  - In `before_agent_start` (when `isOrchestratorActive() && (CONFIG.hasTools || excludeActive)`): calls `pi.setActiveTools(nextTools)` without mutating `event.systemPromptOptions.selectedTools` (avoiding clobbering `builtin:mcp` direct tools on turn 1). If `CONFIG.hasTools`, evaluates `pi.getAllTools()` keeping tool `t` if `isToolAllowed(t.name)` and (`matchesAllow(t.name)` ? `(!t.exposure || t.exposure === "direct" || t.exposure === "model-only" || activeSet.has(t.name))` : `activeSet.has(t.name)`). Else filters `pi.getActiveTools()` keeping `name` where `isToolAllowed(name)`.
  - In `tool_call` (when `isOrchestratorActive() && (CONFIG.hasTools || excludeActive)`): if `!isToolAllowed(event.toolName)`, returns `{ block: true, reason: "Tool disabled by Subfleet orchestrator configuration." }`.
- **System prompt, hook context, and compaction retry delivery**:
  - Tracks `let pendingHookContext = ""` and `let contextInjected = false`.
  - `session_start`: resets both, calls `runHook(["hook", "pi", "session-start", "--managed-by-hooks"], { session_id, cwd, reason }, 5000)`, sets `pendingHookContext = content`.
  - `session_compact`: resets both, calls `runHook(["hook", "pi", "compact", "--managed-by-hooks"], { session_id, cwd }, 5000)`, sets `pendingHookContext = content`.
  - `before_agent_start`: when `isOrchestratorActive()` and instructions are non-empty, sets `event.systemPromptOptions.customPrompt = CONFIG.instructions` if `CONFIG.replaceSystemPrompt` is `true`, otherwise injects them into `event.systemPromptOptions.sections["subfleet_orchestrator"]`. If `pendingHookContext`, consumes `content`, clears `pendingHookContext = ""` and `contextInjected = false`, and returns `{ message: { customType: "subfleet", content, display: false } }`.
  - `context`: if `pendingHookContext`, sets `contextInjected = true` and returns `{ messages: [...event.messages, { role: "custom", customType: "subfleet", content: pendingHookContext, display: false, timestamp: Date.now() }] }` (ensuring delivery on overflow auto-compaction retries where `before_agent_start` does not fire).
  - `agent_end`: if `contextInjected`, clears `pendingHookContext = ""` and `contextInjected = false`.
  - `tool_result`: if `typeof event.toolName === "string" && event.toolName.startsWith("mcp__subfleet__")` and `sessionId`, calls `runHook(["hook", "pi", "post-tool"], { session_id: sessionId, tool_name: event.toolName, tool_input: event.input ?? null, tool_response: event.structuredContent ?? event.content ?? null }, 3000)`.

## Performance and Resource Considerations

- `extensions/subfleet.ts` spawns `subfleet hook pi` only on `session_start`, `session_compact`, and `tool_result` for `mcp__subfleet__*` tools (never on built-in `read`, `bash`, `edit`, `write`, `grep`, `find`, or `ls` calls).
- Injecting orchestrator instructions via `event.systemPromptOptions.sections["subfleet_orchestrator"]` preserves Pi's prompt cache prefix across turns.

## Rollout and Data Migration

No backwards compatibility constraints apply. `orchestrator.clients.pi` is additive alongside existing `antigravity` and `codex` client blocks.

## Security Considerations

- Managed files (`mcp.json`, `extensions/subfleet.ts`) are written atomically with preserved permissions or `0o600` default (directories `0o750`).
- Pre-flight ownership verification uses `os.Lstat` on `<config-dir>/extensions/subfleet.ts`, rejecting symlinks, non-regular files, and user-authored files without the ownership marker.
- `runHook` spawns `subfleet` with `shell: false` and explicit error/timeout handling; Go hooks remain strictly fail-open.

## Overengineering and Overspecification Considerations

- **Justified choices**:
  - Separate `internal/domain/client/pi.go`: avoids merge conflicts with parallel client work.
  - `context` + `agent_end` fallback delivery in `extensions/subfleet.ts`: required because Pi 1.10.0 overflow auto-compaction (`willRetry: true`) calls `agent.continue()` without re-emitting `before_agent_start`.
  - `pi.setActiveTools(...)` instead of mutating `selectedTools`: required because user extensions run before `builtin:mcp` in `before_agent_start`, so mutating `selectedTools` would drop `mcp__subfleet__*` on turn 1.
- **Left to implementers**: internal helper naming, unexported struct layouts inside `internal/controller/hook/pi/`, `internal/usecase/setup/pi/`, `internal/infra/setup/pi/`, and test table organization.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Problem statement.
- [prd.md](prd.md) - Requirements and critical scenarios.
- [plan.md](plan.md) - Delivery plan.
- [docs/arch.md](../../../arch.md) - Repository architecture overview.
