# Subfleet

![Subfleet](docs/assets/banner.png)

**Combine multiple coding agents, models, and working modes into one local, workflow-driven system.**

Subfleet turns standalone coding CLIs (**Claude Code, Codex CLI, Antigravity, Pi, VS Code, or any ACP/MCP agent**) into a coordinated engineering team on your machine. Drive work directly from the built-in **Web Workbench** or from your preferred terminal/IDE assistant, delegate parallel and nested tasks to specialized subagents running on different CLIs and models, and keep complex engineering work on track with **stateful, stage-by-stage workflows**.

> [!WARNING]
> Subfleet is in early alpha. Configuration, APIs, and CLI behavior are under active development and may change in breaking ways between releases.

<p align="center">
  <img src="docs/assets/workbench-main.png" alt="Subfleet Web Workbench managing a multi-agent coding workflow with live subagent delegation, queued follow-ups, and external CLI sessions side by side" />
</p>

<details>
<summary><strong>More Web Workbench views: Workspace board, history search, in-chat find, memory settings, Git worktrees, files, diffs, and subagents</strong></summary>

<br />

**Track parallel work across projects and custom work stages** on the **Workspace board**, while keeping waiting and on-hold chats neatly folded in the sidebar:

<p align="center">
  <img src="docs/assets/workbench-board.png" alt="Subfleet Workspace board organizing chats across checkout-service, edge-gateway, and docs-portal by Research, Active, Waiting, and On hold stages" />
</p>

**Search across active chats, archives, and delegated subagents** with `Ctrl+K` (`Cmd+K`), combining out-of-the-box local full-text search with optional semantic embeddings, exact literal mode, and direct jumps to the matching turn:

<p align="center">
  <img src="docs/assets/workbench-search.png" alt="Subfleet Web Workbench global history search modal showing hybrid matches across active chats, archived history, delegated coder tool output, and a cross-project semantic match" />
</p>

**Find matches across the full recorded history of any open managed chat or subagent** with `Ctrl+F` (`Cmd+F`), jumping across unloaded paginated pages and turns before context compaction:

<p align="center">
  <img src="docs/assets/workbench-find.png" alt="Subfleet Web Workbench in-conversation floating find bar highlighting all four retry matches in the open chat transcript" />
</p>

**Monitor indexing progress, active search mode, and provider diagnostics** in **Settings → Memory & Search** (with one-click **Rebuild index** and per-project exclusion in **Project settings → Memory**):

<p align="center">
  <img src="docs/assets/workbench-memory-settings.png" alt="Subfleet Web Workbench Settings popover displaying Memory & Search status in Hybrid mode with bge-m3 embeddings, bge-reranker-v2-m3 agent reranker, indexed chunk count, and Rebuild index button" />
</p>

**Launch parallel tasks in isolated Git worktrees** straight from **New chat**, with automatic base-branch refresh and optional project setup scripts:

<p align="center">
  <img src="docs/assets/workbench-new-worktree.png" alt="New chat in checkout-service with New worktree selected, origin/main as the base, and the project setup script enabled" />
</p>

**Name and group a project** in **Add project** or update both later under **Project settings → General**, and manage your many-to-many project groups in **Settings → Project groups**. Leave **Project name** blank to use the folder name. Renaming a project or editing its groups changes how it is organized in Subfleet, not the directory or its chats.

**Inspect, import, and clean up worktrees**, configure per-project setup scripts, or exclude a project from memory in **Project settings**:

<p align="center">
  <img src="docs/assets/workbench-worktrees.png" alt="Project settings listing the main checkout, managed worktrees, and an imported external worktree, alongside Setup script and Memory tabs" />
</p>

**Browse project and host files and inspect code in the unified center stage** alongside the live right Inspector, with multi-line selection, full-width focus mode, and a path-copy menu for relative or absolute paths and line references:

<p align="center">
  <img src="docs/assets/workbench-files.png" alt="Subfleet Web Workbench unified center stage file viewer displaying retry.go with lines 26-32 selected, path copy and external editor controls, alongside the live Files inspector with Git status markers and muted ignored entries" />
</p>

**Follow workspace edits live** in Project Files, checkout labels, and open files and diffs. Project Files includes ignored entries in muted styling and marks Git changes on files and folders. Interactive HTML keeps running until you choose **Reload**.

