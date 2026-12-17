# Subfleet

![Subfleet: one catalog for your local coding subagents](docs/assets/banner.png)

**Configure your coding subagents and multi-stage workflows once, then use them from any MCP-compatible agent.** Subfleet is a local daemon that gives your primary coding assistant (Claude Code, Codex CLI, Antigravity, VS Code, or any stdio MCP client) two core capabilities: a shared fleet of specialized CLI subagents (Pi, Codex, Antigravity, or any ACP-compatible CLI) and stateful, stage-by-stage [workflows](docs/operation.md#workflows), all visible live in the built-in Web monitoring page and the `sfw` terminal monitor.

> [!WARNING]
> Subfleet is in early alpha. Configuration, APIs, and CLI behavior are under active development and may change in breaking ways between releases.

## Why Subfleet?

Working with AI coding tools today usually means living with four trade-offs:

- **Siloed setups:** every coding client has its own way to define subagents, prompts, and processes, so switching tools means rebuilding your setup from scratch.
- **One CLI does not fit every job:** you may want one tool or model for deep read-only investigation, another for fast focused edits, and a fresh independent session for code review.
- **Giant prompts fall apart:** stuffing a multi-step engineering process into a single prompt leads agents to skip steps, blur responsibilities, or lose track after context compaction.
- **Opaque, fragile delegation:** background subagents are hard to follow while they run, and work is easily lost when a client restarts.

Subfleet decouples **the client you talk to** from **the team and processes that do the work**. You define your roles, permissions, and workflows once locally, and any MCP client can run them.

## How it works

![How Subfleet works](docs/assets/overview.svg)

A typical session looks like this:

1. **Start in your preferred client** (Claude Code, Codex, Antigravity, or VS Code) and activate a workflow or ask your agent to tackle a task.
2. **Delegate in parallel:** your agent starts specialized roles (for example, a read-only `analyst` on Pi and a `coder` on Codex) in isolated background sessions without filling up its own context window.
3. **Move through structured stages:** each workflow feeds the agent one stage at a time, validates transitions, and routes failed checks back for rework instead of letting steps be skipped.
4. **Follow live in the Web UI or `sfw`:** open `http://127.0.0.1:7337/` in a browser to monitor every project and complete session history (locally or on a trusted LAN) and reload configuration in-page, or run `sfw` in a terminal to watch active sessions, tool calls, reasoning, and workflow stage transitions, and resume any session or run later by ID.

## Workflows: stage-by-stage execution

Workflows are a first-class part of Subfleet, designed to make complex engineering tasks repeatable across clients and models.

Instead of handing an agent an entire playbook upfront, a workflow guides it **one stage at a time**, delivering only the current stage's goal, instructions, and allowed next moves:

- **Validated state machine:** define stages (`initial` to `final`), forward `advance` transitions (including conditional branches with explicit `grounds`), and `rework` edges that send work back to an earlier stage when verification fails. Subfleet checks every requested transition against the graph.
- **Standalone or attached to subagents:** run a workflow directly in your main orchestrator, or configure `initial_workflow` on a subagent role so every new delegated session starts in the right stage automatically.
- **Reusable YAML with prompt fragments:** author workflows once as plain YAML files with shared `{{relative/path}}` includes and use the exact same process from Claude Code, Codex, Antigravity, or VS Code.
- **Survives compaction and restarts:** active workflow runs, stage progress, and instructions persist locally. After a disconnect, daemon restart, or context compaction, the agent gets its current run state back and continues where it left off.

## Key capabilities

- **Configure once, use anywhere:** expose the same catalog of subagents and workflows to every stdio MCP client on your machine.
- **Mix CLIs and models freely:** combine Pi, Codex, Antigravity, and any ACP-compatible CLI in the same task, assigning each role its own backend, instructions, and sandbox settings.
- **Async parallel execution:** launch multiple subagents concurrently, wait for one or all results, send follow-ups, or stop sessions on demand.
- **Durable and resumable:** sessions and workflow runs persist locally across daemon restarts and client context compaction.
- **Controlled delegation:** decide which roles external clients or subagents can start, and enforce read-only or sandboxed modes per role.
- **Full live observability (Web UI and `sfw`):** monitor all projects, full searchable/filterable session history, collapsible Markdown transcripts, and live auto-follow updates in the built-in browser page (with in-page config reload and optional LAN access while keeping MCP and hooks local-only), or use `sfw` in your terminal to inspect sessions, workflow runs, stage transitions, and recent errors across Git worktrees.

<p align="center">
  <img src="docs/assets/web-monitor.png" alt="Subfleet Web Monitor showing projects, grouped sessions, and a collapsible session transcript" width="900" />
</p>

## Install

Requirements:

- Linux or macOS (`amd64` or `arm64`)
- At least one backend CLI installed and configured with model access: `pi`, `agy` (recommended over ACP without `tmux`, or via `tmux`), `codex`, or any ACP-compatible CLI

Download a prebuilt archive from [GitHub Releases](https://github.com/n-r-w/subfleet/releases) and extract `subfleet` and `sfw` into a directory on your `PATH` (for example, `~/.local/bin`):

```sh
tar -xzf subfleet_<version>_<os>_<arch>.tar.gz -C ~/.local/bin
```

Or build from source (requires [Go](https://go.dev/dl/) 1.27.5 or newer and [Node.js](https://nodejs.org/) 24+):

```sh
git clone https://github.com/n-r-w/subfleet.git &&
  cd subfleet &&
  npm --prefix web ci --ignore-scripts &&
  npm --prefix web run build &&
  go build -o ./bin/subfleet ./cmd/subfleet &&
  install -m 755 ./scripts/sfw ./bin/sfw
```

Add the directory containing `subfleet` and `sfw` to your `PATH` so you can run them from any project directory.

> If you prefer not to edit `PATH`, run `subfleet` and `sfw` by their absolute paths. `sfw` automatically finds the `subfleet` binary next to it.

## Configure

Create `~/.config/subfleet/config.yaml`:

```sh
mkdir -p ~/.config/subfleet
```

This minimal configuration lets any external client delegate to the Pi subagent `analyst`. Only roles Subfleet can launch belong in `agents`. Put `type` on the backend, not on the role. By default external clients can start all configured roles, while subagents cannot delegate further. See [Agent permissions](docs/operation.md#agent-permissions) to change these grants.

```yaml
backends:
  pi:
    type: pi
    bin: pi

agents:
  analyst:
    backend: pi
    description: Reviews code and explains findings.
    instructions: Review the requested code without editing it. Report concrete findings with file references.
```

For a multi-backend starting point (`pi`, `acp` for Antigravity, and `codex`), copy [docs/examples/config.yaml](docs/examples/config.yaml) and keep only installed backends and the roles that use them. For every available option and default, see [docs/examples/config.full.yaml](docs/examples/config.full.yaml) and the [Configuration guide](docs/operation.md#configuration).

## Run the daemon

Use matching daemon, bridge and monitor versions. If replacing an earlier installation, stop it and choose a fresh `server.state_dir` for this version. Do not reuse or delete the old database.

Start Subfleet in the foreground:

```sh
subfleet serve
```

To use a different config file, pass `--config /absolute/path/to/config.yaml` or set `SUBFLEET_CONFIG` (the flag takes precedence). Subfleet binds MCP, hooks, and the default web monitoring page (`http://127.0.0.1:7337/`) to `127.0.0.1` (port `7337` by default) for trusted local clients; to expose only the web monitoring page and config reload on a trusted LAN, configure `server.web` in [Monitor sessions and workflows](docs/operation.md#web-monitoring-page).

In another terminal, verify that the daemon is running and your role is available:

```sh
curl -sS http://127.0.0.1:7337/health
curl -sS 'http://127.0.0.1:7337/api/v1/agents'
```

Look for `"ok":true` in the health response and `"available":true` for your role.

After editing the YAML file, [reload the configuration](docs/operation.md#reload-configuration-and-logs) without restarting. To start Subfleet automatically at login, see [Run as a background service](docs/operation.md#run-as-a-background-service).

## Connect to an MCP client

Register one **stdio** server running `subfleet mcp`. Use the same entry when the client runs as a subagent. The bridge connects to `http://127.0.0.1:7337` by default. For another port, use arguments such as `["mcp", "--url", "http://127.0.0.1:7444"]`. Supply only the loopback base URL. Direct HTTP, paths and query parameters are unsupported.

Leave `SUBFLEET_SESSION_ID` unset for external clients. For delegated work the CLI must start a separate bridge for each session and forward that process's inherited `SUBFLEET_SESSION_ID` unchanged, including on resume. Never set a fixed value. For Pi, use an MCP extension or wrapper that forwards the environment.

**VS Code** (`.vscode/mcp.json`):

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

**Claude Code:**

```sh
subfleet setup claude
```

This idempotently registers `mcpServers.subfleet` in `~/.claude.json` (or `$CLAUDE_CONFIG_DIR/.claude.json` when overridden, with `--managed-by-hooks`, a 60-minute stdio timeout, and `alwaysLoad: true`), registers Subfleet's `SessionStart` and `PostToolUse` hooks in `~/.claude/settings.json` (or `<config-dir>/settings.json`), and creates an ownership-marked orchestrator agent at `~/.claude/agents/<agent_name>.md` (default `subfleet.md`) that disables Claude Code's competing built-in `Agent` subagent tool while leaving other MCP servers, settings, third-party hooks, and plain `claude` sessions untouched. Use `--dry-run` to preview changes, `--config /path/to/config.yaml` (or `SUBFLEET_CONFIG`) to read a non-default Subfleet config file, `--config-dir <path>` to override `$CLAUDE_CONFIG_DIR`, or `--uninstall` to remove Subfleet's entries and managed agent files.

Launch Claude Code with the managed Subfleet orchestrator agent:

```sh
claude --agent subfleet
```

Replace `subfleet` with your configured `orchestrator.agent_name` if customized. See [Claude Code setup and hooks](docs/operation.md#claude-code-setup-and-hooks) for details.

**Codex CLI:**

```sh
subfleet setup codex
```

This idempotently registers `[mcp_servers.subfleet]` in `$CODEX_HOME/config.toml` (default `~/.codex/config.toml`, with `--managed-by-hooks`, `env_vars = ["SUBFLEET_SESSION_ID"]`, and `tool_timeout_sec = 3600`), registers and trusts Subfleet's `SessionStart`, `PostToolUse`, and `PreToolUse` hooks in `$CODEX_HOME/hooks.json` and `[hooks.state]`, and creates an ownership-marked Codex profile at `$CODEX_HOME/<agent_name>.config.toml` (default `subfleet.config.toml`) that disables Codex's competing built-in subagents (`[agents] enabled = false`) while leaving other config entries and third-party hooks untouched. Use `--dry-run` to preview changes, `--config /path/to/config.yaml` (or `SUBFLEET_CONFIG`) to read a non-default Subfleet config file, `--config-dir <path>` to override `$CODEX_HOME`, or `--uninstall` to remove Subfleet's entries and managed profile files.

With the daemon running, the trusted `SessionStart` hook supplies orchestrator instructions to every top-level Codex session, including plain `codex` and IDEs using `codex app-server`. Delegated Subfleet sessions are excluded. After upgrading, rerun `subfleet setup codex` once to remove any old instruction copy from the managed profile.

To apply the profile's other settings, launch Codex with

```sh
codex -p subfleet
```

Replace `subfleet` with your configured `orchestrator.agent_name` if customized. See [Codex setup and hooks](docs/operation.md#codex-setup-and-hooks) for details.

**Antigravity CLI:**

```sh
subfleet setup antigravity
```

This idempotently updates only the `subfleet` entries in `~/.gemini/config/mcp_config.json` and `~/.gemini/config/hooks.json`, leaving other MCP servers, hook groups, and `AGENTS.md` untouched. It enables automatic startup initialization (`SessionStart`, injecting `orchestrator_token` and available catalogs without extra tool calls) and automatic state restoration after context compaction (`PreInvocation`). Use `--dry-run` to preview changes, `--config /path/to/config.yaml` (or `SUBFLEET_CONFIG`) to read a non-default Subfleet config file, `--config-dir <path>` to target another directory, or `--uninstall` to remove Subfleet's entries and managed agent files.

**Pi CLI (1.10.0+):**

```sh
subfleet setup pi
```

This idempotently registers `mcpServers.subfleet` in `$PI_CODING_AGENT_DIR/mcp.json` (default `~/.pi/agent/mcp.json`, with `--managed-by-hooks`, `exposure: "direct"`, and `timeout: 3600`) and installs an ownership-marked extension at `$PI_CODING_AGENT_DIR/extensions/subfleet.ts` while leaving other MCP servers and settings untouched. Use `--dry-run` to preview changes, `--config /path/to/config.yaml` (or `SUBFLEET_CONFIG`) to read a non-default Subfleet config file, `--config-dir <path>` to override `$PI_CODING_AGENT_DIR`, or `--uninstall` to remove Subfleet's `mcp.json` entry and managed extension.

Launch Pi in orchestrator mode to enable orchestrator instructions and `orchestrator.clients.pi` tool settings (plain `pi` still keeps Subfleet MCP and lifecycle hooks active):

```sh
pi --subfleet
```

Replace `subfleet` with your configured `orchestrator.agent_name` if customized. When passing a positional prompt alongside `--subfleet`, separate it with `--` or use `-p` (for example, `pi --subfleet -- "your prompt"` or `pi --subfleet -p "your prompt"`), because Pi's CLI parser otherwise consumes the immediately following positional argument as the flag value. See [Pi setup and hooks](docs/operation.md#pi-setup-and-hooks) for details.

**Orchestrator profile and agent configuration (`config.yaml`):**

`subfleet setup antigravity`, `subfleet setup claude`, `subfleet setup codex`, and `subfleet setup pi` read shared orchestrator settings (`agent_name`, `instructions`, `instructions_file`) and client-specific settings under `orchestrator.clients.<client>` from `~/.config/subfleet/config.yaml`:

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
      sandbox_mode: workspace-write # optional: read-only | workspace-write | danger-full-access
      approval_policy: on-request   # optional: untrusted | on-request | never
      web_search: cached            # optional: disabled | cached | live
      shell_tool: true              # optional: bool
    pi:
      tools: [read, grep, find, ls] # optional allowlist; [] disables non-MCP tools while keeping active MCP tools
      exclude_tools: [write, edit, bash] # optional denylist (applies to all tools, including MCP)
      replace_system_prompt: false # optional: bool; replaces default prompt preamble when instructions are non-empty
```

- `subfleet setup claude` always creates or updates `~/.claude/agents/<agent_name>.md` (or `<config-dir>/agents/<agent_name>.md`, with `Agent` always in `disallowedTools`, optional instructions from `instructions` / `instructions_file`, and any settings under `orchestrator.clients.claude`) using an ownership marker so user-authored files are never overwritten or deleted.
- `subfleet setup codex` always creates or updates `$CODEX_HOME/<agent_name>.config.toml` (with `[agents] enabled = false`, and any settings under `orchestrator.clients.codex`) using an ownership marker so user-authored files are never overwritten or deleted.
- `subfleet setup antigravity` creates or updates `~/.gemini/config/agents/<agent_name>.md` (also ownership-marked) when `instructions`, `instructions_file`, or `orchestrator.clients.antigravity.tools` is configured. Launch Antigravity with that agent selected:

```sh
agy --agent subfleet
```

- `subfleet setup pi` always creates or updates `$PI_CODING_AGENT_DIR/extensions/subfleet.ts` (also ownership-marked) with the configured `--<agent_name>` flag, orchestrator instructions, and `orchestrator.clients.pi` settings. Launch Pi in orchestrator mode with `pi --subfleet` (or `pi --subfleet -- "your prompt"` / `pi --subfleet -p "your prompt"`).

Replace `subfleet` with your configured `orchestrator.agent_name` if customized. Re-run `subfleet setup antigravity`, `subfleet setup claude`, `subfleet setup codex`, or `subfleet setup pi` after editing `orchestrator` settings. Run `--uninstall` before changing `orchestrator.agent_name` on Antigravity, Claude Code, or Codex if you want the previously generated file removed automatically. See [Antigravity setup and hooks](docs/operation.md#antigravity-setup-and-hooks), [Claude Code setup and hooks](docs/operation.md#claude-code-setup-and-hooks), [Codex setup and hooks](docs/operation.md#codex-setup-and-hooks), and [Pi setup and hooks](docs/operation.md#pi-setup-and-hooks) for details.

### Troubleshooting the connection

If the bridge cannot connect, check the daemon port and remove old URL registrations. An empty `SUBFLEET_SESSION_ID` is invalid. If the variable is missing from a delegated bridge, the client appears external. It cannot see its assigned run. Without an assignment it may silently gain top-level permissions.

For Codex, check the `warning` on the backend in `/health`. Missing forwarding in the enabled user registration does not block launch. Run `subfleet setup codex` (or ensure `env_vars = ["SUBFLEET_SESSION_ID"]` is configured under `[mcp_servers.subfleet]`) and restart the client. Check project overrides and wrappers even if there is no warning.

## Delegate a task

Open your project in your MCP client and ask it to delegate a task to an available role, for example `analyst`:

> Ask `analyst` to review my uncommitted changes. Report findings with file and line references. Do not edit files.

The agent calls `init`, chooses a target with `subagent_list`, assigns the task with `subagent_start` and reads the answer with `subagent_wait`. It can check progress, follow up or stop work using `subagent_status`, `subagent_send` and `subagent_stop`.

Asking a role not to edit files is only an instruction. To enforce read-only access, configure tool restrictions or a read-only sandbox in the [Configuration guide](docs/operation.md#configuration).

## Run a workflow

To guide a task through a set of stages, enable a [workflow catalog](docs/operation.md#workflows) that includes the example `review` workflow. Ask your client:

> Use Subfleet's review workflow for the changes in this directory. Give me the run ID so I can resume later.

The client needs `init` and the workflow tools enabled. Prompt menus are optional. Standalone runs are isolated to the `orchestrator_token` returned by `init` (at most one active run per orchestrator). If you lost the run ID within that conversation, ask it to call `workflow_find` with its token. Only the delegated session itself can continue its assigned run.

To assign the same workflow to new delegated tasks, set `initial_workflow: review` on a subagent that has the `review` grant and [delegated MCP access](docs/operation.md#workflows).

## Monitor sessions and workflows

With the daemon running, open `http://127.0.0.1:7337/` in a browser for a fleet-wide view of all projects, complete per-project session history, collapsible Markdown transcripts, live auto-follow updates, and in-page configuration reload (with optional LAN access via `server.web`; MCP and hook endpoints always stay local-only).

For terminal-based monitoring, open a terminal in your project directory and run:

```sh
sfw
```

<p align="center">
  <img src="docs/assets/sfw.png" alt="sfw terminal monitor showing active sessions, tool calls, and workflow transitions" width="760" />
</p>

`sfw` is a shortcut for `subfleet watch`. Select a session to read its history and follow live output. Press `w` for active and recently closed workflows or `e` for recent workflow errors, even before a session starts. If Subfleet cannot save a session update, a red storage error appears above the selected journal. In a Git repository, `sfw` shows work across all worktrees of that repository (requires Git 2.31 or later on `PATH`).

Pass `--url http://127.0.0.1:<port>` for a non-default daemon address, or `--agent orchestrator` to show only standalone work and first-level delegations. To follow work a subagent launches, use its exact role name with `--agent`. See [Monitor sessions and workflows](docs/operation.md#monitor-sessions-and-workflows) for examples, keyboard shortcuts and color themes.

## Next steps

- [Configuration](docs/operation.md#configuration) - set up Pi, Antigravity, Codex, and ACP roles, read-only modes, and delegation grants
- [Monitor sessions and workflows](docs/operation.md#monitor-sessions-and-workflows) - Web monitoring page (local & LAN), `sfw` controls, and color themes
- [Reload configuration and logs](docs/operation.md#reload-configuration-and-logs) - apply config changes live and inspect logs
- [Run as a background service](docs/operation.md#run-as-a-background-service) - autostart with `systemd` (Linux) or `launchd` (macOS)
- [Troubleshooting](docs/operation.md#troubleshooting) - diagnose connection, role, and task issues
