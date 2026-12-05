# Subfleet

Configure your subagents once, then ask your coding agent to delegate tasks to them. Connect another coding agent to Subfleet through MCP to use the same subagents there.

![Subfleet: one catalog for your local coding subagents](docs/assets/banner.png)

## Install

On Linux or macOS, install at least one backend CLI: `pi`, `agy` with `tmux`, or `codex`. Configure model access for the CLI you choose. The `watch` command requires Git 2.36 or later on `PATH` for worktree discovery, even when run outside a Git repository.

To build from source, install [Go](https://go.dev/dl/) 1.27.4 or newer and run:

```sh
git clone https://github.com/n-r-w/subfleet-go.git &&
  cd subfleet-go &&
  go build -o ./bin/subfleet ./cmd/subfleet &&
  install -m 755 ./scripts/sfw ./bin/sfw
```

To run `subfleet` and `sfw` by name from any project, add the absolute path of the build's `bin` directory to your `PATH`.

## Configure subagent backends and agents

Choose the subagents you need and the backend that will run each one: Pi, Antigravity, or Codex. Multiple subagents can use the same backend. Set these choices in `~/.config/subfleet/config.yaml`. See the [example config](docs/examples/config.yaml) or the [full settings reference](docs/examples/config.full.yaml).

The configuration has five top-level sections:

- `server` (optional) sets the loopback port (7337 by default), state directory, tmux socket name, maximum nesting depth, and logging.
- `backends` names the CLI installations and sets their binary paths and launch options.
- `agents` defines the roles shown to your coding agent. Each role names one configured backend.
- `callers` controls which roles each caller may delegate to. The example uses strict callers: an omitted label selects `default`, and an unknown explicit label is rejected.
- `watch` (optional) sets the [terminal monitor theme](docs/operation.md#watch-theme).

## Run the service

Start the daemon in the foreground:

```sh
./bin/subfleet serve
```

To choose a different YAML file, pass `serve --config /absolute/path/to/config.yaml` or set `SUBFLEET_CONFIG`. The flag overrides the variable. In another terminal, check the catalog at your daemon's address. Replace `default` with your caller label if it differs:

```sh
daemon_url=http://127.0.0.1:7337
curl -sS "$daemon_url/health"
curl -sS "$daemon_url/api/v1/agents?caller=default"
```

Look for `"ok":true` in health and `"available":true` for the role you plan to use. The Operator catalog includes unavailable roles and their reasons. The MCP catalog omits them. Keep the listener on loopback and connect only local clients you trust.

After editing the YAML file, [reload the configuration](docs/operation.md#reload-and-logs). To start Subfleet at login, follow the [systemd or launchd setup](docs/operation.md#run-as-a-per-user-service).

## Connect to an MCP client

Subfleet works with any coding agent or tool that supports MCP. First decide whether you need nested subagents (subagents calling other subagents):

- **No nested subagents:** use **Direct HTTP** (`http://127.0.0.1:7337/mcp`). This is the simplest setup.
- **Nested subagents** (or a client that only supports stdio): use the **Stdio bridge** (`subfleet mcp`).

### Direct HTTP

Point your client at `http://127.0.0.1:7337/mcp`. If you changed the port in your configuration, use that port instead.

**VS Code** (`.vscode/mcp.json` in a trusted workspace):

```json
{
  "servers": {
    "subfleet": { "type": "http", "url": "http://127.0.0.1:7337/mcp" }
  }
}
```

**Claude Code** (run in your project):

```sh
claude mcp add --transport http --scope local subfleet 'http://127.0.0.1:7337/mcp'
```

**Codex CLI** (`~/.codex/config.toml`):

```toml
[mcp_servers.subfleet]
url = "http://127.0.0.1:7337/mcp"
```

**Antigravity CLI** (`~/.gemini/config/mcp_config.json`):

```json
{
  "mcpServers": {
    "subfleet": { "serverUrl": "http://127.0.0.1:7337/mcp" }
  }
}
```

### Stdio bridge (`subfleet mcp`)

Set your client's command to the absolute path to the `subfleet` binary and its argument to `mcp`. If your daemon uses a different port, add `--url http://127.0.0.1:<port>`.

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

**Codex CLI** (`~/.codex/config.toml`):

```toml
[mcp_servers.subfleet]
command = "/absolute/path/to/subfleet"
args = ["mcp"]
```

**Antigravity CLI** (`~/.gemini/config/mcp_config.json`):

```json
{
  "mcpServers": {
    "subfleet": {
      "command": "/absolute/path/to/subfleet",
      "args": ["mcp"]
    }
  }
}
```

### Delegate a task

Open your project in the MCP client. Ask it to delegate a concrete task to an available role. For example, if you configured a role named `analyst`:

> Ask `analyst` to review my uncommitted changes. Report findings with file and line references. Do not edit files.

A request not to edit files does not enforce read-only access. Use a read-only sandbox when you need that restriction.

## Monitor sessions

With the daemon running, open a terminal in the project you want to monitor and run:

```sh
sfw
```

The monitor connects to the default daemon address. Pass `--url` for a different address or `--caller default` to show only sessions visible to that caller.

Select a session to read its history and follow new events. The list includes sessions from this project's Git worktrees. Outside a Git repository, it shows sessions for the directory where you opened the monitor.

If `sfw` is not on your `PATH`, run the built `bin/sfw` by its absolute path from the same project. See the [monitor controls](docs/operation.md#watch-sessions-in-a-terminal) for navigation and history.
