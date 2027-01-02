# Subfleet User Guide

For installation and first-time setup, see [README.md](../README.md) or use the self-contained [Guided setup prompt](setup-prompt.md) with your coding agent.

- [Configuration](#configuration)
- [Workflows](#workflows)
- [Monitor sessions and workflows](#monitor-sessions-and-workflows)
- [Reload configuration and logs](#reload-configuration-and-logs)
- [Run as a background service](#run-as-a-background-service)
- [Troubleshooting](#troubleshooting)

## Configuration

`subfleet serve` and `subfleet validate` locate the configuration file in this order:

1. `--config <path>` (`-c`) flag
2. `SUBFLEET_CONFIG` environment variable
3. `~/.config/subfleet/config.yaml`

Relative paths inside the YAML (such as `state_dir` or `instructions_file`) resolve relative to the YAML file's directory. A leading `~/` expands to your home directory. YAML does not expand shell variables. Full configuration loading, live reload, and `subfleet validate` reject unknown keys in every section including the configuration root (define any YAML anchors inside recognized sections rather than under extra top-level keys).

Run `subfleet validate` (passing `--config <path>` if needed) to check `config.yaml`, `workflows_dir`, and `instructions_file` offline without opening databases or binding ports.

See [docs/examples/config.yaml](examples/config.yaml) for a working multi-backend layout and [docs/examples/config.full.yaml](examples/config.full.yaml) for every supported field and default value.

### Backends and roles

Define your installed CLIs under `backends` and the roles exposed to your coding agent under `agents`. Multiple roles can share one backend. Each role needs a known `backend` and a nonblank `description`. Only backends have a `type`.

- `description` tells your coding agent when to choose the role.
- `instructions` and `instructions_file` tell the subagent how to do the work. For subagents, the shared orchestrator and managed choices, Subfleet joins inline text first and file text second with a blank line. Only the file can include UTF-8 fragments: in `agents/main.md`, `{{../rules/shared.txt}}` reads `rules/shared.txt` relative to the file's directory. References must be relative. Substitution is single-pass: included text is not scanned again. Missing files and malformed references fail validation. Reload after editing instructions or fragments for new launches; rerun setup for clients that install a copy.
- `model` and `thinking` optionally select a model ID and thinking level supported by that backend.

Backend-specific notes:

- **Pi:** Subfleet appends the combined instructions to Pi's system prompt unless you set `replace_system_prompt: true`. The combined text must fit in one CLI argument. To append a separate file for subagents and managed chats, set `append_system_prompt_file: rules/pi.txt` on the Pi backend. Subfleet checks the file at load time and passes its absolute path to Pi, which reads it at launch without fragment expansion. Replace the corresponding `--append-system-prompt` pair in `extra_args` to avoid appending twice. Other `extra_args` remain literal. Because Pi runs without interactive approvals, restrict `tools` or set `exclude_tools` for roles that should not edit files or run commands. Use `session_dir` to override the backend's session directory, or `use_agent` to select an installed `pi-agent-suite` subagent.
- **Antigravity (`type: acp` with `profile: antigravity`):** Runs `agy` (`>= 1.6.6`) directly over stdio ACP. `AGY_CLI_DISABLE_AUTO_UPDATE=true` is applied by default unless overridden in backend `env`. Supported role `mode` values are `default`, `accept-edits`, `auto`, and `plan`; `data_dir` is not accepted. Non-ACP or conflicting flags in `extra_args` (such as `--stdio`, `--log-file`, `--resume`, `--mode`, `--settings`, `--worker`, `--process-per-session`, `--help`, and `--login`) are rejected; configure role `model`, `thinking`, and `mode` in the role definition instead so Subfleet applies them over ACP. Instruction-only roles are delivered natively, while roles with `tools` or `exclude_tools` write managed definitions in `agents_dir` (unrelated user definitions are not overwritten), and `use_agent` selects an existing Antigravity agent. Routine permission prompts are skipped in trusted workspaces, whereas interactive user-question prompts (`interaction_*`) are never auto-approved: Subfleet cancels them and records a diagnostic entry. Per-launch private logs under `<state_dir>/acp-logs` are removed when a session closes, and stale files are swept on daemon startup. If Antigravity reports a corrupted/poisoned conversation, Subfleet marks the session non-resumable so callers start a fresh session.
- **Generic ACP (`type: acp` with `profile: generic` or omitted `profile`):** Connects any standard ACP-compatible CLI without a dedicated profile. Set `bin` explicitly (bare executable names are looked up on `env.PATH` if configured, or the daemon's `PATH`). `extra_args` are passed verbatim; `tools`, `exclude_tools`, and `use_agent` are not supported.
- **Codex:** Runs `codex` (`>= 0.179.0`). Set `codex_home` if you want to override `CODEX_HOME` (sign in using the same directory). New and resumed Workbench chats run without a sandbox or interactive approvals. Delegated roles default to `danger-full-access` with no interactive approvals. Set `mode: read-only` or `mode: workspace-write` to restrict a role explicitly. Configuring Codex as an MCP client is separate from using it as a backend.

Temporary files across mixed backends:

- Pass cross-session temporary output paths under the OS temporary directory (for example, a dedicated `/tmp/subfleet-scratch/` subdirectory on Linux) rather than a backend-private session directory.
- Antigravity rejects `write_file` calls targeting another session's `<appDataDir>/brain/<conversation-id>/` when parent and child share the same Antigravity data directory, and Codex `workspace-write` sandboxes treat paths outside the workspace and OS temp directory as read-only.
- If you use external MCP servers that enforce their own output root (for example, Playwright MCP via `PLAYWRIGHT_MCP_OUTPUT_DIR`), point them at the same temporary directory so subagents and external tools can write alongside each other.

Example of read-only roles with explicit restrictions:

```yaml
agents:
  analyst:
    backend: pi
    description: Reviews code without making edits.
    instructions: Review the requested code and report concrete findings with file references.
    exclude_tools: [write, edit, bash]

  reviewer:
    backend: codex
    description: Audits changes in a read-only Codex sandbox.
    mode: read-only
    instructions: Inspect the requested code without modifying files and report concrete findings.
```

#### ACP v1 and background work

Subfleet currently supports **ACP v1 only** for both Antigravity and generic ACP backends. In managed chats and delegated sessions, a command can run in the background while the agent continues working on the same request. When the agent ends the turn (`end_turn`), the command may still be running.

If the agent resumes on its own while Subfleet is idle, for example after a timer fires or a command finishes, Subfleet does not open a new turn or add that output to the previous result. The chat can still appear idle, and **Stop** cannot target that untracked work. A completed subagent turn does not produce a second result for `subagent_wait`.

If the result matters, ask the agent to wait for the command and report its outcome before ending the turn. If the turn has already ended, send a follow-up to check the outcome before rerunning the command.

### Agent permissions

Use matching daemon, bridge and Operator client versions. Stop the old daemon before restarting with the same `server.state_dir` so existing chats remain available to open and resume. Update the configuration to the current schema; obsolete keys are unknown keys, even when null. Use `agent` for supported Operator filters. An obsolete `caller` query may be ignored and return more results than expected.

Set top-level grants under `orchestrator` and each subagent's own grants under its role. Names are case-sensitive. The role name `orchestrator` is reserved; `Orchestrator` is a different, valid name.

For example, with the backends in [the sample](examples/config.yaml):

```yaml
orchestrator:
  agents: [reviewer]
  workflows: []
agents:
  reviewer: {backend: codex, description: Reviews changes, agents: [analyst]}
  analyst: {backend: pi, description: Investigates questions}
```

Here external clients can start only `reviewer`. The reviewer can start only `analyst`, which cannot delegate. Set `server.max_depth` to at least 2 for this chain. External clients start at depth zero; each delegation adds one. At the limit no target is listed or launchable.

The two grants are independent: `agents` selects roles, `workflows` selects workflows. In either field:

- Omitting a field at the top level permits all configured targets in that category, including when you omit the entire `orchestrator` section. Omitting it on a subagent grants nothing.
- `[]` grants nothing. A list grants only those names. Quote the scalar `'*'` for every target, including additions on reload.
- Unknown names invalidate the configuration. Without a catalog, an empty list or wildcard is valid but does not enable workflows.

Changes affect new discovery and launches. Removing a role prevents its accepted sessions from discovering or starting new children, but they can still check, message, wait for or stop existing children.

Set `agents.<name>.max_wait_seconds` to an optional positive integer number of seconds to cap each `subagent_wait` call **made by** that role. The default is 1800 seconds, shortened if the ceiling is lower. A successful reload changes the policy for running sessions. Removing the setting lifts the ceiling; deleting the role also lifts it for direct waits on owned children without restoring the role's tool discovery. External MCP callers are unaffected.

### Session memory

Unlike agent-maintained Markdown note files that can omit details, distort decisions, or drift out of date, Subfleet's session memory works directly over the recorded conversation history of managed chats and subagent sessions. Managed agents pull prior turns on demand (`memory_recall`, `memory_get`, `memory_scan`, `memory_sessions`, `memory_sketch`) to step back to earlier discussions and tool outputs (subject to the data hygiene omissions below), and Web Workbench searches the same history (`Ctrl+K` / `Cmd+K` globally and `Ctrl+F` / `Cmd+F` inside any open managed chat or subagent).

#### How it works out of the box

- **Managed-only verbatim indexing:** Subfleet automatically indexes completed turns of all managed chats launched from Web Workbench and all delegated subagents spawned under them, including archived conversations. In-flight streaming output enters the index once a turn finishes or a delegated subagent completes, rather than mid-turn. External standalone CLI sessions launched outside Web Workbench are neither indexed nor granted memory tools.
- **Pull-only and rebuildable:** Subfleet does not inject memory into every prompt and does not summarize or overwrite transcripts. Durable history stays in `<state_dir>/subfleet.db`; the search index lives in a separate rebuildable `<state_dir>/memory.db` (SQLite WAL + FTS5 with Russian/English normalization). Archiving a chat keeps it searchable; deleting a chat, project, or archive permanently purges both history and index.
- **Two-stage warm-up after startup or upgrade:** Starting or restarting `subfleet serve` never blocks on indexing:
  1. Direct-history features work immediately (even while `memory.db` is empty): **Find in conversation** (`Ctrl+F`), global search with **Exact** enabled, and agent `memory_sessions`, `memory_get`, `memory_scan`, and structural `memory_sketch`.
  2. A background indexer backfills the local FTS5 index from newest conversations to oldest (typically a few seconds). Each chat becomes searchable as soon as it is written; after warm-up, only newly settled turns are indexed incrementally.
  3. When `memory.embeddings` is configured, a single sequential background worker computes vectors for conversation messages and turn outcomes (`user`, `assistant`, `outcome`) from newest chats to oldest in 16-chunk batches, reusing existing vectors for identical passage hashes without starving active chats. `thinking`, `tool_call`, and `tool_output` remain indexed verbatim in full-text search (and accessible via `Exact`, `Find`, `memory_scan`, and `memory_get`). Already-embedded messages join hybrid search immediately while remaining passages stay searchable via full-text; progress survives restarts.
- **Data hygiene:** Pasted image attachments, explicit `data:...;base64,` URIs, structured JSON image/audio/base64 tool payloads, Subfleet internal protocol fields (`orchestrator_token`, `sfo_*` tokens, internal workflow/subagent run coordinates, raw `init` output), and previous `memory_*` tool-result bodies are omitted from direct agent memory reads, the index, and outbound provider calls while original chat records in `subfleet.db` remain untouched.

#### Configure optional semantic embeddings and reranking

Local full-text search is enabled by default (`memory.enabled: true`) with zero external dependencies. To enable hybrid semantic search (exact terms plus cross-lingual Russian/English meaning) and optional cross-encoder reranking for agent recall, configure `memory.embeddings` and `memory.reranker` independently in `config.yaml`:

```yaml
memory:
  enabled: true
  # Optional OpenAI-compatible POST /embeddings endpoint (local or remote).
  # Used for Web global search, agent memory_recall, and semantic memory_sketch.
  embeddings:
    base_url: http://127.0.0.1:11435/v1
    model: bge-m3
    # api_key_env: OPENROUTER_API_KEY # Optional env var holding Bearer token (never put secrets in YAML).
    # query_prefix: ""                # Optional prefix for models that require it (for example "query: " on e5).
    # document_prefix: ""             # Optional prefix for stored passages (for example "passage: " on e5).
    # timeout: 30s                    # Background batch timeout; interactive query embedding caps at 5s.
    # min_score: 0.45                 # Optional cosine similarity floor in (0, 1) to filter weak semantic matches.
  # Optional Cohere/Jina-compatible POST /rerank endpoint.
  # Used only for agent memory_recall; Web Workbench search skips reranking to stay fast.
  reranker:
    base_url: http://127.0.0.1:11435/v1
    model: bge-reranker-v2-m3
    # api_key_env: OPENROUTER_API_KEY
    # timeout: 15s
    # min_score: -5.0                 # Optional finite score cutoff for reranked recall hits (accepts negative logits such as bge-reranker-v2-m3; omit to disable; weak hits below the floor are dropped without appending unscored candidates).
```

Provider configuration notes:

- **Local servers:** point `base_url` at the server's loopback base URL (for example `http://127.0.0.1:11435/v1` for `llama-server` or `http://127.0.0.1:11434/v1` for Ollama) and omit `api_key_env`. `llama.cpp` (`llama-server` with `--embeddings` and `--reranking`) and `vLLM` support both OpenAI-compatible `/embeddings` and Cohere/Jina-compatible `/rerank`. `Ollama` and `TEI` work for OpenAI-compatible `/embeddings` (Ollama does not expose a native `/rerank` endpoint, and native TEI `/rerank` uses a different request/response schema).
- **Remote APIs:** set `api_key_env` to the name of an environment variable exported to `subfleet serve` (for example in your shell, `systemd` `EnvironmentFile`, or `launchd` `EnvironmentVariables`). Subfleet sends `Authorization: Bearer <value>` and redacts the secret from logs and diagnostics. OpenAI-compatible `/embeddings` endpoints include OpenAI, OpenRouter, Jina, and Voyage; Cohere/Jina-compatible `/rerank` endpoints (`documents` returning `results[].{index, relevance_score}`) include Jina (`/v1`) and Cohere (`/v2`) (Voyage `/v1/rerank` returns `data` instead of `results` and is not compatible).
- **Safe first-time rollout with remote embedding APIs:** Existing projects default to included after upgrading. If you have sensitive projects that must never be sent to a remote provider, start `subfleet serve` first **without** `memory.embeddings`, exclude those projects in **Project settings → Memory**, then add `memory.embeddings` to `config.yaml` and click **Reload config**.
- **Live reload without restarting:** Click **Reload config** in Web Workbench (or call `POST /api/v1/reload`). Changing `embeddings.model` or `embeddings.document_prefix` invalidates incompatible vectors and recomputes them in the background while full-text search continues uninterrupted. Changing only `query_prefix`, `embeddings.min_score`, `reranker.min_score`, or `api_key_env` applies immediately without re-embedding. Setting `memory.enabled: false` hides global Search (`Ctrl+K`) and disables `memory_*` tools while keeping local `Ctrl+F` available.
- **Graceful fallback:** If either provider is unreachable, misconfigured, or returns an error, active chats and recall calls never fail; search degrades cleanly to the available stages (down to local full-text) and records the original provider error (body capped at 64 KiB with API keys redacted) in logs and **Settings → Memory & Search**.

#### Agent access and role scopes

No separate MCP setup is required: permitted managed chats and subagents automatically discover the five `memory_*` tools over Subfleet's built-in `/mcp` connection.

- **Managed main chats:** Receive all five tools by default (maximum scope `all`, defaulting queries to `workspace`, which groups linked Git worktrees of the same repository), except inside projects excluded from memory.
- **Delegated subagents:** Default to `memory_scope: none` (no `memory_*` tools advertised or permitted) to keep focused roles free of unrelated history. Grant access per role in `config.yaml` and reload live:
  ```yaml
  agents:
    analyst:
      backend: pi
      description: Investigates codebase history and architecture.
      memory_scope: workspace   # none (default) | current | workspace | all
  ```
  - `current`: only the active task and its delegated subagent tree (useful for post-compaction self-recall or inspecting sibling/child runs).
  - `workspace`: all non-excluded managed history in the same project (including linked Git worktrees).
  - `all`: all non-excluded projects.
- **Using memory with agents:** Ask in natural language: *“Recall why we chose approach X”*, *“check the exact test failure before compaction”*, or *“inspect what subagent `sf-2` found”*. Agent recall returns short excerpts and turn numbers; use `memory_get` for the text. Filter `memory_recall` by `subagent` and use inclusive `since` and `until` dates with either `YYYY-MM-DD` (UTC) or RFC 3339 timestamps for `memory_recall` and `memory_sessions`. Workspace search includes linked Git worktrees of the same repository and marks results from active parallel worktrees with `branch` and `other_worktree`.
- **Handing off a conversation:** Choose **Copy reference** from the chat's sidebar menu (`⋮` or right-click), next to **Find in conversation** in Subagent Detail, or on a global Search hit (which also includes the citation and excerpt). Paste the `mref_…` reference into your prompt, or pass it as `target_id` to `memory_recall`, `memory_get`, `memory_scan`, or `memory_sketch`. The action is available only when memory is enabled and the managed root project is included; external standalone conversations do not have references. A reference does not override the receiving agent's scope.
- **Handing off one message:** Right-click a message, thinking entry or outcome in the chat or Subagent Detail and choose **Copy reference**. For tools, choose **Copy call reference** or **Copy result reference**. The actions are disabled until the turn finishes and the content is readable. Paste the token unchanged. The agent can read just that block or reuse it to explore the conversation. References copied before compact references were introduced must be copied again.

#### Orchestrator profile and client settings

In addition to `agents` and `workflows` grants, `orchestrator:` accepts shared orchestrator profile settings and strictly validated client-specific subsections under `orchestrator.clients.<client>`:

```yaml
orchestrator:
  agent_name: subfleet # optional; defaults to "subfleet"
  instructions: | # optional inline instructions shared by orchestrator clients
    Coordinate work through delegated subagents.
  instructions_file: agents/main.md # optional; resolved relative to config.yaml or ~/
  clients:
    antigravity:
      description: Subfleet orchestrator agent. # optional
      tools: [read_file, write_file, edit_file, run_command, manage_task, search_web, schedule]
    claude:
      description: Subfleet orchestrator agent. # optional
      tools: [Read, Edit, Write, Bash, Glob, Grep] # optional
      disallowed_tools: [WebFetch] # optional; "Agent" is always included automatically
      model: sonnet # optional
      effort: high # optional: low | medium | high | xhigh | max
      permission_mode: acceptEdits # optional: default | acceptEdits | auto | dontAsk | bypassPermissions | plan
    codex:
      sandbox_mode: danger-full-access # optional: read-only | workspace-write | danger-full-access
      approval_policy: never   # optional: untrusted | on-request | never
      web_search: cached            # optional: disabled | cached | live
      shell_tool: true              # optional: bool
    pi:
      tools: [read, grep, find, ls] # optional allowlist; [] disables non-MCP tools while keeping active MCP tools
      exclude_tools: [write, edit, bash] # optional denylist (applies to all tools, including MCP)
      replace_system_prompt: false # optional: bool; replaces default prompt preamble when instructions are non-empty
```

- Shared fields: `agent_name` (optional, default `"subfleet"`), `instructions` (optional inline text), and `instructions_file` (optional path resolved relative to `config.yaml` or `~/`).
- `orchestrator.clients.antigravity`: optional `description` (non-empty string, default `"Subfleet orchestrator agent."`) and `tools` (list of Antigravity tool names).
- `orchestrator.clients.claude`: optional `description` (non-empty string, default `"Subfleet orchestrator agent."`), `tools` (list of allowed Claude Code tool names), `disallowed_tools` (list of disallowed Claude Code tool names; `"Agent"` is always included automatically), `model` (non-empty string), `effort` (`low`, `medium`, `high`, `xhigh`, or `max`), and `permission_mode` (`default`, `acceptEdits`, `auto`, `dontAsk`, `bypassPermissions`, or `plan`).
- `orchestrator.clients.codex`: optional `sandbox_mode` (`read-only`, `workspace-write`, or `danger-full-access`), `approval_policy` (`untrusted`, `on-request`, or `never`), `web_search` (`disabled`, `cached`, or `live`), and `shell_tool` (`true` or `false`).
- `orchestrator.clients.pi`: optional `tools` (allowlist of Pi tool names or `*` glob patterns; omitting allows default active tools, while an explicit empty `[]` disables built-in and non-MCP tools while keeping active MCP tools such as `mcp__subfleet__*`), `exclude_tools` (denylist of tool names or `*` glob patterns applied to all tools, including MCP tools), and `replace_system_prompt` (`true` or `false`, default `false`; replaces Pi's default prompt preamble when `instructions` / `instructions_file` are non-empty, and is a no-op when instructions are empty).

Both `subfleet serve` and `subfleet setup <client>` reject unknown client names under `orchestrator.clients` and unknown keys inside any client block. `subfleet setup <client>` also reads `server.port` and `server.state_dir` from `config.yaml`, persisting `--url http://127.0.0.1:<port>` on generated MCP/hook commands when `server.port` differs from `7337` and `--state-dir <path>` on generated hook commands when `server.state_dir` differs from `~/.local/state/subfleet` (ephemeral `server.port: 0` is rejected because a dynamic port cannot be written statically). Re-run `subfleet setup <client>` after editing `orchestrator` settings or changing `server.port` or `server.state_dir`. Run `--uninstall` before changing `orchestrator.agent_name` on Antigravity, Claude Code, or Codex if you want the previously generated file removed automatically.

### Connect a client

Register [one stdio server](../README.md#vs-code-or-any-stdio-mcp-client) running `subfleet mcp` for both external and delegated launches. The bridge needs no daemon configuration file. The default is `http://127.0.0.1:7337`. For another port, use `subfleet mcp --url http://127.0.0.1:7444`. Do not add a path or query or register a direct HTTP server. When a client manages startup discovery through lifecycle hooks, pass `--managed-by-hooks` to `subfleet mcp` so `tools/list` omits `init`, `subagent_list`, and `workflow_list` while keeping all other permitted tools visible.

External clients leave `SUBFLEET_SESSION_ID` unset. Each delegated CLI must launch its own bridge with the global session ID it inherits from Subfleet. Preserve the variable exactly on launch and resume. Do not share a bridge across delegated sessions or hard-code an ID. Check environment forwarding in wrappers, including Pi's MCP extension. Only use trusted local processes: the ID identifies a session, not an authenticated user.

For Codex, run `subfleet setup codex` (see [Codex setup and hooks](#codex-setup-and-hooks)) to register `[mcp_servers.subfleet]` with `env_vars = ["SUBFLEET_SESSION_ID"]`, lifecycle hooks, hook trust, and a managed orchestrator profile in `$CODEX_HOME`. If you configure Codex manually instead, ensure `[mcp_servers.subfleet]` in `$CODEX_HOME/config.toml` includes `env_vars = ["SUBFLEET_SESSION_ID"]` so delegated Codex subagents forward their session ID.

Each chat calls `init` without arguments for its own private `orchestrator_token` along with its currently available subagents and workflows. Keep that token for managing its children and standalone workflow runs; never put it in a task or URL. Clients configured with lifecycle hooks receive this startup context automatically and only fall back to `init` if the daemon was unavailable when the chat started. A session stopped or interrupted before its first accepted input cannot resume. Check for possible effects before starting a replacement.

#### Antigravity setup and hooks

Run one command to configure Antigravity's `~/.gemini/config/mcp_config.json`, `~/.gemini/config/hooks.json`, and (when configured) a managed orchestrator agent under `~/.gemini/config/agents/`:

```sh
subfleet setup antigravity
```

Supported flags:

- `--dry-run`: print planned file actions without writing changes.
- `--uninstall`: remove the `"subfleet"` keys from `mcp_config.json` and `hooks.json` and remove all Subfleet ownership-marked orchestrator agent files in `agents/*.md` (user-authored files without the ownership marker are never modified or deleted).
- `--config-dir <path>`: target a custom configuration directory instead of `~/.gemini/config`.
- `--config <path>`: read a non-default Subfleet configuration file instead of `SUBFLEET_CONFIG` or `~/.config/subfleet/config.yaml`.

Setup is idempotent and non-destructive: it manages `mcpServers.subfleet` (with `args: ["mcp", "--managed-by-hooks"]`, `timeoutSeconds: -1`, eager loading for the 10 exposed working Subfleet tools, and `"background": "always"` for `subagent_wait`) and the top-level `"subfleet"` hook group, leaving all other MCP servers, hook groups, `AGENTS.md`, and `rules/` untouched. When `orchestrator` sets `instructions`, `instructions_file`, or `orchestrator.clients.antigravity.tools`, setup also writes an ownership-marked `~/.gemini/config/agents/<agent_name>.md` file (default `subfleet.md`, using `orchestrator.clients.antigravity.description` when set) and refuses to overwrite or delete any file lacking the ownership marker. Launch Antigravity with `agy --agent <agent_name>`.

The registered hooks run fail-open (returning `{}` with exit code `0` if the daemon is stopped, unreachable, or times out):

- **`SessionStart`** (`subfleet hook antigravity session-start --managed-by-hooks`): initializes an orchestrator with the running daemon and injects a compact system message containing `orchestrator_token` and permitted workflows/subagents, eliminating redundant `init`, `subagent_list`, and `workflow_list` calls. Passing `--managed-by-hooks` omits references to those hidden discovery tools from the injected `<rules>` block. Delegated subagents that can delegate further receive their own startup token and permitted subagents without duplicating `initial_workflow`; leaf subagents with no permitted subagents or extra workflows receive `{}`.
- **`PostToolUse`** (`subfleet hook antigravity post-tool`): captures `orchestrator_token` from eager (`mcp_subfleet_*`) or lazy (`call_mcp_tool`) Subfleet calls as a fallback if the daemon was unavailable during `SessionStart` and the agent later called `init` manually.
- **`PreInvocation`** (`subfleet hook antigravity pre-invocation --managed-by-hooks`): checks the transcript for a new `CHECKPOINT` record. When no new compaction occurred, it returns `{}` immediately without contacting the daemon. After compaction, it queries the daemon and re-injects `orchestrator_token`, permitted workflows and subagent roles, the active workflow run's full `workflow_inspect` state, a compact summary of existing active or suspended child sessions, and a `<rules>` block for continuing from the restored state.

#### Claude Code setup and hooks

Run one command to configure Claude Code's user-scoped MCP registration, lifecycle hooks, and managed orchestrator agent:

```sh
subfleet setup claude
```

Supported flags:

- `--dry-run`: validate inputs, `agent_name`, and target agent ownership, and print planned actions (`create`, `update`, `remove`, `unchanged`) without modifying any files.
- `--uninstall`: remove `mcpServers.subfleet` from `.claude.json`, remove Subfleet hook entries from `settings.json`, and remove all ownership-marked `agents/*.md` files (leaving unrelated MCP servers, settings, third-party hooks, and user-authored agent files intact).
- `--config-dir <path>`: target a custom Claude Code configuration directory instead of `$CLAUDE_CONFIG_DIR` or the default paths.
- `--config <path>`: read a non-default Subfleet configuration file instead of `SUBFLEET_CONFIG` or `~/.config/subfleet/config.yaml`.

Path resolution follows Claude Code's own layout:

- When neither `--config-dir` nor `CLAUDE_CONFIG_DIR` is set, user-scoped MCP config lives at `~/.claude.json` while `settings.json` and `agents/<agent_name>.md` live under `~/.claude/`.
- When `--config-dir` or `CLAUDE_CONFIG_DIR` is set (with `--config-dir` taking precedence and `~/` expanded), `.claude.json`, `settings.json`, and `agents/<agent_name>.md` all live under `<config-dir>/`.

Setup is idempotent and non-destructive:

- **User-scoped MCP registration** (`~/.claude.json` or `<config-dir>/.claude.json`): registers `mcpServers.subfleet` with `type: "stdio"`, the resolved `subfleet` binary path, `args: ["mcp", "--managed-by-hooks"]`, `timeout: 3600000` (60 minutes, avoiding Claude Code's 30-minute stdio idle timeout colliding with `subagent_wait`), and `alwaysLoad: true` (exempting Subfleet tools from deferred tool search), preserving all unrelated top-level keys and other MCP servers.
- **Lifecycle hooks** (`~/.claude/settings.json` or `<config-dir>/settings.json`): registers Subfleet `SessionStart` (`timeout: 10`, matcher omitted) and `PostToolUse` (`matcher: "^mcp__subfleet__.*"`, `timeout: 10`) command hooks while preserving all unrelated settings, hook events, and third-party hooks. Setup never modifies `"agent"` in `settings.json`, so plain `claude` keeps its default behavior.
- **Managed orchestrator agent** (`~/.claude/agents/<agent_name>.md` or `<config-dir>/agents/<agent_name>.md`, default `subfleet.md`): always created or updated with YAML frontmatter starting on line 1, `disallowedTools` guaranteed to include `Agent` (disabling Claude Code's competing built-in subagent tool), optional frontmatter fields from `orchestrator.clients.claude` (`description`, `tools`, `disallowed_tools`, `model`, `effort`, `permission_mode`), the ownership marker `<!-- managed by subfleet setup; do not edit manually -->` immediately after the closing `---`, and optional body text from `orchestrator.instructions` / `orchestrator.instructions_file`. `agent_name` must be valid UTF-8 (`<= 256` bytes), not start with `-`, and not contain `:`, `/`, `\`, whitespace, or control characters; setup refuses to overwrite or delete symlinks or any file lacking the ownership marker. Launch Claude Code with:

```sh
claude --agent subfleet
```

The registered hooks run fail-open (returning `{}` with exit code `0` if the daemon is stopped, unreachable, or times out):

- **`SessionStart`** (`subfleet hook claude session-start --managed-by-hooks`): on `startup`, `clear`, or `fork`, initializes an orchestrator with the daemon, saves the token, and injects `<subfleet>` via `hookSpecificOutput.additionalContext`. On `compact` or `resume`, restores active workflow and child-session state via `<subfleet_restored>` (falling back to fresh initialization for top-level sessions if no token was saved or restore returns empty). Unknown sources return `{}`.
- **`PostToolUse`** (`subfleet hook claude post-tool`): matches `mcp__subfleet__*` calls in main sessions (ignoring events with non-empty `agent_id` from built-in Claude Code subagents) and persists `orchestrator_token` from `tool_input` (or from `tool_response` on `mcp__subfleet__init`) as a fallback if the daemon was unavailable during `SessionStart`.

#### Codex setup and hooks

Run one command to configure Codex CLI's `$CODEX_HOME/config.toml`, `$CODEX_HOME/hooks.json`, hook trust entries, and managed orchestrator profile:

```sh
subfleet setup codex
```

Supported flags:

- `--dry-run`: validate inputs, `agent_name`, profile ownership markers, and `codex app-server` reachability, and print planned actions (`create`, `update`, `remove`, `unchanged`) without modifying any files or calling mutating Codex RPCs.
- `--uninstall`: remove `[mcp_servers.subfleet]`, Subfleet hook entries from `hooks.json`, Subfleet `[hooks.state]` entries from `config.toml`, and all ownership-marked `$CODEX_HOME/*.config.toml` profile files (leaving `config.toml`, unrelated settings, user profiles, and third-party hooks intact, and automatically re-keying shifted third-party `[hooks.state]` entries when needed).
- `--config-dir <path>`: target a custom Codex home directory instead of `$CODEX_HOME` (or `~/.codex` when unset).
- `--config <path>`: read a non-default Subfleet configuration file instead of `SUBFLEET_CONFIG` or `~/.config/subfleet/config.yaml`.

Setup is idempotent and non-destructive:

- **Global MCP registration** (`$CODEX_HOME/config.toml`): registers `[mcp_servers.subfleet]` with the resolved `subfleet` binary path, `args = ["mcp", "--managed-by-hooks"]`, `env_vars = ["SUBFLEET_SESSION_ID"]`, and `tool_timeout_sec = 3600`, preserving unrelated TOML sections and comments. Placing this in global `config.toml` ensures delegated Codex subagents also inherit `SUBFLEET_SESSION_ID` forwarding.
- **Global lifecycle hooks** (`$CODEX_HOME/hooks.json`): registers Subfleet `SessionStart` (`timeout: 10`, `additionalContextLimit: 0`), `PostToolUse` (`matcher: "^mcp__subfleet__"`, `timeout: 10`), and `PreToolUse` (`matcher: "^(send_message_to_user_async|request_user_input_async)$"`, `timeout: 10`) entries while preserving all third-party hook entries.
- **Automatic hook trust** (`$CODEX_HOME/config.toml`): registers `[hooks.state."<key>"]` with `enabled = true` and Codex's canonical `trusted_hash` via `codex app-server --stdio` so Codex executes Subfleet hooks without manual approval prompts.
- **Managed orchestrator profile** (`$CODEX_HOME/<agent_name>.config.toml`, default `subfleet.config.toml`): always created or updated with the ownership marker `# managed by subfleet setup; do not edit manually`, `[agents] enabled = false` (disabling Codex's competing built-in subagents in this profile without affecting plain `codex`), and any settings from `orchestrator.clients.codex` (`sandbox_mode`, `approval_policy`, `web_search`, `[features] shell_tool`). `agent_name` must match Codex's `--profile` identifier rule (`[A-Za-z0-9_-]+`); setup refuses to overwrite or delete any file lacking the ownership marker. Launch Codex with:

```sh
codex -p subfleet
```

The trusted `SessionStart` hook supplies `orchestrator.instructions` and `orchestrator.instructions_file` from the running daemon to every top-level Codex session, including plain `codex` and clients using `codex app-server`. The profile is optional for instructions. After upgrading, rerun `subfleet setup codex` to remove any old `developer_instructions` copy from the managed profile.

[Reload the daemon configuration](#reload-configuration-and-logs) after editing either source. Startup, clear and compaction deliver the current instructions. A fork inherits instructions from its parent and receives a fresh Subfleet token and catalog. Resume reuses the previous developer message when the instructions are unchanged. Updated instructions are appended to retained conversation history. Start a fresh session to discard old rules. When the daemon is unavailable, the hook cannot supply instructions.

The registered hooks fail open on invalid input or runtime errors (and hooks that query the daemon return `{}` with exit code `0` if the daemon is stopped, unreachable, or times out):

- **`SessionStart`** (`subfleet hook codex session-start --managed-by-hooks`): on `startup`, `clear`, or `fork`, initializes an orchestrator with the daemon, saves the token, and injects `<subfleet>` via `hookSpecificOutput.additionalContext`. On `compact` or `resume`, restores active workflow and child-session state via `<subfleet_restored>` (falling back to fresh initialization for top-level sessions if no token was saved or restore returns empty). Delegated Codex subagents (`SUBFLEET_SESSION_ID` set) bind to their delegated session so leaf subagents receive `{}` and orchestrating subagents receive only their permitted catalogs and child token.
- **`PostToolUse`** (`subfleet hook codex post-tool`): matches `mcp__subfleet__*` calls and persists `orchestrator_token` from `tool_input` (or from `tool_response` on `mcp__subfleet__init`) as a fallback if the daemon was unavailable during `SessionStart`.
- **`PreToolUse`** (`subfleet hook codex pre-tool`): evaluates locally without contacting the daemon, matching `send_message_to_user_async` and `request_user_input_async` and denying them only inside delegated Subfleet sessions (`SUBFLEET_SESSION_ID` set) so the subagent returns questions, blockers, or findings in its final response while top-level Codex sessions remain unaffected.

#### Pi setup and hooks

Run one command to configure standalone vanilla Pi CLI (`1.10.0+`) in its agent config directory:

```sh
subfleet setup pi
```

Configuration directory precedence: `--config-dir <path>` -> `$PI_CODING_AGENT_DIR` -> `~/.pi/agent`.

Supported flags:

- `--dry-run`: validate `config.yaml`, `orchestrator.agent_name`, ownership of `extensions/subfleet.ts`, and `mcp.json` structure, and print planned actions (`create`, `update`, `remove`, `unchanged`) without modifying any files.
- `--uninstall`: remove `mcpServers.subfleet` from `mcp.json` (reporting `unchanged` if missing or absent) and remove `extensions/subfleet.ts` after verifying its ownership marker. Uninstall skips `orchestrator.agent_name` and `orchestrator.clients.pi` validation as well as `instructions_file` checks so it succeeds even after `config.yaml` edits.
- `--config-dir <path>`: target a custom Pi agent config directory instead of `$PI_CODING_AGENT_DIR` or `~/.pi/agent`.
- `--config <path>`: read a non-default Subfleet configuration file instead of `SUBFLEET_CONFIG` or `~/.config/subfleet/config.yaml`.

Setup is idempotent and non-destructive:

- **MCP registration** (`mcp.json`): registers `mcpServers.subfleet` with the resolved `subfleet` binary path, `args: ["mcp", "--managed-by-hooks"]`, `exposure: "direct"`, `toolExposure: { "memory_*": "deferred" }`, and `timeout: 3600`, preserving `$schema`, unrelated top-level keys, and other `mcpServers` entries. Malformed JSON, non-object roots, or non-object `mcpServers` values are rejected.
- **Managed extension** (`extensions/subfleet.ts`): always created or updated at the fixed path `<config-dir>/extensions/subfleet.ts` with the line-1 ownership marker `// managed by subfleet setup; do not edit manually`. Before modifying files, setup checks ownership of that fixed path and refuses symlinks, non-regular files, or regular files without the marker.
- **Opt-in orchestrator activation**: the extension registers `--<agent_name>` (default `pi --subfleet`). `orchestrator.agent_name` must match `^[A-Za-z0-9][A-Za-z0-9_-]*$` and must not collide with any of Pi's 42 built-in CLI long flags (`agent-dir`, `api-key`, `append-system-prompt`, `approve`, `continue`, `exclude-tools`, `export`, `extension`, `fork`, `help`, `list-models`, `mode`, `model`, `models`, `name`, `no-approve`, `no-builtin-tools`, `no-context-files`, `no-extensions`, `no-mcp`, `no-prompt-templates`, `no-session`, `no-skills`, `no-themes`, `no-tools`, `offline`, `print`, `prompt-template`, `provider`, `resume`, `session`, `session-dir`, `session-id`, `skill`, `system-prompt`, `theme`, `thinking`, `tools`, `tui-mode`, `use-theme`, `verbose`, `version`).
  - Plain `pi` without `--<agent_name>` keeps Subfleet MCP and lifecycle hooks active without injecting orchestrator instructions or applying `orchestrator.clients.pi` tool restrictions.
  - Launch orchestrator sessions with `pi --subfleet` (or `pi --<agent_name>`). When combining `--subfleet` with a positional prompt, pass `--` or `-p` (for example, `pi --subfleet -- "your prompt"` or `pi --subfleet -p "your prompt"`), because Pi's CLI parser consumes an immediately following positional argument as the flag value.
- **Delegated subagent isolation**: delegated `pi` subagents inherit `SUBFLEET_SESSION_ID` automatically through stdio MCP. When `SUBFLEET_SESSION_ID` is set, `extensions/subfleet.ts` isolates the subagent from top-level orchestrator instructions and `orchestrator.clients.pi` tool filtering across all Pi modes (`tui`, `rpc`, `json`, `print`), while `subfleet hook pi` still serves delegated roles with nested grants and returns `{}` for leaf subagents.

The extension bridges Pi's lifecycle events to `subfleet hook pi <event>`, which runs fail-open (returning `{}` with exit code `0` if the daemon is stopped, unreachable, or times out):

- **`session-start`** (`subfleet hook pi session-start --managed-by-hooks`): dispatches `startup`, `new`, and `fork` to session initialization; dispatches `resume` to state restoration (falling back to session initialization if needed); and treats `reload` (`/reload`) as a no-op returning `{}`.
- **`compact`** (`subfleet hook pi compact --managed-by-hooks`): restores active workflow and child-session state after compaction, including overflow auto-compaction retries where `before_agent_start` does not re-fire.
- **`post-tool`** (`subfleet hook pi post-tool`): captures `orchestrator_token` from `mcp__subfleet__*` tool inputs (and from `mcp__subfleet__init` responses) as a fallback if the daemon was unavailable at startup.

Recognized native commands retain their arguments. Pi checks its command inventory. ACP uses advertised commands and preserves Antigravity’s bare `/compact`, and Codex app-server receives task text. The Antigravity terminal profile recognizes known built-ins, but cannot discover every dynamic command. For path-first tasks that could be mistaken for a command, put the action first, for example `Inspect /help`.

## Workflows

A workflow gives an agent a goal and instructions for one stage at a time. Subfleet checks requested moves, not whether the agent actually completed the work. Enable the six workflow tools on the client you intend to use. Delegation permissions are separate.

### Enable a catalog

Copy [the example directory](examples/workflows) beside your configuration. To start with standalone tasks only, this is a complete configuration:

```yaml
workflows_dir: workflows
orchestrator:
  workflows: [review]
```

Ask your client to list workflows. For a delegated task, grant workflows directly on the executing role, as in [the full example](examples/config.full.yaml). A single permitted workflow is still a choice. Only a subagent can specify `initial_workflow`, and the selected name must exist and be permitted.

To start a run with every new delegated session, set `initial_workflow: review` alongside `workflows: [review]` on the role. The first ordinary task includes the run ID, instructions and stage map. Changing this setting affects new sessions only.

If a launch stops or fails before Subfleet confirms the first turn, its assignment fails and the session cannot resume. Check for possible effects before starting a new session. After acceptance, even a backend failure does not close the run.

Clients with MCP Prompts can preview a workflow without starting it. The preview menu shows the same permitted choices as `workflow_list`.

### Write a workflow

Use [review.yaml](examples/workflows/review.yaml) as a starting point. Each immediate `.yaml` or `.yml` file contains one mapping. Its filename without the extension is the unique, case-sensitive workflow ID. Reserve `*` for grants. Use nonblank strings, quote values that YAML would treat as numbers or booleans, and omit unused optional fields. Unknown or repeated keys are invalid.

- Give the workflow a `description` and optionally a shared `prompt`.
- List `stages` in display order. Each has a unique `id`, a `goal`, a `prompt` and optionally a `description`. Mark exactly one `initial: true` and at least one `final: true`. A single stage can be both.
- List `transitions` with `from`, `to` and `type`. A pair of stages identifies one directed edge. An `advance` must not create a cycle. Every stage must be reachable by advances from the initial stage. Every nonfinal stage must have an advance; a final stage must have none. A single-stage workflow can omit transitions.
- A `rework` can go only to a strict ancestor in the advance graph. During a run that ancestor must still be on the current route.
- Supply `grounds` for every rework and each branch when a stage has multiple advances. List the choices with an `id` unique on that edge and a `when` explanation. An omitted or empty list makes a move unconditional where allowed.

Use `{{relative/path}}` in either kind of prompt to insert a UTF-8 file relative to the definition. Inserted text is literal, even if it contains another reference. Keep reusable fragments in subdirectories. Only reference files you intend to share with every permitted agent.

### Continue work after changes

Use [the workflow tools](mcp-contract.md#workflow-tools) to start, find and inspect a run, change stages, replace a task or explicitly exit.

- **Standalone tasks:** External clients share runs and start keys. Choose a fresh key for each task, even in a different project. Another client can find all unfinished runs in the exact directory, including through a symlink, or inspect a specific run by ID. The search does not include subdirectories or sibling worktrees. Select a run by ID before continuing.
- **Delegated tasks:** Each session has its own keys and at most one active run, even when two sessions use the same role and directory. Neither the parent nor a sibling can inspect or change that run. Use the same session to continue it. Stopping a later turn does not close it.

A client disconnect, completed delegated turn or daemon restart does not end a run. Keep the same state directory and version. On ordinary follow-ups, including a native resume, Subfleet supplies the delegated client with its current run reference. If that lookup fails, the input is refused before submission. Check workflow errors and retry after correcting the cause.

[Reload](#reload-configuration-and-logs) after changing definitions, fragments or grants. Remove named grants and initial selections in the same edit as their definition. A rejected candidate changes nothing. A permitted request already in progress may complete under the previous settings. Subsequent requests use the new catalog, though a client may cache its menu.

- Existing runs keep their original definitions, expanded text and progress, even after revocation.
- An empty directory still enables recovery. Omitting `workflows_dir` disables the tools, previews and follow-up guidance without closing any runs or interrupting ordinary delegation. Re-enable the catalog to continue those runs.

## Monitor sessions and workflows

### Web Workbench

Open `http://127.0.0.1:7337/` (replace `7337` with `server.port`). External clients such as Claude Code are read-only here: you can inspect workflows and delegations known to Subfleet, not the client's private conversation.

#### Find and register projects

**Add project** works on the daemon host and does not start a chat. In either tab, use the arrows to browse directories or enter a path and press **Enter**.

- **Local folder:** click a folder name or **Select current folder**, then **Add project**. A folder inside a Git checkout identifies its repository.
- **New folder:** in **Local folder**, browse to the parent directory, click **New folder**, enter a name and click **Create and add**. **Initialize Git repository** is off by default. Turn it on to start a separate repository, including when creating a project inside another checkout.
- **Clone repository:** paste an HTTPS or SSH URL, check the suggested folder name and parent directory, then click **Clone and add**. Use **Cancel clone** to stop an unfinished clone. Git uses credentials available to the daemon, not a browser sign-in. For HTTPS, configure a credential helper. For SSH, verify the host key first and use an SSH agent or host configuration. Cloning uses OpenSSH in batch mode, not a custom Git SSH command. Do not paste passwords or access tokens into the URL.

Creation and cloning require an unused folder name. If registration fails after the folder is ready, use **Local folder** to add it without recreating it.

Select a registered project in **Projects & chats** to open **Worktrees** for a Git repository or **General** for a folder. **⋯ → Project settings** goes straight to **General**. Register observed directories before configuring them. Use **`+`** to start a chat.

**Save** applies edits across all marked tabs; **Discard** resets all pending edits. Switching tabs or inspecting files and diffs keeps drafts. Leaving the project prompts you to save or discard them. If a save partially fails, only the unsuccessful edits remain pending. Worktree operations and memory inclusion apply immediately after any required confirmation.

- **Organize projects into groups:** Create, rename, and delete many-to-many project groups in **Settings → Project groups** (deleting a group removes only the links and never deletes projects or chats). Assign groups to registered projects in **Project settings → General** or pre-filled in **Add project**. Use the **Project groups** switcher in the top bar to view **All groups**, any union of selected groups (with quick **Only** isolation and one-click reset), or virtual **Ungrouped** (projects without assigned groups, observed directories, and pathless sessions). The selected group scope filters Chats, Archive, collapsed unread badges, the **Workspace board**, and default human History search while keeping global daemon activity visible and leaving your currently open chat and draft untouched.
- **Sort, search, and filter Chats:** Chats are grouped by project. Sort projects by **Projects: Latest · by stage**, **Projects: Latest · newest**, **Projects: A–Z · by stage**, or **Projects: A–Z · newest**; linked worktree chats show their branch beneath the title. Use the sidebar search prefix (**All**, **Projects**, or **Chats**) to search both projects and chats, narrow strictly to matching project names and paths, or narrow strictly to chats (matching titles, branches, workflows, configurations, and initiators, with inline highlights on visible titles, branches, and workflows). Click the filter icon beside sort to open the **Stages and folding** popover for searchable work-stage filtering and **Fold waiting & on hold inside projects**; selected stages appear as removable chips below the toolbar.
- Registered projects stay in the sidebar even with no chats. Use **⋯ → Remove project** on an empty project or **⋯ → Delete project permanently** to delete a project along with its chat history. Neither deletes repository files or Git branches, and both require removing any managed worktrees in **Project settings** first.

#### Start a managed chat

Add named choices under `orchestrator.managed` in your configuration. For example, with backends named `pi` and `acp_generic`:

```yaml
orchestrator:
  managed:
    daily:
      backend: pi
    review:
      backend: pi
      instructions: Review the proposed changes before editing.
    alternate:
      backend: acp_generic
```

Each name selects a backend, not a subagent or a client installed by `subfleet setup`. Choices share the top-level [grants](#agent-permissions) and can add `instructions` and `instructions_file` after shared instructions, plus optional `model` and `thinking` defaults. Reloading changes future choices, not the configuration selected for an existing chat. Without choices you can still observe external work.

Set `orchestrator.managed.<name>.tools` and/or `orchestrator.managed.<name>.exclude_tools` to restrict the built-in tools exposed to a managed chat:

- **Antigravity (`type: acp`, `profile: antigravity`)**: supports `tools` (explicit allowlist, including `[]` for no built-in tools while keeping MCP tools) and `exclude_tools` (subtracted from `tools` when both are set, or from Antigravity's fixed built-in base `read_file`, `write_file`, `edit_file`, `run_command`, `manage_task`, `search_web`, `schedule` otherwise). Cannot be combined with `--agent` in the backend's `extra_args`. Existing chats keep their saved toolset across reloads and restarts.
- **Pi (`type: pi`)**: filters active tools by exact name or `*` glob pattern (`tools` allowlist and `exclude_tools` denylist) and blocks calls to disallowed tools. Active MCP tools (including `mcp__subfleet__*`) and deferred-tool discovery (`tool_search`, when allowed deferred tools exist) remain available unless `tools` includes an MCP pattern (such as `mcp__*` or `mcp__subfleet__*`) or `exclude_tools` matches them. Explicit `tools: []` disables built-in and other non-MCP tools while keeping active MCP tools. Filtering out required Subfleet tools fails managed chat startup. Existing chats keep their saved tool filters across reloads and restarts.
- **Codex (`type: codex`)** and **generic ACP (`type: acp`, `profile: generic`)**: do not support per-session built-in tool filtering and reject `tools` and `exclude_tools` during configuration validation.

Set `orchestrator.managed.<name>.max_wait_seconds` to an optional positive integer number of seconds. The chat keeps this setting from creation, including after reload and restart. The effective ceiling is the lower of this setting and the backend's limit, if both exist. An omitted tool timeout uses 1800 seconds or the effective ceiling, whichever is lower. A timeout ends the wait, not the child work.

To add Pi extensions to managed chats, set `managed_extensions` on the Pi backend used by your launch choice. For example:

```yaml
backends:
  pi:
    type: pi
    managed_extensions:
      - ./extensions/compaction.ts
      - ~/.pi/agent/extensions/restore-skills.ts
orchestrator:
  managed:
    coding:
      backend: pi
```

List local extension paths, not package references or CLI flags. Relative paths resolve beside the YAML file, not in the chat's workspace. Only list extensions you trust: they run inside Pi under the daemon's user account. Automatic extension loading stays off, and Subfleet's own integration still loads. Omit the list or use `[]` for the default isolated startup. Reload the configuration and create a new chat to apply changes; existing chats keep their original selection when reopened. Delegated roles and standalone Pi sessions are unaffected.

Managed Pi chats receive subagent results automatically without installing any extra extension. The chat can keep working while subagents run. If it runs out of independent work, it waits and resumes when the next result is available, without another message from you. The progress row shows whether it is working or waiting and how many subagents and commands are still running. **Steer** can redirect the current reply while it waits; **Queue** still schedules a later turn.

For automatic delivery of background Bash results as well, add an up-to-date `background-tools` extension that supports shared background results in Pi RPC mode. Upgrade older versions before relying on mixed command and subagent results: an older extension can delay results until its commands finish.

Use an installed, signed-in Codex, Pi, Antigravity or other compatible ACP assistant on the daemon host. For Antigravity use `type: acp` with `profile: antigravity`. For another ACP assistant use `type: acp` with `profile: generic`, set `bin`, and supply any arguments needed for unattended stdio operation in `extra_args`. The assistant must discover the Subfleet tools from the supplied session server and run without interactive approvals. Subfleet does not approve permission requests for managed chats.

A name in the picker does not verify the installation. These integrations have been tested with simulated CLI peers, not certified against live CLIs or models.

1. Select **Reload config** after adding a profile. Click **`+`** on a project and choose an orchestrator profile in **New chat**. When a cached model catalog exists for that profile, you can review or override **Model** and **Thinking** directly before launching (Subfleet remembers your last choice per orchestrator profile across browsers and resets it if you edit the profile's static `model` or `thinking` in `config.yaml` and reload). Use the **Refresh models** button beside the selectors to discover newly available models on demand on supported assistants.
2. For a Git project, choose where to work:
   - **Project folder** starts in the project's existing directory without switching branches (non-Git folders launch directly with no checkout choices).
   - **New worktree** creates an isolated worktree from the selected **Base branch** (remote branches refresh automatically before creation, and the refresh button discovers newly pushed branches). If fetching fails, you can retry or proceed with cached refs.
   - **Existing worktree** opens a ready managed or imported worktree. Multiple chats can share the same checkout and see one another's changes.
3. In **New worktree**, enter a **New branch name** or leave it blank to generate one (new branches start independent of the base branch's upstream). To work directly on a non-default branch instead of branching off it, select **Check out `<branch>` directly**. If the project defines a setup script, **Run project setup script** is enabled by default and can be unchecked for that launch.
4. Optionally select a workflow (searchable by ID or description), then click **Start chat**. While the chat is starting, you can adjust **Model** and **Thinking** from the cached catalog (or refresh models on supported assistants) and **Send** your first instruction immediately. It appears in the conversation as soon as it is accepted, and the assistant receives it when ready. If the live session rejects a stale cached model or attachment limit before dispatch, Subfleet holds the prompt in the paused queue so you can adjust settings or attachments and resume. If launch fails, correct the reported problem and use **Retry launch**. An accepted message is not resent automatically; use **Restore draft** on the failed message if you want to send it again.

#### Manage worktrees and setup scripts

Select the Git project in the sidebar:

- **Worktrees** lists the main checkout first along with all managed and imported worktrees, showing active chat and running counts, Git status, and merged state. Select a row or use the header selector to switch the Inspector checkout. The row’s **`+`** starts a chat there without changing the selection.
- **Import external worktree** scans for existing linked Git worktrees on disk so you can launch chats in them from Workbench. Imported worktrees are marked **External**; use **Forget** to unregister one from Subfleet without touching its files or branch.
- **Remove** deletes a managed worktree from disk after checking for running work and uncommitted changes (ignored files such as `.env` or build outputs are also removed with the directory). The local branch is kept by default and can optionally be deleted only when Git confirms it is merged and it is not a protected default branch.
- **Setup script** saves an optional `/bin/sh` script per project that runs inside each new managed worktree (for example, to copy untracked local settings or install dependencies). Available environment variables: `SUBFLEET_ROOT_PATH`, `SUBFLEET_WORKTREE_PATH`, `SUBFLEET_BRANCH`, and `SUBFLEET_PROJECT_NAME`.

When a worktree is removed, its chat history stays readable as read-only; if the local branch still exists, **New chat on `<branch>`** opens a fresh launch on it.

By default, managed worktrees are created under `<state_dir>/worktrees` with generated branch names prefixed by `wt/`. Customize `server.worktrees_dir` (requires restart) or `server.worktree_branch_prefix` (applies on live reload) in `config.yaml`.

#### Direct work and recover a chat

For Antigravity and other ACP chats, see [ACP v1 and background work](#acp-v1-and-background-work) before relying on an automatic follow-up.

- **Send** starts a turn when idle. **Queue** saves work for a later turn; normal completion starts the oldest queued item first. **Steer**, when offered, targets only the current reply. A correction that has to wait appears under **Steering** and never becomes a follow-up. You can edit or withdraw pending items before sending begins.
- Image input, native commands and **Model** or **Thinking** controls depend on session support (with cached model selection and on-demand **Refresh models** available on supported assistants). Setting changes apply to the next turn, not a correction, and update the remembered default for that orchestrator profile. Check the confirmed values.
- Use `@` to find workspace files or `/` to see commands. Use `/workflow` while idle to select a workflow.
- **Stop** in the chat header targets the orchestrator and its active descendants. To stop only one branch, open its session from **Activity** and use **Stop** there. Check the affected descendants before confirming. Watch for remaining work or failed stops and use **Retry stop** if needed. Stopping preserves completed results and does not undo file changes.
- A failed, interrupted or stopped chat turn pauses remaining messages. A direct correction with **Send** leaves them paused. When idle, choose **Resume queue** to continue in order, or remove the remaining items. Stopping a delegated branch does not pause the parent queue.
- Closing a tab does not stop work. After a disconnect, check history and pending items before sending again. If offered, use **Retry original request** to resolve a lost response. For a message with a delivery exception, **Restore draft** copies its text and images into an empty composer without sending. If delivery is uncertain, check for possible effects before choosing to send again. **Resume chat** reopens a released conversation, not its paused queue. If continuation is unavailable, inspect the saved history and start a new chat.

#### Review a task

Use **Activity** to follow workflows and nested sessions. Open a session to compare its instructions and replies with the actions in the chat. A wait can expire while the work continues. Copy an individual message to preserve its Markdown, or open linked files in the File Viewer.

On both local and trusted LAN listeners, **Host** can browse files accessible to the daemon, including provider directories. Provider installation paths do not hide files from preview, editing or Git review. Check the staged changes before committing and the relevant diff before requesting an AI draft: excerpts may go to the configured backend.

When the backend reports a background command result, Workbench shows the output and success or failure beside the original command, even when identical commands finish out of order. Open the command in chat or session history to see its result; the agent does not need to repeat it. **No result** means the turn ended without a reported outcome for that command.

In new Pi activity, expand `codemode` in Main Chat or Subagent Detail to inspect the commands it launched. Only the script counts toward the step total. Its activity indicator stays on after the script returns if a nested command is still running. Check each command’s result separately: the script can succeed even when a command fails or the session stops before a result arrives. Commands run directly still appear separately.

The File Viewer previews Markdown, source code, images, and sandboxed HTML, and can open PDFs in a new tab. For HTML, use **Preview** to interact with the rendered page and **Raw** to read its source. Links to specific lines open in **Raw**. To see the rendered page on its own, open the file in a new tab and choose **Open rendered page in new tab**.

In **Changes**, check the branch and path of the chat's current checkout before opening a diff. Review staged, unstaged and untracked files separately. A shared checkout includes everyone's edits. To review another linked worktree of the same repository used by a subagent in this chat, open it under **Subagent checkouts** (deleted ones appear under **Removed subagent checkouts**), then use the back action to return to the chat's own checkout. Changes shows current Git state, not authorship or a saved snapshot. An unavailable preview does not mean the checkout is clean.

In **Files**, browse read-only project or host files without leaving the chat or changing its working directory:

- **Project** starts at the active chat's working folder, which can be a subfolder of a checkout. Expand folders as needed, search by filename or path, refresh the tree, or turn on **Show Git-ignored files**. If the worktree is removed or unavailable, Workbench reports it rather than substituting the main checkout.
- **File system** browses one folder at a time on the Subfleet daemon host using clickable breadcrumbs, an editable path bar with completion (`~/` supported), **Back**, **Forward**, **Up**, **Home**, **Recent** folders, current-folder filtering, and a **Show hidden files** option. Switching between **Project** and **File system** preserves each view's position independently.
- Clicking a file opens it in a single reusable preview tab beside **Chat**, keeping the message composer live at the bottom and restoring your chat reading position when you switch back to **Chat** or close the preview.
- In source files, **Raw** Markdown or HTML, and text diffs, click a line number to select a line, Shift-click another to extend the range, or select text normally. Use the copy menu beside the filename for the absolute path or a relative path inside your working folder. With text selected in source or on the working-tree side of a diff, you can also copy a line reference such as `#L12` or `#L31-L36`. Older revisions and deleted text offer paths without line numbers.
- Right-click inside a selection to act on it, or outside to target a single line. **Shift+F10** or the **Menu** key opens the menu at the caret. For native browser actions use **Shift+right-click** or long-press on touchscreens. If **Paste (restricted)** appears over plain HTTP, paste with **Ctrl+V** or **⌘V**.
- In Go, JavaScript/JSX, TypeScript/TSX, Python and Rust source, **Ctrl+click** a symbol (**⌘+click** on macOS) to open its definition. If there are several, choose one in **Definitions**. Right-click a symbol and choose **Find References** to browse uses grouped by file. Select a row to jump, or press **Esc** to dismiss the list. **Back** returns to the previous location.
- Navigation runs locally without additional tools. It uses the current draft and saved files from the working folder. In diffs, only current working-tree text supports navigation. Opening from **Project** gives the broadest results; standalone host files have no project-wide search. An imported file outside the working folder opens read-only. Indirect calls and complex imports may not resolve.
- **Prompt suggestions** are off by default. In **Settings**, choose a CLI backend and model, then enable suggestions. This sends filtered chat history to that backend and can use your subscription quota. You can customize the instructions globally or override them for a project. By default, the model suggests a short next message in the language of the conversation.
- Use a backend you trust with this history. A generic ACP server can have its own built-in tools even though Subfleet supplies no MCP servers and denies tool requests. Each request uses filtered chat history, not earlier generated suggestions. A suggestion becomes part of that history only when you send it, with any edits you made.
- After a turn ends or you open an idle managed chat with history, a suggestion can appear in faint text in the empty composer. Press **Tab** to edit it without sending, **Esc** to dismiss it, or just start typing. If generation fails, continue typing as usual. Check the daemon logs for details.
- In the composer, type `@` to search workspace files or navigate directories directly with `@internal/`, `@./`, `@../`, `@~/`, and `@/`. Press **Enter** or **Tab** to insert the highlighted file or folder path. To browse into a folder, click `›` or highlight a folder showing `›` and press **Right arrow** (`→`).

**Terminal**, the fourth tab in the right Inspector, opens an interactive shell in the active chat's working directory or the worktree of the subagent you're viewing. Use **+** to open more shells. Drag the Inspector's left border to make it wider for all tabs, or double-click the border to reset the width. Shells keep running when you switch chats or reload the page while the daemon is running. An exited shell's status stays visible until you close its tab.

#### Search history and manage memory

- **Global history search (`Ctrl+K` / `Cmd+K`, the Search button in the top bar, or `⋮ → Search history` on any included project):** Search across active chats, archived chats, and delegated subagent transcripts (starts automatically once at least 3 characters are entered; the same 3-character minimum applies to in-conversation **Find**). Filter by scope (**Current chat**, **Groups: …** when top-bar project groups are active — defaulted on global open while keeping **All projects** for one-off cross-group lookups without changing the top-bar selection — **All projects**, or **Project**, which reveals an inline searchable project picker across non-excluded projects directly beside it), combine content categories with toggle chips (**Messages** active by default for user prompts, assistant replies, and turn outcomes; **Thinking**, **Tool calls**, and **Tool output** opt-in), toggle **Archived** or **Subagents**, narrow the rolling time window (**Last 24h**, **Last 7d**, **Last 30d**), or switch on **Exact** for literal case-insensitive substring matching (bypassing FTS5 and embeddings). You can also open **Search history** directly from any non-excluded project's `⋮` or right-click menu in either active chats or Archive, even when that project currently has no active chats. Semantic embeddings index conversation messages and turn outcomes only; requests restricted to **Thinking**, **Tool calls**, or **Tool output** skip query embedding and run in **Full-text** mode (or **Exact** fallback for punctuation-only queries). Ordinary conversation hits stay clean without redundant category or turn labels; **All projects** results lead with a prominent project badge, non-default categories (**Thinking**, **Tool call**, **Tool output**, **Outcome**), **Archived**, subagent role, and **Semantic** badges include hover tooltips, and continuation-chunk snippets align to word boundaries with a leading ellipsis. Selecting a hit opens the target chat or subagent (including archived items), synchronizes the left sidebar between active chats and Archive to match, loads the matching page, and highlights the entry; **Copy** copies a compact reference without hiding the timestamp.
- **Full-history find inside an open conversation (`Ctrl+F` / `Cmd+F` or the Find button in the chat/subagent header):** Searches the complete recorded history of the open chat or subagent, including unloaded pages and turns before `/compact`. Step through matches with `Enter` / `Shift+Enter` or `‹` / `›` to jump directly across paginated history and auto-scroll long tool blocks. Press `Ctrl+F` / `Cmd+F` a second time while the find bar is open to fall through to native browser find. Because Find reads local `subfleet.db` history directly, it stays available in excluded projects and when `memory.enabled: false`.
- **Monitor status and rebuild the index (**Settings → Memory & Search**):** Inspect the active interactive search mode (**Full-text** or **Hybrid**), agent reranker status, configured model names, indexed passage count, pending background embeddings, approximate remaining time once rebuild or background embedding throughput stabilizes, and independent per-provider error diagnostics (status and response body up to 64 KiB with API keys redacted). While open, the panel refreshes automatically (rapidly during active rebuild or embedding catch-up and periodically while idle) so newly settled turns appear without closing Settings. Click **Rebuild index** and confirm to recreate the derived `memory.db` from `subfleet.db` without interrupting chats or altering saved history.
- **Exclude or re-include a project (**Project settings → Memory**):** Select **Memory** in a registered Git repository or folder project. Excluding a project stops new dispatches, cancels active requests, hides `memory_*` tools for chats in that project, purges its entries from `memory.db`, and displays a compact crossed-memory icon in the sidebar while keeping chat history intact. The project stays excluded until you re-include it; if purging `memory.db` fails, reconciliation or rebuild cleans any leftover derived rows and Settings retains the last storage error until rebuild or restart.

#### Monitor subscription quotas

When your configuration includes Antigravity (`agy >= 1.6.6`) or Codex (`codex >= 0.179.0`) subscription backends, Web Workbench displays remaining or used quota, burn pace, and reset countdowns in the left TopBar (collapsing to a compact worst-case gauge on narrow screens) and opens a per-group breakdown popover on click.

- **Automatic discovery and deduplication:** Multiple backends sharing the same CLI home/state environment consolidate into one subscription entry; non-subscription Codex authentication modes (such as API key, Bedrock, or GCP) are silently omitted.
- **Refresh cadence:** Automatic CLI quota probes run only while at least one Workbench tab is connected, poll every 5 minutes while idle, refresh after completed turns (with a 5-second trailing debounce), retry transient probe failures up to twice with short backoff before showing an error, and enforce a 60-second minimum cooldown per subscription between separate automatic CLI probes (manual refresh `↻` runs immediately). Active Codex sessions also stream live rate-limit updates without spawning an extra CLI process.
- **Display mode and visibility:** Switch between **Remaining** (default) and **Used** inside the quota popover header, trigger a manual refresh (`↻`), or disable individual subscriptions in **Settings → General → Subscription quota** (persisted daemon-wide without editing `config.yaml`).

#### Session context, token usage, and cost

For structured CLI backends (ACP, Codex, and Pi), Web Workbench displays live and persisted backend-reported session metrics without adding Subfleet-side synthetic token or cost estimates (a CLI backend itself may report estimated values where its native protocol does so, such as post-compaction context projection):

- **Context window usage:** Managed main chats show the context window ring in the composer (with manual compaction when supported). Delegated subagents show a compact read-only mini-ring and percentage in the Subagent Detail header and on the bottom timing row of each card in the **Activity** panel; hovering or tapping opens a read-only `Context window` popover (`<used>/<limit> (<pct>%)` and progress bar).
- **Cumulative token usage, cache hits, and cost:** Whenever a backend reports cumulative metrics, Web Workbench displays a compact summary alongside the context indicator in the main chat composer (and read-only archived or removed-worktree bars), in the Subagent Detail header, and inside **Activity** card popovers (or on the card row when context window usage is unavailable). Hovering or tapping opens a `Session usage` breakdown of the metrics supplied by that backend: total, input, output, cached input tokens (with their share of input tokens), and session cost with currency.
- **Backend coverage and omission:** Metrics appear only when reported by the backend's structured protocol (for example, Codex reports cumulative tokens and cached input without cost; Pi reports cumulative tokens, cached input, and USD cost when priced; ACP reports session cost when emitted). Subfleet never synthesizes token counts or prices from text or local tables; unreported metrics are omitted cleanly rather than shown as zero, and last known metrics persist across reloads and daemon restarts.

#### Archive or delete work

- Use **⋯ → Archive** on a managed chat or external session to remove it from the active list without losing its history. For idle items, **Undo** restores the item you just archived. New activity from an external client automatically returns its session to the active list.
- **Background auto-archiving:** Subfleet checks on startup and every hour for idle managed chats, external sessions, and standalone workflow runs whose inactivity exceeds `server.auto_archive_after_days` (default `30`; set `0` to disable), moving them quietly into Archive without stopping running turns or active subagents. Inactivity is measured from the later of an item's last committed activity or its most recent restore from Archive (without changing the displayed last-activity time), so restored items receive a fresh window. Changes to `server.auto_archive_after_days` take effect immediately on live config reload.
- Open **Archive** from the sidebar footer to search or read archived history (filtered to your active project groups when top-bar groups are selected). When an active search finds archived matches, select the **{n} chat(s) in Archive** link to open Archive with the same search. Choose **Restore chat** or **Restore session** to return to the active list and open that item. Restoring a managed chat focuses its composer when it's ready for input.
- Use **⋯** on a project header to archive or restore the whole project, including items hidden by search or filters. **Undo** for a project archive restores only the items archived by that action. **Delete project permanently** in the active list removes both active and archived items in the project; **Delete archived** in Archive leaves the project's active items untouched.
- **Delete permanently** removes the selected item's Subfleet history and cannot be undone. **Empty archive** permanently removes all archived items in the confirmed project-group scope—or all archived history when unscoped—independent of active search or pagination, without affecting active items. If work is running, **Stop & Archive** or **Stop & Delete** stops managed chats and Subfleet subagents first. These actions do not close external CLI processes or change repository files or local edits.

#### Trusted LAN access

Workbench defaults to loopback. **Anyone who can reach a LAN listener can launch and stop work, browse and preview host files, open interactive host shells through the Workbench Terminal tab, and reload configuration without authentication.** Agents can modify files and run commands with their configured permissions on the daemon host. Only expose Workbench to trusted devices. To enable it, configure `server.web` and restart the daemon:

```yaml
server:
  host: 127.0.0.1
  port: 7337
  web:
    host: 0.0.0.0   # Optional. Defaults to local-only on 127.0.0.1:<server.port>.
    port: 7338      # Optional. Defaults to 7338 when a separate web listener is configured.
```

On startup, `subfleet serve` logs `web_mode` (`local` or `lan`) and `web_addr`. In LAN mode, MCP endpoints (`/mcp`), client hooks (`/api/v1/hooks/*`), and non-web Operator endpoints stay strictly on `127.0.0.1:<server.port>` and are never exposed on the LAN listener.

### Inspect work over HTTP

The Operator API is for the local owner. `GET /api/v1/agents` lists every configured subagent, including hidden or unavailable roles, with its description, backend, driver and availability. `GET /api/v1/workflow-runs`, `GET /api/v1/workflow-errors`, `GET /api/v1/sessions` and `GET /api/v1/sessions/{id}/events` accept `agent` (initiator), `project` (absolute directory) and `git_common_dir` (recorded absolute Git common directory). All supplied filters must match. Use the global session `id`, not the orchestrator-local ID. History returns a finite newline-delimited JSON snapshot or a live stream with `Accept: text/event-stream`. The `agent` query matches the immediate initiator exactly, including case, even after role removal. An unmatched name returns no rows. An out-of-scope journal returns 404, even when resuming with `Last-Event-ID`. Removing roles or changing grants does not affect these reads or the scope of [workflow errors](#logs-and-saved-state).

For example, to inspect work initiated by external clients in the current Git repository, including linked worktrees:

```sh
curl -G http://127.0.0.1:7337/api/v1/workflow-runs \
  --data-urlencode agent=orchestrator \
  --data-urlencode "git_common_dir=$(git rev-parse --path-format=absolute --git-common-dir)"
```

Use your daemon's port. The `runs` array includes all active runs, then all runs closed in the past 24 hours, even with workflows disabled. Within each group, the latest change comes first, with ties sorted by ascending run ID. There is no 20-run limit.

- Use `run_id` to track a run. Check `workflow_id`, `stage_id`, `revision`, `created_at` and `updated_at` for progress. Closed runs keep the last stage. A `replaced` run links to its `successor_id`; `exited` indicates explicit closure and `failed` indicates an assignment that ended before first acceptance.
- Compare `cwd`, `physical_cwd` and, when present, `git_common_dir` to distinguish workspaces.
- For standalone work, `initiator` is `orchestrator` and both `agent` and `session_id` are absent. For delegated work, `initiator` names the immediate parent and `agent` names the executor. The optional `session_id` links to the global journal, even outside the session list. A task launched by a subagent appears under that subagent's name, not the original host's.

## Reload configuration and logs

After editing the YAML file that the daemon loaded at startup, reload it without restarting:

```sh
curl -siS -X POST http://127.0.0.1:7337/api/v1/reload
```

Replace `7337` if you configured a different port.

- `HTTP 200` with `{"applied":true}` confirms the new configuration is active (check `warning` if present).
- `HTTP 400` explains why the new configuration was rejected; the previous configuration remains active.

What reloads live vs. requires a restart:

- **Reloads live:** `orchestrator`, `backends`, `agents`, `memory`, `workflows_dir` and its contents, `server.auto_archive_after_days`, `server.max_depth`, `server.log_level`, and `server.worktree_branch_prefix`. Use **Reload config** in Web Workbench to apply a new branch prefix. Existing delegated conversations keep their launch-time settings. Changes to `agents.<role>.memory_scope` apply on the next call, including on already-open connections. Top-level Codex sessions receive updated instructions on the next `SessionStart` event.
- **Requires a restart:** switching to a different config file, or changing `server.port`, `server.web`, `server.state_dir`, `server.worktrees_dir`, `server.log_max_size_mib`, or `server.log_max_archives`.

Press `Ctrl+C` in the daemon's terminal to stop a foreground daemon.

### Logs and saved state

Subfleet preserves original errors, native transcripts, and recorded tool data (including nested `orchestrator_token` values) in logs and durable state; monitoring UIs omit `orchestrator_token` from rendered tool arguments solely to keep tool cards readable without opaque internal identifiers.

- Foreground `subfleet serve` writes readable diagnostics to stderr. Check the client's `subfleet mcp` stderr for connection and protocol failures.
- Rotating JSON logs are written to `<state_dir>/subfleet.log` (default: `~/.local/state/subfleet/subfleet.log`).
- In `GET /api/v1/sessions/{id}/events`, match `tool_call` and `tool_result` by `tool_id` within the same prompt. When the result includes `args`, use that object in place of the initial arguments. ACP results use the raw output when available; otherwise the journal shows the supplied content, including file diffs.
- Storage write faults appear live in Web Workbench and in the session's `write_fault` field on `GET /api/v1/sessions`, clearing automatically once persistence recovers.
- `GET /api/v1/workflow-errors` returns a window of up to 20 most recent workflow failures since daemon startup, newest first, even with no current catalog. Optional `agent` (immediate initiator), `project` (physical directory and descendants) and `git_common_dir` (recorded Git common directory) filters intersect. Omit all API filters to include failures without known ownership. Logs retain earlier failures, subject to the logging threshold and rotation.
- Reload failures are logged at error level. For verbose diagnostics, set `server.log_level: debug`, reload, reproduce the issue, and then switch back to `info`.
- A client disconnect does not stop running subagent work, and completed history survives a daemon restart as long as you keep the same `state_dir` and native backend session files.

## Run as a background service

Before setting up a service:

1. Test your configuration with `subfleet serve` in the foreground, then stop it (`Ctrl+C`).
2. Copy the service template for your OS and replace these placeholders:
   - `@SUBFLEET_BIN@` - absolute path to the `subfleet` binary
   - `@USER_HOME@` - your home directory path
   - `@SERVICE_PATH@` - colon-separated directories containing `git` (Git 2.31 or later, so `subfleet serve` records the Git repository for new sessions and Web Workbench groups worktrees under one project), your backend CLIs (`pi`, `agy`, `codex`, or custom ACP CLIs), and their runtimes. Service managers do not load your interactive shell profile.
3. If your config file is not at `~/.config/subfleet/config.yaml`, update the `--config` argument in the template.

### Linux: systemd user unit

Save [docs/examples/subfleet.service](examples/subfleet.service) with your paths at `~/.config/systemd/user/subfleet.service`, then verify and start it:

```sh
systemd-analyze --user verify "$HOME/.config/systemd/user/subfleet.service" &&
  systemctl --user daemon-reload &&
  systemctl --user enable --now subfleet.service &&
  systemctl --user status subfleet.service
```

Common commands:

- View logs: `journalctl --user -u subfleet.service`
- Restart: `systemctl --user restart subfleet.service` (run `systemctl --user daemon-reload` first if you edited the unit file)
- Stop and disable: `systemctl --user disable --now subfleet.service`

### macOS: launchd LaunchAgent

Save [docs/examples/local.subfleet.plist](examples/local.subfleet.plist) with your paths at `~/Library/LaunchAgents/local.subfleet.plist`. In XML values, escape `&` as `&amp;` and `<` as `&lt;`. Make sure `~/.config/subfleet` exists for the log files, then validate and load the agent from your logged-in macOS session:

```sh
plist="$HOME/Library/LaunchAgents/local.subfleet.plist"
plutil -lint "$plist" &&
  launchctl bootstrap "gui/$(id -u)" "$plist" &&
  launchctl print "gui/$(id -u)/local.subfleet"
```

Common commands:

- Check startup errors: `~/.config/subfleet/launchd.stderr.log`
- Restart:
  ```sh
  plist="$HOME/Library/LaunchAgents/local.subfleet.plist"
  launchctl bootout "gui/$(id -u)/local.subfleet" &&
    launchctl bootstrap "gui/$(id -u)" "$plist"
  ```
- Stop without restarting: run only `launchctl bootout "gui/$(id -u)/local.subfleet"`. To disable autostart at login, also delete the plist file.

### Verify the service

After starting or restarting the service, check the listener and your roles:

```sh
curl -sS http://127.0.0.1:7337/health
curl -sS 'http://127.0.0.1:7337/api/v1/agents'
```

The provided templates start Subfleet at login; they do not automatically restart it after a crash.

## Troubleshooting

- **MCP client cannot connect:** Check that the daemon is running on the configured port and inspect stderr or service logs. Use the stdio command with the daemon base URL. An empty or malformed `SUBFLEET_SESSION_ID` prevents startup. After a daemon restart the bridge recovers a lost connection automatically. If that fails, restart the client's MCP connection. Check for effects before repeating a call whose outcome is unknown.
- **A delegated client cannot find its assigned workflow or sees top-level permissions:** Check that the CLI forwards `SUBFLEET_SESSION_ID` to its own bridge. If it drops the variable, Subfleet treats the client as external. Without an initial assignment this can silently expose top-level permissions.
- **Unverified CLI version in the daemon log:** Subfleet uses the selected handler and checks session capabilities as usual. This warning alone does not disable a backend or its controls.
- **Codex forwarding warning:** Inspect `warning` on the backend in `/health` or the role in `/api/v1/agents`. The warning does not disable the backend. Check the user `config.toml` selected by `codex_home`, then backend or inherited `CODEX_HOME`, or the default `~/.codex`. Project overrides and wrappers can change what Codex uses.
  - If `CODEX_HOME` is relative, the file depends on the task working directory. Set an absolute path or configure `codex_home`. In an absolute `CODEX_HOME`, a `..` after a symlink selects the parent of the link target. For file or parsing errors, check the permissions and settings reported in the warning.
  - For local stdio, remove or change every `source = "remote"` in `[mcp_servers.subfleet]` under `env_vars`. Even one remote entry prevents local startup, regardless of which variable it names.
  - If the local list lacks `SUBFLEET_SESSION_ID`, add the [forwarding setting](#connect-a-client). Restart Codex after correcting the configuration.
- **A role does not appear in your MCP client:** Only available roles permitted for your agent appear in MCP. Inspect the full role list, including unavailable roles and their reasons:
  ```sh
  curl -sS http://127.0.0.1:7337/api/v1/agents
  ```
  Check `available`, `reason`, and `warning`. Common causes: `orchestrator.agents` or the parent role's `agents` grant excludes the role, the CLI binary is not on the daemon's `PATH` (especially under `systemd` or `launchd`), or the installed CLI version is unsupported.
- **A role is available, but tasks still fail:** Availability checks verify the CLI binary and version, not sign-in or model access. Run the backend CLI directly in your terminal to confirm authentication and model configuration.
- **A delegated task failed or stopped unexpectedly:** Open the session in Web Workbench to inspect its transcript and failure details, and check `<state_dir>/subfleet.log` (or service logs) for backend startup or runtime errors.
- **A delegated agent cannot access its children:** Use the original `orchestrator_token` from the same delegated session. If acceptance is pending, wait briefly and retry the call.
- **Global search runs in `Full-text` fallback or shows a provider error:** Open **Settings → Memory & Search** to read the full provider status and response detail (up to 64 KiB). Common causes: the local embeddings/reranker server is not running on `base_url`, the environment variable named in `api_key_env` is unset or empty in the daemon's environment (especially under `systemd` or `launchd`), or a model switch changed vector dimensions. Fix the server or environment variable and click **Reload config**; background embedding resumes automatically.
- **`memory.db` has an incompatible schema or corrupt index:** Click **Rebuild index** in **Settings → Memory & Search**. Subfleet recreates `<state_dir>/memory.db` from durable `<state_dir>/subfleet.db` history without modifying or losing saved chats or their resume information. For disk or permission errors, fix the storage problem first; do not delete the session database.
- **An agent does not see `memory_*` tools:** Managed main chats receive them automatically unless `memory.enabled: false` or the chat's root project is excluded in **Project settings → Memory**. Delegated subagents default to `memory_scope: none` and must be granted `current`, `workspace`, or `all` under `agents.<name>.memory_scope` (then **Reload config**). External standalone CLI sessions launched outside Web Workbench do not receive memory tools. In Pi, Antigravity, and Codex, `memory_*` tools are deferred until loaded on demand (for example, via `tool_search` or `codemode` in Pi).
