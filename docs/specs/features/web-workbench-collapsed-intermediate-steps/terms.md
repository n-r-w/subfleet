# Collapsed Intermediate Steps Glossary

See the [Subfleet glossary](../../../terms.md) and the [Web Workbench glossary](../web-workbench/terms.md) for general project terminology.

- **Anchor entry**: A timeline entry that always remains visible at the top level and acts as a boundary between intermediate step groups (`Prompt`, `Answer`, failed tool calls, diagnostics and turn or session errors, workflow lifecycle mutations, subagent delegation actions and waits, in-flight `pending` tool or Subfleet calls, and session or turn lifecycle milestones).
- **Context peek**: A muted single-line excerpt of the latest reasoning (`thinking`) entry inside an intermediate step group, rendered in the collapsed group header so operators can see what the burst of work was doing without expanding it.
- **Intermediate step**: A routine visible timeline entry eligible for grouping: a non-empty `thinking` entry, a succeeded generic or foreign MCP tool call, or a succeeded read-only Subfleet MCP call (`workflow_inspect`, `workflow_find`, `workflow_list`, `subagent_status`, `subagent_list`, `init`).
- **Intermediate step group**: A default-collapsed display container that groups two or more consecutive visible intermediate steps between anchor entries into one summary row and reveals its nested child rows on expansion.
- **Live tail**: The trailing end of an active turn's timeline where new reasoning deltas and tool invocations arrive while the agent is still working.
