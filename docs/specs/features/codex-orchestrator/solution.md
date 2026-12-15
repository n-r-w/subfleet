# Technical Solution: Codex CLI Orchestrator Integration and Client-Scoped Orchestrator Config

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

## Proposed Solution

The solution introduces pluggable client-scoped orchestrator configuration decoding (`OrchestratorClientConfigDecoder`), migrates Antigravity setup onto that contract, adds a Codex setup adapter using `codex app-server --stdio` for lossless TOML updates and canonical hook trust management, and adds a Codex hook adapter sharing token-extraction primitives with Antigravity.

### 1. Client-Scoped Orchestrator Config Architecture

Mirroring `DriverConfigDecoder` and `ServerConfigDecoder` in `internal/config/interfaces.go`:

- Add `OrchestratorClientConfigDecoder` in `internal/config/interfaces.go`:
  ```go
  // OrchestratorClientConfigDecoder validates one orchestrator client's settings under orchestrator.clients.
  type OrchestratorClientConfigDecoder interface {
      DecodeClient(fields fields.Fields) ([]byte, error)
  }
  ```
- Refactor `config.OrchestratorAgent` in `internal/config/orchestrator_agent.go`:
  - Export `DefaultOrchestratorAgentName = "subfleet"`.
  - Store `AgentName string`, `Clients map[string][]byte`, `instructions mo.Option[string]`, and `instructionsFile mo.Option[string]`.
  - Replace `HasCustomization()` with `HasInstructions() bool` (true when `instructionsFile.IsPresent()` or trimmed inline `instructions` is non-empty).
  - Decode `orchestrator:` fields (`agent_name`, `instructions`, `instructions_file`, `clients`) with exact lowercase lookup of client names in `clientDecoders` (matching `internal/config/catalog.go`, without case-folding). Reject unknown client names and unknown keys inside each client block; treat null or empty client mappings as empty `fields.Fields`; store marshaled JSON bytes in `Clients[clientName]`.
  - Keep Codex-specific `--profile` plain-name validation (`^[A-Za-z0-9_-]+$`) in `internal/controller/setup/codex` so Antigravity-only configurations containing dots continue to work.
  - Update `config.Load`, `config.LoadOrchestratorAgent`, and `config.LoadOrchestratorAgentForUninstall` to accept `map[string]OrchestratorClientConfigDecoder`.
- Update `setup.OrchestratorAgent` in `internal/controller/setup/adapter.go` to carry `Name string`, `HasInstructions bool`, `Body string`, and `ClientSettings mo.Option[[]byte]`, removing Antigravity-specific `Description` and `Tools` from the shared setup contract. Carrying `HasInstructions` allows `setup/antigravity` to evaluate whether instructions were configured during `--uninstall` without reading `instructions_file` from disk.
- Add `app.OrchestratorClientDecoders()` in `internal/app/config.go` returning `map[string]config.OrchestratorClientConfigDecoder{hookantigravity.ClientName: setupantigravity.NewConfigDecoder(), hookcodex.ClientName: setupcodex.NewConfigDecoder()}`. Both `app.LoadConfig` and `cmd/subfleet/setup.go` reuse this single registration map.
- In `cmd/subfleet/setup.go`, register `setupantigravity.New()` and `setupcodex.New()` in `newSetupRegistry()`, and pass `mo.Some(setup.OrchestratorAgent{...})` whenever `orchestrator:` is present in `config.yaml` (resolving `Body` only when `!uninstall`), letting each adapter apply its own profile/agent materialization rule.

### 2. Antigravity Setup Adapter Migration (`internal/controller/setup/antigravity/`)

- Add `ConfigDecoder` in `internal/controller/setup/antigravity/config.go` implementing `config.OrchestratorClientConfigDecoder`: decodes optional non-empty `description` (default `"Subfleet orchestrator agent."`) and optional `tools` (`[]string`), rejects unknown keys via `fields.CheckEmpty()`, and marshals settings via `encoding/json/v2`.
- Update `setup_agent.go` to reuse `config.DefaultOrchestratorAgentName`, unmarshal `agent.ClientSettings` when present, and evaluate Antigravity's materialization predicate as `agent.HasInstructions || settings.Tools.IsPresent()` for both install and `--uninstall` (avoiding spurious `unchanged` output when `orchestrator:` only configures grants or `clients.codex`). On `--uninstall`, continue validating the target file and scanning `agents/*.md` for the ownership marker.

### 3. Codex Setup Adapter (`internal/controller/setup/codex/`)

Package layout keeps each responsibility in a focused file:

- `adapter.go`: `Adapter` implementing `setup.Adapter`, `New()`, and unexported `newWithBinary(codexBinary string)` for in-package tests (CLI integration tests inject a fake `codex` executable via `PATH`).
- `config.go`: `ConfigDecoder` implementing `config.OrchestratorClientConfigDecoder`, decoding optional `sandbox_mode` (`read-only` | `workspace-write` | `danger-full-access`), `approval_policy` (`untrusted` | `on-request` | `never`), `web_search` (`disabled` | `cached` | `live`), and `shell_tool` (`bool`), rejecting unknown keys via `fields.CheckEmpty()`.
- `rpc.go`: JSON-RPC 2.0 NDJSON client over `codex app-server --stdio` (`initialize`, `initialized`, `hooks/list`, `config/batchWrite`). Always sets `cmd.Dir = codexHome` and `CODEX_HOME=<codexHome>` so caller project `.codex/` configs cannot bleed in. Incoming frames do not require `"jsonrpc": "2.0"` (Codex CLI `0.177.4` omits it on replies) and skip unsolicited notifications until the matching response `id` arrives. Filters `hooks/list` entries strictly to `source == "user"`.
- `config_toml.go`: Read-only local TOML snapshot parsing (`pelletier/go-toml/v2`) for `[mcp_servers.subfleet]` and `[hooks.state]`, `config/batchWrite` edit builders for install and uninstall, and canonical `hooks/list` diffing/remapping helpers.
- `hooks.go`: `hooks.json` read/update/remove using `encoding/json/v2` and `encoding/json/jsontext`, preserving unrelated top-level keys, events, and non-Subfleet hook groups; recognizes Subfleet commands (`hook codex session-start`, `hook codex post-tool`), updates in-place or appends at the end on install, and strips Subfleet entries on uninstall.
- `profile.go`: Codex profile name validation (`^[A-Za-z0-9_-]+$`), TOML rendering for `$CODEX_HOME/<agent_name>.config.toml` (default `subfleet.config.toml`) with ownership marker `# managed by subfleet setup; do not edit manually`, `[agents]\nenabled = false`, optional `developer_instructions`, and optional `sandbox_mode` / `approval_policy` / `web_search` / `[features]\nshell_tool`, `os.Lstat` ownership checks (rejecting symlinks and foreign files), and `$CODEX_HOME/*.config.toml` uninstall discovery (skipping `config.toml`).
- `fs.go`: Atomic file write (`os.CreateTemp` in target dir + `os.Rename` with preserved mode or `0o600` default, dirs `0o750`) and `CODEX_HOME` resolution (`--config-dir` -> `$CODEX_HOME` -> `~/.codex` with `~/` expansion).
- `setup.go`: Orchestrates install, uninstall, and `--dry-run`:
  - **Local pre-flight**: before spawning `codex` or mutating any file, validates profile name, checks target profile ownership via `os.Lstat`, discovers uninstall profiles, parses existing `config.toml` read-only and `hooks.json`, and computes planned profile and `hooks.json` bytes.
  - **Install (`--dry-run`)**: never passes the real `configDir` as `CODEX_HOME` (because `codex app-server` creates local state files inside `CODEX_HOME` and fails if `CODEX_HOME` does not exist). Instead creates a disposable temporary directory (`os.MkdirTemp`, cleaned up via `defer os.RemoveAll`), writes the planned `hooks.json` into it, launches `codex app-server --stdio` against that temp dir, calls `hooks/list` (`source == "user"`), maps each Subfleet hook's event/index suffix onto canonical `<configDir>/hooks.json`, and compares against local `config.toml` `[mcp_servers.subfleet]` and `[hooks.state]` to report exact `create`/`update`/`unchanged` actions without touching `configDir`.
  - **Install (real)**: ensures `configDir` exists (`0o750`), launches `codex app-server --stdio` against `configDir`, snapshots pre-write Subfleet hook keys via `hooks/list`, writes profile and `hooks.json` only if changed, calls `hooks/list` post-write to read exact Codex-canonical `key`/`currentHash`/`trustStatus`/`enabled`, builds minimal `config/batchWrite` edits (`mcp_servers.subfleet` if changed, `hooks.state."<key>"` for any untrusted/disabled Subfleet hook, and `value: null` deletes for stale pre-write Subfleet keys), and calls `config/batchWrite` only when edits are non-empty.
  - **Uninstall (short-circuit & `--dry-run`)**: if `configDir` does not exist, or locally `config.toml` has no `mcp_servers.subfleet`, `hooks.json` has no Subfleet hooks, and no managed `*.config.toml` profiles exist, reports `unchanged` without spawning `codex app-server`. On `--dry-run` with planned changes, checks `codex app-server` reachability against a disposable temp dir and reports exact `update`/`remove`/`unchanged` actions without mutating `configDir`.
  - **Uninstall (real)**: launches `codex app-server --stdio` against `configDir`, snapshots `hooks/list` (`source == "user"`) **before** writing `hooks.json`, writes updated `hooks.json` (if changed), and snapshots `hooks/list` (`source == "user"`) **after** writing `hooks.json`. Pairs surviving non-Subfleet hooks positionally per event between before and after snapshots to obtain exact Codex-canonical `oldKey -> newKey` pairs. Builds a collision-free desired `hooks.state` edit map from local `config.toml`: deletes `mcp_servers.subfleet` if present, deletes removed Subfleet `hooks.state` keys unless overwritten by a shifted third-party hook moving into that slot, and for each shifted third-party hook with a persisted `hooks.state` entry emits `replace` on `<newKey>` with its original `{enabled, trusted_hash}` and `value: null` delete on `<oldKey>` (unless `<oldKey>` is itself a `<newKey>`). If `config/batchWrite` fails after `hooks.json` was written, performs best-effort restoration of the original `hooks.json` bytes so retrying `--uninstall` remains idempotent. Finally removes ownership-marked `*.config.toml` profile files.