**Review Git changes across worktrees** directly inside Web Workbench with staged, unstaged, committed, and single-commit file lists, split or unified syntax-highlighted diffs, on-demand unmodified context expansion, line-wrap toggling, and standalone diff tabs:

<p align="center">
  <img src="docs/assets/workbench-changes.png" alt="Subfleet Web Workbench unified center stage diff viewer displaying syntax-highlighted Git changes for internal/webhook/retry.go alongside the live Changes inspector" />
</p>

**Drill into any delegated subagent** to inspect its backend, model, active workflow transitions, structured tool calls, and nested delegations live:

<p align="center">
  <img src="docs/assets/workbench-subagent.png" alt="Subfleet Web Workbench subagent detail view showing Codex reviewer session, workflow transitions, structured test execution output, and nested delegation" />
</p>

</details>

## Why Subfleet?

Modern AI coding tools are powerful on their own, yet working across real engineering tasks still hits the same walls:

- **Every tool locks you into its own silo:** subagents, custom instructions, and team rules live inside one client. Switch from Claude Code to Codex, Antigravity, or Pi and you rebuild everything from scratch.
- **No single agent or model is best at every step:** you want a fast, read-only model for codebase tracing, a strong coding agent for isolated implementation, and a fresh independent session on a different CLI for review, without manually copying context between terminals.
- **Giant playbooks drift and break:** cramming a multi-stage engineering process into one system prompt leads agents to skip checks, blur roles, or forget where they were after context compaction.
- **Agent-written memory files go stale and distort:** asking agents to maintain Markdown note files means key details get missed, paraphrased inaccurately, or left outdated as decisions change.
- **Background work turns into a black box:** once an agent spawns parallel helpers, it is hard to see what is running, steer the work, inspect diffs, or resume cleanly after a disconnect.

Subfleet solves this by separating **how you interact** from **the agents and workflows that execute the work**:

1. **Mix agents and modes freely:** launch managed orchestrator chats straight from **Web Workbench** (locally or over a trusted LAN), or work from **Claude Code, Codex CLI, Antigravity, Pi, or VS Code** while Subfleet observes them in the same workspace.
2. **Compose a heterogeneous fleet:** assign each role its own backend (`pi`, `codex`, `acp` for Antigravity or any ACP-compatible CLI), model, thinking level, instructions, sandbox, and delegation grants, including multi-level nested delegation.
3. **Enforce real engineering workflows:** define reusable YAML state machines that feed an agent one stage at a time, validate transitions and rework loops, attach automatically to subagent roles, and survive context compaction and daemon restarts.
4. **Recall real history without stale memory files:** index completed turns across managed chats and delegated subagents automatically so agents and humans can step back to exact prior decisions, discussions, and tool outputs verbatim instead of relying on lossy agent-maintained notes.
5. **Stay in full control from one cockpit:** watch live transcripts, track chats across projects and custom work stages on the **Workspace board**, search full chat and subagent history (`Ctrl+K` / `Ctrl+F`), monitor context usage and run compaction, queue or steer follow-ups while agents work, stop an entire run or a single delegated branch, run parallel chats in isolated Git worktrees, browse files and review split or unified diffs in the unified center stage alongside an expandable terminal, and reload configuration without restarting.

## How it works

![How Subfleet combines coding agents, workflows, and session memory across modes](docs/assets/overview.svg)

Consider a typical feature task, like the webhook retry queue shown above:

1. **Start in Web Workbench or your CLI:** open a managed chat in your browser or launch your connected CLI (`claude --agent subfleet`, `codex -p subfleet`, `agy --agent subfleet`, or `pi --subfleet`) and activate your `coding` workflow. In managed chats, the orchestrator can also pull prior workspace decisions on demand via `memory_*` tools.
2. **Execute stage by stage:** in `plan`, the orchestrator delegates read-only codebase tracing to `investigator` on **Pi** without bloating its own context window.
3. **Delegate across backends in parallel:** after transitioning to `build`, `coder` on **Antigravity** implements the feature and runs `-race` tests. In `verify`, an independent `reviewer` on **Codex** starts in a clean session with its own `review` workflow (and can delegate test collection to a nested `extractor`).
4. **Steer, search, review, and ship from Web Workbench:** queue follow-up instructions while subagents finish, inspect any subagent's tool calls and workflow transitions, search across active and archived history (`Ctrl+K` / `Ctrl+F`), review the resulting Git diff in **Changes**, and archive completed work once merged.

