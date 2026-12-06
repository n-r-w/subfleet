# Analysis Results: Antigravity and ACP Driver Practices Across Cloudroom, T3 Code, and Orca

This analysis extracts actionable findings from three open-source coding-agent orchestrators (`davidondrej/cloudroom`, `pingdotgg/t3code`, and `stablyai/orca`) and cross-checks them against Subfleet's own codebase (`internal/driver/tmux/`, `internal/driver/common/`, `internal/usecase/session/`) to prepare two independent workstreams:

- **Track 1 (`tmux` Mode)**: Bug fixes and operational hardening for Subfleet's existing interactive terminal Antigravity driver (`internal/driver/tmux/antigravity`).
- **Track 2 (`ACP` Mode)**: Design and creation of an additional structured Agent Client Protocol driver (`internal/driver/acp`) with Antigravity (`agy acp`) as its first profile and other ACP-capable CLIs as follow-ons.

Each section separates Track 1 and Track 2 explicitly so the two tasks can be planned and executed independently.

## Scope

- **Track 1 (`tmux` Mode) - In scope**:
  - Runtime issues in `agy` that affect Subfleet's existing interactive `tmux` launches (`AGY_CLI_DISABLE_AUTO_UPDATE`, `--disable-telemetry`, async global MCP warmup, `1.5.25` version verification, disk side effects, and API-key settings).
  - Gaps in Subfleet's existing `tmux` observation and SQLite `step_type = 17` error path (`internal/driver/tmux/antigravity/observation/transcript_sqlite.go`, `status/conversation_error.go`).
