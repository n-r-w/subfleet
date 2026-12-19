# ISS.19 — Sending a message to a cold or starting chat shows no message or progress in the chat stream until backend launch completes

**Status:** Fixed.

## Problem

When an operator sends a message to a cold (`released`) or warming (`starting` / `preparing`) managed chat, the composer clears upon HTTP 202 `admitted` and `OperationStatus` disappears once `op.receipt` exists. However, the durable `input_sent` timeline row is only written once the backend process finishes launching and reaches the driver's `InputSent` barrier. During that pause, the chat stream shows neither the submitted message nor a progress indicator explaining that the chat is starting or sending.

## Fix

- Export `LiveActivityFooter` from `web/src/components/History.tsx` and render it as the Virtuoso footer (and inside an empty-chat live container when no durable rows exist yet).
- Derive the pending admitted `send` message from `work.local.pending` in `web/src/components/TaskActivity.tsx` while the chat is `starting`/`working` with `preparing`/`dispatching` delivery and no matching durable `input_sent` row exists in the recent tail.
- Show a spinning progress row (`Preparing <configuration>…`, `Sending to <configuration>…`, or `Working…`) in the chat stream instead of leaving an empty pause, and suppress the duplicate empty/preparing `ChatNotice` while live activity is displayed.
- Add `web/src/state/useDelayedValue.ts` (`200ms` show delay and `400ms` minimum visible duration) and apply it to transient chat progress rows and `OperationStatus` banners so fast operations do not flash briefly on screen, while keeping user-sent message bubbles and error/offline states immediate.
