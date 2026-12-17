# Feature Terminology: Web Page for Monitoring All Subagent Sessions

For project-wide definitions (`subfleet`, `daemon`, `operator`, `orchestrator`, `external orchestrator`, `initiator`, `executor`, `subagent`, `session`, `turn`, `watch`), see [docs/terms.md](../../../terms.md).

## Feature Terms

- **terminal monitor (`sfw`)**: The existing interactive terminal monitoring interface (`subfleet watch` / `sfw`) used to inspect sessions in a terminal window.
- **fleet-wide view**: A monitoring scope covering every session across all orchestrators, subagents, and workspaces managed by the daemon, without restricting visibility to a single directory or repository.
- **project**: A logical workspace unit grouping sessions that belong to the same Git repository (including its subdirectories and worktrees, sharing the same Git common directory) or, for sessions outside any Git repository, the same canonical working directory. Delegated child sessions launched from within a project remain associated with that project.
- **active session**: A session currently in `starting` or `running` status.
- **inactive session**: A session currently in `idle`, `suspended`, or `error` status.
- **transcript**: The chronological record of a session's prompts, subagent outputs, tool calls, tool results, lifecycle events, failure details, and any workflow events recorded within that session.
- **storage fault**: A live condition in which a session failed to persist turn state or history to durable storage.
- **configuration reload**: Triggering the running daemon to re-read its configuration file and apply updated settings without restarting active sessions.
- **auto-follow**: Automatic scrolling of a session transcript to keep the newest incoming entries in view while the operator is at the bottom of the transcript.
- **local-only mode**: Access mode in which the monitoring page is reachable solely from the host machine running the daemon.
- **local-network (LAN) mode**: Access mode in which the monitoring page is reachable both from the host machine and from other devices on the local network without authentication.
