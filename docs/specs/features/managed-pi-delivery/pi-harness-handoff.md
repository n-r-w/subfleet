# Background continuation: Pi harness contract for Subfleet

## Scope and Companion Contracts

- Consumer: Subfleet's managed Pi extension using the Pi harness RPC coordinator.
- Companion contract files: none. This describes the planned in-process behavior, not a released package.
- Out of scope: interactive Pi, delegated callers, global setup and the daemon's subagent authorization and storage.

## Business Context

One user request may span several model turns. Background commands and delegated tasks can finish in any order. Waiting for all sources before resuming would prevent the orchestrator from using early answers.

## Summary of Changes

One shared RPC coordinator exposes first-ready scheduling for managed chats, request cancellation and live progress. Its standalone distribution works without installing Pi harness. The optional background Bash source joins the same session owner.

## Contract and Behavioral Changes

### Session attachment and work

- **Contract:** Synchronous Pi extension event-bus discovery returns one versioned session controller, independent of load order. Managed attachment selects first-ready scheduling. A registration takes a source category (`command` or `subagent`), a source-local string key, cancellation and cleanup hooks. The returned work handle accepts one terminal publication of a Pi custom-message draft, silent retirement or fatal delivery failure.
- **Access and invocation requirements:** Trusted extensions in the same RPC session. No credentials are exchanged. Registration is scoped to the current user request.
- **Business logic and observable behavior:** One pending item per category and key. Completion frees the key without overwriting an earlier ready result. An ordinary failed task is a result, not a delivery failure. The first ready result permits continuation at a safe history boundary; other unfinished items stay active. Native recovery takes precedence. An accepted Steer releases waiting without cancelling tasks. No run starts after settlement.

### Progress and cancellation

- **Contract:** Subscription emits an initial snapshot and updates with `waiting` (boolean), `commands` and `subagents` (nonnegative counts), and returns an unsubscribe operation. Host cancellation wakes the current wait and closes outstanding work for the request.
- **Access and invocation requirements:** Same session. Repeated cancellation is harmless. Before stopping, replacing, or closing a parked managed Pi session, the host must send native `abort` followed by the private wake command without waiting for the abort acknowledgement. Pi 1.10 and 1.11 can wait for idle before shutdown; the wake command cancels the parked coordinator so the request can drain.
- **Business logic and observable behavior:** Waiting is true only while suspended for a result. Counts exclude ready items. Cancellation suppresses late input and initiates shell termination, not a blanket stop of delegated work. A terminal model failure cancels unfinished commands; a retry does not.

## Errors and Edge Cases

An incompatible advertised controller fails attachment. A fatal delivery failure ends the request with its cause. Silent retirement and timeouts do not request inference. A late publication from a closed request is ignored. No cross-request replay is promised.

## Compatibility

Mixed operation requires a participating background-tools release. An older independent Bash join can still delay results. Non-managed RPC Bash retains its end-of-run batching behavior.

## Open Questions

None for observable behavior.
