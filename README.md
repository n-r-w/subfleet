# Subfleet

Configure your subagents once, then ask your coding agent to delegate tasks to them. Connect another coding agent to Subfleet through MCP to use the same subagents there.

![Subfleet: one catalog for your local coding subagents](docs/assets/banner.png)

## Install

On Linux or macOS, install at least one backend CLI: `pi`, `agy` with `tmux`, or `codex`. Configure model access for the CLI you choose. The `watch` command requires Git 2.36 or later on `PATH` for worktree discovery, even when run outside a Git repository. The service checks below use `curl`.

To build Subfleet from source, install [Go](https://go.dev/dl/) 1.27.4 or newer and run these commands from the repository root:

```sh
go build -o ./bin/subfleet ./cmd/subfleet &&
  install -m 755 ./sfw ./bin/sfw
```

To run `sfw` or `subfleet` by name from any project, copy both files from `bin/` to a directory already on your `PATH`. Otherwise, use their paths.

## Configure the service

Subfleet reads YAML from `~/.config/subfleet/config.yaml` by default. Copy the [example config](examples/config.yaml) without overwriting an existing file:

```sh
mkdir -p "$HOME/.config/subfleet" &&
  (set -C; umask 077; cat examples/config.yaml > "$HOME/.config/subfleet/config.yaml")
```

If you already have TypeScript config or state, use a fresh Go config and state directory; do not point Go at TypeScript data. If the copy reports an existing config, stop before running the default `serve` command.

For every setting, its default, and which backends support it, see the [full annotated configuration](examples/config.full.yaml).

The configuration has four top-level sections:

- `server` (optional) sets the loopback port (7337 by default), state directory, tmux socket name, maximum nesting depth, and logging.
- `backends` names the CLI installations and sets their binary paths and launch options.
- `agents` defines the roles shown to your coding agent. Each role names one configured backend.
- `callers` controls which roles each caller may delegate to. The example uses strict callers: an omitted label selects `default`, and an unknown explicit label is rejected.

## Configure subagent backends and agents

Subagent names belong to Subfleet, not the underlying CLI. You do not need to install an `analyst` role in Pi or a `reviewer` role in Codex.

| Role in the example | Backend and prerequisites | Role configuration |
| --- | --- | --- |
| `analyst` | Pi (`type: pi`): `pi` with model access. Pi 1.7.0 runs without a version warning. | Subfleet passes the role's review instructions to Pi. The `use_agent` option can select an existing `pi-agent-suite` subagent. |
| `coder` | Antigravity (`type: antigravity`): authenticated `agy`, `tmux` 3.x on the backend's `PATH`, and `/usr/sbin/lsof` on macOS. Antigravity CLI 1.5.20 through 1.5.22 run without a version warning. | The example runs the default Antigravity agent. Custom instructions or tool filters can generate a managed definition; `use_agent` selects an existing definition instead. |
| `reviewer` | Codex (`type: codex`): `codex` 0.136.0 or newer; sign in using `codex login` or configure credentials for the CLI. Codex 0.172.0 runs without a version warning. Set `codex_home` on the backend to use a separate Codex directory. | The example sets `mode: read-only`. Codex does not accept Subfleet's `tools` or `exclude_tools` fields. |

An unparseable CLI version or one below the Codex minimum makes the role unavailable. Other parseable releases not listed as warning-free are used on a best-effort basis with a warning. Availability does not verify sign-in or model access. The sample can be used as-is with one installed backend: MCP discovery shows only available roles permitted for that caller. To keep only Pi, for example, keep `backends.pi` and `agents.analyst`, remove the other backend and role entries, and set `callers.default.allowed_agents: [analyst]`. Make the equivalent edits for Codex or Antigravity. Remove references to roles you delete from every caller list.

Claude Code can be the MCP host, but Subfleet does not provide a Claude Code subagent backend.

## Run the service

Start the daemon in the foreground:

```sh
./bin/subfleet serve
```

To choose a different YAML file, pass `serve --config /absolute/path/to/config.yaml` or set `SUBFLEET_CONFIG`. The flag overrides the variable. In another terminal, set `daemon_url` to the address of your daemon (port 7337 by default) and check the catalog:

```sh
daemon_url=http://127.0.0.1:7337
curl -sS "$daemon_url/health"
curl -sS "$daemon_url/api/v1/agents?caller=default"
```

Look for `"ok":true` in health and `"available":true` for the role you plan to use. The Operator catalog includes unavailable roles and their reasons. The MCP catalog omits them. Keep the listener on loopback and connect only local clients you trust.

After editing the YAML file, use the same terminal and address to reload it:

```sh
curl -sS -X POST "$daemon_url/api/v1/reload"
```

`{"applied":true}` means the new settings are active. If the configuration is invalid, Subfleet explains the error and keeps the previous settings. Existing conversations keep their saved launch settings. Changing the listener port, state directory, or log rotation settings requires a restart. Use Ctrl+C in the daemon terminal to stop it. To start Subfleet at login, follow the [systemd or launchd setup](docs/operation.md#run-as-a-per-user-service).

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
      "command": "/absolute/path/to/subfleet-go/bin/subfleet",
      "args": ["mcp"]
    }
  }
}
```

**Claude Code:**

```sh
claude mcp add --transport stdio --scope local subfleet -- \
  /absolute/path/to/subfleet-go/bin/subfleet mcp
