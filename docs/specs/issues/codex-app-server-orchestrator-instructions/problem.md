# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `orchestrator`, `backend`, `driver`, `subagent`, `session`), see [docs/terms.md](../../../terms.md). For Codex orchestrator terms (`orchestrator client`, `delegated session`, `hook trust`, `profile config`, `CODEX_HOME`), see [codex-orchestrator/terms.md](../../features/codex-orchestrator/terms.md).

- **`codex app-server` host**: A GUI or IDE client (such as Codex Desktop, VS Code, or Orca's native Codex chat UI) that drives Codex over JSON-RPC via `codex app-server` rather than running the interactive `codex` terminal CLI.
- **Orchestrator instructions**: Top-level prompt instructions configured in Subfleet via `orchestrator.instructions` or `orchestrator.instructions_file`.

## Context

`subfleet setup codex` integrates Codex as a top-level orchestrator client by registering `[mcp_servers.subfleet]` in `$CODEX_HOME/config.toml`, installing and trusting `SessionStart` and `PostToolUse` hooks in `$CODEX_HOME/hooks.json`, and writing a managed profile config at `$CODEX_HOME/<agent_name>.config.toml` (default `subfleet.config.toml`) that holds `developer_instructions` (resolved from `orchestrator.instructions` / `orchestrator.instructions_file`) and `[agents] enabled = false`.

While interactive CLI invocations (`codex -p subfleet`) layer `$CODEX_HOME/subfleet.config.toml` on top of `config.toml`, GUI and IDE hosts that embed Codex via `codex app-server` cannot activate a `--profile` config at all because Codex CLI explicitly rejects `--profile` on `app-server`. Meanwhile, Subfleet's `SessionStart` hook (`subfleet hook codex session-start --managed-by-hooks`) does execute inside `codex app-server` sessions and injects `<subfleet>` (`orchestrator_token`, `<workflows>`, `<subagents>`, and `<rules>`), but does not deliver orchestrator instructions.

## Observed Problem

- PRM.01: Top-level Codex orchestrator sessions hosted over `codex app-server` silently run without Subfleet's configured orchestrator instructions (`orchestrator.instructions` / `orchestrator.instructions_file`), even after `subfleet setup codex` succeeds and Subfleet's `SessionStart` hook attaches the session to the daemon. Operators assume their orchestrator rules and safety guardrails are active because Subfleet MCP tools and the `<subfleet>` block are present, but the agent executes solely under Codex's default instructions and violates configured orchestrator constraints (for example, mutating project files without confirmation and ignoring communication or formatting rules).
  - PRB.01: Host starts Codex over `codex app-server`. Even when the user configures `-p subfleet` in the host's Codex CLI arguments, the native chat UI spawns `codex ... app-server` without `--profile`, and Codex CLI `0.177.4` rejects `--profile` on `app-server` outright (`Error: --profile only applies to runtime commands, 'codex mcp', and 'codex migrate-nfs-db'...`). Because `developer_instructions` exists only inside `$CODEX_HOME/subfleet.config.toml`, the `app-server` session starts with `developer_instructions` unset while `SessionStart` still injects `<subfleet>` and `orchestrator_token`. Examples: in observed Codex Desktop (`source: "vscode"`) sessions running `codex -c hooks.state={...} app-server`, `<subfleet>` was injected by `subfleet hook codex session-start --managed-by-hooks`, `turn_context.developer_instructions` remained empty, and the agent silently created files in the repository without asking for confirmation.
  - PRB.02: No safe global fallback in `$CODEX_HOME/config.toml`. Moving orchestrator instructions manually into `$CODEX_HOME/AGENTS.md` leaks them into delegated Codex subagents (as noted in [codex-orchestrator/problem.md](../../features/codex-orchestrator/problem.md)), and putting `developer_instructions` directly into global `$CODEX_HOME/config.toml` risks affecting non-Subfleet Codex sessions or leaking into delegated subagents unless verified to be overridden on every `thread/start`.

## Affected Audience

- Developers using Codex as their top-level Subfleet orchestrator through `codex app-server` hosts (Codex Desktop, VS Code, Orca native chat UI, and similar clients).
- Operators maintaining shared orchestrator rules in `orchestrator.instructions` / `orchestrator.instructions_file` across Antigravity, Claude Code, Pi, and Codex clients.

## Evidence

Verified on Codex CLI `0.177.4` and Subfleet source code:

1. **Codex CLI rejects `--profile` on `app-server`:**
   - Running `codex -p subfleet app-server --stdio` exits with status `1` and stderr:
     `Error: --profile only applies to runtime commands, 'codex mcp', and 'codex migrate-nfs-db': 'codex', 'codex exec', 'codex review', 'codex resume', 'codex queue', 'codex archive', 'codex delete', 'codex unarchive', 'codex fork', 'codex mcp', 'codex migrate-nfs-db', 'codex sandbox', and 'codex debug prompt-input'.`
   - By contrast, `codex -p subfleet debug prompt-input` confirms `$CODEX_HOME/subfleet.config.toml` is valid and loaded for CLI runtime commands.
2. **Observed `codex app-server` host sessions:**
   - Process inspection of two live Orca native chat sessions confirmed the spawned command is `codex -c hooks.state={...} app-server` with no `--profile` flag, even when `-p subfleet` is configured in the host's CLI arguments.
   - Both session rollouts recorded `originator: "Codex Desktop"`, `source: "vscode"`, empty `developer_instructions`, and a `developer` message containing the `<subfleet>` block injected by `subfleet hook codex session-start --managed-by-hooks`.
3. **Subfleet source code:**
   - `internal/infra/setup/codex/profile.go:19-46` writes `developer_instructions` exclusively into `$CODEX_HOME/<agent_name>.config.toml`.
   - `internal/infra/setup/codex/hooks.go` and `~/.codex/hooks.json` register `subfleet hook codex session-start --managed-by-hooks` with `"additionalContextLimit": 0` (no truncation limit).
   - `internal/controller/hook/codex/hook.go:65-95` handles `startup`, `clear`, `fork` via `runner.SessionStart(...)` and `compact`, `resume` via `runner.Restore(...)`, returning `hookSpecificOutput.additionalContext`.
   - `internal/usecase/hook/service.go:36-78` already separates top-level orchestrators (`sessionID` absent, `SUBFLEET_SESSION_ID` unset) from delegated subagent sessions (`sessionID` present), but `HookSessionStartResult` and `HookRestoreResult` currently return only `OrchestratorToken`, `Workflows`, `Subagents`, `WorkflowRun`, and `Sessions`, with no orchestrator instructions payload.

## Impact

**HIGH.**

- Top-level Codex orchestrators running in any `codex app-server` host appear fully connected to Subfleet (MCP tools, workflows, and subagents work), yet silently ignore all configured orchestrator instructions, including state-change confirmation guardrails, workflow-selection policies, and communication rules.
- Operators cannot work around the issue by passing `-p subfleet` in host settings because `codex app-server` forbids `--profile`.

## Current State

- `subfleet setup codex` delivers `orchestrator.instructions` / `orchestrator.instructions_file` only by writing `developer_instructions` into `$CODEX_HOME/<agent_name>.config.toml`.
- `subfleet hook codex session-start --managed-by-hooks` runs on `startup`, `clear`, `fork`, `compact`, and `resume` in both CLI and `codex app-server` sessions, with `additionalContextLimit: 0`.
- On `SessionStart` and `Restore`, the daemon identifies whether the caller is a top-level orchestrator or a delegated session (`SUBFLEET_SESSION_ID`) and returns `<subfleet>` catalog/state XML (`internal/usecase/clienthook/format.go`), without including orchestrator instructions.
- As a result, CLI sessions launched with `codex -p subfleet` receive orchestrator instructions, while `codex app-server` sessions receive `<subfleet>` without orchestrator instructions.

## Desired State

Top-level Codex orchestrator sessions hosted via `codex app-server` receive Subfleet's configured orchestrator instructions reliably at session start and across compaction/resume via the `SessionStart` hook lifecycle, without leaking orchestrator instructions into delegated Codex subagents and without duplicating instructions when CLI sessions run with `-p subfleet`.

## Problem Boundary

**Inside boundary:**
- Delivering configured `orchestrator.instructions` / `orchestrator.instructions_file` to top-level Codex orchestrator sessions running under `codex app-server` (and keeping CLI `codex -p <agent_name>` sessions free of duplicate instructions).
- Preserving isolation so delegated Codex subagents (`SUBFLEET_SESSION_ID` set) never receive top-level orchestrator instructions.
- Preserving orchestrator instructions across Codex `SessionStart` lifecycle events (`startup`, `clear`, `fork`, `compact`, `resume`).
- Keeping `subfleet setup codex`, `docs/operation.md`, and `README.md` consistent with the resulting delivery mechanism.

**Outside boundary:**
- Modifying Codex CLI itself or Orca's host launcher to accept `--profile` on `codex app-server`.
- Delivering Codex-specific profile settings other than instructions (such as `sandbox_mode`, `approval_policy`, `web_search`, or `[agents] enabled = false`) when the host controls them directly over `app-server` JSON-RPC or `config.toml`.
- Other orchestrator clients (`antigravity`, `claude`, `pi`), whose existing instruction delivery mechanisms already work without `--profile`.

## Assumptions

- Codex `app-server` delivers `SessionStart` hook `hookSpecificOutput.additionalContext` as a `developer`-role message without truncating when `additionalContextLimit: 0` is configured in `$CODEX_HOME/hooks.json` (verified for the `3.5 KB` `<subfleet>` payload in observed `0.177.4` sessions; not yet verified for combined payloads around `12-20 KB`).
- Delegated Codex subagents spawned by Subfleet always carry `SUBFLEET_SESSION_ID` in their process environment (or do not receive top-level orchestrator identity in `internal/usecase/hook/service.go`), allowing the daemon to distinguish top-level orchestrators from delegated subagents reliably.

## Open Questions

- QST.01: How should `subfleet setup codex` prevent duplicate orchestrator instructions when a user launches CLI `codex -p subfleet` after `SessionStart` starts injecting instructions?
  - Purpose: Determine whether `developer_instructions` should be removed from `$CODEX_HOME/<agent_name>.config.toml` (making `SessionStart` the single delivery path for both CLI and `app-server`) or deduplicated conditionally.
  - Goal: Ensure CLI `codex -p subfleet` sessions do not pay double context tokens or suffer conflicting repeated instruction blocks.
  - If unanswered: CLI users running `codex -p subfleet` would receive the full orchestrator prompt twice in every session.
- QST.02: Does Codex `0.177.4` drop earlier `SessionStart` `additionalContext` developer messages during context compaction (`source: "compact"`) or session resume (`source: "resume"`)?
  - Purpose: Confirm whether orchestrator instructions must be re-injected on `Restore` (`compact` and `resume` events in `internal/controller/hook/codex/hook.go`), or only on `startup`, `clear`, and `fork`.
  - Goal: Guarantee that long-running `codex app-server` sessions never lose orchestrator rules after compaction or resume, without duplicating them unnecessarily on resume if Codex preserves prior developer messages.
  - If unanswered: Sessions could either silently lose all orchestrator rules right after compaction or accumulate duplicate copies on every resume.
- QST.03: Should `SessionStart` inject orchestrator instructions into every non-delegated Codex session that runs the global `$CODEX_HOME/hooks.json` hook, or should this behavior be controlled by an explicit config option under `orchestrator.clients.codex`?
  - Purpose: Establish the intended opt-in boundary for operators who run both Subfleet-orchestrated Codex sessions and standalone non-Subfleet Codex sessions sharing one `$CODEX_HOME`.
  - Goal: Match operator expectations without breaking existing non-Subfleet Codex workflows.
  - If unanswered: Injecting unconditionally could surprise operators running standalone Codex sessions, whereas gating behind an off-by-default option would leave `codex app-server` broken out of the box.
- QST.04: Should the daemon serve live orchestrator instructions from its in-memory config on each `SessionStart` hook call (so `POST /api/v1/reload` takes effect immediately for new or compacted sessions), or read from a setup-generated artifact?
  - Purpose: Clarify the source of truth and reload semantics for hook-delivered orchestrator instructions.
  - Goal: Keep instruction updates consistent with Subfleet's daemon reload model and avoid stale prompt copies between `config.yaml` edits and `subfleet setup codex`.
  - If unanswered: Operators could edit `orchestrator.instructions_file` and reload the daemon while Codex sessions continue receiving stale instructions.
- QST.05: Does Codex `0.177.4` impose any undocumented practical limit or ordering quirk on `SessionStart` `additionalContext` when the combined `<subfleet>` + orchestrator instructions payload is ~10-20 KB?
  - Purpose: Verify end-to-end payload size and message placement behavior in live `codex app-server` and CLI sessions before finalizing the wire format.
  - Goal: Ensure the injected instructions are delivered intact and placed where Codex treats them as authoritative developer instructions.
  - If unanswered: Large orchestrator instruction files could be silently truncated or rejected by the Codex hook runtime.