- **Track 2 (`ACP` Mode) - In scope**:
  - Reusable ACP transport + per-CLI profile architecture used across Cloudroom, T3 Code, and Orca, mapped onto Subfleet's `session.Driver` / `DriverEvent` / `common.Process` contracts.
  - `agy acp` launch flags (verified on local `agy 1.5.25`), concurrency isolation (`--process-per-session` vs standalone / `--gemini-dir`, accounting for Subfleet's per-session `SUBFLEET_*` env vars), protocol lifecycle, system prompt delivery, capabilities, permissions, modes, streaming, steering, background work, compaction, and ACP error/poisoned-session detection.
- **Out of scope**:
  - Overall product/UI architecture of Cloudroom, T3 Code, or Orca (desktop/web/mobile apps, cloud VM sandboxes, session teleportation, cloud OAuth delivery, billing).
  - Protocol analysis of non-ACP drivers (`codex`, `pi`, `claude-code`).

## Key definitions and abbreviations

- **`tmux` mode**: Subfleet's existing Antigravity runtime (`internal/driver/tmux` + `internal/driver/tmux/antigravity`), which runs interactive `agy` inside a `tmux` pane, detects readiness from screen/log output, discovers session IDs via presence locks, observes transcripts via JSONL/SQLite, and sends input/interrupts as terminal keys.
- **`ACP` mode**: A proposed additional Subfleet runtime (`internal/driver/acp` + per-CLI profiles such as `internal/driver/acp/antigravity`) communicating with CLIs over JSON-RPC 2.0 `stdin`/`stdout` (Agent Client Protocol) without `tmux` or terminal screen scraping.
- **Shared ACP server pool**: Orca's pattern of multiplexing multiple Antigravity sessions onto one `agy acp --process-per-session` process per credential store to prevent parallel `agy acp` processes from running crash-recovery against each other.
- **Reactive wakeup / post-`end_turn` update**: Unsolicited `session/update` notifications emitted by `agy acp` after `session/prompt` already returned `end_turn` (when a background command, subagent, or scheduled task finishes).
- **Poisoned session**: A saved Antigravity conversation whose state can no longer be sent to the model (corrupted thought signature, internal placeholder model enum leak, or failed executor rebuild), requiring a fresh conversation instead of retrying the same session ID.
- **Managed agent definition**: A Subfleet-rendered Markdown file with YAML frontmatter in `~/.gemini/config/agents/<name>.md` passed to `agy` via `--agent <name>`.

## Executive Summary

Cross-checking Cloudroom, T3 Code, and Orca against Subfleet's actual implementation yields clear, concrete inputs for both tracks:

1. **Track 1 (`tmux` Mode - bug fixes and hardening)**:
   - Subfleet's `internal/driver/tmux/terminal.go` already handles live pane process-group teardown (`reapGroup`: `SIGTERM` -> `100ms` -> `SIGKILL` on `-group`), so normal pane close already cleans up child MCP servers in the pane's process group.
   - Real gaps to fix in `tmux` mode are: injecting `AGY_CLI_DISABLE_AUTO_UPDATE=true` (exact `"true"`, not `"1"`; requires a small profile-env hook because `tmux.Profile` currently builds only CLI args) and evaluating `--disable-telemetry`; verifying `agy 1.5.25` in `compatibility.go`; and checking whether `observation/transcript_sqlite.go` (`shouldCheckTerminalDBError` skips `ReadTerminalError` whenever `Answer != ""`) can misclassify mid-turn `step_type = 17` errors or assistant-text quota/verification notices, plus recognizing poisoned-session errors in `status/conversation_error.go`.
2. **Track 2 (`ACP` Mode - additional driver)**:
   - All three reference projects drive Antigravity through `agy acp` on top of one reusable ACP engine plus thin per-CLI profiles, matching Subfleet's `driver/<protocol>` + `<profile>` architecture and opening a shared path to ~10+ ACP CLIs.
   - Checking Subfleet's own `common.AgentEnv` (`SUBFLEET_CALLER`, `SUBFLEET_SESSION_ID`, `SUBFLEET_DEPTH`) reveals an important constraint: unlike Orca, Subfleet relies on per-session environment variables (and `--agent`) for nested delegation and roles, which conflict with sharing one `agy acp --process-per-session` front process across sessions. A focused live probe on `agy 1.5.25` is needed to test concurrent standalone `agy acp` behavior, `--agent` frontmatter enforcement, and exact `1.5.25` `configOptions` IDs before finalizing `driver/acp` design.

## Background and Context

Subfleet currently runs three backend drivers (`docs/arch.md`, `internal/usecase/session/interfaces.go`):
- `internal/driver/pi`: structured JSON-RPC (`pi --mode rpc`) over `common.Process`.
- `internal/driver/codex`: structured protocol over `common.Process`.
- `internal/driver/tmux` + `internal/driver/tmux/antigravity`: interactive terminal driver verified on `agy` 1.5.20-1.5.22.

Every Subfleet driver implements `session.Driver` (`PrepareLaunch`, `PrepareResume`, `ValidateSaved`, `Launch`) and returns a per-session `AgentHandle` emitting ordered `DriverEvent` values (`BackendSessionBound`, `TurnAccepted`, `SteeringQueued`/`SteeringDelivered`, `Output`, `TurnSettled`, `ProcessExit`, `ObservationLost`). Subfleet passes per-session delegation metadata via `common.AgentEnv` (`SUBFLEET_CALLER`, `SUBFLEET_SESSION_ID`, `SUBFLEET_DEPTH`) and does not inject MCP server URLs into drivers.

Keeping `tmux` mode reliable is a separate task from adding `ACP` mode as an additional structured driver for `agy acp` and future ACP CLIs.

## Method and Data Sources

- Static code inspection of three external repositories (shallow clones at HEAD on 2026-12-06):
  - **Cloudroom** (`https://github.com/davidondrej/cloudroom`): `core/docs/harnesses.md`, `core/src/runtime/{mod.rs,antigravity.rs,cursor.rs}`, `gui/plugins/provider-acp/src/known-agents.ts`, `gui/packages/provider-bridge-acp/src/{dialect.ts,antigravity.ts,delta-translation.ts}`, `gui/packages/provider-bridge-acp/src/bridge/{bridge.ts,provider-maintenance.ts}`, `gui/packages/process-utils/src/antigravity-status.ts`, `gui/plugins/accounts/src/antigravity.ts`.
  - **T3 Code** (`https://github.com/pingdotgg/t3code`): `docs/user/providers-antigravity.md`, `apps/server/src/provider/antigravityAuthSupport.ts`, `apps/server/src/provider/Drivers/AntigravityDriver.ts`, `apps/server/src/provider/acp/{AntigravityAcpSupport.ts,AntigravityProtocol.ts,AntigravityTurnOutcome.ts,AntigravitySessionFiles.ts}`.
  - **Orca** (`https://github.com/stablyai/orca`): `docs/site/content/docs/agents/antigravity.mdx`, `src/main/antigravity/{antigravity-acp-launch-spec.ts,antigravity-cli-settings.ts,antigravity-process-per-session.ts,antigravity-process-cwd.ts}`, `src/main/acp/launch/{acp-launch-registry.ts,acp-session-meta.ts,acp-instructions.ts}`, `src/main/acp/shared-server/acp-shared-server-pool.ts`, `src/main/acp/fixtures/antigravity-v1.4.3-options.json`, `src/main/acp/acp-dialects/{antigravity-dialect.ts,antigravity-executor-error.ts,antigravity-quota-notice.ts,antigravity-child-sessions.ts}`.
- Static inspection of Subfleet's own codebase:
  - `docs/arch.md`
  - `internal/usecase/session/{interfaces.go,driver_event.go}`
  - `internal/driver/common/process.go`
  - `internal/driver/tmux/{launch.go,terminal.go,pane.go,handle.go,recovery.go}`
  - `internal/driver/tmux/antigravity/{registration.go,compatibility.go}`, `launch/interactive_args.go`, `agents/managed_definition.go`, `status/conversation_error.go`, `discovery/presence_lock.go`, `observation/transcript_sqlite.go`.
- Local read-only CLI inspection: `agy --version` (`1.5.25`) and `agy acp --help`.
- **Limitations**: No live `agy acp` JSON-RPC session was executed during this analysis. Runtime ACP behaviors on `agy 1.5.25` require verification in the Track 2 live probe.

## Observations

### Track 1: Findings applicable to `tmux` Mode (`internal/driver/tmux/antigravity`)

- **Background self-update requires `AGY_CLI_DISABLE_AUTO_UPDATE=true`**: Cloudroom (`gui/packages/process-utils/src/antigravity-status.ts`) and Orca (`antigravity-acp-launch-spec.ts`) both set `AGY_CLI_DISABLE_AUTO_UPDATE=true`, documenting that in `agy 1.5.20` `"1"` does nothing while `"true"` disables background self-updates. Subfleet's `internal/driver/tmux/launch.go` passes only `backend.Env` + `PATH` + `common.AgentEnv(...)`, and `tmux.Profile` has no method to supply profile default env vars. `interactive_args.go` also does not pass `--disable-telemetry`.
- **Verified version drift**: Local `agy --version` reports `1.5.25`, while `internal/driver/tmux/antigravity/compatibility.go` lists `1.5.20`-`1.5.22` as verified.
- **Child MCP process teardown is already handled for live panes in `driver/tmux`**: Cloudroom (`antigravity-status.ts`) found that `agy` leaves child MCP servers running in its process group when `agy` exits unless the process group is signaled (`killpg`). Inspection of `internal/driver/tmux/pane.go:103-107` and `terminal.go:172-248` confirms Subfleet already records `t.group = p.pid` on live panes and runs `reapGroup()` (`SIGTERM` -> `100ms` -> `SIGKILL` on `-group`) before `kill-pane` on both `handle.Close()` and `ReleaseResource()`. The only intentional POSIX boundary is `terminal.go:213-216`: if `agy` already exited (`p.dead == true`) before `Close()`, `releaseGroup` skips signaling because a dead pane no longer proves ownership of that numeric PGID.
- **Async global MCP server startup**: T3 Code (`AntigravityAcpSupport.ts`, `providers-antigravity.md`) records that `agy` loads servers from `~/.gemini/config/mcp_config.json` asynchronously after startup (up to 5 seconds if a server is slow or broken), so a prompt sent immediately after startup can miss their tools.
- **Error detection in Subfleet's `transcript_sqlite.go` and `status/conversation_error.go`**:
  - `status/conversation_error.go` already decodes `step_type = 17` (`ERROR_MESSAGE`) and `status = 3` (`DONE`) protobuf rows from `conversations/<id>.db`, returning `fullErr` / `userErr` / `shortErr`.
  - `observation/transcript_sqlite.go:164-169` (`shouldCheckTerminalDBError`) queries `status.ReadTerminalError` only when `drainedIdle && o.checkpoint.Answer == "" && o.checkpoint.LastStep != nil`.
  - T3 Code (`AntigravityTurnOutcome.ts`) and Orca (`antigravity-executor-error.ts`) document concrete `agy` error payloads relevant to both terminal and ACP turns: `VALIDATION_REQUIRED` (HTTP 403 / `PERMISSION_DENIED`, with `validation_url` embedded in the error payload), poisoned-session errors (`INVALID_THINKING_SIGNATURE` / `Corrupted thought signature` and `unknown model key MODEL_PLACEHOLDER_*`), and transient mid-turn errors (`UNAUTHENTICATED (code 401): ... Expected OAuth 2 access token` and post-reply `404`).
- **On-disk side effects and session artifacts**: T3 Code records that `agy` creates empty `.gemini/skills` and `.agents/skills` directories in workspaces on start (`providers-antigravity.md`), and writes per-session state across `conversations/<id>.db` (plus `-wal`, `-shm`, `-journal`), `brain/<id>`, and `annotations/<id>.pbtxt` (`AntigravitySessionFiles.ts`).
- **API-key authentication caveat**: Orca (`antigravity.mdx`) notes that setting `GEMINI_API_KEY` alone can still trigger Google sign-in unless `~/.gemini/antigravity-cli/settings.json` sets `"modelProvider": "gemini"`.
- **Native quota command**: From `agy 1.5.22+`, `agy usage` reads quota directly (T3 Code), superseding Cloudroom's PTY `statusLine` hack.

### Track 2: Findings applicable to `ACP` Mode (`internal/driver/acp` + `antigravity` profile)

#### Shared ACP transport + profile pattern
- **Cloudroom**: One shared protocol engine (`core/src/runtime/cursor.rs` in Rust; `gui/packages/provider-bridge-acp/src/bridge/bridge.ts` in TypeScript) drives ~10 ACP CLIs (Antigravity, Cursor, OpenCode, OpenClaw, Droid, Kimi, Hermes, Devin, Grok, Agent Zero) via thin `Flavor` / `AcpDialect` descriptors.
- **T3 Code**: One shared `AcpSessionRuntime` (`@t3tools/provider-acp`) drives Antigravity via support modules (`AntigravityAcpSupport.ts`, `AntigravityProtocol.ts`, `AntigravityTurnOutcome.ts`, `AntigravitySessionFiles.ts`).
- **Orca**: One shared `src/main/acp/` engine drives ~20 ACP CLIs via per-agent `AcpLaunchSpec` and `AcpDialect`.
- **Subfleet process-group primitive**: `internal/driver/common/process.go` (`StartProcess`) already spawns stdio drivers in an independent POSIX process group (`Setpgid: true`) and sends `SIGKILL` to `-pid` in `reap()` as well as `SIGTERM` -> `SIGKILL` in `Close()`, which automatically prevents orphaned child MCP servers for per-session ACP processes.

#### `agy acp` CLI flags, version gates, and concurrency
- Local `agy 1.5.25` `agy acp --help` exposes `--stdio` (default), `--agent`, `--dangerously-skip-permissions`, `--disable-telemetry`, `--log-file` (`--cli_log_file`), `--add-dir`, `--sandbox`, `--process-per-session`, `--gemini-dir`, `--app-data-dir`, and `--cli_dir_name`.
- Orca (`src/main/antigravity/antigravity-cli-settings.ts`) confirms that `agy acp` exits on undefined or TUI-only flags (such as `--mode`, `--settings`, `--resume`), while forwarding `--agent`, `--add-dir`, `--log-file`, `--sandbox`, and `--disable-telemetry`.
- Version milestones observed across the three projects: `1.5.0` (`agy acp` + prompt steering), `1.5.1+` (all models open to non-allowlisted ACP clients), `1.5.5+` (ACP `/compact`), `1.5.10+` (`session/prompt` stays open during backgrounded `run_command`), `1.5.15+` (Orca minimum for reliable background/subagent behavior), `1.5.21+` (`AGY_CLI_FORCE_FILE_TOKEN_STORAGE=true`).
- **Cross-process crash-recovery contention (Orca)**: Concurrent standalone `agy acp` processes sharing one store run crash-recovery against each other (`antigravity-acp-launch-spec.ts`). Orca mitigates this by pooling one shared `agy acp --process-per-session` process per credential store with an empty isolated server `cwd` (so `$HOME` or unrelated workspace `AGENTS.md` never leak), stripping process-wide `--dangerously-skip-permissions`, enforcing permissions per session via `session/request_permission`, and publishing per-session tool caller identity via an on-disk side channel (`publishSessionEnv`) because a shared process cannot carry per-session env vars.
- **Directory isolation alternative (T3 Code)**: Launches `agy acp --gemini-dir <profileDir> --app-data-dir antigravity-acp`, noting `--app-data-dir` is always joined beneath `--gemini-dir` even when an absolute path is supplied (`antigravityAuthSupport.ts`).

#### Handshake, capabilities, system prompt, modes, and permissions
- `initialize` uses `protocolVersion: 1`.
- **`fs.writeTextFile` must stay `false` (T3 Code)**: Advertising `clientCapabilities.fs.writeTextFile: true` causes `agy` to replace native diff edits with whole-file `client_edit_file` (`AntigravityAcpSupport.ts`). Both Cloudroom (`core/`) and T3 Code also set `terminal: false`.
- **Agent questions and `interaction_*` trap (Orca)**: Advertising `clientCapabilities: { elicitation: { form: {} } }` delivers agent questions as structured forms with free-text fields. Without it, `agy` asks questions via `session/request_permission` with `toolCallId` starting with `interaction_`; Orca warns these must never be auto-approved even in full-access mode and only accept one offered `optionId` (`antigravity-dialect.ts`). Risky `Allow Always` options can carry `_meta["agy.security.warning"]`.
- **Native system prompt append (T3 Code and Orca)**: When `initialize` returns `agentCapabilities._meta.antigravity.systemPrompt.append === true`, passing `_meta: { antigravity: { systemPrompt: { append: text } } }` in `session/new` appends standing instructions. Orca verified on `agy 1.5.20` that `agy` persists these instructions with the session across process restarts (`acp-instructions.ts`).
- **Session modes (`session/set_mode`)**: Orca's `antigravity-v1.4.3-options.json` fixture shows `modes` / `configOptions[id="mode"]` listing `default`, `auto_edit`, `yolo`, while T3 Code (`AntigravityAcpSupport.ts`) and Orca (`antigravity-acp-launch-spec.ts`) on `agy 1.5.x` record that `agy` CLI rejects `yolo` and `auto_edit` in `session/set_mode` and rejects `auto` unless listed in `availableModes` (accepted values: `default`, `accept-edits`, conditional `auto`). Full access uses either `--dangerously-skip-permissions` (single-session process) or client-side `session/request_permission` approval (shared server).
- **Config option ID vs category**: In Orca's `1.4.3` fixture, the reasoning option has `id: "thinking_level"` and `category: "thought_level"`, whereas Cloudroom's `antigravity.rs` looks up `id == "thought_level"` and T3 Code (`AntigravityAcpSupport.ts:274`) matches by `category === "thought_level"`.
- **Unadvertised HTTP MCP servers (T3 Code)**: `agy 1.5.22` advertises no `mcpCapabilities`, yet accepts HTTP `mcpServers` in `session/new` (`acceptsUnadvertisedHttpMcp: true`). Subfleet's current `session.Driver` does not inject MCP server URLs (child sessions inherit `SUBFLEET_*` env vars and use the user's configured MCP setup).
- **Built-in `schedule` tool**: `agy` has no CLI flag to disable `schedule`. Cloudroom injects a `PreToolUse` hook into `~/.gemini/config/hooks.json` guarded by `$ROOM_THREAD_ID`, whereas Subfleet already excludes `schedule` via managed agent `tools` frontmatter (`agents/managed_definition.go`).

