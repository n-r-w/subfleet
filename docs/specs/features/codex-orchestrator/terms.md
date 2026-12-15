# Feature Terminology: Codex CLI Orchestrator Integration

For project-wide definitions (`subfleet`, `daemon`, `host agent`, `orchestrator`, `caller`, `backend`, `driver`, `subagent`, `session`, `turn`, `managed agent`, `watch`, `stdio bridge`), see `docs/terms.md`.

## Feature Terms

- **orchestrator client**: A top-level coding CLI (such as Antigravity CLI or Codex CLI) used directly by the operator to run Subfleet workflows and delegate work to Subfleet subagents, managed via `subfleet setup <client>` and `subfleet hook <client> <event>`.
- **delegated session**: A subagent session spawned by Subfleet with `SUBFLEET_SESSION_ID` set in its process environment.
- **hook trust (`hooks.state`)**: Codex CLI's persisted trust table in `$CODEX_HOME/config.toml` (`[hooks.state."<key>"]` with `enabled` and `trusted_hash`), required before Codex executes command hooks declared in `$CODEX_HOME/hooks.json`.
- **profile config (`<name>.config.toml`)**: Codex CLI's profile configuration file at `$CODEX_HOME/<name>.config.toml`, activated with `codex -p <name>` or `codex --profile <name>` and layered on top of `$CODEX_HOME/config.toml`.
- **`CODEX_HOME`**: Codex CLI's configuration directory, defaulting to `~/.codex` when the `CODEX_HOME` environment variable is unset.
- **client-scoped orchestrator config**: Configuration layout under `orchestrator:` in `config.yaml` that keeps shared fields (`agents`, `workflows`, `agent_name`, `instructions`, `instructions_file`) at the root of `orchestrator:` and isolates client-specific settings under `orchestrator.clients.<client>`.
