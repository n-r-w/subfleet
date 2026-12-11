# Subfleet

> [!WARNING]
> Subfleet is in early alpha. Configuration, APIs, and CLI behavior are under active development and may change in breaking ways between releases.

Subfleet is a local MCP daemon that lets you configure your coding subagents once (backed by Pi, Antigravity, Codex, or any ACP-compatible CLI) and use them from any MCP-compatible coding agent. It also includes `sfw`, a terminal monitor for watching live subagent sessions.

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

Here is a minimal configuration with one backend (`pi`) and one role (`analyst`). Replace `backends` with `codex` or a two-level `type` + `profile` entry (`type: acp` with `profile: antigravity` for Antigravity, `type: acp` with `profile: generic` or omitted `profile` for any standard ACP-compatible CLI, or `type: tmux` with `profile: antigravity`):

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

callers:
  default:
    allowed_agents: [analyst]
```

For a multi-backend starting point (`pi`, `acp` for Antigravity, and `codex`), copy [docs/examples/config.yaml](docs/examples/config.yaml) and keep only the backends you have installed. For every available option and default, see [docs/examples/config.full.yaml](docs/examples/config.full.yaml) and the [Configuration guide](docs/operation.md#configuration).

## Run the daemon

Start Subfleet in the foreground:

```sh
subfleet serve
```

To use a different config file, pass `--config /absolute/path/to/config.yaml` or set `SUBFLEET_CONFIG` (the flag takes precedence). Subfleet listens only on `127.0.0.1` (port `7337` by default) for trusted local clients.

In another terminal, verify that the daemon is running and your role is available:

```sh
curl -sS http://127.0.0.1:7337/health
curl -sS 'http://127.0.0.1:7337/api/v1/agents?caller=default'
```

Look for `"ok":true` in the health response and `"available":true` for your role.

After editing the YAML file, [reload the configuration](docs/operation.md#reload-configuration-and-logs) without restarting. To start Subfleet automatically at login, see [Run as a background service](docs/operation.md#run-as-a-background-service).

## Connect to an MCP client

Subfleet works with any coding agent or tool that supports MCP. Choose the transport based on your workflow:

- **Direct HTTP:** use this if you only delegate tasks from your main coding agent and do not need nested subagents.
- **Stdio bridge (`subfleet mcp`):** use this if your subagents need to call other subagents (nested subagents), or if your MCP client only supports stdio.

### Direct HTTP

Point your MCP client at `http://127.0.0.1:7337/mcp` (or your configured port).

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

Set your client's command to the absolute path to `subfleet` and its argument to `mcp`. If your daemon uses a different port, add `--url http://127.0.0.1:<port>`.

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

## Delegate a task

Open your project in your MCP client and ask it to delegate a task to an available role, for example `analyst`:

> Ask `analyst` to review my uncommitted changes. Report findings with file and line references. Do not edit files.

Asking a role not to edit files is only an instruction. To enforce read-only access, configure tool restrictions or a read-only sandbox in the [Configuration guide](docs/operation.md#configuration).

## Monitor sessions

With the daemon running, open a terminal in your project directory and run:

```sh
sfw
```

`sfw` is a shortcut for `subfleet watch`. Select a session to read its history and follow live output. In a Git repository, `sfw` shows sessions across all worktrees of that repository (requires Git 2.31 or later on `PATH`).

Pass `--url http://127.0.0.1:<port>` for a non-default daemon address, or `--caller <label>` to filter sessions by caller. See [Monitor sessions in the terminal](docs/operation.md#monitor-sessions-in-the-terminal) for keyboard shortcuts and color themes.

## Next steps

- [Configuration](docs/operation.md#configuration) - set up Pi, Antigravity, Codex, and ACP roles, read-only modes, and caller policies
- [Monitor sessions in the terminal](docs/operation.md#monitor-sessions-in-the-terminal) - navigation controls and color themes
- [Reload configuration and logs](docs/operation.md#reload-configuration-and-logs) - apply config changes live and inspect logs
- [Run as a background service](docs/operation.md#run-as-a-background-service) - autostart with `systemd` (Linux) or `launchd` (macOS)
- [Troubleshooting](docs/operation.md#troubleshooting) - diagnose connection, role, and task issues