#### Session lifecycle, streaming, steering, background work, compaction, and ACP errors
- **Resume, model, and `thought_level`**:
  - `session/resume` avoids replaying full history (preferred over `session/load` in Cloudroom `core/`, T3 Code, and Orca).
  - Model and reasoning (`none`, `low`, `medium`, `high`, `xhigh`, `max`) use `session/set_config_option`. `agy` resets `thought_level` on resume, so clients re-apply it on resume and before turns with changed effort (Cloudroom).
  - On `agy 1.5.12`, `session/new` sometimes returned an empty model list while `session/set_config_option` still accepted a model ID; `agy models` prints a TSV catalog (Cloudroom).
  - When Google's servers are unreachable, `session/load` can hang indefinitely, requiring process kill on cancel (Cloudroom `bridge.ts`).
  - `agy 1.5.12` ignored `cwd` passed to `session/load` and ran commands in the workspace URI stored in `trajectory_metadata_blob` inside `conversations/<id>.db` (Cloudroom `antigravity-status.ts`, T3 Code `AntigravitySessionFiles.ts`).
- **Hidden `end_turn` failures and retries**:
  - `agy acp` reports upstream failures as ordinary assistant text followed by `stopReason: "end_turn"` (or `stopReason: "refusal"` for `QUOTA_EXHAUSTED` per T3 Code).
  - **Internal retry (NOT a failure)**: `⚠ Model produced invalid output.` is emitted by `agy 1.5+` while retrying an empty model reply (Orca `antigravity-dialect.ts`).
  - **Failure notices**: `⚠ Individual quota reached...`, `⚠ Third-party quota reached...`, `⚠ You have exhausted your quota/capacity on this model...`, `⚠ Verification Required`, `⚠ <GOOGLE_RPC_STATUS> (code 4xx/5xx)...`, `⚠ agent executor error: ...`, `⚠ failed to construct executor: plan model not specified`, `⚠ request failed (code 4xx/5xx)...`, `⚠ There was a network issue connecting to the server, please try again.` (Cloudroom `antigravity.rs`, Orca `antigravity-executor-error.ts`, `antigravity-quota-notice.ts`).
  - **Structured SQLite confirmation (T3 Code)**: Recording the step index in `conversations/<id>.db` before `session/prompt` and checking for a new `step_type = 17` row after `end_turn` yields exact HTTP/gRPC codes, `VALIDATION_REQUIRED` + `validation_url`, and `INVALID_THINKING_SIGNATURE`. When only `"⚠ Verification Required"` is seen without SQLite details, Cloudroom parses `"validation_url"` from the `agy` log file.
  - **Poisoned sessions**: `Corrupted thought signature` / `INVALID_THINKING_SIGNATURE`, `MODEL_PLACEHOLDER_*`, and `Failed to rebuild agent: ...` (after which `agy` returns `Session not found: <id>`) break the session permanently (T3 Code, Orca).
