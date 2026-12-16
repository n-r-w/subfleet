# Feature Terminology: Claude Code Orchestrator Integration

For project-wide definitions (`subfleet`, `daemon`, `host agent`, `orchestrator`, `caller`, `backend`, `driver`, `subagent`, `session`, `turn`, `managed agent`, `watch`, `stdio bridge`), see [docs/terms.md](../../../terms.md).

## Feature Terms

- **Claude Code config directory (`CLAUDE_CONFIG_DIR`)**: Claude Code's configuration directory. When neither `--config-dir` nor `CLAUDE_CONFIG_DIR` is set, `settings.json` and `agents/` live under `~/.claude/` while user-scoped MCP config lives at `~/.claude.json`. When `--config-dir` or `CLAUDE_CONFIG_DIR` is set (including `CLAUDE_CONFIG_DIR=~/.claude`), `.claude.json`, `settings.json`, and `agents/` all live directly inside `<config-dir>/`.
- **`.claude.json`**: Claude Code's user-scoped JSON configuration file holding `mcpServers.<key>` registrations.
- **`settings.json` hooks**: Claude Code's JSON settings file at `<config-dir>/settings.json` declaring `hooks.SessionStart` and `hooks.PostToolUse` command hook groups.
- **managed custom agent (`agents/<agent_name>.md`)**: An ownership-marked Markdown agent definition file with YAML frontmatter on line 1 written under `<config-dir>/agents/<agent_name>.md` (default `subfleet.md`) and selected at launch with `claude --agent <agent_name>`.
- **`disallowedTools: [Agent]`**: YAML frontmatter field in Claude Code custom agents that disables Claude Code's built-in `Agent` subagent tool so delegation goes exclusively through Subfleet.
- **`agent_id`**: Optional field in Claude Code `PostToolUse` hook stdin payloads present when a tool call originates from a built-in Claude Code subagent rather than the top-level session; `subfleet hook claude post-tool` ignores events where `agent_id` is non-empty.
- **`orchestrator.clients.claude`**: Client-scoped orchestrator configuration block in `config.yaml` accepting optional `description`, `tools`, `disallowed_tools`, `model`, `effort`, and `permission_mode`.
