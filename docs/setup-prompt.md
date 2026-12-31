# Subfleet Guided Setup Prompt

Use this prompt with your coding agent (for example, Claude Code, Codex CLI, Antigravity, Pi, or another terminal/IDE agent) to configure Subfleet on your machine from scratch or update an existing setup.

The prompt is self-contained and assumes you have only the `subfleet` binary (no cloned repository required). Copy the entire prompt block below and send it to your agent.

````markdown
You are setting up Subfleet on the user's machine. Subfleet is a local MCP daemon (`subfleet serve`) with an embedded Web Workbench, an offline config validator (`subfleet validate`), a stdio MCP bridge (`subfleet mcp`), and client setup helpers (`subfleet setup`) that coordinate coding CLI backends (`pi`, `codex`, `acp`, `tmux`), delegated subagents, stage-by-stage YAML workflows, and verbatim session memory.

Assume the user has only the `subfleet` binary and no local copy of the Subfleet repository. Rely on `Self-contained Subfleet reference` below together with direct inspection of the user's machine. Converse in the language the user uses with you, keep questions concise, and verify YAML keys, CLI flags, and model IDs against the reference or local CLIs rather than guessing.

## Operating boundaries

1. Do not write or edit files, install software, start background services, or run `subfleet setup` without `--dry-run` until the user explicitly approves your setup plan.
2. Never print, log, or embed secret values (such as API keys or tokens) in `config.yaml`, service files, or replies. Inspect only whether environment variable names exist.
3. Never read, copy, mount, or pass Antigravity authentication token files, and never configure `GEMINI_API_KEY` for Antigravity. Antigravity uses only its own signed-in CLI authentication.
4. Preserve unrelated user files and settings. If `~/.config/subfleet/config.yaml` (or `$SUBFLEET_CONFIG`) already exists, treat the task as an update unless the user asks for a clean replacement.
5. Keep proposals open-ended: state selection criteria first and mark named roles, providers, and models as examples rather than exhaustive lists.

## Phase 1: Environment discovery (read-only)

Goal: gather observable machine facts before asking configuration questions. No writes or installs.

Run read-only checks for:

1. Operating system and architecture (`uname -s`, `uname -m`). Subfleet supports Linux (`amd64`, `arm64`) and macOS (`amd64`, `arm64`); native Windows is not supported. If the user is on native Windows, recommend running Subfleet inside WSL2 before continuing.
2. `subfleet` availability (`command -v subfleet`, `subfleet --version`) and `git --version` (Git 2.31+ is required for repository and worktree grouping in Web Workbench).
3. Existing Subfleet config (`$SUBFLEET_CONFIG` and `~/.config/subfleet/config.yaml`) and whether a daemon is already listening on its configured port (default `http://127.0.0.1:7337/health`).
4. Installed coding CLIs and versions (`pi`, `codex`, `agy`, `claude`, `tmux`, plus any other ACP CLI the user mentions).
5. Hardware and local inference servers (useful if the user wants semantic search): CPU/RAM, Apple Silicon unified memory or GPU (`nvidia-smi`, `rocm-smi`, or `system_profiler` as applicable), and installed local servers (for example, `llama-server`, `ollama`, `vLLM`, `TEI`, or Docker).
6. Names only (never values) of relevant API key environment variables already exported (for example, `OPENROUTER_API_KEY`, `OPENAI_API_KEY`, `JINA_API_KEY`, `COHERE_API_KEY`, `VOYAGE_API_KEY`).

Completion criterion: report a concise discovery summary before asking questions. If `subfleet` is not installed yet, offer to help install it before entering Phase 2:

- Prebuilt release archive from `https://github.com/n-r-w/subfleet/releases` (when published for the user's OS/arch):
  ```sh
  tar -xzf subfleet_<version>_<os>_<arch>.tar.gz -C ~/.local/bin
  ```
- Build from source (requires Go 1.27.5+ and Node.js 24+):
  ```sh
  git clone https://github.com/n-r-w/subfleet.git &&
    cd subfleet &&
    npm --prefix web ci --ignore-scripts &&
    npm --prefix web run build &&
    go build -o ./bin/subfleet ./cmd/subfleet
  ```

## Phase 2: Interview and approval gate (read-only)

Goal: settle all relevant configuration choices in short grouped turns and obtain explicit user approval of a concrete plan. No writes or installs. Skip anything already settled in Phase 1 or by earlier answers.

First ask the user to choose setup depth:

- **Quick starter**: ask only primary working mode (Web Workbench and/or one external client), installed backends to enable, and 1-2 starter roles; skip optional workflows, semantic search, custom paths, and OS services unless requested, then go directly to the approval gate.
- **Full setup**: cover each applicable topic below in 2-3 short turns, applying the exact rules from the referenced sections:

1. **Working mode and orchestrator** (see `orchestrator` and `Client setup CLI`): Web Workbench `orchestrator.managed` profiles, first-class external clients (`subfleet setup`), and/or generic stdio MCP clients (such as VS Code or Cursor); optional `agent_name`, `clients.<client>`, and `instructions`/`instructions_file`. Keep `orchestrator.instructions` focused on user working policies (for example, delegation preferences, review standards, or scratch directory rules) and avoid duplicating Subfleet MCP mechanics (`init`, `orchestrator_token`, tool schemas, or compaction recovery), which Subfleet hooks and MCP definitions supply automatically.
2. **Backends and subagent fleet** (see `backends` and `agents`): confirm installed backends (recommend Antigravity ACP over `tmux`), propose a tailored role set (for example, read-only `analyst`/`investigator`, write-enabled `coder`, independent read-only `reviewer`, or fast `extractor`), clarify backend-native read-only vs write restrictions, delegation grants and `server.max_depth`, inline vs external instruction files (for example, under `~/.config/subfleet/prompts/`), optional `max_wait_seconds`, and whether to pin `model`/`thinking` (inspect available IDs from the installed CLI first, such as `pi --list-models`, `agy models`, or the user's Codex settings, or omit to use CLI defaults). When mixing Antigravity and Codex backends, suggest placing cross-session scratch files in a shared OS temp subdirectory (such as `/tmp/subfleet-scratch/`) because Antigravity blocks writes into another session's private directory and an explicit Codex `workspace-write` mode blocks writes outside the workspace and OS temp directory.
3. **Workflows** (optional; see `workflows_dir` and workflow YAML): skip for now or enable `workflows_dir` (for example, starting with `review.yaml`) and assign `workflows` / `initial_workflow` grants.
4. **Session memory and semantic search** (see `memory`): confirm local FTS5 stays enabled (managed chats and their delegated subagents only), ask whether to add optional `memory.embeddings` and/or `memory.reranker`, and set delegated role `memory_scope` grants where helpful (for example, `workspace` on an `analyst` role). If semantic search or reranking is requested:
   - Ask which languages the user works in (for example, English only, Russian + English, or other multilingual mixes) and their preferred execution mode (local/private, remote API, or hybrid split, honoring the endpoint compatibility and `llama-server` notes in `memory`).
   - Recommend 2-3 fitting models based on the user's languages, hardware (including GGUF quantization such as `Q8_0` or `Q4_K_M` for local `llama.cpp`), and provider, covering required `query_prefix`/`document_prefix` and `min_score` cutoffs. Verify current model IDs with the chosen provider before writing config. Examples: multilingual local/open models such as `BAAI/bge-m3`, `Qwen3-Embedding` (0.6B/4B/8B), `intfloat/multilingual-e5-large-instruct`, `BAAI/bge-reranker-v2-m3`, or `jina-reranker-v2-base-multilingual`; hosted API models such as `openai/text-embedding-3-small`, `openai/text-embedding-3-large`, `qwen/qwen3-embedding-8b`, `baai/bge-m3` (via OpenRouter), or Jina/Cohere endpoints.
   - Confirm `api_key_env` for any remote provider, and warn about excluding sensitive existing projects before enabling remote embeddings (see `memory`).
5. **Daemon lifecycle, network access, and apply mode** (see `server` and `Background OS service templates`): foreground `subfleet serve` vs OS service (`systemd` on Linux or `launchd` on macOS, plus optional local `llama-server` command/service), loopback-only vs trusted LAN (`server.web`, explicitly warning that the LAN web listener is unauthenticated), custom `port`/`state_dir`/`worktrees_dir`/`worktree_branch_prefix` only if needed, and whether to apply and verify automatically after approval or output files and commands for manual execution.

Approval gate (completion criterion): present the full proposed `config.yaml`, contents of any prompt/workflow/service files, exact commands to run, and manual prerequisites (CLI logins, exporting `api_key_env`). If the user chose manual output only, stop here without modifying the machine. Otherwise wait for explicit user approval before entering Phase 3.

## Phase 3: Apply and verify

Goal: materialize approved files, configure clients and services, and confirm the installation works objectively. Execute in order:

1. Create directories and write referenced `instructions_file` and `workflows_dir` files before `config.yaml` (missing `instructions_file` paths fail validation). Write `config.yaml` (preserving a backup or showing a diff when updating an existing file).
2. Validate the full configuration offline (`subfleet validate`, passing `--config <path>` when non-default). Fix any validation error and rerun until it succeeds.
3. For each selected first-class client (`antigravity`, `claude`, `codex`, `pi`), run `subfleet setup <client> --dry-run` first. If `--dry-run` reports an error or an ownership conflict with a user-authored file, stop and resolve it with the user rather than overwriting user files; otherwise run `subfleet setup <client>` (passing `--config <path>` when non-default). For generic stdio MCP clients, write or output the stdio entry (see `Client setup CLI`).
4. If approved, configure and verify any local embedding/reranker server and/or OS background service (`Background OS service templates`).
5. Start or reload the daemon without hanging a synchronous shell tool call:
   - If a daemon is already running on the target port and only live-reloadable settings changed (see `Config file resolution and YAML rules`), reload via `curl -siS -X POST http://127.0.0.1:<port>/api/v1/reload`.
   - If using `systemd` or `launchd`, start or restart the service.
   - If using foreground `subfleet serve` (no OS service), never block a synchronous shell command on `subfleet serve`: either launch it temporarily in the background only for step 6 checks (then stop it and give the user the `subfleet serve` command for their terminal) or ask the user to start it before running step 6.
6. Run verification checks and fix any reported issue before finishing:
   - `curl -sS http://127.0.0.1:<port>/health` -> confirm `"ok":true` and check warnings.
   - `curl -sS http://127.0.0.1:<port>/api/v1/agents` -> confirm `"available":true` for every expected role and inspect `reason`/`warning` (for example, Codex `SUBFLEET_SESSION_ID` forwarding warnings or missing binaries on service `PATH`).
   - If `memory.embeddings` or `memory.reranker` is configured: inspect `curl -sS http://127.0.0.1:<port>/api/v1/web/memory/status` and also run a minimal smoke `POST` to the provider's `/embeddings` and/or `/rerank` endpoint (without echoing secret values), because on an empty database `status` records provider errors only after real indexing or recall traffic. If running as an OS service, verify that the service environment exports `api_key_env`.
7. Completion handoff: report Web Workbench URL(s), exact launch commands for configured clients (see `Client setup CLI`), `subfleet validate` and live-reload commands (`POST /api/v1/reload` or Web Workbench **Reload config**), and note that role availability checks verify CLI binaries and versions only, not account sign-in or model quotas.

---

## Self-contained Subfleet reference

### Config file resolution and YAML rules

- Precedence (shared by `subfleet serve` and `subfleet validate`): `--config <path>` (`-c`) -> `SUBFLEET_CONFIG` -> `~/.config/subfleet/config.yaml`.
- Relative paths (`state_dir`, `worktrees_dir`, `workflows_dir`, `instructions_file`, `managed_extensions`, etc.) resolve relative to the YAML file's directory; leading `~/` expands to the home directory; shell variables (`$HOME`, `$API_KEY`) are not expanded.
- Unknown keys are rejected in every section including the configuration root (define YAML anchors inside recognized sections, never under extra root keys). Quote numeric-looking strings in `env` and quote `'*'` in grants.
- Offline validation: `subfleet validate [-c <path>]` validates full configuration, workflows, and `instructions_file` without creating `state_dir`, opening databases, or binding ports.
- Live-reloaded (`POST /api/v1/reload` or Web Workbench **Reload config**): `orchestrator`, `backends`, `agents`, `memory`, `workflows_dir` and its contents, `server.auto_archive_after_days`, `server.max_depth`, `server.log_level`, `server.worktree_branch_prefix`.
- Restart required: switching config file, `server.port`, `server.web`, `server.state_dir`, `server.worktrees_dir`, `server.log_max_size_mib`, `server.log_max_archives`.

### `server` (optional)

- `host`: must be `127.0.0.1` (default).
- `port`: `0`-`65535`, default `7337`. Ephemeral `0` cannot be used with `subfleet setup <client>` because static client commands require a fixed port.
- `web`: optional trusted-LAN Web Workbench listener (`host`: IPv4 or IPv6 literal without hostname or zone ID; `port`: default `7338`). Anyone reaching the LAN listener can launch/stop work, browse host files, and reload config without authentication; MCP and hooks always remain on `127.0.0.1:<server.port>`.
- `state_dir`: default `~/.local/state/subfleet` (stores `subfleet.db`, `memory.db`, `subfleet.log`, `acp-logs`).
- `worktrees_dir`: default `<state_dir>/worktrees`.
- `worktree_branch_prefix`: default `wt/`.
- `tmux_socket`: named tmux server for `type: tmux` backends, default `subfleet` (name only, not a path).
- `idle_ttl_seconds`: positive integer, default `1800`.
- `auto_archive_after_days`: non-negative integer, default `30` (`0` disables background auto-archiving of idle chats, external sessions, and standalone workflow runs; reloads live).
- `max_depth`: non-negative integer, default `3` (top-level orchestrator is depth 0; each delegation adds 1; `0` disables delegation).
- `log_level`: `debug`, `info` (default), `warn`, or `error` (supports offsets such as `debug+2`).
- `log_max_size_mib`: positive integer, default `10`.
- `log_max_archives`: non-negative integer, default `3`.

### `backends`

Each key is a custom backend name; multiple roles and managed profiles may share one backend.

- Common fields: `type` (required: `pi`, `codex`, `acp`, or `tmux`), `profile` (rejected on `pi`/`codex`; required on `tmux`; defaults to `generic` on `acp`), `bin` (defaults: `pi`, `codex`, `agy` for `antigravity`; required for generic `acp`), `extra_args` (YAML string list, one arg per element), `env` (map of string values; `HOME` cannot be overridden).
- `type: pi`: optional `session_dir`, `managed_extensions` (list of local `.ts` paths loaded only in Web Workbench managed chats, not delegated roles). Do not pass `--mode` or `--session-id` in `extra_args`.
- `type: acp` with `profile: antigravity` (recommended for Antigravity, requires `agy >= 1.5.15`): optional `agents_dir` (default `~/.gemini/config/agents`), `startup_retry_max_attempts` (`4`), `startup_retry_initial_delay_seconds` (`2`), `startup_retry_multiplier` (`2`), `startup_retry_timeout_seconds` (`60`), `verification_retry_max_attempts` (`3`), `verification_retry_initial_delay_seconds` (`5`), `verification_retry_multiplier` (`2`). Rejects `data_dir` and conflicting `extra_args` (`--stdio`, `--log-file`, `--cli_log_file`, `--resume`, `--mode`, `--settings`, `--worker`, `--process-per-session`, `--help`, `-h`, `--login`, conflicting `--agent`). Sets `AGY_CLI_DISABLE_AUTO_UPDATE=true` by default unless overridden in `env`.
- `type: acp` with `profile: generic` (or omitted `profile`): `bin` required; `extra_args` passed verbatim for unattended stdio ACP operation.
- `type: tmux` with `profile: antigravity` (optional interactive terminal attachment / cross-restart adoption): optional `data_dir` (default `~/.gemini/antigravity-cli`), `agents_dir` (default `~/.gemini/config/agents`), `tmux_cols` (`200`), `tmux_rows` (`50`), `acknowledgment_timeout_seconds` (`15`), `prompt_jitter_seconds` (`5`). Concurrent `agy` processes sharing one `data_dir` can contend on shared conversation databases.
- `type: codex`: optional `codex_home` (overrides `env.CODEX_HOME` and inherited `CODEX_HOME`). Do not override transport, sandbox, approval policy, or profile in `extra_args` (including `-c` policy overrides).

### `orchestrator` (optional)

- `agents` and `workflows`: top-level grants. Omitting a field (or omitting `orchestrator`) permits all configured targets in that category; `[]` permits none; `'*'` permits all including future reloads; unknown names fail validation.
- `agent_name`: optional, default `subfleet`. Client constraints:
  - Codex: `[A-Za-z0-9_-]+`.
  - Claude Code: UTF-8 `<= 256` bytes, no leading `-`, no `:`, `/`, `\`, whitespace, or control characters.
  - Pi: `^[A-Za-z0-9][A-Za-z0-9_-]*$` and must not collide with Pi built-in CLI flags (such as `model`, `mode`, `tools`, `help`, `resume`, `session`, `thinking`, `version`).
- `instructions` and `instructions_file`: optional shared orchestrator instructions.
- `managed.<name>`: named Web Workbench managed chat profiles. Required: `backend` (must reference a managed-capable backend: `pi`, `codex`, or `acp`; `tmux` backends are rejected at validation time, and Claude Code is an external client rather than a backend). Optional: `model`, `thinking`, `instructions`, `instructions_file` (appended after shared `orchestrator` instructions), `tools`, `exclude_tools` (supported on `pi` and Antigravity `acp`; rejected on `codex`, generic `acp`, and Antigravity backends with `--agent` in `extra_args`. On Antigravity, `tools: []` exposes no built-in tools while keeping MCP tools, and `exclude_tools` alone subtracts from `read_file`, `write_file`, `edit_file`, `run_command`, `manage_task`, `search_web`, `schedule`. On `pi`, entries accept exact names or `*` globs, active MCP tools and `tool_search` stay available unless `tools` lists an MCP pattern or `exclude_tools` matches them, `tools: []` disables built-in and other non-MCP tools while keeping active MCP tools, and filtering out required Subfleet tools fails startup), `max_wait_seconds` (positive integer capping each `subagent_wait` call in seconds; default `1800`).
- `clients.<client>`: strictly validated per-client settings used by `subfleet setup <client>` (unknown clients or keys are rejected):
  - `antigravity`: `description` (non-empty), `tools` (Antigravity built-in names: `read_file`, `write_file`, `edit_file`, `run_command`, `manage_task`, `search_web`, `schedule`).
  - `claude`: `description` (non-empty), `tools` (for example, `Read`, `Edit`, `Write`, `Bash`, `Glob`, `Grep`, `WebFetch`), `disallowed_tools` (`Agent` is always added automatically), `model`, `effort` (`low` | `medium` | `high` | `xhigh` | `max`), `permission_mode` (`default` | `acceptEdits` | `auto` | `dontAsk` | `bypassPermissions` | `plan`).
  - `codex`: `sandbox_mode` (`read-only` | `workspace-write` | `danger-full-access`), `approval_policy` (`untrusted` | `on-request` | `never`), `web_search` (`disabled` | `cached` | `live`), `shell_tool` (bool).
  - `pi`: `tools` (Pi built-in names `read`, `bash`, `edit`, `write`, `grep`, `find`, `ls`, or `*` globs; explicit `[]` disables non-MCP tools while keeping active MCP tools), `exclude_tools` (denylist applied to all tools including MCP), `replace_system_prompt` (bool, default `false`).

### `agents` (subagent roles)

Each key is a case-sensitive role name (`orchestrator` is reserved). Roles do not have a `type` field.

- Required: `backend` (configured backend name), `description` (nonblank text telling callers when to choose this role).
- Grants: `agents`, `workflows`. Unlike top-level `orchestrator`, omitting a grant on a subagent grants nothing. Use `'*'` for all targets or a list of names.
- `initial_workflow`: optional workflow ID automatically started on every new delegated session (must also be permitted in that role's `workflows`).
- Common optional fields: `model`, `thinking`, `instructions`, `instructions_file` (must exist before load/reload), `idle_ttl_seconds`, `max_wait_seconds` (same semantics as under `orchestrator.managed`), `memory_scope` (`none` default | `current` | `workspace` | `all`), `tags` (catalog labels only).
- Backend-specific role fields:
  - `pi`: `tools`, `exclude_tools`, `session_dir`, `replace_system_prompt`, `use_agent`. Runs without interactive approvals; restrict read-only roles with `exclude_tools: [write, edit, bash]` or `tools: [read, grep, find, ls]`. `instructions_file` takes precedence over inline `instructions`.
  - `acp` / `tmux` (`antigravity`): `mode` (`default` | `accept-edits` | `auto` | `plan`), `tools`, `exclude_tools`, `use_agent` (mutually exclusive with `instructions`, `instructions_file`, `tools`, `exclude_tools`). With `exclude_tools` alone (for example, `[write_file, edit_file, run_command]`), Subfleet filters Antigravity's built-in tool set; with both lists, exclusions are subtracted from `tools`. On ACP Antigravity, instruction-only roles deliver natively; adding `tools`/`exclude_tools` writes a managed definition in `agents_dir`.
  - `acp` (`generic`): optional opaque `mode`; rejects `tools`, `exclude_tools`, `use_agent`.
  - `codex`: `mode` (`read-only` | `workspace-write` | `danger-full-access` default); rejects `tools`, `exclude_tools`, `session_dir`, `use_agent`, `replace_system_prompt`. Runs without interactive approvals; use `mode: read-only` for read-only roles.
- ACP v1 note: if an ACP turn finishes while a background shell command is still running, Subfleet does not push later background output automatically; instruct ACP roles to wait for important background commands before ending their turn.

### Complete `config.yaml` structural example

Adapt to the user's installed backends and chosen roles (keep only installed backends; omit unneeded optional sections):

```yaml
server:
  port: 7337
  max_depth: 3
  # web:
  #   host: 0.0.0.0
  #   port: 7338

backends:
  pi:
    type: pi
    bin: pi
    env:
      NO_COLOR: '1'
  antigravity:
    type: acp
    profile: antigravity
    bin: agy
  codex:
    type: codex
    bin: codex

orchestrator:
  agents: [analyst, coder, reviewer]
  agent_name: subfleet
  instructions: Delegate read-only tracing to analyst, edits to coder, and independent review to reviewer.
  managed:
    daily:
      backend: pi
    coding:
      backend: codex
  clients:
    claude:
      permission_mode: acceptEdits
    codex:
      sandbox_mode: danger-full-access
      approval_policy: never

agents:
  analyst:
    backend: pi
    description: Traces codebase behavior without editing files.
    instructions: Inspect the requested code without modifying files and report concrete file and line references.
    exclude_tools: [write, edit, bash]
    memory_scope: workspace
  coder:
    backend: antigravity
    description: Implements code changes and runs tests.
    mode: auto
    instructions: Implement the requested change, run relevant tests, and report concrete results.
  reviewer:
    backend: codex
    description: Audits changes independently in a read-only sandbox.
    mode: read-only
    agents: [analyst]
    instructions: Audit the changes without modifying files and report concrete findings with evidence.
```

### `memory` (optional)

Local SQLite FTS5 full-text search (Russian/English normalization) is enabled by default (`memory.enabled: true`) for Web Workbench managed chats and their delegated subagents; external standalone CLI sessions are neither indexed nor granted `memory_*` tools. Managed main chats receive `memory_*` tools automatically (default query scope `workspace`, max `all`); delegated subagents default to `memory_scope: none`. In Pi, Antigravity, and Codex, `memory_*` tools are deferred until loaded on demand.

`embeddings` (used for Web global search, agent `memory_recall`, and semantic `memory_sketch`) and `reranker` (used only for agent `memory_recall`; skipped in Web search) are independent and optional:

```yaml
memory:
  enabled: true
  embeddings:
    base_url: http://127.0.0.1:11435/v1  # OpenAI-compatible POST <base_url>/embeddings (no redirects)
    model: bge-m3
    # api_key_env: OPENROUTER_API_KEY    # Env var name only (^[A-Za-z_][A-Za-z0-9_]*$); sent as Bearer token
    # query_prefix: ""                   # Optional query prefix (for example "query: " on E5 or instruction prefix on Qwen3)
    # document_prefix: ""                # Optional passage prefix (for example "passage: " on E5; empty on bge-m3/OpenAI)
    # timeout: 30s                       # Go duration; background batch timeout (interactive queries cap at 5s)
    # min_score: 0.45                    # Cosine similarity floor strictly in (0, 1); default 0.45
  reranker:
    base_url: http://127.0.0.1:11436/v1  # Cohere/Jina-compatible POST <base_url>/rerank (no redirects)
    model: bge-reranker-v2-m3
    # api_key_env: JINA_API_KEY          # Env var name only; sent as Bearer token
    # timeout: 15s                       # Go duration; default 15s
    # min_score: -5.0                    # Optional finite cutoff (accepts negative logits such as bge-reranker-v2-m3); omit to disable
```

- Wire contracts (HTTP redirects are not followed; always use the final `base_url`):
  - Embeddings: `POST <base_url>/embeddings` with `{"model": "...", "input": [...]}` returning `{"data": [{"index": 0, "embedding": [...]}]}`.
  - Reranker: `POST <base_url>/rerank` with `{"model": "...", "query": "...", "documents": [...], "top_n": N}` returning `{"results": [{"index": 0, "relevance_score": 0.95}]}`.
- Provider compatibility:
  - Local servers: `llama.cpp` (`llama-server` with `--embeddings` and `--reranking`; single-model `llama-server` runs one mode at a time, so for both embeddings and reranking either run two instances on separate loopback ports such as `11435` and `11436` or use `llama-server` multi-model router mode) and `vLLM` support both endpoints; `Ollama` (`http://127.0.0.1:11434/v1`) and `TEI` support OpenAI-compatible `/embeddings` (Ollama has no native `/rerank`, and native TEI `/rerank` uses a different schema).
  - Remote APIs: OpenAI-compatible `/embeddings` endpoints include OpenRouter (`https://openrouter.ai/api/v1`), OpenAI (`https://api.openai.com/v1`), Jina (`https://api.jina.ai/v1`), and Voyage; Cohere/Jina-compatible `/rerank` endpoints include Jina (`https://api.jina.ai/v1`) and Cohere (`https://api.cohere.com/v2`) (Voyage `/v1/rerank` returns `data` instead of `results` and is not compatible).
- Safe rollout and reload:
  - If enabling a remote provider on an existing installation with sensitive projects, start `subfleet serve` without `memory.embeddings`, exclude those projects in Web Workbench (**Project settings -> Memory**), then add `memory.embeddings` and reload.
  - Embeddings cover `user`, `assistant`, and `outcome` blocks; `thinking`, `tool_call`, and `tool_output` stay indexed verbatim in FTS5.
  - Provider failures degrade cleanly down to FTS5 and record redacted diagnostics (up to 64 KiB) in **Settings -> Memory & Search** and `GET /api/v1/web/memory/status`.
  - Reloading after changing `embeddings.model` or `embeddings.document_prefix` recomputes vectors in the background; changing `query_prefix`, `embeddings.min_score`, `reranker.min_score`, or `api_key_env` applies immediately.

### `workflows_dir` and workflow YAML (optional)

Set `workflows_dir: workflows` (relative to `config.yaml` or `~/`). Each immediate `.yaml` / `.yml` file defines one workflow whose case-sensitive ID is the filename without extension.

- Keys: `description` (required), `prompt` (optional shared prompt), `stages` (required list in display order), `transitions` (required unless single-stage). Unknown or duplicate keys are invalid.
- Stage fields: unique `id`, `goal`, `prompt`, optional `description`, `initial: true` (exactly one stage), `final: true` (at least one stage; one stage can be both).
- Transition fields: `from`, `to`, `type` (`advance` or `rework`), optional `grounds: [{id, when}]`. `advance` edges must form a DAG with every stage reachable from `initial`, every nonfinal stage having an advance, and final stages having none; `rework` edges may target only a strict ancestor in the advance graph; `grounds` are required on every `rework` edge and every outgoing `advance` when a stage has multiple advances.
- Prompt includes: `{{relative/path}}` inserts a UTF-8 file relative to the workflow YAML literally (store fragments in subdirectories).

Minimal valid example (`workflows/review.yaml`):

```yaml
description: Review a change and verify each finding against the code.
stages:
  - id: examine
    initial: true
    goal: Identify changes that could affect callers.
    prompt: Compare the changed code to its callers and list suspected regressions.
  - id: verify
    goal: Confirm which suspected regressions are real.
    prompt: Check each claim against the execution path or a focused test.
  - id: report
    final: true
    goal: Present confirmed findings.
    prompt: Report confirmed findings ordered by impact and note any verification gaps.
transitions:
  - {from: examine, to: verify, type: advance}
  - {from: verify, to: report, type: advance}
  - from: report
    to: examine
    type: rework
    grounds:
      - {id: omitted, when: A changed caller has not been examined.}
```

### Client setup CLI (`subfleet setup`) and manual stdio MCP

- Commands: `subfleet setup <antigravity|claude|codex|pi>`. Flags: `--dry-run` (`-n`), `--uninstall`, `--config <path>`, `--config-dir <path>` (`-c`).
- Non-default `server.port` and `server.state_dir` from `config.yaml` are persisted automatically as `--url` (for MCP and hooks) and `--state-dir` (for hooks). Re-run `subfleet setup <client>` after changing `orchestrator`, `server.port`, or `server.state_dir`. Run `--uninstall` before renaming `orchestrator.agent_name` on Antigravity, Claude Code, or Codex to remove the previous managed file automatically.
- Per-client behavior and launch commands (default `<name>` is `subfleet`):
  - **Claude Code** (`claude --agent <name>`): writes `~/.claude.json` (or `<config-dir>/.claude.json`), hooks in `settings.json`, and managed agent `agents/<name>.md` (disabling built-in `Agent`); plain `claude` stays untouched.
  - **Codex CLI** (`codex -p <name>`): writes `[mcp_servers.subfleet]` (with `env_vars = ["SUBFLEET_SESSION_ID"]`), `hooks.json`, hook trust via `codex app-server --stdio` (requires `codex` on `PATH` and working `codex app-server`), and profile `<name>.config.toml` (disabling built-in subagents). The trusted `SessionStart` hook delivers `orchestrator.instructions` from the running daemon even to plain `codex`, while `-p <name>` applies profile settings and disables built-in subagents.
  - **Antigravity CLI** (`agy --agent <name>`): writes `mcp_config.json` and `hooks.json`; creates `agents/<name>.md` only when `orchestrator` sets `instructions`, `instructions_file`, or `clients.antigravity.tools`.
  - **Pi CLI 1.10.0+** (`pi --<name>`): writes `mcp.json` (with `toolExposure: { "memory_*": "deferred" }`) and `extensions/subfleet.ts`. Plain `pi` keeps Subfleet MCP and hooks active without orchestrator instructions or `clients.pi` tool filters; pass `--<name>` to opt in (separate positional prompts with `--` or `-p`, for example `pi --subfleet -- "your prompt"` or `pi --subfleet -p "your prompt"`).
- Generic stdio MCP clients (for example, VS Code `.vscode/mcp.json`): run `subfleet mcp` (use `["mcp", "--url", "http://127.0.0.1:<port>"]` for a non-default port) and leave `SUBFLEET_SESSION_ID` unset for external clients:
  ```json
  {
    "servers": {
      "subfleet": {
        "type": "stdio",
        "command": "/absolute/path/to/subfleet",
        "args": ["mcp"]
      }
    }
  }
  ```
- Manual Codex setup (only if not using `subfleet setup codex`): include `env_vars = ["SUBFLEET_SESSION_ID"]` under `[mcp_servers.subfleet]` in `$CODEX_HOME/config.toml` so delegated Codex subagents forward their session ID.

### Background OS service templates

Service managers do not load interactive shell profiles. Replace `<SUBFLEET_BIN>`, `<USER_HOME>`, and `<SERVICE_PATH>` with resolved absolute paths (`<SERVICE_PATH>` must contain `git` 2.31+, all configured backend CLIs, their runtimes such as Node.js, and `tmux` if used). When `memory.embeddings` or `memory.reranker` uses `api_key_env`, propagate that variable via `EnvironmentFile=` (systemd) or `EnvironmentVariables` (launchd).

Linux `systemd` user unit (`~/.config/systemd/user/subfleet.service`):

```ini
[Unit]
Description=Subfleet local MCP daemon

[Service]
Type=simple
Environment="PATH=<SERVICE_PATH>"
# EnvironmentFile=%h/.config/subfleet/env
ExecStart="<SUBFLEET_BIN>" serve --config "<USER_HOME>/.config/subfleet/config.yaml"
KillMode=mixed
UMask=0077

[Install]
WantedBy=default.target
```

Verify and enable on Linux:

```sh
systemd-analyze --user verify "$HOME/.config/systemd/user/subfleet.service" &&
  systemctl --user daemon-reload &&
  systemctl --user enable --now subfleet.service &&
  systemctl --user status subfleet.service
```

macOS `launchd` LaunchAgent (`~/Library/LaunchAgents/local.subfleet.plist`, escape `&` as `&amp;` and `<` as `&lt;`):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>local.subfleet</string>
    <key>ProgramArguments</key>
    <array>
        <string><SUBFLEET_BIN></string>
        <string>serve</string>
        <string>--config</string>
        <string><USER_HOME>/.config/subfleet/config.yaml</string>
    </array>
    <key>EnvironmentVariables</key>
    <dict>
        <key>PATH</key>
        <string><SERVICE_PATH></string>
    </dict>
    <key>RunAtLoad</key>
    <true/>
    <key>Umask</key>
    <integer>63</integer>
    <key>StandardOutPath</key>
    <string><USER_HOME>/.config/subfleet/launchd.stdout.log</string>
    <key>StandardErrorPath</key>
    <string><USER_HOME>/.config/subfleet/launchd.stderr.log</string>
</dict>
</plist>
```

Verify and load on macOS (ensure `~/.config/subfleet` exists first):

```sh
plist="$HOME/Library/LaunchAgents/local.subfleet.plist"
plutil -lint "$plist" &&
  launchctl bootstrap "gui/$(id -u)" "$plist" &&
  launchctl print "gui/$(id -u)/local.subfleet"
```
````
