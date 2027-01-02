# Subfleet Issues

## Rules

- Keep this file as a concise index table (`ID`, `Status`, `Summary`, `Docs`): one row per issue with a brief summary (plus an optional note in parentheses) and links to its documents under `docs/specs/issues/<slug>/` (or to the superseding feature document when consolidated).
- Use one of the statuses: `Open`, `Fixed`, `Canceled`, `Superseded`.
- Do not write detailed problem descriptions, reproduction steps, root causes, or fix plans in this file. Store all issue documents (`problem.md`, `terms.md`, `prd.md`, `solution.md`) and artefacts (mockups, screenshots, evidence) inside `docs/specs/issues/<slug>/`, not under `docs/artefacts/` (reserve `docs/artefacts/` for cross-cutting research).
- Keep rows ordered by `ISS.<NN>` identifier and never reuse existing IDs; archive resolved rows separately when cleaning up completed history.

## Items

| ID | Status | Summary | Docs |
| --- | --- | --- | --- |
| ISS.41 | Fixed | Artificial host image limits (visual attachment and queue-editor UI defects consolidated into `RM21`) | [problem](web-image-limits-and-attachment-ux/problem.md), [terms](web-image-limits-and-attachment-ux/terms.md), [requirements](web-image-limits-and-attachment-ux/prd.md), [solution](web-image-limits-and-attachment-ux/solution.md) |
| ISS.44 | Canceled | Inconsistent icons and verbose status and badge labels in `subfleet watch` (removed in `RM27`) | [problem](watch-tui-icons-and-labels/problem.md) |
| ISS.46 | Superseded | Main Chat mixes child subagent workflow transitions into the parent stream, overloads entity icons, and formats delegation and wait rows inconsistently (consolidated into `RM21`) | [problem](../features/web-workbench-visual-rebuild/problem.md) |
| ISS.48 | Fixed | Unread chat indicator triggers on internal subagent and workflow activity during active work | [problem](web-chat-unread-indicator/problem.md), [terms](web-chat-unread-indicator/terms.md), [requirements](web-chat-unread-indicator/prd.md), [solution](web-chat-unread-indicator/solution.md) |
| ISS.49 | Fixed | Antigravity steering can cut off a subagent or report delivery too early in chat (delegated subagent cutoff fixed; managed chat premature delivery consolidated into `ISS.51`) | [problem](acp-antigravity-steering-delivery/problem.md), [solution](acp-antigravity-steering-delivery/solution.md) |
| ISS.51 | Fixed | Outgoing messages in Web Workbench can disappear, repeat or reach the wrong reply | [problem](web-outgoing-messages/problem.md), [terms](web-outgoing-messages/terms.md), [prd](web-outgoing-messages/prd.md), [scenarios](web-outgoing-messages/scenarios.md), [solution](web-outgoing-messages/solution.md), [mockup](web-outgoing-messages/mockup.html) |
| ISS.52 | Fixed | Main Chat and Subagent Detail stop following live output without user input | [problem](web-stream-auto-follow/problem.md), [solution](web-stream-auto-follow/solution.md) |
| ISS.53 | Fixed | Tool titles can obscure operation names and recorded inputs can lose argument fields | [problem](driver-boundary-tool-event-normalization/problem.md), [terms](driver-boundary-tool-event-normalization/terms.md), [prd](driver-boundary-tool-event-normalization/prd.md), [scenarios](driver-boundary-tool-event-normalization/scenarios.md), [solution](driver-boundary-tool-event-normalization/solution.md) |
| ISS.54 | Canceled | Workflow guidance prepended ahead of leading slash skills in delegated tmux Antigravity sessions prevents skill invocation (tmux driver removed) | [problem](tmux-antigravity-delegated-skill-prefix/problem.md) |
| ISS.55 | Fixed | Reopening a suspended chat after new messages causes prolonged automatic scrolling through missed history (consolidated into `RM63`) | [problem](web-chat-reconnect-scroll/problem.md), [solution](../features/web-workbench-chat-performance/solution.md) |
| ISS.56 | Fixed | Changes tree nests interactive action buttons inside `<summary>` disclosure elements | [problem](web-changes-tree-interactive-summary/problem.md) |
| ISS.57 | Fixed | Dense tool history and overlapping tool spans inflate chat pages and stall history scrolling (consolidated into `RM63`) | [problem](web-history-span-and-payload-density/problem.md), [solution](../features/web-workbench-chat-performance/solution.md) |
| ISS.58 | Fixed | Antigravity ACP startup retries lack observability, waste attempts on negative cache, and leak bridge processes | [problem](acp-antigravity-startup-retries/problem.md), [analysis](acp-antigravity-startup-retries/analysis.md) |
| ISS.59 | Fixed | Nested Pi background commands appear as separate tools and inflate step counts instead of staying inside `codemode` | [problem](pi-codemode-nested-tools/problem.md) |
| ISS.60 | Fixed | Workbench Back and Forward disagree with in-view navigation and can exit file inspection instead of restoring the previous code location | [problem](web-workbench-navigation-history/problem.md), [prd](web-workbench-navigation-history/prd.md), [scenarios](web-workbench-navigation-history/scenarios.md), [solution](web-workbench-navigation-history/solution.md) |
| ISS.61 | Fixed | Global `Exact` history search stalls for 15+ seconds on large local histories | [problem](memory-exact-search-performance/problem.md), [analysis](memory-exact-search-performance/analysis.md), [solution](memory-exact-search-performance/solution.md) |
| ISS.62 | Fixed | Opening a chat or subagent session can show only a few rows at the top with blank space below until reopened | [problem](web-chat-tail-underfill/problem.md), [analysis](web-chat-tail-underfill/analysis.md) |
