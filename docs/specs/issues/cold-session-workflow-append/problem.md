# Problem Statement

## Key definitions and abbreviations

- **Cold session:** A saved delegated conversation with no active session actor in the daemon.
- **Follow-up:** A new instruction sent by the parent to an existing delegated session.
- **Session history:** The ordered record of the conversation, including workflow activity.

## Context

A parent can send a follow-up to a suspended subagent. A workflow change for that same session can also reach the session history while the conversation is being resumed.

## Observed Problem

- PRM.01: A parent can receive a storage error instead of resuming an existing conversation, even though the saved session is present.
  - PRB.01: A workflow event begins recording while the session is cold. The parent sends a follow-up before recording finishes. If the event reaches history after the conversation has loaded but before its first resume update, the follow-up fails before delivery. The session reports a write fault.

## Affected Audience

Operators and parent orchestrators continuing delegated sessions with workflows.

## Evidence

- Reproduced at `c51d740` in a temporary in-process integration probe using the production session manager, session repository and a temporary SQLite database. Generated mocks controlled scheduling and simulated driver preparation. No live CLI was needed.
- Start with a suspended, previously accepted session with a saved backend ID. Pause the cold workflow append before its database write. Start the parent's Send and hold it during resume preparation. Let the append commit, then continue the resume. All five repeated runs with this ordering returned `session sf-1 is missing at committed history sequence 1`. The session was still present at sequence 2, the workflow event had advanced history, and the manager reported `storage_write_failed`.
- The existing [delegated workflow case](../../../../tests/cases/workflows/delegated.jsonc#L170-L179) exercises cold workflow activity and a later follow-up sequentially, not this overlap.

## Impact

MEDIUM. The affected conversation cannot take the intended follow-up at that point. The diagnostic suggests a missing session even though history is intact. The probe did not show loss of the previous result or unintended execution.

## Current State

The workflow event can be saved while the concurrent follow-up fails. The failure is specific to the overlapping operations, not a missing backend conversation.

## Desired State

Recording workflow activity and resuming the same cold session both succeed in a consistent order, without losing history or delivering the follow-up twice.

## Problem Boundary

This concerns a delegated session and its own workflow history. It does not concern standalone workflows, separate sessions, genuinely missing native conversations or an unavailable database.

## Assumptions

The overlap is possible but likely infrequent. Forced ordering confirms the failure mechanism, not its frequency in normal operation.

## Open Questions

No open questions about the reproduced failure. Its frequency through real MCP clients has not been measured.
