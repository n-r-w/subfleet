# Subfleet User Guide

For installation and first-time setup, see [README.md](../README.md).

- [Configuration](#configuration)
- [Monitor sessions in the terminal](#monitor-sessions-in-the-terminal)
- [Reload configuration and logs](#reload-configuration-and-logs)
- [Run as a background service](#run-as-a-background-service)
- [Troubleshooting](#troubleshooting)

## Configuration

`subfleet serve` locates its configuration file in this order:

1. `--config <path>` flag
2. `SUBFLEET_CONFIG` environment variable
3. `~/.config/subfleet/config.yaml`

Relative paths inside the YAML (such as `state_dir` or `instructions_file`) resolve relative to the YAML file's directory. A leading `~/` expands to your home directory. YAML does not expand shell variables.

See [docs/examples/config.yaml](examples/config.yaml) for a working multi-backend layout and [docs/examples/config.full.yaml](examples/config.full.yaml) for every supported field and default value.

### Backends and roles

Define your installed CLIs under `backends` and the roles exposed to your coding agent under `agents`. Multiple roles can share one backend.

- `description` tells your coding agent when to choose the role.
- `instructions` and `instructions_file` tell the subagent how to do the work. Create any `instructions_file` before loading or reloading the config.
- `model` and `thinking` optionally select a model ID and thinking level supported by that backend.

Backend-specific notes:

- **Pi:** `instructions_file` takes precedence over inline `instructions`. Subfleet appends role instructions to Pi's system prompt unless you set `replace_system_prompt: true`. Because Pi runs without interactive approvals, restrict `tools` or set `exclude_tools` for roles that should not edit files or run commands. Use `session_dir` to override the backend's session directory, or `use_agent` to select an installed `pi-agent-suite` subagent.
- **Antigravity (`type: acp` with `profile: antigravity`, recommended):** Runs `agy` (`>= 1.5.15`) directly over stdio ACP without `tmux`. `AGY_CLI_DISABLE_AUTO_UPDATE=true` is applied by default unless overridden in backend `env`. Supported role `mode` values are `default`, `accept-edits`, `auto`, and `plan`; `data_dir` is not accepted. Non-ACP or conflicting flags in `extra_args` (such as `--stdio`, `--log-file`, `--resume`, `--mode`, `--settings`, `--worker`, `--process-per-session`, `--help`, and `--login`) are rejected; configure role `model`, `thinking`, and `mode` in the role definition instead so Subfleet applies them over ACP. Instruction-only roles are delivered natively, while roles with `tools` or `exclude_tools` write managed definitions in `agents_dir` (coexisting safely with `tmux` Antigravity definitions and user definitions), and `use_agent` selects an existing Antigravity agent. Routine permission prompts are skipped in trusted workspaces, whereas interactive user-question prompts (`interaction_*`) are never auto-approved: Subfleet cancels them and records a diagnostic entry. Per-launch private logs under `<state_dir>/acp-logs` are removed when a session closes, and stale files are swept on daemon startup. If Antigravity reports a corrupted/poisoned conversation, Subfleet marks the session non-resumable so callers start a fresh session.
- **Antigravity (`type: tmux` with `profile: antigravity`):** Use when you need interactive terminal mode (`tmux` attachment) or cross-restart process adoption. Point `data_dir` to your existing Antigravity CLI data directory. Either set `use_agent` to reuse a native Antigravity agent, or configure `instructions`, `instructions_file`, `tools`, or `exclude_tools` so Subfleet creates a managed agent definition in `agents_dir` (unrelated user definitions are not overwritten). Antigravity launches trust the selected workspace and skip interactive permission prompts, so delegate only in trusted projects. Limitations in `tmux` mode: Antigravity sessions use subscription-based CLI authentication only (`GEMINI_API_KEY` is not supported); interactive `agy` sessions share the configured `data_dir` (default `~/.gemini/antigravity-cli`), so running concurrent Antigravity sessions or another interactive `agy` process against the same `data_dir` can contend on shared conversation databases; and CLI telemetry is governed by your Antigravity account settings rather than per-launch CLI flags.
- **Generic ACP (`type: acp` with `profile: generic` or omitted `profile`):** Connects any standard ACP-compatible CLI without a dedicated profile. Set `bin` explicitly (bare executable names are looked up on `env.PATH` if configured, or the daemon's `PATH`). `extra_args` are passed verbatim; `tools`, `exclude_tools`, and `use_agent` are not supported.
- **Codex:** Set `codex_home` if you want to override `CODEX_HOME` (sign in using the same directory). Because Codex runs without interactive approvals, set `mode: read-only` for roles that should not modify files. Configuring Codex as an MCP client is separate from using it as a backend.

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

### Callers and access control

Subfleet listens only on `127.0.0.1`. Connect only trusted local clients. Caller labels under `callers` select local policies rather than authenticated identities.

- `allowed_agents` controls which roles a caller can discover and start: a list of role names, `[]` for none, or `'*'` for all roles.
- `strict_callers: true` (under `server`) rejects unknown caller labels instead of falling back to `default_caller` (`default`).
- `can_view_all_sessions: true` allows `sfw --caller <label>` to see sessions started under other callers.

To add a restricted caller (for example, `review` with access only to `analyst`), add it under `callers` while keeping your `default` entry, then [reload the configuration](#reload-configuration-and-logs):

```yaml
callers:
  default:
    allowed_agents: [analyst, reviewer]
  review:
    allowed_agents: [analyst]
```

If you remove a role from `agents`, also remove it from every `allowed_agents` list that references it. To select a non-default caller over Direct HTTP, configure your MCP client to send the `X-Subfleet-Caller` header.

## Monitor sessions in the terminal

Open a terminal in your project directory and run:

```sh
sfw
```

`sfw` runs `subfleet watch`. If `sfw` is not on your `PATH`, invoke it by its absolute path (for example `/path/to/bin/sfw`).

Useful options:

- `--url http://127.0.0.1:<port>` - connect to a daemon on a custom port
- `--caller <label>` - show only sessions visible to that caller policy

Behavior notes:

- `sfw` requires Git 2.31 or later on `PATH`, even when run outside a Git repository.
- Inside a Git repository, `sfw` shows new sessions across its worktrees without needing a restart. Removing a worktree does not hide its recorded sessions.
- Outside a Git repository, `sfw` shows sessions started in the current directory.
- The session list shows active sessions first, followed by up to 20 inactive sessions from the last 24 hours. Older sessions are still kept on disk; the list only limits what is displayed.

### Controls

| Control | Effect |
| --- | --- |
| `Tab` or left-click | Switch focus between the session list and the transcript pane. Left-clicking a session row selects it. |
| `Up`/`Down` or mouse wheel | Move selection or scroll the transcript. The mouse wheel acts on the pane under the pointer. |
| `p` | Expand or fold long messages and recorded tool arguments. |
| `m` | Toggle mouse mode so you can select and copy text with your terminal, then press `m` again to resume mouse navigation. |
| `q` or `Ctrl+C` | Quit `sfw` without stopping the daemon. |

Scrolling up pauses auto-follow and shows `[SCROLL +N]` in the header. Scroll back to the bottom to resume `[FOLLOW]`.

### Watch theme

Set `watch.theme` in your Subfleet YAML to change the color scheme of `sfw`:

```yaml
watch:
  theme: tokyo-night
```

Run `sfw --list-themes` to list all built-in theme names. If `watch.theme` is omitted, `sfw` uses `terminal` (your terminal's ANSI palette).

`sfw` reads `SUBFLEET_CONFIG` if set, or `~/.config/subfleet/config.yaml` otherwise. Reopen `sfw` to apply a theme change; no daemon reload is needed.

## Reload configuration and logs

After editing the YAML file that the daemon loaded at startup, reload it without restarting:

```sh
curl -siS -X POST http://127.0.0.1:7337/api/v1/reload
```

Replace `7337` if you configured a different port.

- `HTTP 200` with `{"applied":true}` confirms the new configuration is active (check `warning` if present).
- `HTTP 400` explains why the new configuration was rejected; the previous configuration remains active.

What reloads live vs. requires a restart:

- **Reloads live:** `backends`, `agents`, `callers`, and `server.log_level`. Existing conversations keep the settings they started with.
- **Requires a restart:** switching to a different config file, or changing `server.port`, `server.state_dir`, `server.log_max_size_mib`, or `server.log_max_archives`.

Press `Ctrl+C` in the daemon's terminal to stop a foreground daemon.

### Logs and saved state

- Foreground `subfleet serve` writes readable diagnostics to stderr.
- Rotating JSON logs are written to `<state_dir>/subfleet.log` (default: `~/.local/state/subfleet/subfleet.log`).
- For verbose diagnostics, set `server.log_level: debug`, reload, reproduce the issue, and then switch back to `info`.
- A client disconnect does not stop running subagent work, and completed history survives a daemon restart as long as you keep the same `state_dir` and native backend session files. Protect `state_dir`, as logs and transcripts can contain project data.

## Run as a background service

Before setting up a service:

1. Test your configuration with `subfleet serve` in the foreground, then stop it (`Ctrl+C`).
2. Copy the service template for your OS and replace these placeholders:
   - `@SUBFLEET_BIN@` - absolute path to the `subfleet` binary
   - `@USER_HOME@` - your home directory path
   - `@SERVICE_PATH@` - colon-separated directories containing `git` (Git 2.31 or later, so `subfleet serve` records the Git repository for new sessions and `sfw` in a Git repository can see them), your backend CLIs (`pi`, `agy`, `codex`, or custom ACP CLIs), their runtimes, and `tmux` (if using `type: tmux`). Service managers do not load your interactive shell profile.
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
curl -sS 'http://127.0.0.1:7337/api/v1/agents?caller=default'
```

The provided templates start Subfleet at login; they do not automatically restart it after a crash.

## Troubleshooting

- **MCP client cannot connect:** Check that the daemon is running on the configured port and inspect stderr or service logs. After restarting the daemon, reconnect Direct HTTP clients. If a stdio client reports `404 session not found`, restart the MCP connection in your client so it spawns a fresh `subfleet mcp` process.
- **A role does not appear in your MCP client:** Only available roles permitted for your caller appear in MCP. Inspect the full role list, including unavailable roles and their reasons:
  ```sh
  curl -sS http://127.0.0.1:7337/api/v1/agents
  ```
  Check `available`, `reason`, and `warning`. Common causes: the role is missing from `callers.<label>.allowed_agents`, the CLI binary is not on the daemon's `PATH` (especially under `systemd` or `launchd`), or the installed CLI version is unsupported.
- **A role is available, but tasks still fail:** Availability checks verify the CLI binary and version, not sign-in or model access. Run the backend CLI directly in your terminal to confirm authentication and model configuration.
- **A delegated task failed or stopped unexpectedly:** Open `sfw` in the project directory to read the session transcript, and check `<state_dir>/subfleet.log` (or service logs) for backend startup or runtime errors.
- **Caller policy changes did not take effect or access was revoked:** A caller label is bound when an MCP connection opens. Reloading updates permissions for that caller, but if you removed that caller from `callers`, reconnect your MCP client with a valid label.
