# RM12: Directing and supervising coding work

## Key definitions and abbreviations

See the [Web Workbench glossary](terms.md).

## Context

An operator gives a task to a top-level orchestrator. The orchestrator may follow a standalone workflow, delegate parts of the task, or do both. Subfleet gives orchestrators a common way to delegate tasks, check progress and send follow-ups across different kinds of subagents. The operator has no equivalent common interface for directing top-level orchestrators.

## Observed Problem

- PRM.01: The operator can inspect delegated work in the browser but must leave it to direct the task.
  - PRB.01: Starting a new task, the operator opens the Web Monitor. There is no conversation in which to give the initial instruction. The operator must start elsewhere and then locate the corresponding delegated work in the monitor.
  - PRB.02: A subagent transcript reveals a misunderstanding. The operator cannot correct the top-level instruction or stop the subagent from the monitor. Finding the right conversation takes time while work may continue in the wrong direction.
- PRM.02: The operator cannot reconstruct the whole task from the delegated sessions alone.
  - PRB.03: An external orchestrator starts a standalone workflow before delegating anything. The operator checks the Web Monitor for the current stage. There is no delegated session to inspect, so the operator must check another view to distinguish progress from inactivity.
  - PRB.04: Two tasks use separate worktrees of one repository. When reviewing a reported edit, the operator can inspect a linked file but cannot see the set of local changes for that checkout in the monitor. Reviewing the wrong checkout can lead to incorrect feedback.

- PRM.03: Switching between kinds of top-level orchestrators changes how the operator performs the same everyday tasks, even when both clients support them.
  - PRB.05: After working with one orchestrator, the operator starts a different one for the next task. To select a workspace, give instructions and correct the task in progress, the operator must recall the new client's controls, commands and conventions. This interrupts the work even when no subagents are involved.

## Affected Audience

Subfleet operators supervising coding tasks from a browser, particularly those switching between orchestrator clients or handling several conversations or checkouts at once.

## Evidence

- Operators report having to adapt to each orchestrator client's conventions when switching clients. By contrast, the [Subfleet glossary](../../../terms.md) describes a common delegated conversation and turn model.
- The [browser layout](../../../../web/src/components/MonitorShell.tsx) presents projects, delegated sessions, transcripts and linked files.
- The [Operator API](../../../../api/operator/main.tsp) lists workflow runs separately from project sessions. It exposes neither conversation controls nor a worktree change view.
- The [monitoring analysis](analysis.md#observations) records the difference between terminal and browser visibility. No incident rate or time loss has been measured.

## Impact

MEDIUM: The operator can complete the work using other tools, but switching clients requires relearning routine controls. Switching contexts also delays intervention and creates opportunities to confuse tasks or checkouts.

## Current State

The external client holds the top-level conversation. The terminal monitor shows workflow progress. The Web Monitor shows delegated activity. Reviewing local changes requires a separate Git view.

## Desired State

The operator can switch between supported top-level orchestrators without changing how they work in the browser. Only function availability varies. The operator can review progress and results in context and observe work reported by external clients.

## Problem Boundary

This concerns one operator's work in Subfleet. A consistent interface does not imply identical capabilities or limiting the operator to functions supported by every orchestrator. Subfleet defines the functions and their meaning. Shared controls keep their names, relative order and interaction patterns across orchestrators. The operator sees only functions supported in the selected session. A supported function remains visible but disabled when the current state temporarily prevents its use. An individual orchestrator's capabilities are expressed through these common functions, not client-specific controls. For external conversations, the visibility gap concerns activity already reported to Subfleet, not access to the private conversation or control of the external client. Local changes describe a checkout, not proof of which agent made an edit.

## Assumptions

Operators use the browser during active work, not only for retrospective review. Delayed corrections and checkout confusion are plausible consequences, not documented incidents.

## Open Questions

No additional facts are needed to describe the current gaps.
