# Glossary: Web Workbench Chat Performance

Shared domain terms are defined in the [Domain Glossary](../../../terms.md). Feature-specific history-density and reconnection terms are defined in [ISS.57](../../issues/web-history-span-and-payload-density/problem.md) and [ISS.55](../../issues/web-chat-reconnect-scroll/problem.md).

- **Main Chat**: The primary Web Workbench conversation view for a managed or external orchestrator, combining the chronological timeline, message composer, header, and navigation sidebar.
- **Subagent Detail**: The Web Workbench conversation view for an individual delegated subagent session opened from a parent chat.
- **chat switch**: Navigating from one chat (or workspace view) to another chat within an already open Web Workbench tab.
- **key-to-paint latency**: Elapsed time between pressing a key in the message composer and the resulting character becoming visible on screen.
- **live streaming**: Incremental delivery of assistant prose, thinking output, and tool progress while an active turn is executing.
- **collapsed tool row**: A tool invocation or completion entry shown in summary form (either inside a folded step group or as a closed disclosure row) whose detailed arguments and output are hidden until expanded.
- **summary history page**: A bounded history page carrying inline prose, errors, structured call metadata, and collapsed row labels while deferring full hidden tool arguments and outputs until requested on demand.
- **tool detail**: The complete arguments, file links, output, and error text for a single tool invocation or completion, loaded when the operator expands that row or navigates to a match inside it.
- **bounded span closure**: Limiting how far a single history page expands across overlapping long-running tool invocations so every page stays within a predictable row and payload budget.
- **output-only update**: A live streaming text or thinking fragment that extends an active turn's displayed output without changing conversation status, controls, queue, context usage, subagents, workflows, or outcomes.
- **metadata transition**: A committed change to chat lifecycle status, delivery state, queue, controls, context usage, title, work stage, archive state, active subagents, workflows, or terminal outcomes.
