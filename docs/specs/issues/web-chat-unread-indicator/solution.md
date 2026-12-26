# Technical Solution: Chat attention and checkout freshness

## Problem Statement

[ISS.48](problem.md) and [critical scenarios](prd.md#critical-scenarios).

## Proposed Solution

Keep the existing task-wide settlement signal for Changes. Project a separate attention mark on the same activity sequence so one browser acknowledgement still covers all earlier notifications.

In ListOutcomeRows, group the existing settlement and exit sources by activity task. Include only external failures from session events and external root exits (no session owner) in attention. Identify managed tasks by root membership in managed_chats. Preserve explicit managed outcomes, including a failed startup (the chat itself failed) and a stopped turn (settled, not failed). Add the latest nonblank managed text per owner using the existing activity order; avoid grouping all streamed chunks. Treat absent and zero settlement marks identically in the hook. Current failed-status counts are separate from unread and remain visible.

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

[useOutcomes](../../../../web/src/state/useOutcomes.ts) compares only attention and failure marks with the last viewed position. The resulting map drives all unread surfaces. Changes watches only the settlement mark. Preserve visibility, coverage, cross-tab storage and error handling. No new settings.

## Performance and Resource Considerations

Keep a single unfiltered summary request, not transcript fetches per card. One additional integer per row.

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
