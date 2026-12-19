# Problem Statement

**ISS.10 — Open.**

## Key definitions and abbreviations

- **Admitted (`disposition: 'admitted'`):** The daemon accepted the submitted message, recorded it in the chat timeline (`input_sent`), and started dispatching it to the agent backend.
- **Dispatching (`delivery: 'dispatching'`):** The message is persisted in the timeline and being delivered to the agent backend, before native delivery acknowledgement (`delivery: 'acknowledged'`).
- **Composer:** The bottom message input box and action bar in Web Workbench (`Composer.tsx`).

## Context

When an operator sends a message in Web Workbench, the daemon first admits the request (`disposition: 'admitted'`) and emits the user prompt into the chat timeline with `delivery: 'dispatching'` while the chat transitions to `working`. Native delivery acknowledgement (`delivery: 'acknowledged'`) may arrive later.

## Observed Problem

- PRM.01: After submitting a message in Web Workbench, the UI displays the same message text twice and repeats the sending status, making it look stuck or queued twice and forcing manual cleanup before typing a follow-up.
  - PRB.01: Once a `send` request is admitted (`disposition: 'admitted'`) while awaiting `delivery: 'acknowledged'`, the submitted text remains in the composer input box even though it is already rendered in the chat timeline above it. Meanwhile the chat enters `working` and the primary button switches to a disabled `Queue ↵`, so the operator must manually select and delete the already-sent text to compose a follow-up.
  - PRB.02: While the message is in `delivery: 'dispatching'`, the timeline prompt displays a `Sending` badge and `OperationStatus` simultaneously renders `Sending message…` directly underneath it.

## Affected Audience

Operators interacting with managed chats in Web Workbench, especially on backends where delivery acknowledgement lags behind admission.

## Evidence

- Observed in Web Workbench on an active Antigravity session immediately after sending a message: the prompt appeared in the timeline with a `Sending` badge, `Sending message...` appeared right below it, and the exact same message text remained inside the composer box with a disabled `Queue ↵` button.
- `reconcile()` in [useWorkbench.ts](../../../../web/src/state/useWorkbench.ts#L305-L332) keeps admitted operations in `pending` while `delivery !== 'acknowledged'` and clears `drafts[key]` only on `delivery === 'acknowledged'` or `disposition === 'completed'`.
- [Composer.tsx](../../../../web/src/components/Composer.tsx#L55) works around the uncleared draft by disabling the primary button (`submitted = work.awaiting(id).some((op) => op.source === draft)`), which leaves the old text in the editor.
- [History.tsx](../../../../web/src/components/History.tsx#L136-L147) renders a `Sending` pill on the prompt bubble (`delivery === 'dispatching'`), while [ManagedControls.tsx](../../../../web/src/components/ManagedControls.tsx#L127-L129) renders `<small>Sending message…</small>` for every operation in `work.awaiting(id)` directly below it.
- [ManagedControls.tsx](../../../../web/src/components/ManagedControls.tsx#L66-L76) already retains `op.source` for failed-delivery recovery (`Original message` / `Restore draft`), so keeping the draft in the live editor is unnecessary for crash or refusal recovery.
- [Composer.test.tsx](../../../../web/src/components/Composer.test.tsx#L438-L476) currently asserts this workaround (the `Queue ↵` button disabled while the submitted draft remains in the field).

## Impact

MEDIUM. Every send with noticeable dispatch latency produces confusing duplicate text and status noise, and adds friction whenever an operator wants to queue a follow-up message.

## Current State

Admitted messages remain in the composer input box with a disabled `Queue ↵` button until `delivery === 'acknowledged'`, and the UI shows both the timeline `Sending` badge and a duplicate `Sending message…` status line above the composer.

## Desired State

As soon as a submitted message is admitted by the daemon and represented in the chat timeline, the composer clears immediately so the operator can type a follow-up without manual deletion, and the sending state is shown in one clear place without duplicating `Sending` and `Sending message…`. If delivery later fails (`refused` or `uncertain`), the original text remains recoverable without losing user input.

## Problem Boundary

This issue covers Web Workbench composer draft clearing and in-flight/admitted sending status presentation in `web/src/` and its frontend tests. Backend delivery semantics and receipt contracts are out of scope unless a gap prevents clean UI state transitions.

## Open Questions

- If an admitted message later fails delivery (`refused` or `uncertain`) while the composer is empty, should the original text be automatically restored into the composer, or only offered via the existing `Restore draft` action in the failure recovery block?
