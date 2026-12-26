# RM26 Proposal: Post-RM12 Managed Execution, Stop, and Driver Lifecycle Refactoring

## Overview

Consolidate and clarify internal boundaries left after `RM12` while preserving external behavior and API contracts.

## Findings and Planned Scope

1. **Share common execution lifecycle (`FND.18`):** Unify shared attempt progression, effect permission, worker completion, interruption, and release across [managed execution](../../../../internal/usecase/execution/chat_actor.go), [delegated execution](../../../../internal/usecase/execution/runtime.go), and [turn rules](../../../../internal/domain/execution/turn.go), keeping managed readiness, binding, queue, and delegated identity distinct.
2. **Separate Stop policy from its transaction (`FND.20`):** Move active/retained work, cleanup, and completion classification out of [Stop persistence](../../../../internal/repository/execution/stop.go) (alongside [branch scope](../../../../internal/domain/branch/scope.go) and [Fleet](../../../../internal/usecase/fleet/service.go)) while preserving transactional scope revalidation and exclusion installation.
3. **Use the committed managed version for live faults (`FND.28`):** Return the committed record from [chat writer](../../../../internal/repository/execution/chat.go) instead of predicting the revision in [managed actor](../../../../internal/usecase/execution/chat_actor.go), and overlay only fault-owned facts in [task reader](../../../../internal/usecase/webmonitor/tasks.go) so a storage fault cannot mask independently updated controls or Stop state.
4. **Consolidate task ancestry lookups (`FND.30`):** Unify repeated relational lookups of the top-level task owner across [task query](../../../../internal/repository/inspection/tasks.go), [task members](../../../../internal/repository/inspection/task_activity.go), and [activity attribution](../../../../internal/repository/activity/write.go), verifying query cost on the activity write path first.
5. **Keep queue availability and claim decisions aligned (`FND.31`):** Remove duplicated explicit resume availability/claim conditions and Stop rechecks across [queue controls](../../../../internal/domain/chat/controls.go) and [automatic advance](../../../../internal/usecase/execution/chat_events.go).
6. **Propagate managed Stop attribution (`FND.34`):** Carry the winning cancellation source explicitly instead of inferring user attribution separately across [settlement](../../../../internal/usecase/execution/stop.go), [chat response](../../../../internal/controller/web/commands.go), and [timeline](../../../../internal/repository/inspection/task_activity.go).
7. **Clarify the managed ACP retry barrier (`FND.37`):** Make the contract between [ACP retry](../../../../internal/infra/driver/acp/submission/retry.go) and [execution events](../../../../internal/usecase/execution/chat_events.go) distinguish refreshing evidence from granting replay permission, preserving the prohibition on replay without positive evidence of non-execution.
8. **Consolidate repeated Pi identity and idle checks (`FND.41`):** Deduplicate ID resolution and cold-qualification checks across [Pi launch](../../../../internal/infra/driver/pi/launch/managed_bridge.go), [managed session](../../../../internal/infra/driver/pi/submission/managed_session.go), and [native state](../../../../internal/infra/driver/pi/submission/get_state.go), keeping the extra saved-history and directory checks.
9. **Clarify ownership of instruction composition (`FND.43`):** Unify where frozen instructions and current guidance are combined across [execution guidance](../../../../internal/usecase/execution/chat_actor.go), [Pi refresh](../../../../internal/infra/driver/pi/launch/managed_bridge.go), and [ACP delivery](../../../../internal/infra/driver/acp/submission/managed.go), keeping native delivery adapter-specific.

## Sequencing and Overlap

- Do not run in parallel with `RM20` ([web-workbench-launch-controls-and-workflow-descriptions](../web-workbench-launch-controls-and-workflow-descriptions/solution.md)) due to shared managed execution and driver files (`chat_actor.go`, `chat_events.go`, `controls.go`, `pi/*`, `acp/*`); sequence them explicitly.

## Open Questions

Formal refactoring architecture and delivery plan have not yet been authored.
