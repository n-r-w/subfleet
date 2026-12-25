# Architecture: Automatic subagent results for managed Pi chats

## Architectural Goals and Constraints

Meet the [requirements](prd.md) and [scenarios](scenarios.md) in the original user request. The model may end a turn freely. It neither requests retrieval nor polls. A ready result can resume work before slower subagents finish. Keep the existing delivery guarantee and clients outside the managed Pi root unchanged.

## Key definitions and abbreviations

See [definitions](prd.md#definitions). An eligible boundary is a Pi opportunity to persist ordered input and request another model turn without preempting native recovery. Temporary provider context projections do not qualify. A claim is Subfleet recording delivery for one delegated attempt, not proof the model read it.

## System Context

Subfleet runs a private extension inside each managed Pi process. Pi hosts the model loop and its Model Context Protocol (MCP) integration. Subfleet owns delegated execution and answers. The separate background Bash extension owns shell jobs only.

## Solution Overview

One request-scoped coordinator in the Pi process is the only background component that waits at Pi lifecycle boundaries. It resumes on the first ready result from any participating source. The managed extension and optional background Bash supply work to that same instance. Each can run alone. Waiting for all outstanding work before final settlement does not mean waiting for it all before the next model input.

Subfleet keeps the bound MCP connection and uses its existing wait operation privately, not as a model tool. The coordinator reports actual waiting and pending counts for the [approved chat progress row](progress.html). No post-settlement prompt or extra user message.

## Components

- **Managed Pi driver:** selects automatic delivery for its own binding, validates readiness and treats extension failure as a request failure. Other launches retain their current contract.
- **RPC coordinator (Pi harness):** extract the lifecycle part of the current RPC Bash owner into a source-neutral module. It owns pending registrations, the ready queue, wakeups, interruption and progress snapshots. No commands, credentials, MCP semantics or Subfleet dependency.
- **Background Bash (Pi harness):** owns permissions, shell handles, result formatting and process termination. Submit one work item per background command. Replace the independent RPC join and drain, not the interactive coordinator or native shell path.
- **Managed Pi extension:** adapt the built-in MCP factory's registration for the reserved namespace. Retain the wait executor privately. Observe accepted delegation operations, submit one work item per outstanding session and translate outcomes into model context data. Subscribe to aggregate progress. Leave unrelated servers and normal tools with Pi.
- **Managed chat and Workbench:** the Pi driver converts progress into a backend-neutral observation. The managed actor validates current ownership and publishes the latest live state. Web monitoring supplies it through existing task snapshots and change notifications. Workbench renders the existing progress row.
- **Subfleet MCP presentation:** select caller guidance and actionable errors from the binding's delivery capability, not a provider name. Keep the raw bound wait operation, authorization and schema. Do not instruct an automatic caller to invoke it.
- **Existing delegation and status services:** sole owners of acceptance, unread protection, stop semantics, wait limits and delivery claims. No second consumer, durable queue or new result store.

## Component diagram

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
  B["`Background Bash`"] -->|"Enabled commands"| C["`RPC coordinator`"]
  M["`Bound Subfleet MCP`"] -->|"Wait outcomes"| E["`Managed extension`"]
  E -->|"Delegated work"| C
  C -->|"Ready entries"| P["`Pi model loop`"]
  C -->|"Progress subscription"| D["`Managed driver via extension`"]
  D -->|"Live chat state"| W["`Workbench`"]
```

## Overengineering and Overspecification Considerations

One lifecycle owner replaces two incompatible waits. Shared source plus a pinned embedded artifact costs a release sync check, but avoids both runtime installation and parallel implementations. A live summary is required because a pending MCP call no longer means the model is idle. No persistent progress history, extra server, global registry, remote polling loop or second MCP connection. Defer event payloads, binding fields, ordering and verification details to the technical solution. Leave filenames and private helper layout to implementation.

## Folder structure

- Pi harness: `pi-package/shared/background-tasks` owns the standalone RPC coordination module; `pi-package/extensions/background-tools` owns the Bash source.
- Subfleet: `internal/infra/driver/pi/launch` embeds a pinned distribution of this module and the managed extension. `submission` handles Pi readiness and progress.
- `internal/usecase/execution`, `orchestrator` and `mcp` propagate automatic delivery through the managed binding, including proof rotation. `internal/controller/mcp` presents the caller contract. Status and execution repositories retain existing claims.
- `internal/usecase/live` and `webmonitor` publish and project transient state. `api/operator/main.tsp` owns the public contract; `web/src/components/task` consumes it.

## Data Models

The delegated attempt and its delivery mark remain authoritative. The source tracks observation by local session, not a second result ledger. The coordinator counts pending work by category and retains separate ready items even for successive tasks in one session. State survives automatic continuations, never a finished request.

The daemon retains only the latest active progress snapshot scoped to chat, handle generation and request. It contains actual waiting and pending counts for direct subagents and background commands. Finished work queued for input is not pending. No new database records for progress.

## Programming Interfaces

Use the installed extension factory, tool registration, lifecycle events and Pi's extension event bus. Follow the existing synchronous session discovery pattern in Pi harness: both distributions look up the same RPC coordinator before creating one. The first installs the hooks once, the second attaches, independent of load order. Check interface compatibility before accepting work. Dispose on session shutdown. Use a distinct RPC contract, not the interactive callback queue.

Sources register work before returning acceptance, publish an entry or retire without one, and respond to cancellation. The coordinator publishes immutable aggregate snapshots on change and on subscription. It never interprets result payloads. Keep Pi-specific events in the driver; use consumer-owned contracts across Go layers.

## Contracts

- Discovery owns the authorized inventory. Require a private wait executor when start or send is authorized, including continuation-only access. A chat without delegation can start without wait and still report Bash progress. Verify the exact partition into visible tools and private wait at startup only. The first listing is not a live catalog. Apply the same local filter on refresh, replace or invalidate the private executor and refuse delegation if retrieval is unavailable. Do not compare changed grants to a stale listing or assume refresh exceptions reach the driver. No model or codemode path to it.
- Delegation returns acceptance normally. A successful start or send ensures observation for that session. An unread rejection identifies a session to observe, not a new task. For this binding only, extend the current error-only structured payload with a disposition for unread rejection or uncertain acceptance. The MCP presenter maps typed reasons once; the tool wrapper consumes this field before forwarding the normal model-facing reply. Do not parse prose or use stripped MCP metadata. Transport exceptions are distinct from ordinary rejections. Never convert uncertain acceptance to success or retry the launch automatically.
- Automatic reads use the existing wait contract and attribution. Record their automatic origin in the existing call journal at authenticated admission. Preserve target, timeout and claim accounting. Exclude these reads from manual waiting and ordinary and failed action rows even after the binding retires; report actual request failure separately. Model context receives the session, outcome and answer or applicable diagnostic as data, not a forged tool reply.

- Progress: reuse the scoped extension-to-driver notification path with a distinct message from readiness. Publish an authoritative working snapshot even at zero counts for automatic callers. Map only matching active updates. For these callers never infer waiting from outstanding MCP reads, including before the first update. Preserve manual wait projection for others. Supply counts and actual phase through the generated Operator contract and existing snapshot refresh path, including reconnects. Keep private observation calls in diagnostics, not as apparent model actions in the chat.

## Key Behavior

1. Observe each active session independently, with at most one wait in flight per session. A new accepted operation during an outstanding observation requires rechecking that session after the response, not assuming another answer is due. An inactive response ends observation if no newer operation intervened. Timeouts renew observation without calling the model.
2. For managed requests, deliver ready entries without blocking at successful tool-turn boundaries and before a known natural continuation. Preserve other extensions' entries. On a final answer yield to Pi's post-run decisions. Only the managed `agent_before_settle` boundary waits: by then Pi has had the opportunity to recover or consume queued input. If new input bypasses this boundary, retain results to the next eligible one. No temporary provider-only projection or retrospective insertion.
3. At pre-settlement, preserve prior proposals. If Pi will continue already, never hold it for a background task. Otherwise wait only while work is pending and nothing is ready. Publish waiting only while parked. Release on the first result, native queued input, failure, cancellation or exhaustion. Append the ready batch in order and request continuation only with data. Let Pi consume Steer itself, including when it arrives during waiting; retain pending tasks. A normal Workbench Queue action stays outside Pi until its scheduled request. A silent retirement alone never triggers inference.
4. Keep one request identity across low-level runs and bind each live abort signal while available. For managed Stop, retain queue clearing and native RPC abort. Within the same correlated interrupt, send abort followed immediately by a registered extension wake command over the same Pi RPC input, without waiting for abort acknowledgement first. The command releases the managed wait only; Pi owns native cancellation. Stop wins over queued input. Never await idle inside the command. The driver must distinguish the two reply IDs, preserve natural completion and bound teardown on failure. Reserve and verify the command at launch, exclude it from Workbench command discovery and user invocation, and require handled disposition. Do not send an unverified slash prompt. No separate stop file.
5. Stop does not unconditionally discard a session. The existing claim rules decide whether an answer remains due. User cancellation interrupts observations, invalidates late callbacks and leaves descendant stop scope to Subfleet. Clear request state on final settlement or shutdown.
6. Keep work and ready results through native retries and compaction. A length stop alone is not failure. Do not append or request continuation on a truncated or failed turn. If Pi recovers, use the next eligible boundary; if Pi does not retry and still reports completion, use normal cancellable pre-settlement waiting. On confirmed terminal model failure in a managed request, cancel remaining commands and await shell exit rather than waiting for natural completion. On cancellation or fatal delivery failure invalidate observations, cancel and drain shells, and never trigger another turn. Use final settlement and shutdown for idempotent cleanup, not new input.
7. On fatal delivery failure signal native abort independently of reporting the error: Pi can continue after handler exceptions. Keep the original cause through cleanup and report it before public settlement even if abort skips the normal boundary. Never classify it as a user stop. Surface detached failures through an awaited lifecycle handler so the managed driver's extension error path sees them; an extension log alone is insufficient. Preserve the accepted crash window after a claim.

## Configuration

The daemon supplies the coordinator and automatic delegation adapter inside the existing private extension at managed Pi root launch. No separate installation, no change to `subfleet setup pi`, no delegation adapter in global extensions or delegated launches. Keep the optional Bash source configured through `managed_extensions`. Retain existing effective wait limits. No new operator toggle or required installation of the Bash extension.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

One cancellable long wait per outstanding session, with local fan-out proportional to actual delegated work. No subagent status polling. Only while parked, use one short local check interval per managed request for native queued input, not one per task. Release each observation when no work remains.

### Security

Reuse the private binding and existing grants. Never place the proof in context or diagnostics. Restrict registration adaptation to the exact reserved namespace and operation. Other servers cannot supply the private executor.

### Reliability and Observability

Keep ordinary wait history and the existing failure path. Detect missing delivery capability before accepting work. A committed delivery may survive a lost reply; no replay guarantee. Verify against the approved scenarios using the real Pi loop with controlled model responses.

## Evolution, Compatibility, and Transition

Ship a self-contained JavaScript module from Pi harness with a pinned copy embedded in Subfleet, retaining the MIT license and source revision. Verify artifact identity at update time; no adjacent checkout or package download for normal builds or launches. Pi harness uses the same source. Standalone Subfleet supplies its own instance, not a separate fallback algorithm.

Mixed operation needs an updated background-tools extension. The current join-all version cannot participate. Document the paired update and check the handshake for participating sources. A legacy extension that never advertises itself cannot be distinguished by bus discovery alone from an absent extension. No storage migration.

## Architectural Decisions

- DEC.01: Keep wait private at the Pi registration boundary. Merely hiding a tool makes it unreachable through normal Pi calls; retaining the registered executor avoids relying on a global tool execution API or another connection.
- DEC.02: Continue inside Pi, not via a second daemon prompt. This preserves ownership, stop scope and the original request.
- DEC.03: Wait for any delegated answer, not all. Copying Bash's join-all behavior would prevent work on a fast answer. Reusing the daemon's claim mechanism avoids competing readers.

- DEC.04: Include all results received by Pi at the eligible history boundary. A result arriving while the next input is being prepared can reach the following turn. Native recovery takes precedence. Do not insert temporary results into a provider-only projection or append them retroactively after the answer. Do not pause a ready continuation to synchronize with a daemon snapshot.

- DEC.05: Use the established Pi event bus to share a single RPC instance. Two independent blockers, even with separate wait-any logic, still delay each other. The interactive coordinator supports unsolicited callbacks; the RPC owner must not.
- DEC.06: Distribute one implementation in both products. Requiring a Pi harness installation violates standalone use; a third runtime package or system service adds no coordination benefit.
- DEC.07: Use live progress, not command parsing or durable wait history. Only the coordinator knows whether it actually parked. Preserve the existing delayed row, preparation and delivery precedence, both themes and terminal cleanup.

- DEC.08: The managed launch selects first-ready scheduling even for Bash-only workloads. Outside this scope preserve the existing RPC Bash end-of-run batching policy using the same lifecycle owner, without a second blocking listener. This avoids extra model turns in unrelated clients. Interactive mode is unchanged.

- DEC.09: Use one managed waiting point after native recovery decisions. A local queue check is needed because an input event precedes actual Pi acceptance. Pi 1.11.0 processed an extension command while native abort awaited idle in an isolated RPC probe. Use that channel instead of a filesystem marker. Do not issue two ordinary serialized driver requests: the first cannot complete until the handler returns. Keep pairing local to the managed interrupt, not a general concurrent transport. Other RPC clients retain their original abortable Bash join.

## Architecture Risks

- HIGH: Pi registration or executor context requirements may change. Verify the supported SDK path, including reconnects, and fail closed on mismatched readiness.
- HIGH: Duplicate owners or legacy Bash would recreate cross-source delays. Verify both load orders and both completion orders, standalone operation, and absence of an independent join in the updated extension.
- HIGH: Stale progress after interruption could mislead the user. Reject old observations and clear on terminal state, handle loss and replacement.
- HIGH: A late wait reply could retire newer work. Serialize observation changes per session and check the follow-up race.

## Trade-off/technical debt

The private tool adaptation couples the driver to Pi's extension API. It avoids reimplementing MCP conversion or duplicating Subfleet storage rules. Per-session waits create more journal entries than one fixed batch but allow new work to join without interrupting existing reads.

## Assumptions

The bound bridge permits concurrent calls and Pi's generated wait executor can be used outside a model call without fabricating a tool context. Verify both in the technical feasibility check before implementation.

## Open Questions

Validate paired distribution, cancellation, private execution, live projection and input ordering with steering in the technical solution. Isolated Pi 1.11.0 with a scripted provider accepted Steer and resumed when the handler yielded. Abort alone waited until the probe deadline at pre-settlement. In three paired trials the wake command was handled, settlement was aborted and no additional provider input was produced. Actual Subfleet driver integration, overlapping steering, late commands, and other SDK versions still require verification. No guarantee for uncoordinated legacy extensions.

## Standards Deviations

None proposed.

## References

- Subfleet `docs/mcp-contract.md`, `internal/infra/driver/pi/launch/managed_extension.js`, `submission/managed_session.go`, `submission/managed_stream.go`, `internal/usecase/status/read.go`.
- Pi SDK 1.11.0 `dist/extensions/mcp/{index,tools}.js`, `dist/core/agent-session.js`.
- Pi harness `pi-package/extensions/background-tools/{index,rpc-bash-tasks}.ts`, `pi-package/shared/background-tasks/coordinator.ts`, `LICENSE`.
- Subfleet `internal/usecase/live/service.go`, `internal/usecase/webmonitor/{tasks,stream}.go`, `web/src/components/task/TaskActivity.tsx`.
