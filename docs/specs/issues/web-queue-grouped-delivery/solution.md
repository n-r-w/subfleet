# ISS.22: Related queued messages reach the assistant in separate turns

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Grouped pending ordinary messages into one attempt while keeping individual message rows and attachment associations in history and submission (migration `017_managed_group.sql`). `chat.State` partitions the queue in strict FIFO order: each claim takes either the maximal contiguous ordinary prefix or a single prompt-bound head (preserving `A → S → B` order). Host aggregate limits and driver pre-write encoded-request limits are validated before dispatch; on overflow, the group is held intact with actionable diagnostics and `Resume` disabled until corrected (no automatic splitting, no replay of uncertain deliveries). Blocking encoded-overflow evidence is only persisted when the rejected model still matches `QueueModel`. Grouped Pi submissions also reject trailing members containing implicit native commands.

## Constraints

Reconciled `FRQ.07` in [web-workbench/prd.md](../../features/web-workbench/prd.md). New arrivals belong to the next group.

## Verification

Covered by domain, execution, app integration, and E2E tests including `tests/cases/drivers/pi/managed_queue.jsonc`.
