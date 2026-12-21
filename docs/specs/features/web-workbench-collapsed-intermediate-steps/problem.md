# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context

Operators monitor active and completed agent work in Web Workbench across two timeline views: the Subagent Transcript (`TranscriptView`) for delegated sessions and the Main Chat Timeline (`History`) for managed chats and external orchestrator sessions. During realistic coding, investigation, and verification turns, agents emit dense runs of reasoning (`thinking`) entries, routine tool calls (`bash`, `read`, `edit`, `grep`, foreign MCP tools), and read-only Subfleet status queries between higher-level milestones.

## Observed Problem

- PRM.01: Routine intermediate steps render flat at the same visual level as prompts, answers, failures, workflow stage transitions, and subagent delegations, burying the high-signal narrative of a session in uniform vertical noise.
  - PRB.01: In a subagent transcript (`TranscriptView`), a typical implementation or verification burst emits 10 or more alternating `thinking` and succeeded tool rows (`bash`, `edit`, `read`) between a failed tool call and a workflow stage transition (`subagent-coding · Stage changed · implement → verify`). Although each individual row's body is collapsed, every row occupies a full peer line, forcing operators to scan and scroll across screens of routine steps to spot errors, stage changes, and final answers.
  - PRB.02: In the main chat or external session timeline (`History`), long sequences of reasoning rows, succeeded tool calls, and routine read-only Subfleet queries (`workflow_inspect`, `workflow_find`, `workflow_list`, `subagent_status`, `subagent_list`, `init`) stretch vertically between `Prompt`, delegation cards (`subagent_start` / `subagent_send` / `subagent_wait`), workflow transitions, failed tools, and `Answer`, obscuring the conversation flow.

## Affected Audience

- Operators monitoring live agent progress, diagnosing failures, or reviewing completed multi-step sessions in Web Workbench.

## Evidence

- `web/src/components/TranscriptView.tsx`: renders every visible `TranscriptPanel` as an individual top-level Ant Design `<Collapse>` item with no run-level grouping.
- `web/src/components/History.tsx` and `web/src/state/taskHistory.ts`: render every visible projected `HistoryRow` as an individual virtualized `<Virtuoso>` row with no run-level grouping.
- Real `subagent-coding` transcripts commonly show 10+ consecutive `thinking` and succeeded `bash` / `edit` / `read` rows between a failed `bash` invocation, a `Stage changed` workflow event, and the next workflow stage or answer.

## Impact

- HIGH: Operators lose fast scannability of errors, workflow transitions, subagent delegations, and answers during long coding turns and have to scroll extensively through routine tool chatter to orient themselves.

## Current State

- Both Web Workbench timelines collapse the *body* of individual step rows by default while keeping `Prompt` and `Answer` open.
- Every visible `thinking`, succeeded tool, and read-only Subfleet query still renders as its own separate top-level row in both `TranscriptView` and `History`.
- Neither timeline summarizes consecutive intermediate actions into a single collapsible block.

## Desired State

- Consecutive intermediate actions in both Web Workbench timelines collapse by default into a compact single-line summary row displaying tool-call counts, thought count, a brief context peek from the latest thought, duration, and end timestamp.
- High-signal anchor entries (`Prompt`, `Answer`, failed tool calls and errors, workflow mutations, subagent delegations, lifecycle milestones, and currently running `pending` tool calls) remain immediately visible at the top level so operators can read the session skeleton at a glance and expand any collapsed burst on demand.

## Problem Boundary

Covers the presentation and disclosure of intermediate steps in both Web Workbench timeline views (`TranscriptView` and `History`). Excludes the terminal monitor (`subfleet watch`), durable event storage, Operator API schemas, and server-side event suppression.

## Assumptions

- Operators still need on-demand access to every individual reasoning entry, tool invocation, and read-only Subfleet call without leaving the timeline.
- Routine read-only Subfleet checks (`workflow_inspect`, `workflow_find`, `workflow_list`, `subagent_status`, `subagent_list`, `init`) carry low narrative weight when they succeed, whereas their failures and all workflow or delegation mutations remain high-signal events.

## Open Questions

None.
