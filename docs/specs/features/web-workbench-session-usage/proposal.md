# Session token usage and cost in Web Workbench

The context indicator shows how much of the model's window is occupied now. It does not tell operators how many tokens a session has processed, how much input was served from cache, or how much the session has cost.

Show cumulative statistics alongside the context indicator for each main chat and each subagent session:

- Total, input, and output tokens.
- Cached input tokens and their share of input tokens.
- Session cost with currency.

Show each metric only when the backend provides enough data for it. Missing data does not mean zero. For example, show token counts even when cost is unavailable.

## Implementation dependency

Only placing the subagent statistics beside the [RM43 context indicator](../web-workbench-subagent-context-usage/design.md) requires RM43. Collecting cumulative metrics and displaying main-chat statistics can proceed independently.