### 4. Codex Hook Adapter (`internal/controller/hook/codex/`) and Shared Token Extraction

- Extract shared `MaxHookPayload = 4 << 20` and `ExtractOrchestratorToken(values ...jsontext.Value) string` into `internal/controller/hook/token.go` so both `internal/controller/hook/antigravity` and `internal/controller/hook/codex` share one implementation.
- Add `internal/controller/hook/codex/`:
  - `adapter.go`: `ClientName = "codex"`, `Adapter` implementing `hook.Adapter`, `New()`.
  - `hook.go`: handles `session-start` and `post-tool` with stdin capped at `hook.MaxHookPayload`:
    - `session-start`: decodes `{session_id, cwd, source}`. Dispatches `startup`, `clear`, and `fork` to `Daemon.SessionStart` (persisting non-empty token via `StateStore.SaveSessionStart` and formatting via `hook.FormatSessionStart`). Dispatches `compact` and `resume` to `Daemon.Restore` (loading token from `StateStore`, formatting via `hook.FormatRestore`); for top-level sessions (`env.BoundSession` absent), if no token is saved or restore returns empty, falls back to `Daemon.SessionStart`, saves the new token, and formats via `hook.FormatSessionStart`. Wraps non-empty text in `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"..."}}`; otherwise returns empty (`{}\n`).
    - `post-tool`: decodes `{session_id, tool_name, tool_input, tool_response}`. Requires `strings.HasPrefix(tool_name, "mcp__subfleet__")` and non-empty `session_id`. Extracts `orchestrator_token` from `tool_input` for any `mcp__subfleet__*` tool, and falls back to `tool_response` (including JSON-encoded strings inside MCP `CallToolResult.content[].text`) **only** when `tool_name == "mcp__subfleet__init"` (preventing delegated workflow tool responses from polluting `hook-state.json`). Persists the token via `StateStore.UpdateToken` and returns `{}\n`.
- Register `hookcodex.New()` in `cmd/subfleet/hook.go`.

## Performance and Resource Considerations

- `subfleet setup codex` spawns one short-lived `codex app-server --stdio` process (~236 ms cold start) per setup/uninstall run; this is a one-time operator command.
- `PostToolUse` registers `"matcher": "^mcp__subfleet__"`, avoiding spawning `subfleet` on built-in Codex shell or file tools.
- `subfleet hook codex` preserves the 2-second loopback HTTP timeout and fail-open behavior. Integration tests use a fast self-re-exec fake `codex` test helper (`os.Executable()`) to avoid slowing down `task check`.

## Rollout and Data Migration

No backwards compatibility is maintained. Legacy top-level `orchestrator.tools` and `orchestrator.description` move to `orchestrator.clients.antigravity.{tools,description}` and are rejected at the top level. Updated configuration examples are documented in `README.md`, `docs/operation.md`, and `docs/examples/config.full.yaml`.

## Security Considerations

- Managed files (`hooks.json`, `<agent_name>.config.toml`) are written atomically with preserved permissions or `0o600` default (directories `0o750`).
- Profile ownership verification uses `os.Lstat` before mutating any file, rejecting symlinks and user-authored files lacking the ownership marker.
- Hooks remain strictly fail-open and never expose internal diagnostics to the agent beyond the existing `<subfleet>` and `<subfleet_restored>` contract.

## Overengineering and Overspecification Considerations

- **Justified additions**:
  - `OrchestratorClientConfigDecoder` + `orchestrator.clients.<client>`: architectural necessity to keep Antigravity and Codex settings isolated and strictly validated in shared `config.yaml` without leaking client-specific fields into shared config/setup contracts.
  - `hooks.state` re-keying on `--uninstall`: low-cost reuse of the existing `hooks/list` + `config/batchWrite` RPC client to prevent silent trust breakage for third-party hooks when Subfleet hooks are removed before them (`OCCURS` whenever third-party hooks follow Subfleet entries).
  - Unexported `newWithBinary(codexBinary string)`: avoids adding test-only exported constructors or test-only interfaces.
- **Left to implementers**: internal helper naming, unexported struct layouts inside `internal/controller/setup/codex/` and `internal/controller/hook/codex/`, and test table organization.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Problem statement.
- [prd.md](prd.md) - Requirements and critical scenarios.
- [plan.md](plan.md) - Delivery plan.
- `internal/config/interfaces.go`, `internal/config/orchestrator_agent.go` - Orchestrator client decoder contract and config loader.
- `internal/controller/setup/adapter.go`, `internal/controller/setup/antigravity/`, `internal/controller/setup/codex/` - Setup framework and client adapters.
- `internal/controller/hook/token.go`, `internal/controller/hook/codex/` - Shared token extraction and Codex hook adapter.
- `cmd/subfleet/setup.go`, `cmd/subfleet/hook.go`, `internal/app/config.go` - CLI and composition wiring.
