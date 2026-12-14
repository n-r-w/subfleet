# Feature Terminology: MCP Workflows

See the [Subfleet glossary](../../../../terms.md) for agent, main agent (host agent), subagent, operator and other project-wide terms.

## Feature Terms

- **workflow**: A named declarative graph of stages and allowed transitions that guides a coding agent through a structured task by delivering focused guidelines for the active step.
- **stage**: A single phase of a workflow that defines the target goal to reach, the guidelines for that phase, and the outgoing transitions permitted from it.
- **transition**: A validated move from the active stage of a workflow to another stage permitted by the graph, either moving forward (`advance`) or returning to an earlier visited stage (`rework`).
- **workflow catalog**: The collection of declarative workflow definitions and reusable rule fragments available to connected coding agents.
- **permitted workflows**: The workflows an agent is explicitly allowed to start.
- **initial workflow**: The optional workflow selected from an agent's permitted workflows to start automatically when Subfleet launches the agent for a delegated task.
- **workflow run**: One tracked execution of a workflow, with its own identity, current stage and record of visited stages.
