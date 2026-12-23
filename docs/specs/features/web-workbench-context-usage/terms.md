# Terms and Definitions

See also the [Subfleet glossary](../../../terms.md) and the [Web Workbench glossary](../web-workbench/terms.md).

- **Context window**: The maximum token budget that the active model accepts for a single inference request in a conversation.
- **Context window usage**: A driver-reported snapshot consisting of two integers: the current occupied token count (`used_tokens`) and the active model's maximum context capacity (`limit_tokens`).
- **Context usage indicator**: A compact `26×26px` circular progress ring displayed in the Web Workbench managed chat composer showing the rounded context fill percentage, paired with an on-demand detail popover.
- **Managed chat**: A Web Workbench conversation whose lifecycle and backend CLI process are managed directly by Subfleet (using the ACP, Pi, or Codex managed drivers).
- **Cumulative session tokens**: The lifetime sum of tokens billed across all turns and tool calls in a conversation; distinct from current context window usage, which reflects only the active request window.
