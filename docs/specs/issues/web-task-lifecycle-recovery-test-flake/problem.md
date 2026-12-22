# ISS.42: `TaskLifecycleRecovery.test.tsx` intermittently fails on `Stop & Delete` button loading state

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Accessible button name**: The name computed by Testing Library (`getByRole('button', { name })`), which includes Ant Design's loading spinner icon label (`loading`) while `Button` has `loading={true}`.

## Context

`web/src/components/TaskLifecycleRecovery.test.tsx` verifies project deletion confirmation after refreshing stale lifecycle preview data. During test runs under CPU load, line 76 (`within(refreshed).getByRole('button', { name: 'Stop & Delete' })`) can execute while the confirmation button still renders its Ant Design loading spinner (`ant-btn-loading`), causing the button's accessible name to be `"loading Stop & Delete"` instead of `"Stop & Delete"`.

## Observed Problem

- PRM.01: `TaskLifecycleRecovery.test.tsx` fails intermittently with a Testing Library `Unable to find an accessible element with the role "button" and name "Stop & Delete"` error when the previous loading transition has not cleared before the synchronous `getByRole` query runs.
  - PRB.01: Running `cd web && npm test` concurrently or under load failed `src/components/TaskLifecycleRecovery.test.tsx:76` because the rendered modal button still carried `ant-btn-loading` (`<span aria-label="loading">`), while immediate re-runs passed (33/33 files, 292/292 tests).

## Affected Audience

Developers and CI running `cd web && npm test`.

## Evidence

- Observed in Vitest run on `web/src/components/TaskLifecycleRecovery.test.tsx:76`: rendered DOM showed `<button class="... ant-btn-loading"><span aria-label="loading">...</span><span>Stop & Delete</span></button>` at the moment `within(refreshed).getByRole('button', { name: 'Stop & Delete' })` executed.

## Impact

LOW. Causes intermittent false-negative Vitest failures during local verification.

## Current State

Line 76 of [TaskLifecycleRecovery.test.tsx](../../../../web/src/components/TaskLifecycleRecovery.test.tsx#L74-L78) synchronously queries `within(refreshed).getByRole('button', { name: 'Stop & Delete' })` without waiting for the button to finish its loading state.

## Desired State

The test deterministically waits for the refreshed confirmation action to become idle/enabled before clicking `Stop & Delete`, eliminating the timing flake.

## Problem Boundary

Test synchronization (and, if needed, modal loading-state settling) for the project delete confirmation recovery flow in `web/src/components/TaskLifecycleRecovery.test.tsx`.

## Assumptions

No assumptions.

## Open Questions

No open questions.
