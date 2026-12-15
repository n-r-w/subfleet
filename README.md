# Subfleet

> [!WARNING]
> Subfleet is in early alpha. Configuration, APIs, and CLI behavior are under active development and may change in breaking ways between releases.

Subfleet is a local MCP daemon that lets you configure your coding subagents once (backed by Pi, Antigravity, Codex, or any ACP-compatible CLI) and use them from any coding agent that supports stdio MCP. You can also share [workflows](docs/operation.md#workflows) across clients and resume a task by ID, even after restarting the daemon. Subfleet includes `sfw`, a terminal monitor for following subagent sessions, workflow runs and recent failures.

![Subfleet: one catalog for your local coding subagents](docs/assets/banner.png)

## Install

Requirements:

- Linux or macOS (`amd64` or `arm64`)
- At least one backend CLI installed and configured with model access: `pi`, `agy` (recommended over ACP without `tmux`, or via `tmux`), `codex`, or any ACP-compatible CLI

Download a prebuilt archive from [GitHub Releases](https://github.com/n-r-w/subfleet/releases) and extract `subfleet` and `sfw` into a directory on your `PATH` (for example, `~/.local/bin`):

```sh
tar -xzf subfleet_<version>_<os>_<arch>.tar.gz -C ~/.local/bin
```

Or build from source (requires [Go](https://go.dev/dl/) 1.27.5 or newer):

```sh
git clone https://github.com/n-r-w/subfleet.git &&
  cd subfleet &&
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

To use a different config file, pass `--config /absolute/path/to/config.yaml` or set `SUBFLEET_CONFIG` (the flag takes precedence). Subfleet listens only on `127.0.0.1` (port `7337` by default) for trusted local clients.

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
claude mcp add --transport stdio --scope local subfleet -- \
  /absolute/path/to/subfleet mcp
```

**Codex CLI:**

```sh
subfleet setup codex
```

This idempotently registers `[mcp_servers.subfleet]` in `$CODEX_HOME/config.toml` (default `~/.codex/config.toml`, with `--managed-by-hooks`, `env_vars = ["SUBFLEET_SESSION_ID"]`, and `tool_timeout_sec = 3600`), registers and trusts Subfleet's `SessionStart` and `PostToolUse` hooks in `$CODEX_HOME/hooks.json` and `[hooks.state]`, and creates an ownership-marked Codex profile at `$CODEX_HOME/<agent_name>.config.toml` (default `subfleet.config.toml`) that disables Codex's competing built-in subagents (`[agents] enabled = false`) while leaving other config entries and third-party hooks untouched. Use `--dry-run` to preview changes, `--config /path/to/config.yaml` (or `SUBFLEET_CONFIG`) to read a non-default Subfleet config file, `--config-dir <path>` to override `$CODEX_HOME`, or `--uninstall` to remove Subfleet's entries and managed profile files.

Launch Codex with the managed Subfleet profile:

```sh
codex -p subfleet
```

Replace `subfleet` with your configured `orchestrator.agent_name` if customized. See [Codex setup and hooks](docs/operation.md#codex-setup-and-hooks) for details.

**Antigravity CLI:**

```sh
subfleet setup antigravity
```

This idempotently updates only the `subfleet` entries in `~/.gemini/config/mcp_config.json` and `~/.gemini/config/hooks.json`, leaving other MCP servers, hook groups, and `AGENTS.md` untouched. It enables automatic startup initialization (`SessionStart`, injecting `orchestrator_token` and available catalogs without extra tool calls) and automatic state restoration after context compaction (`PreInvocation`). Use `--dry-run` to preview changes, `--config /path/to/config.yaml` (or `SUBFLEET_CONFIG`) to read a non-default Subfleet config file, `--config-dir <path>` to target another directory, or `--uninstall` to remove Subfleet's entries and managed agent files.

**Orchestrator profile and agent configuration (`config.yaml`):**

Both `subfleet setup antigravity` and `subfleet setup codex` read shared orchestrator settings (`agent_name`, `instructions`, `instructions_file`) and client-specific settings under `orchestrator.clients.<client>` from `~/.config/subfleet/config.yaml`:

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
    codex:
      sandbox_mode: workspace-write # optional: read-only | workspace-write | danger-full-access
      approval_policy: on-request   # optional: untrusted | on-request | never
      web_search: cached            # optional: disabled | cached | live
      shell_tool: true              # optional: bool
```

- `subfleet setup codex` always creates or updates `$CODEX_HOME/<agent_name>.config.toml` (with `[agents] enabled = false`, optional `developer_instructions` from `instructions` / `instructions_file`, and any settings under `orchestrator.clients.codex`) using an ownership marker so user-authored files are never overwritten or deleted.
- `subfleet setup antigravity` creates or updates `~/.gemini/config/agents/<agent_name>.md` (also ownership-marked) when `instructions`, `instructions_file`, or `orchestrator.clients.antigravity.tools` is configured. Launch Antigravity with that agent selected:

```sh
agy --agent subfleet
```

Replace `subfleet` with your configured `orchestrator.agent_name` if customized. Re-run `subfleet setup antigravity` or `subfleet setup codex` after editing `orchestrator` settings. Run `--uninstall` before changing `orchestrator.agent_name` if you want the previously generated file removed automatically. See [Antigravity setup and hooks](docs/operation.md#antigravity-setup-and-hooks) and [Codex setup and hooks](docs/operation.md#codex-setup-and-hooks) for details.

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

With the daemon running, open a terminal in your project directory and run:

```sh
sfw
```

`sfw` is a shortcut for `subfleet watch`. Select a session to read its history and follow live output. Press `w` for active and recently closed workflows or `e` for recent workflow errors, even before a session starts. If Subfleet cannot save a session update, a red storage error appears above the selected journal. In a Git repository, `sfw` shows work across all worktrees of that repository (requires Git 2.31 or later on `PATH`).

Pass `--url http://127.0.0.1:<port>` for a non-default daemon address, or `--agent orchestrator` to show only standalone work and first-level delegations. To follow work a subagent launches, use its exact role name with `--agent`. See [Monitor sessions and workflows](docs/operation.md#monitor-sessions-and-workflows) for examples, keyboard shortcuts and color themes.

## Next steps

- [Configuration](docs/operation.md#configuration) - set up Pi, Antigravity, Codex, and ACP roles, read-only modes, and delegation grants
- [Monitor sessions and workflows](docs/operation.md#monitor-sessions-and-workflows) - navigation controls and color themes
- [Reload configuration and logs](docs/operation.md#reload-configuration-and-logs) - apply config changes live and inspect logs
- [Run as a background service](docs/operation.md#run-as-a-background-service) - autostart with `systemd` (Linux) or `launchd` (macOS)
- [Troubleshooting](docs/operation.md#troubleshooting) - diagnose connection, role, and task issues