- **Steering and step boundaries**: On `agy 1.5.0+`, sending a concurrent `session/prompt` steers an active turn without cancelling background work; `agy` emits `usage_update` at the end of each model step, marking the boundary between pre-steer and post-steer output (T3 Code `AntigravityProtocol.ts`, Orca `antigravity-dialect.ts`).
- **Background work and child subagents**: From `1.5.10+`, backgrounded `run_command` calls keep `session/prompt` open (`inTurnBackgroundExecute`), while commands past `WaitMsBeforeAsync`, subagents, and `schedule` can still emit `session/update` after `end_turn`. Native subagents/Swarm emit custom `antigravity/session/child_update` notifications (`rootSessionId`, `childSessionId`, `type`, `state`, `tokens`, `error`; Orca `antigravity-child-sessions.ts`). Subfleet's `DriverEvent` model (`internal/usecase/session/driver_event.go`) has no unsolicited auto-turns or background-task records, only turn-scoped `Output` and `TurnSettled`.
- **Compaction (`/compact`)**: Must send bare `"/compact"` only (trailing text runs as another turn per Orca); empty `end_turn` means success, non-empty rejection text means failure (Cloudroom); `usage_update` during compaction carries stale pre-compaction totals (Orca `compactionUsageIsStale`).
- **Tool call normalization (Orca)**: `agy` sends mixed-case keys (`CommandLine`/`command_line`/`commandLine`, `Cwd`/`WorkingDirectory`/`working_dir`, `combinedOutput`/`combined_output`, `exitCode`/`exit_code`) and puts the full command line into `toolCall.title` for `execute` calls.

## Analysis and Interpretations

