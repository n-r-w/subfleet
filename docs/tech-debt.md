# Technical Debt

Format each entry as `## TD.NN: <short title>` with bullets `**Location:**` (relative link), `**Observation:**`, `**Impact:**`, and optional `**Note:**`. Remove resolved entries instead of marking them closed.

## TD.03: Systematize TUI icons

- **Location:** [Terminal monitor](../internal/controller/watch/)
- **Observation:** The web workbench now uses [shared entity icons](../web/src/components/EntityIcon.tsx), including a distinct workflow symbol. The TUI glyph audit remains open.
- **Impact:** Inconsistent symbols make activity and state harder to scan.
- **Note:** Check the terminal glyphs for consistent meaning across views.

## TD.04: Share the common execution lifecycle after RM12

- **Location:** [Managed execution](../internal/usecase/execution/chat_actor.go), [delegated execution](../internal/usecase/execution/runtime.go), [turn rules](../internal/domain/execution/turn.go)
- **Observation:** Managed and delegated conversations separately coordinate shared attempt progression, effect permission, worker completion, interruption and release.
- **Impact:** Fixes to a common transition can reach just one kind of conversation.
- **Note:** Separate post-RM12 refactoring (FND.18). Keep managed readiness, binding, queue and delegated identity distinct.

## TD.05: Separate Stop policy from its transaction

- **Location:** [Stop persistence](../internal/repository/execution/stop.go), [branch scope](../internal/domain/branch/scope.go), [Fleet](../internal/usecase/fleet/service.go)
- **Observation:** SQL and repository code still classify active or retained work, cleanup and completion in addition to persisting the reviewed scope and exclusion.
- **Impact:** Admission, interruption and restart cleanup can disagree when attempt semantics change.
- **Note:** Separate post-RM12 refactoring (FND.20). Preserve transactional scope revalidation and exclusion installation.

## TD.06: Use the committed managed version for live faults

- **Location:** [Managed actor](../internal/usecase/execution/chat_actor.go), [chat writer](../internal/repository/execution/chat.go), [task reader](../internal/usecase/webmonitor/tasks.go)
- **Observation:** The actor predicts the writer's final version and the reader overlays an entire matching chat state.
- **Impact:** A fault can mask independently updated controls or Stop state. Use the committed result and overlay only fault-owned facts (FND.28).

## TD.07: Consolidate task ancestry lookups

- **Location:** [Task query](../internal/repository/inspection/tasks.go), [task members](../internal/repository/inspection/task_activity.go), [activity attribution](../internal/repository/activity/write.go)
- **Observation:** Reads and writes resolve the same top-level owner through several relational paths.
- **Impact:** Lineage changes require coordinated updates. Check query cost on the activity write path before consolidating (FND.30).

## TD.08: Keep queue availability and claim decisions aligned

- **Location:** [Queue controls](../internal/domain/chat/controls.go), [automatic advance](../internal/usecase/execution/chat_events.go)
- **Observation:** Explicit resume availability and claim repeat conditions, and automatic advance rechecks the Stop state.
- **Impact:** A future condition may enable an action that the writer will not perform (FND.31).

## TD.09: Propagate managed Stop attribution

- **Location:** [Settlement](../internal/usecase/execution/stop.go), [chat response](../internal/controller/web/commands.go), [timeline](../internal/repository/inspection/task_activity.go)
- **Observation:** Current chat and historical activity separately infer user attribution from a stopped outcome.
- **Impact:** Adding a cancellation source would require coordinated reader changes to preserve the winning cause (FND.34).

## TD.10: Clarify the managed ACP retry barrier

- **Location:** [ACP retry](../internal/infra/driver/acp/submission/retry.go), [execution events](../internal/usecase/execution/chat_events.go)
- **Observation:** After input dispatch the managed adapter emits a retry barrier but ignores its answer and declines replay.
- **Impact:** The contract obscures the difference between refreshing evidence and granting permission. Preserve the prohibition on replay without positive evidence of non-execution (FND.37).

## TD.11: Share verified delegation membership

- **Location:** [MCP recording](../internal/usecase/mcp/call.go), [activity projection](../internal/repository/inspection/actions.go)
- **Observation:** Recording and projection separately list the delegation operations that produce verified actions.
- **Impact:** A new operation could be recorded but missing from history or counted twice (FND.38).

## TD.12: Consolidate repeated Pi identity and idle checks

- **Location:** [Pi launch](../internal/infra/driver/pi/launch/managed_bridge.go), [managed session](../internal/infra/driver/pi/submission/managed_session.go), [native state](../internal/infra/driver/pi/submission/get_state.go)
- **Observation:** Launch paths repeat ID resolution, and cold qualification repeats common checks on a single native state response.
- **Impact:** Native identity or readiness changes can produce inconsistent acceptance. Keep the extra saved-history and directory checks (FND.41).

## TD.13: Clarify ownership of instruction composition

- **Location:** [Execution guidance](../internal/usecase/execution/chat_actor.go), [Pi refresh](../internal/infra/driver/pi/launch/managed_bridge.go), [ACP delivery](../internal/infra/driver/acp/submission/managed.go)
- **Observation:** Opening and refreshing a handle combine frozen instructions and current guidance in different places.
- **Impact:** A change to composition may reach only some launches or later turns. Keep native delivery adapter-specific (FND.43).

## TD.14: Keep TUI status and badge labels concise

- **Location:** [Terminal monitor](../internal/controller/watch/)
- **Observation:** The [web workbench labels](../web/src/utils/format.ts) have been shortened. The equivalent review of terminal status labels and counters remains open.
- **Impact:** Verbose labels crowd narrow terminal panes and can truncate adjacent information.
- **Note:** Prefer short labels such as `Error` or `Fault` where the surrounding context already identifies the subject.

## TD.15: Expose context window usage across managed drivers, Operator API, and Web Workbench composer

- **Location:** [ACP updates](../internal/infra/driver/acp/updates/updates.go#L267), [Pi](../internal/infra/driver/pi/), [Codex](../internal/infra/driver/codex/), [managed chat](../internal/domain/chat/), [Operator API](../api/operator/main.tsp), [Composer](../web/src/components/Composer.tsx)
- **Observation:** ACP handles `KindUsageUpdate` as a step boundary. Context window usage is not propagated end to end from managed drivers through chat state and the Operator API to the Workbench.
- **Impact:** Operators cannot tell how much context remains before sending another message or attachment.
- **Note:** Expose usage and capacity as optional telemetry per driver. When available, show a compact 26x26px circular ring in the composer with the percentage inside and a hover card displaying exact token numbers (`<used>/<limit> (<pct>%)`) and a progress bar (without internal estimation notes). Omit the indicator when usage is unknown.

## TD.16: Generalize terminal attachment diagnostics

- **Location:** [Execution history](../internal/domain/execution/history.go), [Operator API](../api/operator/main.tsp)
- **Observation:** Shared contracts carry tmux-specific attachment coordinates (`AttachHint.socket_path`, `AttachHint.pane_id`) and `pane_screen` diagnostics.
- **Impact:** A second attachable terminal driver would have to fit tmux's attachment model.
- **Note:** Generalize when another attachable terminal driver needs it. Preserve complete raw terminal diagnostics.
