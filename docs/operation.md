# Subfleet user guide

For installation and first use, see the [quickstart](../README.md). To manage an existing installation, [configure the daemon](#configuration), [delegate work](#delegate-through-mcp), [diagnose problems](#caller-policy-and-diagnostics), [watch a project](#watch-sessions-in-a-terminal), [reload configuration](#reload-and-logs), or [resume a conversation](#keep-or-resume-a-conversation).

## Configuration

Copy the [starter configuration](../examples/config.yaml) for a working catalog. Use the [full configuration reference](../examples/config.full.yaml) to look up a setting, its default, and which backends support it.

`subfleet serve` selects `--config <path>` first, then `SUBFLEET_CONFIG`, then `~/.config/subfleet/config.yaml`. A relative config filename is relative to the directory from which you start `serve`. Supported path fields inside the YAML, such as `state_dir`, `instructions_file`, or `bin` when it contains `/`, resolve relative to the YAML file's directory. A leading `~/` uses your home directory. YAML does not expand shell variables. A bare `bin` such as `pi` is looked up on the backend's effective `PATH`.

### Server and caller settings

The server listens on `127.0.0.1`. Keep the listener local and connect only clients you trust. Caller labels select policy, not authenticated identity. A local process with access to the listener can select a caller or use the unfiltered operator reads.

`callers.<label>.allowed_agents` controls which roles the label can discover and start. Use a list of role names, `[]` for none, or the quoted string `'*'` for all roles. `can_view_all_sessions: true` lets operator reads under that label see work from other callers; it does not let that caller use another orchestrator's MCP session IDs. Omit the label on an MCP connection to use `default_caller`, normally `default`. With `strict_callers: true`, an unknown explicit label is rejected; otherwise a new connection can fall back to the default. To limit a workflow to the analyst, add this entry under the existing `callers` map and [reload](#reload-and-logs):

```yaml
review:
  allowed_agents: [analyst]
```

Keep the configured default caller when adding labels. If you remove a role, remove it from every caller list that names it.

### Backends and roles

Multiple roles can share one CLI installation. Use `description` to tell the host when to choose a role, and `instructions` or `instructions_file` to tell the backend how to do the work. Create any instruction files before loading the configuration.

- **Pi:** `instructions_file` takes precedence over inline `instructions`. Pi appends role instructions to its system prompt unless `replace_system_prompt: true` requests replacement. A role's `session_dir` overrides the backend's directory. `use_agent` selects a separately installed `pi-agent-suite` subagent; omit it for standard Pi. Subfleet runs Pi without interactive approvals; restrict `tools` or set `exclude_tools` when the role should not use particular tools.
- **Antigravity:** `data_dir` must point to the existing native CLI data directory; it does not relocate it. Either set `use_agent` to reuse a native definition, or set role instructions or tool filters so Subfleet writes a managed definition to the CLI's `agents_dir`. Subfleet does not overwrite unrelated user definitions. Antigravity launches trust the selected workspace and skip interactive permission prompts; delegate only in projects you trust.
- **Codex:** Set `codex_home` to override `env.CODEX_HOME` and the daemon's inherited `CODEX_HOME`. Sign in with the same Codex directory selected for delegation. Codex runs without interactive approvals; set the sandbox `mode` to `read-only` for work that needs no edits. Configuring Codex as an MCP host is separate from using it as a backend.

## Delegate through MCP

For connection setup and a natural-language delegation example, see [Connect to an MCP client](../README.md#connect-to-an-mcp-client). To call the tools directly:

1. Call `init` once for the delegating conversation. Pass the returned `orchestrator_token` only to other Subfleet tools, never in prompts. The public `orch-N` shown by watch and the operator API is not the token.
2. Call `list_subagents` with the token and choose a role. Call `start` with that role as `subagent`, the checkout's absolute `cwd`, a short `description`, and a full `prompt`. The working directory must exist and decides which project can see the work in watch.
3. Keep the returned local `session_id`. Call `wait` with the token and a `session_ids` array to collect the result. If it times out, call `wait` again: the timeout does not stop work. A failed turn is reported in the `wait` result, not as a tool call error. Use `status` to inspect a session, or omit its ID to list your sessions. Use `send` for a follow-up or `stop` to cancel work.

If delivery could not be confirmed, check `status` before retrying. If `start` returned no ID, look for the description in the list of your sessions. Retry only if you can establish that the task or message did not run. Use the [operator reads](#caller-policy-and-diagnostics) for original diagnostics rather than expecting backend details in a tool reply.

For direct HTTP, send `X-Subfleet-Caller` when the host initializes `/mcp`; `?caller=` does not select an MCP caller. A nested HTTP host must forward its inherited caller and depth as `X-Subfleet-Caller` and `X-Subfleet-Depth`. The bridge `subfleet mcp --url http://127.0.0.1:7337` reads `SUBFLEET_CALLER` and `SUBFLEET_DEPTH` from its environment and forwards them. The daemon uses depth zero for an omitted depth. `max_depth` limits new starts at or above that depth, so `0` disallows top-level starts too. A nested host initializes its own orchestrator rather than reusing its parent's token.

## Caller policy and diagnostics

Set `daemon_url` to the origin of the running daemon for the examples below:

```sh
daemon_url=http://127.0.0.1:7337
curl -sS "$daemon_url/health"
curl -sS "$daemon_url/api/v1/agents?caller=review"
```

- **Cannot connect:** Check the listener address and the daemon's stderr or service logs. If the port is taken, stop the process using it or select another port in your configuration and update your clients. Reconnect MCP clients after a daemon restart.
- **Missing role:** MCP `list_subagents` returns only available roles permitted for that connection. `GET /api/v1/agents?caller=review` lists the configured roles permitted for `review`, including unavailable ones and their `reason`. Omit `caller` to compare against the full catalog. Check the service's `PATH` and version information. `/health` reports whether the daemon responded; inspect each backend's `available`, `reason`, or `warning` separately. Availability probes can run the configured binary with `--version`; they do not prove sign-in, model access, or successful turns.
- **Policy changed:** Caller identity is fixed when an MCP connection opens. Reload applies changes to the bound caller's permissions. If that caller ceases to exist, reconnect with a valid label; an existing connection does not inherit the default caller.
- **Turn failed:** Find the session in watch or the operator API and read its history; look in the log for startup or backend faults. A generic MCP error can correspond to a detailed operator diagnostic.

### Inspect a session over HTTP

The list route uses the global `id` for history, alongside the public `orchestrator_id` and `local_session_id`. Use the **local** ID and its token for MCP. For operator reads, an omitted `caller` gives unfiltered local visibility; add `caller` to apply the selected policy. Add repeatable `project` parameters with absolute roots to the list or history, for example `--data-urlencode "project=$(pwd -P)"` in a `curl --get` call.

```sh
curl -sS "$daemon_url/api/v1/sessions?caller=review"
session_id=sf-1  # Replace with the global id from the list.
curl -sS "$daemon_url/api/v1/sessions/$session_id/events?caller=review"
curl -NsS -H 'Accept: text/event-stream' \
  "$daemon_url/api/v1/sessions/$session_id/events?caller=review"
```

The first history request returns a finite JSON Lines snapshot; the second replays committed events and then follows live events until you close it or access is revoked. `after_seq` skips events through the specified sequence. For a live request, a nonempty `Last-Event-ID` header takes precedence over `after_seq`. A caller without visibility gets a not-found response for that session. Operator reads do not need an orchestrator token.

## Watch sessions in a terminal

Watch requires Git on `PATH`, even outside a Git repository. Open a terminal in the project you want to watch. With the daemon on the default listener, run:

```sh
subfleet watch
```

If `subfleet` is not on `PATH`, use its absolute path. Pass `--url` only to select a different listener, and `--caller` to apply a caller policy to both the list and history. For example, if the daemon listens on port 7440 and you configured the `review` policy:

```sh
subfleet watch --url http://127.0.0.1:7440 --caller review
```

Without a caller label, watch shows all sessions within the project. If a reload revokes access, watch clears the old transcript. For a temporary list connection failure, it displays a diagnostic and retries.

Watch resolves physical Git worktrees at startup, including when you open it from a subdirectory or through a symlink. Reopen it after adding or moving a worktree. Outside Git it shows sessions run under the physical invocation directory. The list shows starting and running sessions first, then up to 20 inactive sessions with a last turn in the preceding 24 hours. To find older work, [list sessions over HTTP](#inspect-a-session-over-http) without a `project` filter. The display window does not delete history.

The list shows each session's start time in the terminal's local time zone, public `orch-N / sf-N` pair, role, and current state. The history shows prompts and answers formatted as Markdown, including code blocks, and recorded tool details. The panes sit side by side at 130 columns or more and stack in narrower terminals. Enlarge the terminal if it is smaller than 24 columns by 12 rows.

| Control | Effect |
| --- | --- |
| Tab or mouse click | Tab switches panes. Click history to focus it, or click a session to select it and focus the list. |
| Up/Down or mouse wheel | Move selection or scroll history, depending on focus. The wheel acts on the pane under the pointer. |
| `p` | Expand or fold long messages and any recorded tool detail. |
| `m` | Release the mouse so you can select and copy text using your terminal's controls; press again for navigation. |
| `q` or Ctrl+C | Quit and restore the terminal without stopping the daemon. |

`[SCROLL +N]` counts the rows below the viewport. New events leave the passage in view while you are reading older history. Scroll to the bottom to resume `[FOLLOW]`. `[FOLLOW]` describes scrolling, not connection health.

## Reload and logs

Edit the same YAML file the daemon loaded at startup, then run:

```sh
curl -siS -X POST "$daemon_url/api/v1/reload"
```

HTTP 200 with `{"applied":true}` confirms publication. Check `warning` if present: the new configuration is active even if cleanup failed. HTTP 400 reports why a candidate was rejected; the old configuration remains active. Reload updates the catalog, caller policies, managed definitions, log severity and settings for new launches. Existing conversations keep their saved launch settings. Restart to change the listener, `state_dir` or log rotation settings. Press Ctrl+C in the daemon's terminal to stop it.

The rotating operator log is `subfleet.log` directly under `state_dir`, with one JSON record per line. Rotated files have timestamped names. The foreground daemon writes readable diagnostics to stderr, including startup errors and the listener announcement at `info`. Use `log_level: debug` and reload when you need more detail, then return to your normal level. If a daemon does not start, check stderr first: invalid YAML or an unwritable state directory can prevent it from opening the file log. Log rotation does not remove session history. Protect the state directory, logs, and transcripts; they can contain project or session details.

## Keep or resume a conversation

A host disconnect does not stop work. After reconnecting, use the same `orchestrator_token` and local `session_id` with `status` or `wait`. A new `init` creates a different owner. A caller label or `orch-N` cannot replace a lost token.

After a daemon restart, use the same `state_dir`. Completed work remains available. When a released session still has its native backend data, send a follow-up to resume the conversation with its saved launch settings. Subfleet can observe an identifiable surviving Antigravity conversation after interruption without resending the prompt. Preserve both the native conversation files and the Subfleet state directory.

## Run as a per-user service

First run `subfleet serve` in the foreground with your configuration, then stop it to free the port. Copy the template for your OS and edit the copy before loading it. Replace `@SUBFLEET_BIN@` with the absolute path to the built Go binary, `@USER_HOME@` with your home directory, and `@SERVICE_PATH@` with the colon-separated directories containing your backend CLIs, their interpreters, and tmux if used. The service manager does not load your interactive shell profile. The templates use `~/.config/subfleet/config.yaml`; if your YAML is elsewhere, change the argument after `--config`.

### Linux: systemd user unit

From the checkout, copy the [systemd user unit](../examples/subfleet.service):

```sh
mkdir -p "$HOME/.config/systemd/user"
cp -i examples/subfleet.service "$HOME/.config/systemd/user/subfleet.service"
```

After filling in the paths, verify and start it:

```sh
systemd-analyze --user verify "$HOME/.config/systemd/user/subfleet.service"
systemctl --user daemon-reload
systemctl --user enable --now subfleet.service
systemctl --user status subfleet.service
```

Read startup errors with `journalctl --user -u subfleet.service`. After editing the unit, run `systemctl --user daemon-reload` before restarting it. To stop it and disable automatic startup, run `systemctl --user disable --now subfleet.service`.

### macOS: launchd LaunchAgent

From the checkout, copy the [LaunchAgent plist](../examples/local.subfleet.plist) into your user account. Its logs go in `~/.config/subfleet` even if your YAML is elsewhere:

```sh
mkdir -p "$HOME/Library/LaunchAgents" "$HOME/.config/subfleet"
cp -i examples/local.subfleet.plist "$HOME/Library/LaunchAgents/local.subfleet.plist"
```

After filling in the paths, check the plist and load it from your logged-in macOS session. In XML strings, write `&amp;` for a literal `&` and `&lt;` for `<`.

```sh
plist="$HOME/Library/LaunchAgents/local.subfleet.plist"
plutil -lint "$plist"
launchctl bootstrap "gui/$(id -u)" "$plist"
launchctl print "gui/$(id -u)/local.subfleet"
```

Look in `~/.config/subfleet/launchd.stderr.log` for startup errors. To unload the service, run `launchctl bootout "gui/$(id -u)/local.subfleet"`. To prevent startup at the next login, also remove the installed plist.