### Track 1: `tmux` Mode (`internal/driver/tmux/antigravity`)

- **Auto-update suppression is a high-value fix that needs a small `tmux.Profile` env hook**:
  - Evidence: Inspection of `internal/driver/tmux/launch.go` and `internal/driver/tmux/antigravity/launch/interactive_args.go` vs Cloudroom (`antigravity-status.ts`) and Orca (`antigravity-acp-launch-spec.ts`). Because Subfleet routes Antigravity behavior by probed CLI version (`compatibility.go`), an unmanaged background `agy` self-update can shift CLI behavior mid-session. Adding profile default env support (setting `AGY_CLI_DISABLE_AUTO_UPDATE=true` unless overridden) and evaluating `--disable-telemetry` eliminates this risk.
- **No process-group teardown bug exists on live `tmux` pane close**:
  - Evidence: Code inspection of `internal/driver/tmux/pane.go:103-107` and `terminal.go:172-248`. Subfleet already terminates `-group` (`SIGTERM` -> `SIGKILL`) before `kill-pane`, matching Cloudroom's `killpg` mitigation for `agy`'s child MCP servers. No Track 1 change is needed here.
- **Check `transcript_sqlite.go` and `status/conversation_error.go` against mid-turn and poisoned-session failures**:
  - Evidence: Inspection of `internal/driver/tmux/antigravity/observation/transcript_sqlite.go:164-169` and `status/conversation_error.go:104-152` vs T3 Code (`AntigravityTurnOutcome.ts`) and Orca (`antigravity-executor-error.ts`). Subfleet already surfaces `step_type = 17` errors when `o.checkpoint.Answer == ""`, so two specific improvements are worth evaluating: (1) check whether a turn that produced partial assistant text before failing with a `step_type = 17` row is silently settled as a normal answer because `shouldCheckTerminalDBError` requires `Answer == ""`, and (2) surface `VALIDATION_REQUIRED` (`validation_url`) and poisoned-session diagnostics (`INVALID_THINKING_SIGNATURE`, `MODEL_PLACEHOLDER_*`) cleanly.
- **Verify `1.5.25` route compatibility and document async MCP warmup**:
  - Evidence: Local `agy --version` (`1.5.25`) vs `compatibility.go` (`1.5.20`-`1.5.22`), and T3 Code's `waitForAntigravityProfileMcpServers` finding (0-5s async `mcp_config.json` loading after startup).

### Track 2: `ACP` Mode (`internal/driver/acp` + `antigravity` profile)

- **A shared `internal/driver/acp` transport + thin profile matches Subfleet's architecture and unlocks ~10+ CLIs**:
  - Evidence: Convergence across Cloudroom (`cursor::Protocol` + `Flavor`), T3 Code (`AcpSessionRuntime`), and Orca (`src/main/acp` + `AcpLaunchSpec`/`AcpDialect`), compared with Subfleet's existing `driver/tmux` + `driver/tmux/antigravity` boundary (`docs/arch.md`). Generic JSON-RPC 2.0 stdio transport (built on `common.Process`), handshake, session lifecycle, cancellation, and `session/update` normalization belong in `internal/driver/acp`; CLI flags, version routing (`common.Compatibility[T]`), quirk classification, and managed-agent wiring belong in per-CLI profiles (starting with `internal/driver/acp/antigravity`, followed by CLIs such as OpenCode, Cursor, Kimi, Droid, Hermes, or Devin).
- **Subfleet's per-session `SUBFLEET_*` env vars create a sharp trade-off against Orca's shared `agy acp --process-per-session` pool**:
  - Evidence: Inspection of `internal/driver/common/process.go:44-51` (`SUBFLEET_CALLER`, `SUBFLEET_SESSION_ID`, `SUBFLEET_DEPTH`) and `internal/driver/tmux/antigravity/launch/interactive_args.go` (`--agent`) vs Orca's `antigravity-acp-launch-spec.ts:196-206`. On a shared `agy acp --process-per-session` process, all sessions share one process environment and one `--agent` flag; Orca had to build an on-disk side channel (`publishSessionEnv`) and drop process-wide flags to make pooling work. Therefore, Subfleet must test whether standalone per-session `agy acp` processes actually collide on `1.5.25` (and whether `--gemini-dir` / `--app-data-dir` isolation avoids contention cleanly) before accepting the complexity of a shared server pool.
- **Role delivery (`--agent` vs `_meta.antigravity.systemPrompt.append`) follows directly from the process topology**:
  - Evidence: Orca (`antigravity-cli-settings.ts:15`) confirms `agy acp` accepts `--agent`, while T3 Code (`AntigravityAcpSupport.ts`) and Orca (`acp-instructions.ts`) deliver per-session instructions via `_meta.antigravity.systemPrompt.append` (persisted across resume on `1.5.20`). With per-session `agy acp` processes, `--agent <name>` can reuse Subfleet's `ManagedAgentManager` (including `tools` frontmatter and `schedule` exclusion) if live testing confirms enforcement; on a shared server, `_meta.antigravity.systemPrompt.append` is required instead.
- **ACP turn settlement for Antigravity should combine protocol signals with Subfleet's existing SQLite `step_type = 17` decoder**:
  - Evidence: T3 Code's `AntigravityTurnOutcome.ts` + Orca's `antigravity-dialect.ts` + Subfleet's existing `status/conversation_error.go`. Checking ACP `stopReason` (`refusal` = quota), filtering `⚠`-notices (ignoring `⚠ Model produced invalid output.` retries), and confirming via `step_type = 17` (with `--log-file` as fallback for `validation_url`) catches hidden `end_turn` failures and poisoned sessions reliably.
