# Subfleet User Guide

For installation and first-time setup, see [README.md](../README.md).

- [Configuration](#configuration)
- [Workflows](#workflows)
- [Monitor sessions and workflows](#monitor-sessions-and-workflows)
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
    type: subagent
    backend: pi
    description: Reviews code without making edits.
    instructions: Review the requested code and report concrete findings with file references.
    exclude_tools: [write, edit, bash]

  reviewer:
    type: subagent
    backend: codex
    description: Audits changes in a read-only Codex sandbox.
    mode: read-only
    instructions: Inspect the requested code without modifying files and report concrete findings.
```

### Agent permissions

Subfleet listens only on `127.0.0.1`. Connect only trusted local clients. Names identify agents, not authenticated users. Use a clean state directory and matching versions of the daemon, bridge and watch. Older databases, tokens and configuration are incompatible. Remove `callers`, `server.strict_callers` and `server.default_caller`; Subfleet rejects them.

Each entry in `agents` has a unique, case-sensitive name and a required `type`:

- `main`: connects from your MCP client. Omit launch settings.
- `subagent`: accepts delegated tasks. Supply a backend and description.
- `both`: supports both uses with the same grants. Supply a backend and description. Connecting directly does not launch the backend.

For example, with the backends in [the sample](examples/config.yaml):

```yaml
agents:
  host: {type: main, agents: '*'}
  reviewer: {type: both, backend: codex, description: Reviews changes, agents: [analyst]}
  analyst: {type: subagent, backend: pi, description: Investigates questions}
```

The `agents` grant names the subagents this agent can start. Omit it or use `[]` for none. Quote the scalar `'*'` for every eligible target, including future additions. Each agent uses its own grant, never its parent's. A missing target or a main-only name in the list makes the configuration invalid. The independent `workflows` grant accepts an empty list or `'*'` without a catalog; neither enables workflows. Named workflows and `initial_workflow` require a catalog.

Use one registration per access mode over HTTP or [stdio](../README.md#stdio-bridge-subfleet-mcp). For the example above:

- Register the host at `http://127.0.0.1:7337/mcp?agent=host`. Supply exactly one name, URL-encoded. There is no default.
- In the launched CLI, enable Subfleet tools at `http://127.0.0.1:7337/mcp?delegated=reviewer` or use `?delegated=*` for several roles. Do not also expose a host registration. A trusted project setting can override your user configuration; check the effective registration. Subfleet does not install servers or enable client tools.

A main agent starts at depth zero. Each delegation adds one. At `server.max_depth` no target is listed or launchable. Changes to grants affect the next discovery or start, not ownership of existing sessions.

Removing an agent blocks new work and direct connections under that name. To reconnect directly, restore it as `main` or `both`. A delegated session whose first task was accepted can reconnect with its original registration even if you remove its agent or change it to `main`. It can still manage its children but cannot list or start new ones.

Each delegated agent receives a private `session_token` with ordinary task messages, including follow-ups and resumed tasks. It supplies this value on **every** Subfleet tool call. Main agents omit it. Each agent calls `subagent_init` for its own `orchestrator_token` to manage its children. Never forward a parent's tokens or put tokens in URLs. Use ordinary task text for delivery; recognized native commands retain their arguments and do not receive a token. Pi checks its command inventory. ACP uses advertised commands and preserves Antigravity’s bare `/compact`, and Codex app-server receives task text. The Antigravity terminal profile recognizes known built-ins, but cannot discover every dynamic command. For path-first tasks that could be mistaken for a command, put the action first, for example `Inspect /help`. A session stopped or interrupted before its first accepted input cannot resume. Check for possible effects before starting a replacement.

## Workflows

A workflow gives an agent a goal and instructions for one stage at a time. Subfleet checks requested moves, not whether the agent actually completed the work. Enable the six workflow tools on the client you intend to use. Delegation permissions are separate.

### Enable a catalog

Copy [the example directory](examples/workflows) beside your configuration. To start with standalone tasks only, this is a complete configuration:

```yaml
workflows_dir: workflows
agents:
  host: {type: main, workflows: [review]}
```

Connect as `?agent=host` and ask the client to list workflows. For a delegated task, grant workflows directly on the executing role, as in [the full example](examples/config.full.yaml). A list grants those names, `'*'` grants all current definitions, and omission or `[]` grants none. A single permitted workflow is still a choice. Only a delegatable agent can specify `initial_workflow`, and the selected name must exist and be permitted.

To start a run with every new delegated session, set `initial_workflow: review` alongside `workflows: [review]` on a `subagent` or `both` role. The first ordinary task includes the run ID, instructions and stage map. A direct connection to a `both` role starts nothing automatically. Changing this setting affects new sessions only.

If a launch stops or fails before Subfleet confirms the first turn, its assignment fails and the session cannot resume. Check for possible effects before starting a new session. After acceptance, even a backend failure does not close the run.

Clients with MCP Prompts can preview a workflow without starting it. For delegated previews, register one executor by name, such as `?delegated=analyst`. The wildcard delegated registration supports workflow tools with proof but has no prompt menu.

### Write a workflow

Use [review.yaml](examples/workflows/review.yaml) as a starting point. Each immediate `.yaml` or `.yml` file contains one mapping. Its filename without the extension is the unique, case-sensitive workflow ID. Reserve `*` for grants. Use nonblank strings, quote values that YAML would treat as numbers or booleans, and omit unused optional fields. Unknown or repeated keys are invalid.

- Give the workflow a `description` and optionally a shared `prompt`.
- List `stages` in display order. Each has a unique `id`, a `goal`, a `prompt` and optionally a `description`. Mark exactly one `initial: true` and at least one `final: true`. A single stage can be both.
- List `transitions` with `from`, `to` and `type`. A pair of stages identifies one directed edge. An `advance` must not create a cycle. Every stage must be reachable by advances from the initial stage. Every nonfinal stage must have an advance; a final stage must have none. A single-stage workflow can omit transitions.
- A `rework` can go only to a strict ancestor in the advance graph. During a run that ancestor must still be on the current route.
- Supply `grounds` for every rework and each branch when a stage has multiple advances. List the choices with an `id` unique on that edge and a `when` explanation. An omitted or empty list makes a move unconditional where allowed.

Use `{{relative/path}}` in either kind of prompt to insert a UTF-8 file relative to the definition. Inserted text is literal, even if it contains another reference. Keep reusable fragments in subdirectories. Only reference files you intend to share with every permitted agent.

### Continue work after changes

Use [the workflow tools](mcp-contract.md#workflow-tools) to start, find and inspect a run, change stages, replace a task or explicitly exit. A client disconnect, completed delegated turn or daemon restart does not end a run. Keep the same state directory and version. On ordinary follow-ups, including a native resume, Subfleet supplies the delegated client with its current run reference. If that lookup fails, the input is refused before submission. Check workflow errors and retry after correcting the cause.

[Reload](#reload-configuration-and-logs) after changing definitions, fragments or grants. Remove named grants and initial selections in the same edit as their definition. A rejected candidate changes nothing. A permitted request already in progress may complete under the previous settings. Subsequent requests use the new catalog, though a client may cache its menu.

- Existing runs keep their original definitions, expanded text and progress, even after revocation.
- An empty directory still enables recovery. Omitting `workflows_dir` disables the tools, previews and follow-up guidance without closing any runs or interrupting ordinary delegation. Re-enable the catalog to continue those runs.

## Monitor sessions and workflows

Open a terminal in your project directory and run:

```sh
sfw
```

`sfw` runs `subfleet watch`. If `sfw` is not on your `PATH`, invoke it by its absolute path (for example `/path/to/bin/sfw`).

Useful options:

- `--url http://127.0.0.1:<port>` - connect to a daemon on a custom port
- `--agent <name>` - match the immediate initiating agent exactly, even after removal. Omit for all work in scope.

Behavior notes:

- `sfw` requires Git 2.31 or later on `PATH`, even when run outside a Git repository.
- Inside a Git repository, `sfw` shows sessions and runs across its worktrees. Removing a worktree does not hide recorded work.
- Outside a Git repository, `sfw` shows sessions and runs started in the current directory or its descendants.
- The session list shows active sessions first, followed by up to 20 inactive sessions from the last 24 hours. The selected journal stays open when its session leaves that list. The header shows the selected initiator → executor. A lost connection resumes from the last displayed event; a denied or missing journal clears the selection.

The summary at the top of the screen shows the number of active runs and the latest change, even before you start a session. Press `w` to replace the list with run details. Move between runs with the arrow keys and page through long details with `Page Up` and `Page Down`. The selection follows the run as the order changes. Press `w` again to return to sessions. Your selected journal and scroll position stay in view. Run refreshes are independent of session updates. If a refresh fails, check the error in the footer before relying on the last displayed data.

### Inspect work over HTTP

The Operator API is for the local owner. `GET /api/v1/agents` lists all configured types. Availability applies only to delegation targets. `GET /api/v1/workflow-runs`, `GET /api/v1/sessions` and `GET /api/v1/sessions/{id}/events` accept `agent` (initiator), `project` (absolute directory) and `git_common_dir` (recorded absolute Git common directory). All supplied filters must match. Use the global session `id`, not the orchestrator-local ID. History returns a finite newline-delimited JSON snapshot or a live stream with `Accept: text/event-stream`. An unmatched name returns no rows and an out-of-scope journal returns 404. Changing grants does not affect these reads.

For example, to inspect work initiated directly by `host` in the current Git repository, including linked worktrees:

```sh
curl -G http://127.0.0.1:7337/api/v1/workflow-runs \
  --data-urlencode agent=host \
  --data-urlencode "git_common_dir=$(git rev-parse --path-format=absolute --git-common-dir)"
```

Use your daemon's port. The `runs` array includes all active runs, then all runs closed in the past 24 hours, even with workflows disabled. Within each group, the latest change comes first, with ties sorted by ascending run ID. There is no 20-run limit.

- Use `run_id` to track a run. Check `workflow_id`, `stage_id`, `revision`, `created_at` and `updated_at` for progress. Closed runs keep the last stage. A `replaced` run links to its `successor_id`; `exited` indicates explicit closure and `failed` indicates an assignment that ended before first acceptance.
- Compare `cwd`, `physical_cwd` and, when present, `git_common_dir` to distinguish workspaces.
- For standalone work, `initiator` and `agent` both name the main agent. For delegated work they name the immediate parent and the executor. The optional `session_id` links to the global journal, even outside the session list. A task launched by a subagent appears under that subagent's name, not the original host's.

### Controls

| Control | Effect |
| --- | --- |
| `w` | Switch between sessions and workflow runs. |
| `Page Up`/`Page Down` | Page through the selected run’s details in the focused pane. |
| `Tab` or left-click | Switch focus between the list and the transcript pane. Left-clicking a session row selects it. |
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

- **Reloads live:** `backends`, `agents`, `workflows_dir` and its contents, `server.max_depth`, and `server.log_level`. Existing conversations keep the settings they started with.
- **Requires a restart:** switching to a different config file, or changing `server.port`, `server.state_dir`, `server.log_max_size_mib`, or `server.log_max_archives`.

Press `Ctrl+C` in the daemon's terminal to stop a foreground daemon.

### Logs and saved state

- Foreground `subfleet serve` writes readable diagnostics to stderr.
- Rotating JSON logs are written to `<state_dir>/subfleet.log` (default: `~/.local/state/subfleet/subfleet.log`).
- `GET /api/v1/workflow-errors` returns the last 20 runtime failures since startup, newest first, even with no current catalog. Optional `agent` (immediate initiator), `project` (physical directory and descendants) and `git_common_dir` (recorded Git common directory) filters intersect. Omit all filters to include failures without known ownership. Logs retain earlier failures, subject to the logging threshold and rotation.
- Reload failures are logged at error level. For verbose diagnostics, set `server.log_level: debug`, reload, reproduce the issue, and then switch back to `info`.
- A client disconnect does not stop running subagent work, and completed history survives a daemon restart as long as you keep the same `state_dir` and native backend session files. Protect `state_dir` and native transcripts. The database holds retrievable session credentials. Screens and model replies can contain tokens and project data.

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
curl -sS 'http://127.0.0.1:7337/api/v1/agents'
```

The provided templates start Subfleet at login; they do not automatically restart it after a crash.

## Troubleshooting

- **MCP client cannot connect:** Check that the daemon is running on the configured port and inspect stderr or service logs. After restarting the daemon, reconnect Direct HTTP clients. If a stdio client reports `404 session not found`, restart the MCP connection in your client so it spawns a fresh `subfleet mcp` process.
- **A role does not appear in your MCP client:** Only available roles permitted for your agent appear in MCP. Inspect the full role list, including unavailable roles and their reasons:
  ```sh
  curl -sS http://127.0.0.1:7337/api/v1/agents
  ```
  Check `available`, `reason`, and `warning`. Common causes: the role is missing from `agents.<name>.agents`, the CLI binary is not on the daemon's `PATH` (especially under `systemd` or `launchd`), or the installed CLI version is unsupported.
- **A role is available, but tasks still fail:** Availability checks verify the CLI binary and version, not sign-in or model access. Run the backend CLI directly in your terminal to confirm authentication and model configuration.
- **A delegated task failed or stopped unexpectedly:** Open `sfw` in the project directory to read the session transcript, and check `<state_dir>/subfleet.log` (or service logs) for backend startup or runtime errors.
- **A delegated agent cannot access its children:** Check the delegated URL and use the `session_token` from the latest ordinary task. If acceptance is pending, wait briefly, then retry the same call with the same token.
