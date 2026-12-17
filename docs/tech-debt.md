# Technical Debt

## TD.01: `ListOperatorSessions` sorts `last_turn_at_ms IS NULL` sessions last and drops them from workspace-scoped inactive windows

- **Location:** [internal/repository/session/operator.go](../internal/repository/session/operator.go#L23-L34)
- **Observation:** `listOrder` and `projectSelection` order by `s.last_turn_at_ms DESC` without `COALESCE(s.last_turn_at_ms, s.updated_at_ms)` and filter workspace-scoped inactive rows with `last_turn_at_ms >= ?`. Sessions that fail before `TurnAccepted` (for example, `SubmissionFailed`) leave `last_turn_at_ms = NULL`, so they sort at the bottom of unfiltered Operator listings and are omitted from workspace-scoped `sfw` inactive views.
- **Note:** Left unchanged while designing `docs/specs/features/web-monitor/` to preserve existing `sfw` behavior; the new web monitoring queries handle `COALESCE(s.last_turn_at_ms, s.updated_at_ms)` explicitly.

## TD.02: `RecordWorkflowEvent` on a non-resident session signals history without broadcasting fleet changes

- **Location:** [internal/usecase/session/inspection.go](../internal/usecase/session/inspection.go#L80-L92)
- **Observation:** When `RecordWorkflowEvent` records a mirrored workflow event for a non-resident session, it calls `signalHistoryLocked(sessionID)` to wake per-session history streams, but does not call `broadcastLocked()` to wake `SubscribeChanges()` consumers.
- **Impact:** Fleet-level change subscribers (such as `SubscribeChanges()` listeners) do not receive an immediate wakeup for workflow events mirrored onto an idle/non-resident session until another session mutation occurs.
