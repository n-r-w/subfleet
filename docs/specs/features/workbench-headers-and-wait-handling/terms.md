# Unified Web Workbench Headers and Wait Handling Glossary

See the [Subfleet glossary](../../../terms.md), [Web Workbench glossary](../web-workbench/terms.md), and [Archive and Delete glossary](../web-workbench-chat-archive-delete/terms.md) for general project terminology.

- **Call completion**: The mutually exclusive terminal disposition of one journaled MCP invocation (succeeded with optional wait result, canceled by caller, or failed with diagnostic text).
- **Host wait limit**: Maximum safe `subagent_wait` observation duration declared by a managed driver to remain safely below its host CLI's per-call MCP tool timeout.
- **Managed binding**: Live in-memory proof listing in `usecase/orchestrator` linking an active managed bridge attempt to its owner, epoch, discovery callback, and optional host wait limit.
- **Subagent detail**: The review pane opened for one child session from a task's Activity panel (`SessionHeader` and `TranscriptView`).
- **Wait policy**: Domain value object (`delegation.WaitPolicy`) encapsulating the default wait duration (`1800s`) and optional host maximum wait duration.