## Stage-by-stage workflows

Workflows are a first-class primitive in Subfleet, built to make complex tasks repeatable across every client and model.

Instead of dumping a massive playbook upfront, Subfleet delivers **one stage at a time**: only the active stage's goal, instructions, and valid next transitions:

- **Validated state machine:** define `initial` to `final` stages, forward `advance` edges (including conditional branches with explicit `grounds`), and `rework` edges that route failed verification back to an earlier stage. Subfleet validates every transition against the graph.
- **Portable across every mode:** author a workflow once in plain YAML with reusable `{{relative/path}}` prompt includes, then run the exact same process from Web Workbench, Claude Code, Codex CLI, Antigravity, or Pi.
- **Standalone or attached to roles:** run a workflow in your top-level orchestrator, or set `initial_workflow` on a subagent role so every new delegated session automatically enters stage one.
- **Durable across compaction and restarts:** active runs and stage state persist locally. After a disconnect, restart, or context compaction, lifecycle hooks (or `workflow_find` / `workflow_inspect`) restore the active stage so work continues where it left off.

See [docs/examples/workflows/review.yaml](docs/examples/workflows/review.yaml) for a working example and [Workflows](docs/operation.md#workflows) for the full schema.

## Verbatim session memory

Most agent memory tools rely on agents explicitly writing summaries into Markdown files. That approach breaks down in real work: agents miss nuances, misstate conclusions, and leave notes silently out of date as decisions evolve.

Subfleet takes a fundamentally different approach: memory works directly over the **actual recorded history** of your managed chats and subagent sessions, never rewritten into separate note files:

- **Always grounded in real interactions:** completed turns from human-agent chats and agent-to-agent subagent runs enter the index automatically, with no manual "remember this" calls and no separate memory docs to keep in sync.
- **Verbatim time travel, not lossy recaps:** instead of trusting a compressed summary, agents can search by meaning or keywords, browse recent chats by time, get a quick chronological overview, scan for exact strings across messages and tool outputs, and step back to any earlier turn (including turns before context compaction) to read recorded conversation text (subject to data hygiene omitting sensitive payloads and prior memory-tool results; see [How it works out of the box](docs/operation.md#how-it-works-out-of-the-box)).
- **Pull-on-demand with zero prompt bloat:** nothing is injected into every turn by default. Agents pull history only when needed, bounded by per-role visibility scopes (`none`, `current`, `workspace`, `all`) and per-project exclusion.
- **Shared between agents and humans:** search the exact same history yourself from Web Workbench (`Ctrl+K` / `Cmd+K` globally or `Ctrl+F` / `Cmd+F` inside any open managed chat or subagent), or copy a conversation reference (`mref_…`) directly into an agent prompt.

Works out of the box with local full-text search (no external server required); see [Session memory](docs/operation.md#session-memory) for optional semantic embeddings, reranking, and role scopes.

## Web Workbench

Open `http://127.0.0.1:7337/` whenever `subfleet serve` is running. Web Workbench brings managed chats and external CLI orchestrators together in one browser workspace:

- **Projects, project groups, work stages, and isolated Git worktrees:** organize projects into many-to-many groups with a top-bar multi-select scope across Chats, Archive, **Workspace board**, and History search, search projects and chats explicitly (`All / Projects / Chats`) with a one-click **Stages and folding** popover, track customizable work stages (`Research`, `Active`, `Waiting`, `On hold`), launch parallel work in fresh or shared Git worktrees with optional per-project setup scripts, import existing external worktrees, and clean up finished worktrees safely without losing chat history.
- **Managed chats and context compaction:** launch named orchestrator profiles (`orchestrator.managed`) on Pi, Codex, Antigravity, or any ACP CLI with an optional workflow, switch models and thinking levels, monitor context window usage and trigger compaction (`/compact`), attach images where supported, and use `@` file mentions or `/` commands.
- **Subscription quota visibility:** see remaining or used subscription quota, burn pace, and reset countdowns across configured Antigravity and Codex subscriptions directly in the TopBar and breakdown popover, with per-subscription visibility switches in **Settings → General**.
- **Queue and Steer:** queue follow-up turns while a chat is busy (with inline editing, pausing, and withdrawal) or steer an in-flight reply when supported.
- **External sessions side by side:** follow workflows and delegated subagents launched from Claude Code, Codex CLI, Antigravity, Pi, or VS Code in the same project tree without taking control of the external client.
- **History navigation:** in chats, external sessions and subagent transcripts, click the scrollbar or drag and release its thumb to jump anywhere in the conversation. Use ↓ to return to the latest output and follow new entries.
- **Session memory and history search:** press `Ctrl+K` (`Cmd+K` on macOS) to search across active chats, archives, and delegated subagents, or `Ctrl+F` (`Cmd+F`) to search the full recorded history of an open conversation and jump straight to the matching turn. Managed chats recall prior workspace history on demand via `memory_*` tools out of the box with local full-text search, with optional semantic embeddings and reranking configured in `config.yaml` and per-project exclusion in **Project settings**.
- **Markdown diagrams and math:** in file previews and agent messages, use fenced blocks labeled `mermaid`, `plantuml`, `dot` (or `graphviz`), `d2`, or `nomnoml`. Write inline math as `$E=mc^2$` and display math between `$$` delimiters. Rendering runs in your browser without sending the document to a diagram service.
- **Activity, Changes, Files, and Terminal:** inspect subagent trees and tool output, browse project or host files, copy line references, and preview Markdown, HTML, and Git diffs while working in a chat.
- **Open in an external editor:** open a chat’s working directory, a project checkout, or a file in your preferred desktop editor. Use the arrow beside the editor name to change the default or override the automatic local/SSH connection.
- **Project View:** click a registered project’s name in Chats to open it without starting a chat. Browse Files, inspect and work with Git Changes, or open a Terminal. Pick a checkout to switch all three together. Files and diffs open inline, and Terminal shows the same shell tabs from Project View and chats in the same directory. Separate checkouts keep their own tabs.
- **Git operations:** In **Changes**, inspect staged, unstaged, and committed diffs; stage and commit files; create or switch branches; and fetch, pull, push, or publish. Create or open GitHub pull requests and GitLab merge requests using `gh` or `glab` on the Subfleet host. You can optionally draft commit messages and review text with AI. Set writing preferences in **Settings** and override them in **Project Settings**; both are saved across restarts.
- **Archive, live reload, and optional LAN access:** archive or restore chats and whole projects, automatically move long-inactive idle items to Archive (`server.auto_archive_after_days`, default 30 days), reload `config.yaml` with one click, and optionally expose Workbench to trusted devices on your LAN (see [Trusted LAN access](docs/operation.md#trusted-lan-access)).

## Quick start

### 1. Install

Requirements:

- Linux or macOS (`amd64` or `arm64`); on Windows, run inside WSL2
- At least one supported CLI installed and signed in with model access: `pi`, `codex`, `agy` (Antigravity over ACP), or any ACP-compatible CLI

Download a prebuilt archive from [GitHub Releases](https://github.com/n-r-w/subfleet/releases) and extract `subfleet` into a directory on your `PATH` (for example, `~/.local/bin`):

```sh
tar -xzf subfleet_<version>_<os>_<arch>.tar.gz -C ~/.local/bin
```

Or build from source (requires [Go](https://go.dev/dl/) 1.27.5+ and [Node.js](https://nodejs.org/) 24+):

```sh
git clone https://github.com/n-r-w/subfleet.git &&
  cd subfleet &&
  npm --prefix web ci --ignore-scripts &&
  npm --prefix web run build &&
  go build -tags "$(cat internal/infra/codenav/grammar.tags)" -o ./bin/subfleet ./cmd/subfleet
```

Add the directory containing `subfleet` to your `PATH` (or invoke `subfleet` by its absolute path).

### 2. Configure backends, roles, and managed chats

> [!TIP]
> Prefer guided setup? Copy the self-contained [Guided setup prompt](docs/setup-prompt.md) to your coding agent (Claude Code, Codex, Antigravity, Pi, etc.) so it can inspect your installed CLIs, walk you through backends, subagent roles, workflows, optional semantic search, and background services, and verify the generated configuration.

To configure manually, create `~/.config/subfleet/config.yaml`:

```sh
mkdir -p ~/.config/subfleet
```

Below is a practical starting config that wires `pi` (swap in `codex`, `antigravity`, or any ACP CLI you have installed), defines a read-only `analyst` subagent, and enables a `daily` managed chat profile in Web Workbench:

```yaml
backends:
  pi:
    type: pi
    bin: pi

orchestrator:
  managed:
    daily:
      backend: pi

agents:
  analyst:
    backend: pi
    description: Reviews code and explains findings without editing files.
    instructions: Review the requested code without editing it. Report concrete findings with file references.
    exclude_tools: [write, edit, bash]
```

For a multi-backend starter (`pi`, `acp` for Antigravity, and `codex`), copy [docs/examples/config.yaml](docs/examples/config.yaml) and keep only installed backends. For every option, delegation grants, and read-only sandboxes, see [docs/examples/config.full.yaml](docs/examples/config.full.yaml) and [Configuration](docs/operation.md#configuration). Validate your configuration offline before starting the daemon:

```sh
subfleet validate
```

### 3. Start the daemon

```sh
subfleet serve
```

Pass `--config /absolute/path/to/config.yaml` or set `SUBFLEET_CONFIG` to use a custom config path. Verify the daemon and your configured roles in another terminal:

```sh
curl -sS http://127.0.0.1:7337/health
curl -sS 'http://127.0.0.1:7337/api/v1/agents'
```

Look for `"ok":true` in `/health` and `"available":true` for your roles. After editing `config.yaml`, reload live from Web Workbench (**Reload config**) or via `POST /api/v1/reload`. To run Subfleet automatically at login, see [Run as a background service](docs/operation.md#run-as-a-background-service).

## Connect your agent or open Web Workbench

You can start working immediately in Web Workbench, connect any of your existing coding CLIs, or use both together against the same daemon.

### Web Workbench (browser)

Open [`http://127.0.0.1:7337/`](http://127.0.0.1:7337/), click **Add project** to select or create a folder or clone a repository, then click **`+`** on that project to open **New chat**. Pick a profile from `orchestrator.managed` (such as `daily`), choose **Project folder**, **New worktree**, or **Existing worktree** (for Git projects) and an optional workflow, then click **Start chat**. See [Web Workbench](docs/operation.md#web-workbench) for worktree management, recovery, and LAN setup.

### Claude Code

```sh
subfleet setup claude
claude --agent subfleet
```

Registers the `subfleet` stdio MCP server, `SessionStart` / `PostToolUse` lifecycle hooks (automatic token init and post-compaction recovery), and an ownership-marked `subfleet` orchestrator agent that disables Claude Code's competing built-in `Agent` tool while leaving plain `claude` sessions untouched. See [Claude Code setup and hooks](docs/operation.md#claude-code-setup-and-hooks).

### Codex CLI

```sh
subfleet setup codex
codex -p subfleet
```

Registers `[mcp_servers.subfleet]` with `SUBFLEET_SESSION_ID` forwarding, installs and trusts Subfleet's `SessionStart` / `PostToolUse` / `PreToolUse` hooks, and creates an ownership-marked `subfleet` profile that disables built-in Codex subagents. The trusted `SessionStart` hook also delivers orchestrator instructions to plain `codex` and IDEs using `codex app-server`. See [Codex setup and hooks](docs/operation.md#codex-setup-and-hooks).

### Antigravity CLI

```sh
subfleet setup antigravity
agy --agent subfleet
```

Registers `mcpServers.subfleet`, `SessionStart` / `PostToolUse` / `PreInvocation` hooks (automatic startup initialization and post-compaction state restoration), and an ownership-marked agent definition when shared instructions or Antigravity tools are configured. See [Antigravity setup and hooks](docs/operation.md#antigravity-setup-and-hooks).

### Pi CLI (1.10.0+)

```sh
subfleet setup pi
pi --subfleet
```

Registers `mcpServers.subfleet` in `mcp.json` and installs an ownership-marked `extensions/subfleet.ts` extension that bridges Pi lifecycle hooks. Plain `pi` keeps Subfleet MCP active; pass `--subfleet` to enable orchestrator instructions and tool settings (with a positional prompt, separate it via `pi --subfleet -- "your prompt"` or `pi --subfleet -p "your prompt"`). See [Pi setup and hooks](docs/operation.md#pi-setup-and-hooks).

### VS Code or any stdio MCP client

Register one **stdio** MCP server running `subfleet mcp` (for a custom daemon port, pass `["mcp", "--url", "http://127.0.0.1:7444"]`). Example `.vscode/mcp.json`:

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

All `subfleet setup <client>` commands are idempotent, never overwrite user-authored files, and support `--dry-run`, `--config <path>`, `--config-dir <path>`, and `--uninstall`. To customize shared `orchestrator.agent_name`, `instructions`, or per-client settings under `orchestrator.clients.<client>`, see [Orchestrator profile and client settings](docs/operation.md#orchestrator-profile-and-client-settings) and [Connect a client](docs/operation.md#connect-a-client).

## Try it out

### Delegate to a specialized subagent

In Web Workbench or your connected CLI, ask your orchestrator to delegate a task:

> Ask `analyst` to review my uncommitted changes and report findings with file and line references.

Your orchestrator starts `analyst` in an isolated background session (`subagent_start`), waits for completion (`subagent_wait`), and incorporates the findings while you can follow every step live in Web Workbench's **Activity** panel.

### Run a stage-by-stage workflow

Copy [docs/examples/workflows](docs/examples/workflows) next to your `config.yaml` and add `workflows_dir: workflows` (then click **Reload config**). Ask your agent:

> Use Subfleet's `review` workflow for the changes in this directory.

In Web Workbench, you can also pick a workflow directly in **New chat** or type `/workflow` in an idle managed chat. To run a workflow automatically inside delegated roles, set `initial_workflow: review` on that role alongside its `workflows` grant.

### Recall prior decisions with session memory

Session memory is enabled out of the box for managed chats with local full-text search (no external server required). New messages enter the index once a turn finishes or a delegated subagent completes, rather than mid-stream while a reply is still running. Press `Ctrl+K` (`Cmd+K`) to search across active chats, archives, and subagents (or pick **Search history** from the menu of any project included in session memory, even when it has no active chats), press `Ctrl+F` (`Cmd+F`) to search the full history of an open managed chat or subagent, or simply ask a managed chat to pull past context on demand:

> Recall why we chose `FOR UPDATE SKIP LOCKED` in earlier chats for this project, and check the exact error from before compaction.

To hand off a specific conversation, choose **Copy reference** in the sidebar chat menu, beside **Find in conversation** in Subagent Detail, or on a global Search result. Paste the `mref_…` reference into an agent prompt. Copying is available when session memory is enabled and the managed chat's project is included. It does not change who can read the conversation.

To point an agent to a single message, right-click the message and choose **Copy reference**. For a tool, choose **Copy call reference** or **Copy result reference**. The actions stay disabled until the turn finishes. Paste the copied token into a prompt.

To add optional hybrid semantic embeddings, agent reranking, or per-role subagent memory scopes (`agents.<name>.memory_scope`), see [Session memory](docs/operation.md#session-memory).

## Next steps

- [Guided setup prompt](docs/setup-prompt.md) - self-contained prompt for your coding agent to configure Subfleet, subagent roles, workflows, semantic search, and background services end to end
- [Configuration](docs/operation.md#configuration) - configure Pi, Codex, Antigravity, and generic ACP backends, read-only sandboxes, delegation grants, and `orchestrator.clients.*`
- [Session memory](docs/operation.md#session-memory) - understand background index warm-up, connect optional local or remote embeddings and rerankers, grant subagent memory scopes, and exclude sensitive projects
- [Workflows](docs/operation.md#workflows) - write reusable YAML workflows with stages, transitions, rework loops, and prompt fragments
- [Web Workbench](docs/operation.md#web-workbench) - register projects, search history, launch chats in Git worktrees, inspect activity and diffs, and configure trusted LAN access
- [Reload configuration and logs](docs/operation.md#reload-configuration-and-logs) - apply config changes live and inspect structured logs
- [Run as a background service](docs/operation.md#run-as-a-background-service) - autostart Subfleet with `systemd` (Linux) or `launchd` (macOS)
- [Troubleshooting](docs/operation.md#troubleshooting) - diagnose MCP bridges, Codex forwarding, role availability, and task failures
