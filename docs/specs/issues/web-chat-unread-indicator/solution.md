# Technical Solution: Chat attention and checkout freshness

## Problem Statement

[ISS.48](problem.md) and [critical scenarios](prd.md#critical-scenarios).

## Proposed Solution

Keep the existing task-wide settlement signal for Changes. Project a separate attention mark on the same activity sequence so one browser acknowledgement still covers all earlier notifications.

In ListOutcomeRows, group the existing settlement and exit sources by activity task. Include only external failures from session events and external root exits (no session owner) in attention. Identify managed tasks by root membership in managed_chats. Preserve explicit managed outcomes, including a failed startup (the chat itself failed) and a stopped turn (settled, not failed). Add the latest nonblank managed text per owner using the existing activity order; avoid grouping all streamed chunks. Treat absent and zero settlement marks identically in the hook. Current failed-status counts are separate from unread and remain visible.

For collapsed project indicators, ListTasks already owns filtered, ordered project membership. For a non-archived group at positions [g,h) and a page [start,end), emit optional WebTaskGroup.remaining_task_ids (string array) with the IDs at [end,h) only if start <= g < end < h. This is the one group that begins on this page and continues beyond it. Do not send the suffix again on continuation pages.

Derive membership from field-bearing group summaries across the current list query's retained pages, separately from latest group totals. Only for a displayed closed section, include unread marks from those IDs not already loaded. Count a failed chat once, preserving existing failed-status counts. Use the same unseen map so viewing and cross-tab acknowledgement apply immediately. Do not create headers for unloaded projects or alter expanded sections, parked summaries, Archive or global counts.

### Folder structure

Unchanged.

### Data Models

One outcome row per non-archived task with a settlement, workflow exit or qualifying reply. Keep the latest qualifying failure independently of the latest attention mark.

### Programming Interfaces

Extend the existing inspection repository projection, webmonitor result and Web controller mapping. Regenerate Operator and TypeScript bindings from [TypeSpec](../../../../api/operator/main.tsp).

### Contracts

GET `/api/v1/web/tasks/outcomes` returns the following int64 marks per task:

- `cursor`: last subtree settlement or workflow exit; zero for a reply alone.
- `attention_cursor`: last event qualifying under [FRQ.01 and FRQ.02](prd.md#functional-requirements); zero for internal activity alone.
- `failure_cursor`: most recent qualifying failure, omitted if none.

### Behavior and Configuration

[useOutcomes](../../../../web/src/state/useOutcomes.ts) compares only attention and failure marks with the last viewed position. The resulting map drives all unread surfaces. Changes watches only the settlement mark. If it advances during the initial uncached checkout read, keep the mark pending and refresh once after that read finishes. Switching checkout keys starts a separate observation. Preserve visibility, coverage, cross-tab storage and error handling. No new settings.

## Performance and Resource Considerations

Keep a single unfiltered summary request, not transcript fetches per card. One additional integer per row. The compact membership summary scales with the remainder of one project, not a fixed byte cap. This avoids extra requests, repeated tails and full-card downloads while preserving immediate accurate indicators.

## Rollout and Data Migration

Ship the API and embedded browser together. Existing browser positions use the same sequence.

## Security Considerations

No message content crosses the summary endpoint. Access controls are unchanged.

## Overengineering and Overspecification Considerations

- Complexity: a single mark cannot represent independent reply and settlement events.
- Overall assessment: one additional value avoids a second endpoint and client-side reconstruction of task lineage.
- Implementation discretion: local names, query layout and fixture selection.

## Open Questions

None.
