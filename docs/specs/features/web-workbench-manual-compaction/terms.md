# Terms and Definitions

See also the [Subfleet glossary](../../../terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Context Usage glossary](../web-workbench-context-usage/terms.md).

- **Native compaction**: A backend-provided operation that summarizes or rewrites the active conversation's model context in place within the same backend session, distinct from sending an ordinary user prompt or starting a new conversation.
- **Compaction-capable chat**: A managed chat whose active backend driver and profile support a verified native compaction mechanism (Pi RPC, Codex app-server, or Antigravity ACP).
- **Pending compaction**: An admitted manual compaction request scheduled while a managed chat is currently replying (or reopening), waiting to execute after the current reply settles and before any queued messages are dispatched.
- **Context usage ring**: The non-focusable `26×26px` circular utilization indicator in the managed chat composer that opens the `Context window` detail popover on hover or tap.
- **Reserved `/compact` command**: The `/compact` slash command token reserved exclusively for native manual context compaction and never delivered as an ordinary prompt, queued message, or steering text.