- **Protocol invariants to bake into `driver/acp` from day one**:
  - Evidence: Cross-project findings from Cloudroom, T3 Code, Orca, and `antigravity-v1.4.3-options.json`. Keep `clientCapabilities.fs.writeTextFile = false` and `terminal = false`; never auto-approve `interaction_*` permission requests (or declare `elicitation.form`); match the reasoning config option by `category == "thought_level"` rather than hardcoding `id` (`"thinking_level"` vs `"thought_level"`); tolerate non-JSON stdout lines; re-apply reasoning effort on `session/resume`; bound `session/resume`/`session/load` with a timeout that kills the process when offline; send bare `"/compact"` and ignore stale compaction `usage_update`; normalize mixed-case `agy` tool keys; and safely ignore unsolicited post-`end_turn` `session/update` frames while idle (matching Subfleet's turn-scoped `DriverEvent` contract).

## Hypotheses and Tests

### Track 1: `tmux` Mode Verification

- **Hypothesis T1 (`AGY_CLI_DISABLE_AUTO_UPDATE=true` and `agy 1.5.25` interactive parity)**: Interactive `agy 1.5.25` passes existing `internal/driver/tmux/antigravity` readiness, presence-lock discovery, transcript observation, and interrupt tests with `AGY_CLI_DISABLE_AUTO_UPDATE=true` (and optional `--disable-telemetry`).
  - Test: Run existing `internal/driver/tmux/antigravity` integration checks against local `agy 1.5.25`. Effort: low (20 minutes).
- **Hypothesis T2 (Partial-answer + `step_type = 17` edge case)**: When an interactive `agy` turn emits partial assistant text and then fails with a `step_type = 17` error step, `shouldCheckTerminalDBError` (`o.checkpoint.Answer == ""`) currently skips `ReadTerminalError` and settles the partial text as success.
  - Test: Add a unit test in `internal/driver/tmux/antigravity/observation/` simulating partial `Answer` + trailing `step_type = 17` row and verify current vs desired settlement behavior. Effort: low (15 minutes).

### Track 2: `ACP` Mode Live Probes (`agy 1.5.25`)

- **Hypothesis A1 (`--agent` enforcement under `agy acp`)**: `agy acp --agent <managed-name>` loads `~/.gemini/config/agents/<managed-name>.md`, applies its system prompt, and enforces its `tools` allowlist (including excluding `schedule`).
  - Test: Run a live `agy acp --agent <test-role> --dangerously-skip-permissions --disable-telemetry` session on `1.5.25` and check tool availability and prompt adherence. Effort: low (30 minutes).
- **Hypothesis A2 (Concurrent standalone `agy acp` vs `--process-per-session` / `--gemini-dir`)**: Two parallel standalone `agy acp` processes against the same `~/.gemini/antigravity-cli` exhibit crash-recovery contention on `1.5.25`, whereas either `--process-per-session` or isolated `--gemini-dir` avoids it.
  - Test: Run two concurrent turns in two different directories on `1.5.25` under standalone `agy acp`, isolated `--gemini-dir`, and shared `--process-per-session`; inspect logs, `pwd`, `AGENTS.md` isolation, and conversation DB integrity. Effort: low-medium (1 hour).
- **Hypothesis A3 (`_meta.antigravity.systemPrompt.append`, `configOptions`, `modes`, and `session/resume`)**: `agy 1.5.25` advertises `_meta.antigravity.systemPrompt.append: true`, persists appended instructions across `session/resume`, exposes `model` / `thought_level` (`category: "thought_level"`) / `mode` config options, skips history replay on `session/resume`, resets `thought_level` on resume, and keeps `cwd` intact in the same bound directory.
  - Test: Capture full `initialize`, `session/new`, `session/set_config_option`, and `session/resume` JSON-RPC transcripts on `1.5.25`. Effort: low (30 minutes).
- **Hypothesis A4 (Cancel, steering, background commands, and `/compact`)**: `session/cancel` settles with `stopReason: "cancelled"`; a concurrent `session/prompt` steers with `usage_update` marking step boundaries; background commands past `WaitMsBeforeAsync` emit post-`end_turn` updates; bare `"/compact"` completes with empty text and stale `usage_update`.
  - Test: Script all four flows on `1.5.25` and save JSONL transcripts as unit-test fixtures. Effort: medium (1 hour).

## Options and Trade-offs

Options are grouped independently per track.

### Track 1: `tmux` Mode (`internal/driver/tmux/antigravity`)

- **OPT.01**: Full targeted hardening of `internal/driver/tmux/antigravity` - add `AGY_CLI_DISABLE_AUTO_UPDATE=true` (via a small profile default env hook) and evaluate `--disable-telemetry`, verify `1.5.25` compatibility, review `shouldCheckTerminalDBError` for partial-answer + `step_type = 17` failures, and extend `status/conversation_error.go` diagnostics for `VALIDATION_REQUIRED` (`validation_url`) and poisoned-session errors.
  - **Pros**: Immediately improves reliability and operator diagnostics of `tmux` mode; error-classification logic can be shared later with `ACP` mode.
  - **Cons**: Does not remove `tmux` TUI fragility (screen scraping, presence locks, keystrokes).
  - **Risks**: Low; all changes stay within `driver/tmux` and `driver/tmux/antigravity`.
  - **Cost/effort**: Low (0.5-1 day).
  - **When to choose**: Choose as the standard hardening pass for `tmux` mode.

- **OPT.01.1**: Minimal launch-safety-only fix on `internal/driver/tmux/antigravity` (`AGY_CLI_DISABLE_AUTO_UPDATE=true` + `1.5.25` verification only, deferring error-classification extensions).
  - **Pros**: Fastest possible fix (1-2 hours).
  - **Cons**: Leaves poisoned-session and partial-answer error diagnostics weaker in `tmux` mode.
  - **Risks**: Low.
  - **Cost/effort**: Very low (hours).
  - **When to choose**: Choose only if minimizing immediate change size takes priority over diagnostic coverage.

### Track 2: `ACP` Mode (`internal/driver/acp`)

- **OPT.02**: Build a reusable `internal/driver/acp` transport with `internal/driver/acp/antigravity` as its first profile (mirroring `internal/driver/tmux` + `internal/driver/tmux/antigravity`).
  - **Pros**: Eliminates TUI scraping, presence locks, and keystroke injection for Antigravity ACP sessions; provides structured streaming (thinking, text, tool calls, usage, child updates), native `sessionId`, `session/cancel`, and concurrent steering; provides one shared protocol foundation for ~10+ ACP CLIs (OpenCode, Cursor, Kimi, Droid, Hermes, Devin, etc.).
  - **Cons**: Requires upfront design of `acp.Profile` boundaries, Antigravity concurrency topology, ACP quirk handling, and integration tests.
  - **Risks**: Minor ACP schema/flag shifts across `agy` releases (mitigated by `common.Compatibility[T]` version routing); trade-off between shared `--process-per-session` and Subfleet's per-session `SUBFLEET_*` env vars / `--agent`.
  - **Cost/effort**: Medium (probe + PRD/technical solution + implementation + tests).
  - **When to choose**: Choose as the architecture for Subfleet's additional `ACP` mode.

- **OPT.03**: Build a dedicated Antigravity-only ACP driver (`internal/driver/antigravity`) without a shared `driver/acp` layer.
  - **Pros**: Marginally less initial indirection than `OPT.02`.
  - **Cons**: Duplicates JSON-RPC ACP framing, handshake, prompt/cancel, and update translation as soon as a second ACP CLI is added.
  - **Risks**: Couples generic ACP mechanics to Antigravity-specific workarounds.
  - **Cost/effort**: Medium (nearly identical to `OPT.02`).
  - **When to choose**: Choose only if Subfleet explicitly rules out supporting any other ACP CLI.

## Recommendation

Execute Track 1 and Track 2 as two separate deliverables:

- **For Track 1 (`tmux` Mode)**: Adopt **OPT.01**. Execute it independently with its own focused ticket/PR so `tmux` Antigravity sessions immediately gain auto-update protection (`AGY_CLI_DISABLE_AUTO_UPDATE=true`), verified `1.5.25` support, and stronger `step_type = 17` failure diagnostics.
- **For Track 2 (`ACP` Mode)**: Adopt **OPT.02** (`internal/driver/acp` + `internal/driver/acp/antigravity` as an additional driver), gated by running the Track 2 live probe (Hypotheses A1-A4) on local `agy 1.5.25` before finalizing the technical solution.

- **Rationale**:
  - Separating the two tracks keeps `tmux` bug fixes small and immediately shippable while `ACP` mode is designed cleanly from scratch.
  - For `ACP` mode, all three reference orchestrators converged on a shared ACP engine plus thin per-CLI profiles; testing `agy 1.5.25` concurrency and `--agent` enforcement upfront avoids choosing a process topology that clashes with Subfleet's per-session `SUBFLEET_*` environment variables.

## Action Plan

### Track 1: `tmux` Mode Improvements (Independent, Short-Term)

1. **T1.1 (Launch safety & `1.5.25` compatibility)**: Add profile default env support in `driver/tmux` so Antigravity sets `AGY_CLI_DISABLE_AUTO_UPDATE=true` (and evaluate `--disable-telemetry`), and verify `agy 1.5.25` against `compatibility.go` (Hypothesis T1).
   - Success criteria: `agy` launches carry `AGY_CLI_DISABLE_AUTO_UPDATE=true`; `compatibility.go` and tests cover `1.5.25`.
2. **T1.2 (SQLite `step_type = 17` error diagnostics)**: Verify Hypothesis T2 (`shouldCheckTerminalDBError` with partial assistant answer) and extend `status/conversation_error.go` to surface `VALIDATION_REQUIRED` (`validation_url`) and poisoned-session errors (`INVALID_THINKING_SIGNATURE` / `Corrupted thought signature`, `MODEL_PLACEHOLDER_*`).
   - Success criteria: Unit and integration tests cover partial-answer terminal errors and poisoned/verification payloads; `task check` passes.

### Track 2: New `ACP` Mode (Separate Feature Track)

1. **T2.1 (Live `agy 1.5.25` ACP probe)**: Run a disposable probe script testing Hypotheses A1-A4 (`--agent`, concurrent standalone processes vs isolated `--gemini-dir` vs `--process-per-session`, `_meta.antigravity.systemPrompt.append`, `configOptions`/`modes`, `session/resume`, `session/cancel`, steering, background commands, `/compact`, and `step_type = 17` on errors).
   - Success criteria: Recorded JSON-RPC wire transcripts answering QST.01, QST.02, and QST.05, reusable as golden test fixtures.
2. **T2.2 (Feature specification & technical solution)**: Author `docs/specs/features/<acp-driver>/` defining `internal/driver/acp` + `internal/driver/acp/antigravity` as an additional driver, covering config schema, concurrency topology, role delivery, error/poisoned-session detection, and idle/in-turn handling of background updates.
   - Success criteria: Approved PRD and technical solution with clean `driver/acp` vs `driver/acp/antigravity` boundaries.
3. **T2.3 (Implementation & follow-on profiles)**: Implement `internal/driver/acp` and `internal/driver/acp/antigravity` with unit and integration tests; afterwards evaluate adding thin profiles for additional ACP CLIs (OpenCode, Cursor, Kimi, Droid, Hermes, Devin).
   - Success criteria: `task check` passes with race detector; adding a second ACP CLI requires only a thin profile package.

## Assumptions

- **Track 1 (`tmux` Mode)**: Setting `AGY_CLI_DISABLE_AUTO_UPDATE=true` does not alter interactive `agy` readiness, presence-lock, or transcript behavior. Verified in Action Plan T1.1.
- **Track 2 (`ACP` Mode)**: Local `agy 1.5.25` supports the ACP surface (`protocolVersion: 1`, `session/new`, `session/resume`, `session/set_config_option`, `session/prompt`, `session/cancel`, `session/update`, `_meta.antigravity.systemPrompt.append`, `--process-per-session`) documented in Cloudroom, T3 Code, and Orca. Verified in Action Plan T2.1.
- **Track 2 (`ACP` Mode)**: Because Subfleet binds each session to one immutable workspace directory, Cloudroom's SQLite protobuf workspace-rewrite workaround (`moveAntigravityConversation`) is unnecessary for normal Subfleet resume. Verified in Action Plan T2.1 (Hypothesis A3).

## Open Questions

All open questions below are strictly runtime behaviors of `agy 1.5.25` ACP mode that cannot be confirmed from static code inspection alone.

### Track 2: `ACP` Mode

#### QST.01: Does `agy acp --agent <name>` enforce Subfleet's managed agent definitions on `1.5.25`?
- **Purpose**: Determine whether `ACP` mode can keep role prompts and tool allowlists (including excluding `schedule`) via existing `~/.gemini/config/agents/<name>.md` files without mutating global `~/.gemini/config/hooks.json`.
- **Impact**: HIGH
- **Expected answer**: Verified runtime behavior of `--agent <name>` in `agy 1.5.25` ACP mode for both prompt body and `tools` frontmatter.
- **What was done**: Confirmed `--agent` is listed in `agy 1.5.25` `agy acp --help` and forwarded by Orca (`antigravity-cli-settings.ts`). Static inspection cannot confirm whether ACP enforces `tools` frontmatter identically to interactive mode.
- **How/when resolved**: Live probe in Action Plan T2.1.

#### QST.02: What exact `configOptions` IDs and `modes` does `agy 1.5.25` return from `session/new` and `session/resume`?
- **Purpose**: Confirm the exact option IDs (`thinking_level` vs `thought_level`), supported `mode` values, and whether `session/resume` resets `thought_level` on `1.5.25` before writing `driver/acp/antigravity` configuration mapping.
- **Impact**: MEDIUM
- **Expected answer**: Captured `session/new` and `session/resume` payloads on `agy 1.5.25` showing exact `configOptions` and `modes`.
- **What was done**: Inspected Orca's `antigravity-v1.4.3-options.json` (`id: "thinking_level"`, `category: "thought_level"`), Cloudroom's `antigravity.rs` (`id: "thought_level"`), and T3 Code's `AntigravityAcpSupport.ts` (`category: "thought_level"`, noting `yolo`/`auto_edit` rejection on `1.5.x`).
- **How/when resolved**: Live probe in Action Plan T2.1.

#### QST.05: Do concurrent standalone `agy acp` processes trigger crash-recovery contention on `agy 1.5.25`?
- **Purpose**: Choose the right process topology for parallel Subfleet Antigravity sessions. Subfleet injects per-session `SUBFLEET_CALLER`, `SUBFLEET_SESSION_ID`, and `SUBFLEET_DEPTH` env vars (`common.AgentEnv`) and per-role `--agent`, which fit per-session processes cleanly but clash with a shared `agy acp --process-per-session` process.
- **Impact**: HIGH
- **Expected answer**: Tested verdict on `agy 1.5.25` comparing concurrent standalone `agy acp`, isolated `--gemini-dir`, and shared `--process-per-session`.
- **What was done**: Analyzed Orca's `AcpSharedServerPool` + `antigravity-process-per-session.ts`, T3 Code's `--gemini-dir`/`--app-data-dir` isolation, and Subfleet's `internal/driver/common/process.go` (`AgentEnv`, `Setpgid`). Confirmed `--process-per-session` exists in local `agy 1.5.25`.
- **How/when resolved**: Live concurrency probe in Action Plan T2.1, finalized in Action Plan T2.2.

## References

- `https://github.com/davidondrej/cloudroom` - External repository (`core/docs/harnesses.md`, `core/src/runtime/{mod.rs,antigravity.rs,cursor.rs}`, `gui/plugins/provider-acp/src/known-agents.ts`, `gui/packages/provider-bridge-acp/src/{dialect.ts,antigravity.ts,delta-translation.ts}`, `gui/packages/provider-bridge-acp/src/bridge/{bridge.ts,provider-maintenance.ts}`, `gui/packages/process-utils/src/antigravity-status.ts`, `gui/plugins/accounts/src/antigravity.ts`).
- `https://github.com/pingdotgg/t3code` - External repository (`docs/user/providers-antigravity.md`, `apps/server/src/provider/antigravityAuthSupport.ts`, `apps/server/src/provider/Drivers/AntigravityDriver.ts`, `apps/server/src/provider/acp/{AntigravityAcpSupport.ts,AntigravityProtocol.ts,AntigravityTurnOutcome.ts,AntigravitySessionFiles.ts}`).
- `https://github.com/stablyai/orca` - External repository (`docs/site/content/docs/agents/antigravity.mdx`, `src/main/antigravity/{antigravity-acp-launch-spec.ts,antigravity-cli-settings.ts,antigravity-process-per-session.ts,antigravity-process-cwd.ts}`, `src/main/acp/launch/{acp-launch-registry.ts,acp-session-meta.ts,acp-instructions.ts}`, `src/main/acp/shared-server/acp-shared-server-pool.ts`, `src/main/acp/fixtures/antigravity-v1.4.3-options.json`, `src/main/acp/acp-dialects/{antigravity-dialect.ts,antigravity-executor-error.ts,antigravity-quota-notice.ts,antigravity-child-sessions.ts}`).
- `docs/arch.md` - Subfleet architecture overview, driver boundaries, and component wiring.
- `internal/usecase/session/interfaces.go` - Subfleet `Driver`, `RetainedDriver`, and `AgentHandle` contracts.
- `internal/usecase/session/driver_event.go` - Subfleet turn-scoped `DriverEvent` stream contract.
- `internal/driver/common/process.go` - Subfleet detached POSIX process-group wrapper (`Setpgid`, `reap`, `Close`) and `AgentEnv` (`SUBFLEET_CALLER`, `SUBFLEET_SESSION_ID`, `SUBFLEET_DEPTH`).
- `internal/driver/tmux/terminal.go` - Subfleet `tmux` pane lifecycle and `reapGroup` process-group termination.
- `internal/driver/tmux/pane.go` - Subfleet `tmux` pane identity and process-group capture (`readPane`).
- `internal/driver/tmux/launch.go` - Subfleet `tmux` launch preparation and environment handling.
- `internal/driver/tmux/antigravity/registration.go` - Current Subfleet Antigravity `tmux` profile registration.
- `internal/driver/tmux/antigravity/launch/interactive_args.go` - Current interactive `agy` launch flags and `extra_args` validation.
- `internal/driver/tmux/antigravity/agents/managed_definition.go` - Current managed agent Markdown/YAML frontmatter rendering for Antigravity.
- `internal/driver/tmux/antigravity/observation/transcript_sqlite.go` - Current Antigravity turn observation and `shouldCheckTerminalDBError` check.
- `internal/driver/tmux/antigravity/status/conversation_error.go` - Existing Subfleet read-only SQLite protobuf decoder for Antigravity `step_type = 17` error rows.
- `internal/driver/tmux/antigravity/discovery/presence_lock.go` - Existing Subfleet presence-lock discovery for interactive `agy`.
- `internal/driver/tmux/antigravity/compatibility.go` - Current Antigravity CLI version-routing table (`1.5.20`-`1.5.22`).
