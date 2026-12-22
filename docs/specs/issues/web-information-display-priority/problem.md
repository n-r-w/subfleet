# Problem Statement

## Problem

Single-line activity rows and compact metadata headers in Web Workbench do not enforce an explicit information display priority when competing fields overflow horizontal space.

In workflow transition rows inside the main chat timeline (`History.tsx`), the structured workflow and stage transition label (`coding · verify → accept`, `subagent-coding · prepare → implement`, `subagent-coding · exited`) shares a flex container with the free-text `basis` / `reason` preview under the same default `flex-shrink: 1`. Because CSS Flexbox subtracts overflow proportionally to `flex-basis * flex-shrink`, a long free-text `basis` captures ~90% of the row width and crushes the short workflow transition label down to unreadable fragments such as `codin...` or `subagent-...`.

The same structural issue recurs across other Web Workbench surfaces:
- `WorkflowCallHeading` (used in both Main Chat and Subagent Transcript) gives `.sf-workflow-call-title` and `.sf-workflow-call-preview` equal shrink weights.
- Native subagent call rows in `History.tsx` give the operation/role title and the free-text description equal shrink weights.
- Ad-hoc percentage caps (`max-width: 24%` on timeline `.sf-pill`, `max-width: 48%` on `.sf-root-workflow`, `max-width: 55%` on `.sf-session-stage-step`) and weak shrink weights (`flex-shrink: 2` on `.sf-directories button small`) prematurely clip primary or stage labels even when space is available, while omitting hover tooltips on some truncated elements (`History.tsx` workflow `basis`, tool rows, and `TaskHeader` root workflow).

## User Story

As a developer monitoring live orchestrators and subagents in Web Workbench, I want structured workflow labels, stage transitions, operation names, and role badges to remain readable while secondary free-text previews truncate first, so I can scan workflow progress and actions at a glance without expanding every row.