```

**Codex CLI** (`~/.codex/config.toml`):

```toml
[mcp_servers.subfleet]
command = "/absolute/path/to/subfleet-go/bin/subfleet"
args = ["mcp"]
```

**Antigravity CLI** (`~/.gemini/config/mcp_config.json`):

```json
{
  "mcpServers": {
    "subfleet": {
      "command": "/absolute/path/to/subfleet-go/bin/subfleet",
      "args": ["mcp"]
    }
  }
}
```

### Delegate a task

Open this repository in your coding agent and ask:

> Ask `analyst` to review `internal/controller/watch/project.go` for cases where a symlink or a nested checkout could select the wrong project. Use this checkout as the working directory. Report findings with file and line references; do not edit files.

If only Codex is installed, ask `reviewer` instead; if only Antigravity is installed, ask `coder` and keep the no-edit instruction. That instruction is a request, not a permission restriction. The starter's Codex `reviewer` uses a read-only sandbox; Pi and Antigravity run without interactive approvals, so delegate only in trusted workspaces. Open the monitor in the same project to follow the task live or read the result later.

## Monitor sessions

With the daemon running, open a terminal in the project you want to monitor and run:

```sh
sfw
```

If you left the files in the build directory, use the absolute path to `bin/sfw` from your project. For example, if you built in `~/src/subfleet-go`, run `~/src/subfleet-go/bin/sfw`. The same flags work with either invocation. `sfw` runs `subfleet watch` using the executable beside it first, then looks on `PATH`.

The monitor connects to the default daemon address. Pass `--url` for a different address or `--caller default` to show only sessions visible to that caller.

Select a session to read its history and follow new events. The list includes sessions from this project's Git worktrees. Outside a Git repository, it shows sessions for the directory where you opened the monitor.

| Control | Effect |
| --- | --- |
| Tab or mouse click | Tab switches panes. Click history to focus it, or click a session to select it and focus the list. |
| Up/Down or mouse wheel | Move the list selection or scroll history. The wheel applies to the pane under the pointer. |
| `p` | Fold or expand long messages and tool details. |
| `m` | Release mouse reporting for terminal text selection; press again for mouse navigation. |
| `q` or Ctrl+C | Quit and restore the terminal without stopping the daemon. |

When scrolling back, `[SCROLL +N]` counts the rows below the viewport. New events do not move the passage you are reading. Scroll to the bottom to return to `[FOLLOW]`.

## Further documentation

- [Subfleet user guide](docs/operation.md): configure, monitor, and troubleshoot a running daemon.
- [Full annotated configuration](examples/config.full.yaml): look up server, backend, role, and caller settings.
