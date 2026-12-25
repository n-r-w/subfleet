# Technical Solution: Show background command results in Web Workbench

## Problem Statement

See [problem.md](problem.md), [prd.md](prd.md), [scenarios.md](scenarios.md), and [mockup.html](mockup.html). When a backend starts a command asynchronously and reports completion later, Subfleet must distinguish the background start from final completion, pair out-of-order completion results back to the original command invocation, persist them cleanly without creating new turns, and display active, finished, and unsettled states accurately in Web Workbench.

## Proposed Solution

Reuse Subfleet's existing tool-call/tool-result correlation pipeline (`ToolID` within an attempt or prompt) and add one backend-neutral optional boolean (`Background`) on non-terminal `ToolCall` observations rather than introducing a parallel background-command entity or custom message turn type.

1. **Driver layer (backend-specific parsing only):**
   - **Pi driver** (`internal/infra/driver/pi/`): decode `entry_appended` on the RPC wire envelope; detect `background-tools` launch receipts on `tool_execution_end` (`!isError && structuredContent.backgrounded == true && task_id != ""`), map `task_id -> toolCallId` in `settlement.Observation`, emit a non-terminal `ToolCall` with `Background: true` and empty text (suppressing the launch receipt's `role: "toolResult"` settlement in both managed and delegated modes), and on `entry_appended` (`type: "custom_message"`, `customType: "background-task-result"`) look up `details.taskId -> toolCallId` and emit `ToolResult` with original `ToolID`, raw entry JSON in `Text`, normalized output in `ToolOutput`, and `Failed: status != "completed"`. Preserve active background task mappings across delegated steering with a `priorTurns` counter so late completions still attribute to their originating prompt.
   - **Antigravity tmux driver** (`internal/infra/driver/tmux/antigravity/observation/`): when `applyGeneric` moves a call to `BackgroundTasks` on `RUNNING`, also emit a non-terminal `ToolCall` with `Background: true` and empty text so Web Workbench displays the same running-in-background state while preserving existing `SYSTEM_MESSAGE` completion pairing and settlement behavior.
2. **Domain, persistence, and read projections (backend-neutral):**
   - Propagate `Background bool` on `execution.Progress`, `ToolBackground bool` on `chat.Item`, `ToolBackground mo.Option[bool]` on `execution.HistoryFacts`, `Background bool` (`json:"background,omitempty"`) on `session_events` records, and `tool_background INTEGER NOT NULL DEFAULT 0` on `managed_events` (migration `026_tool_background.sql`).
   - Update `nativeStartJoin` (`internal/repository/inspection/task_attempts.go`) to pick the earliest `tool_call` (`ORDER BY s.id ASC LIMIT 1`) for a `(owner, attempt_id, tool_id)` pair so the second non-terminal background-start `tool_call` never displaces the original command start timestamp, subject, or arguments.
   - Update `transcript.Projector.projectTool` (`internal/usecase/transcript/tool.go`) so a non-terminal `ToolCall` update for an already pending `(PromptNumber, ToolCallID)` updates that entry in place (setting `ToolBackground`) instead of appending a duplicate row, while never overwriting an already settled entry.
3. **Operator API and Web Workbench:**
   - Add optional `tool_background?: boolean` to `WebChatItem`, `SessionTranscriptEntry`, and `TranscriptEntry` in `api/operator/main.tsp` and regenerate Go and TypeScript types via `task generate`.
   - In `web/src/state/taskHistory.ts`, preserve `tool_background` across `combineChat` merges for the same `tool_id` and preserve earlier `tool_args`/`tool_subject` when a background-confirmation update omits them.
   - In `web/src/components/transcript/History.tsx` and `TranscriptView.tsx`:
     - Keep actively running background commands (`pending && tool_background`) ungrouped outside step groups so concurrent background commands stay individually visible.
     - Render a calm muted `Background` qualifier (Tier 1 fixed signal before `OperationTiming`) while `pending && tool_background`, clearing it when `tool_result` arrives.
     - When an attempt or turn settles without a `tool_result` (`!pending && toolState === 'pending' && tool_background`), render `callState={undefined}` (never `'succeeded'`) with a calm muted `No result` qualifier before `HH:MM`, keeping the row ungrouped.

### Folder structure

Existing package layout is unchanged:
- `internal/domain/execution/` and `internal/domain/chat/` — optional `Background` / `ToolBackground` fields.
- `internal/infra/driver/pi/{framing,settlement,submission}/` — `entry_appended` decoding, background launch/completion correlation (`settlement/background_task.go`), and managed/delegated stream forwarding.
- `internal/infra/driver/tmux/antigravity/observation/` — emit non-terminal background `ToolCall` on `RUNNING`.
- `internal/repository/{sqlite/migrations,activity,execution,inspection}/` — migration `026_tool_background.sql`, write/scan `tool_background`, `ORDER BY s.id ASC` in `nativeStartJoin`.
- `internal/usecase/{execution,transcript,webmonitor}/` — propagate `ToolBackground`, in-place pending `ToolCall` update in `transcript/tool.go`.
- `api/operator/main.tsp` and `internal/controller/web/` — optional `tool_background` field and mapping.
- `web/src/{state,components/transcript}/` — merge preservation, ungrouped active background rows, `Background` and `No result` qualifiers, CSS styling.

### Data Models

- `execution.Progress.Background bool`: true only on a non-terminal `ToolCall` observation confirming that the invocation is executing in the background.
- `chat.Item.ToolBackground bool` and `managed_events.tool_background INTEGER NOT NULL DEFAULT 0`: durable marker on the managed event row.
- `execution.HistoryFacts.ToolBackground mo.Option[bool]` and `eventRecord.Background bool` (`json:"background,omitempty"`): durable marker in `session_events.payload_json`.
- `transcript.Entry.ToolBackground bool`: projected flag for delegated session transcripts.
- Pi driver in-memory `settlement.Observation`:
  - `calls map[string]toolState`: adds `background bool` so launch-receipt `role: "toolResult"` messages are ignored while unsettled.
  - `backgroundTasks map[string]backgroundTask`: maps backend `task_id` (for example `"bg-1"`) to `{toolCallID, server, tool, priorTurns}`. Cleared on new prompt (`Reset`) and preserved with incremented `priorTurns` across delegated steering (`AdvanceTurn`).

### Programming Interfaces

- `settlement.Observation.AdvanceTurn()` (in `internal/infra/driver/pi/settlement/`): resets turn-local answer/failure/foreground call state on delegated steering while retaining unsettled `backgroundTasks` with `priorTurns++` so late completions still resolve to their originating prompt.
- `settlement.Observation.Observe(record framing.Envelope, managed bool)` returns `[]ObservedProgress` (or attaches `PriorTurns` on the returned record) when a delegated background completion belongs to a prior steered prompt; `Stream.ObserveRecord` sets `ev.PriorTurns` on the emitted `DriverEvent`. (For managed chats `PriorTurns` is unused because steering stays inside the same `attempt_id`.)
- Existing cross-layer interfaces (`ChatSignals`, `SessionReadSnapshot`, `Projector`) keep their existing signatures; only struct fields are extended.

### Contracts

- **Pi RPC wire (`background-tools`):**
  - Launch confirmation: `tool_execution_end` with `!isError`, `result.isError == false`, and `result.structuredContent` object containing `backgrounded: true` and non-empty string `task_id`.
  - Completion: `entry_appended` with `entry.type == "custom_message"`, `entry.customType == "background-task-result"`, and `entry.details` object containing non-empty string `taskId`, `status` (`"completed"`, `"failed"`, `"aborted"`), optional `summary`, optional `error`, optional `toolName`.
  - Output normalization: preserve raw `string(record.Entry)` in `Progress.Text`. For `Progress.ToolOutput`: if `details.summary` is present and non-empty, use it; else if `details.error` is present and non-empty, use it; else if `details.summary` was explicitly present as empty string, use `"(no output)"` (matching Pi's native empty Bash output so `DisplayToolResult` never falls back to raw entry JSON); else extract text from `entry.content` (string or text blocks), falling back to `"(no output)"`. Set `Failed = details.status != "completed"`.
- **Operator Web API (`api/operator/main.tsp`):**
  - `WebChatItem.tool_background?: boolean` (present only when `true`).
  - `SessionTranscriptEntry.tool_background?: boolean` and `TranscriptEntry.tool_background?: boolean` (present only when `true`).
  - Additive fields; no breaking changes to existing endpoints or SSE event types.

### Behavior and Configuration

- **Launch and out-of-order completion:** `tool_execution_start` emits `ToolCall` (`ToolID: call_1`). `tool_execution_end` with `backgrounded: true, task_id: "bg-1"` records `backgroundTasks["bg-1"] = call_1` and emits non-terminal `ToolCall` (`ToolID: call_1`, `Background: true`, empty `Text`/`ToolOutput`). Multiple commands (`bg-1`, `bg-2`) maintain independent entries in `backgroundTasks`. When `entry_appended` arrives for `bg-2` first, `Observe` deletes `bg-2`, marks `calls["call_2"].settled = true`, and emits `ToolResult` (`ToolID: "call_2"`). `taskHistory.ts` and `transcript.Projector` update `call_2`'s original row in place without affecting `call_1` or creating a new turn.
- **Managed continuations and Steer:** Under RM41, automatic continuations and managed Steer stay within the same managed `attempt_id` and never call `s.settlement.Reset()`. `entry_appended` is ignored by `managedSteer.observe` and does not advance `s.turn.message` or alter `s.turn.answer`.
- **Unmatched completion defensively handled:** If `entry_appended` carries a valid `background-task-result` whose `taskId` is not in `backgroundTasks` (for example, if a launch receipt was missed), emit an orphan `ToolResult` keyed by `"background:" + taskId` with `Tool: cmp.Or(details.ToolName, "bash")` so real reported output is never silently dropped.
- **Unsettled on stop/failure:** When the owning attempt settles without a `ToolResult` (for example, Pi Stop or terminal model failure cancels the shell before emitting a completion entry), `History.tsx` and `TranscriptView.tsx` detect `!pending && toolState === 'pending' && tool_background` and render no active badge, no false `'succeeded'` label, and the muted `No result` qualifier.
- **Pagination and reload:** `task_window.go` already uses `TaskItemSpan(attempt, toolID, true)` to keep `tool_call` and late `tool_result` spans coherent, and `nativeStartJoin` (`ORDER BY s.id ASC LIMIT 1`) recovers the initial start time and arguments on reload.
- **Configuration:** No new configuration keys or operator setup steps.

## Performance and Resource Considerations

Minimal impact: one extra small integer column in `managed_events`, one in-memory map entry per active background command inside `settlement.Observation`, and one extra `ToolCall` row per backgrounded command launch. No extra polling, timers, or database queries.

## Rollout and Data Migration

SQLite migration `026_tool_background.sql` adds `tool_background INTEGER NOT NULL DEFAULT 0` to `managed_events` automatically on daemon startup. Older sessions without the column default to `0`. No manual migration or backfill required.

## Security Considerations

No change to authentication, authorization, or file-link grants. Backend-reported output is displayed as plain bounded text without executing HTML or automatically granting file access to arbitrary paths printed in command output.

## Overengineering and Overspecification Considerations

- Complexity: Adding a single `Background` boolean on existing tool-call records avoids inventing a separate background-task table, custom event kind, or parallel timeline renderer while supporting both Pi and Antigravity tmux cleanly. Keeping `Failed: status != "completed"` avoids introducing a fourth `ToolState` enum for an `aborted` status that Pi RPC does not emit.
- Overall assessment: Proportional and tightly aligned with Subfleet's existing tool correlation, pagination, and step-grouping mechanisms.
- Implementation discretion: Exact private helper names, CSS class names for the calm muted `Background` / `No result` qualifier, and test fixture structure remain implementation choices.

## Open Questions

None.

## References

- `docs/roadmap.md` (`RM39`, `RM41`).
- `docs/specs/features/managed-pi-delivery/solution.md` — RM41 coordination and `entry_appended` coexistence.
- `internal/infra/driver/pi/settlement/agent_settled.go`, `internal/infra/driver/tmux/antigravity/observation/tool_tracking.go`, `internal/repository/inspection/task_attempts.go`, `internal/usecase/transcript/tool.go`, `web/src/state/taskHistory.ts`, `web/src/components/transcript/{History,TranscriptView}.tsx`.
