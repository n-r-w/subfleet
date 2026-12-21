# ISS.39: Chat header shows a pointless Cancel button while starting

[Issue register](../issues.md)

## Context

When a managed chat is created or reopened in Web Workbench, the backend process starts up in status `starting` before transitioning to `ready`. If startup hangs or fails, the daemon startup timeout transitions the chat to `failed` with a clear error banner and a recovery action (`Retry launch` / `Resume chat`).

## Observed Problem

- PRM.01: While a managed chat is in `starting` status with no active descendants, the chat header displays a red `Cancel` button next to the archive and delete actions.
  - PRB.01: Opening a brand-new `New chat` flashes a red `Cancel` button in an otherwise empty screen with no visible work to cancel. Clicking `Cancel` leaves an empty chat sitting in `released` (`stopped by you`) state, even though sending a message will restart it anyway and the neighboring Delete button already stops and deletes an unwanted hung chat.
  - PRB.02: For an existing chat reopening in `starting` status, startup timeout and `Resume chat` / `Retry launch` recovery already handle hung launches without needing a header `Cancel` action.

## Affected Audience

Web Workbench users creating or reopening managed chats.

## Evidence

Observed live in a newly opened `antigravity` managed chat (`web/src/components/Stop.tsx` lines 123–154: `const startup = !session && chat?.status === 'starting' && preview?.descendants === 0` renders `Cancel` via `(available || stopping || pending || startup)`).

## Impact

LOW. Adds visual noise and confusion in the chat header during normal startup without providing a necessary user action.

## Current State

[Stop.tsx](../../../../web/src/components/Stop.tsx#L123-L154) treats `chat?.status === 'starting'` with zero descendants as a stoppable startup state and renders a danger `Cancel` button in the chat header.

## Desired State

Remove the `Cancel` button for the `starting` state so the header stop control appears only when active work or active subagent descendants actually exist (relying on Delete for unwanted new chats and startup timeout + `Retry launch`/`Resume chat` for failed launches).

## Problem Boundary

Header stop/cancel control visibility during chat `starting` state in Web Workbench (and any associated stop-scope expectations in tests). Does not change stopping active turns or active subagents.
