# Problem Statement

**ISS.14 — Fixed.**

## Key definitions and abbreviations

- **Managed chat:** An interactive orchestrator conversation launched and managed by the Subfleet daemon through Web Workbench or the Operator API.
- **Native session ID (`NativeID`):** The confirmed backend conversation identifier persisted in SQLite and used to resume a native conversation on disk.
- **Provisional native ID (`ProvisionalID`):** A backend conversation identifier generated during launch before Subfleet has received execution acknowledgment for the first turn.
- **Blocked (`Blocked`):** A persisted managed-chat state flag that permanently disables both sending new messages (`CanSend`) and reopening the chat (`CanOpen`).
- **Delivery uncertain (`Delivery == Uncertain`):** A state indicating that a submitted prompt crossed the dispatch boundary without delivery confirmation, so the operator should check history before resending.

## Context

When an operator starts working with an agent in Subfleet Web Workbench, the backend persists the conversation on disk (for Pi and Codex once the first turn is handled, and for Antigravity ACP upon session creation). Failures such as daemon restarts, backend errors, process termination, or manual stops should not prevent the operator from continuing to work with that conversation afterward.

Currently, Subfleet maintains a persisted `Blocked` flag that irrevocably prohibits reopening or sending to a managed chat under several conditions, even when a valid native session exists on disk.

## Observed Problem

- PRM.01: Managed chats become permanently locked (`Blocked`) after recoverable failures, handle-cleanup errors, or unacknowledged stops, preventing operators from resuming conversations whose native sessions still exist on disk.
  - PRB.01: When a driver classifies a turn failure as `NonResumable` (for example, Antigravity's substring-based poison classification triggered in [ISS.13](../acp-antigravity-resume-empty-model-catalog/problem.md)), Subfleet persists `Blocked = true` and permanently disables both reopening and sending. The operator cannot retry resume, retry after a transient backend issue, or switch models to continue the saved conversation.
  - PRB.02: When closing a managed handle returns any error during release or stop (including incidental process teardown or temporary-file cleanup errors), Subfleet unconditionally fails the chat with `Blocked = true`, permanently locking a chat whose prior turns succeeded and whose `NativeID` is intact.
  - PRB.03: When a chat is stopped or fails after the first prompt crosses the dispatch barrier but before Subfleet receives execution acknowledgment, Subfleet permanently sets `Blocked = true` without attempting recovery using the saved `ProvisionalID`, even if the backend already wrote a resumable conversation to disk.
- PRM.02: When a managed chat is blocked, Subfleet displays factually inaccurate diagnostics and contradictory Web Workbench UI instructions.
  - PRB.04: Subfleet unconditionally appends `no durable native conversation is available. Start a new chat` to any `Blocked` failure diagnostic, even when a confirmed `NativeID` is saved in SQLite and the block was caused by poison classification or a handle-cleanup error.
  - PRB.05: When a failed chat is blocked (`can_open == false`, `can_send == false`), Web Workbench hides the `Retry launch` / `Resume chat` button in the header and shows `Start a new chat to continue.` in the banner, while simultaneously disabling the composer with the placeholder `Retry launch to write a message`.

## Affected Audience

Operators using managed orchestrator chats in Subfleet Web Workbench across all managed backends (Pi, Codex, and ACP/Antigravity).

## Evidence

- Observed in Web Workbench on a failed Antigravity managed chat whose `native_id` was present in SQLite: the error banner showed `Start a new chat to continue.` with technical details ending in `: no durable native conversation is available. Start a new chat`, no `Retry launch` or `Resume chat` button appeared, and the disabled composer displayed `Retry launch to write a message`.
- [chat_events.go](../../../../internal/usecase/execution/chat_events.go#L170-L188) and [chat_events.go](../../../../internal/usecase/execution/chat_events.go#L286-L319): `failChat` persists `v.Blocked = blocked || r.missingContinuation()` and unconditionally appends `noContinuation` (`"no durable native conversation is available. Start a new chat"`) whenever `v.Blocked` is true, even when `r.NativeID != ""`.
- [chat_actor.go](../../../../internal/usecase/execution/chat_actor.go#L260-L280): `chatActor.release` passes `blocked = true` (`a.fail(ctx, err, true)`) on any `a.handle.Close()` error.
- [chat.go](../../../../internal/usecase/execution/chat.go#L317-L336) and [stop.go](../../../../internal/usecase/execution/stop.go#L234-L258): `missingContinuation()` and `releaseChat` permanently block chats with an empty `NativeID` past dispatch without inspecting or attempting resume against `ProvisionalID`.
- [chat.go](../../../../internal/domain/chat/chat.go#L52-L65): `CanSend` and `CanOpen` both return `false` whenever `Blocked` is true.
- [TaskHeader.tsx](../../../../web/src/components/TaskHeader.tsx#L90-L99) and [TaskHeader.tsx](../../../../web/src/components/TaskHeader.tsx#L176): hides the `Retry launch` / `Resume chat` button when `can_open` is false and appends `Start a new chat to continue.`.
- [Composer.tsx](../../../../web/src/components/Composer.tsx#L53) and [DraftEditor.tsx](../../../../web/src/components/DraftEditor.tsx#L100): disables the draft editor when `chat.status === 'failed' && !can_send && !working` and hardcodes the placeholder `Retry launch to write a message` regardless of whether retry is permitted.

## Impact

HIGH. Operators lose the ability to continue ongoing work in the same chat after recoverable backend errors, incidental cleanup failures, or interrupted first turns, and must manually start over in a new chat despite having a native session on disk.

## Current State

Subfleet treats missing delivery confirmation, handle-cleanup errors, and text-classified driver poison errors as irreversible continuity blocks (`Blocked = true`), locking the chat permanently, reporting `no durable native conversation is available` even when `NativeID` exists, and showing a contradictory `Retry launch to write a message` composer placeholder when no retry action exists.

## Desired State

Failures, stops, cleanup errors, and uncertain deliveries never permanently lock an operator out of continuing a managed chat:

- When an interrupted first prompt leaves no confirmed `NativeID` and probing `ProvisionalID` confirms that no native session exists on disk (as happens for Pi and Codex before the first turn is persisted), Subfleet does not block the chat and does not display the unsent/unpersisted prompt as a completed turn; the operator can start a fresh native session inside the same chat and resend if needed.
- Permanent `Blocked` locking is removed whenever a `NativeID` exists: if resuming fails, the chat transitions to `failed` with the actual backend error (without `no durable native conversation is available. Start a new chat`), while Retry, model/configuration changes, and Send remain available.
- When continuation genuinely fails at the backend, Subfleet reports the actual cause clearly and displays accurate, consistent recovery controls in Web Workbench.

## Problem Boundary

This issue covers managed-chat continuity and blocking policy across all managed backends (Pi, Codex, ACP/Antigravity), continuity diagnostics, and Web Workbench recovery controls and placeholders. The Antigravity ACP empty-model-catalog trigger on resume is tracked separately in [ISS.13](../acp-antigravity-resume-empty-model-catalog/problem.md).

## Assumptions

- Operators prefer an explicit attempt to reopen/resume (with clear warning if prior delivery was uncertain or a prior resume failed) over an irreversible local lock that forbids trying.

## Open Questions

No open questions.
