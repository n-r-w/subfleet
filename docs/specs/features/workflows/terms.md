# Feature Terminology: MCP Workflows

See the [Subfleet glossary](../../../terms.md) for external orchestrator, subagent, session, initiator, executor and stdio bridge.

## Feature Terms

- **workflow**: A named declarative graph of stages and allowed transitions that guides an agent through a task.
- **stage**: One phase of a workflow with a goal, instructions and available transitions.
- **transition**: A permitted move to a new stage (`advance`) or back to an earlier stage on the current route (`rework`).
- **workflow catalog**: A collection of workflow definitions and reusable instructions available to Subfleet.
- **permitted workflows**: The workflows that the external orchestrator or a particular subagent may start.
- **initial workflow**: A permitted workflow assigned automatically when a subagent starts a new session.
- **workflow run**: One execution of a workflow with its own ID, saved definition, current stage and visit history.
- **standalone run**: A workflow run shared at the top level, independent of any particular client or chat.
- **delegated run**: A workflow run belonging to exactly one delegated session.
