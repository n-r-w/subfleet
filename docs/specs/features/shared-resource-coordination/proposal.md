# RM71 Proposal: Shared Host Resource Coordination for Concurrent Agents

## Overview

Multiple concurrent agents connected to a single Subfleet daemon (managed chats, delegated subagents, and external standalone MCP clients) run on the same machine and contend for shared host resources. Common collision points include exclusive UI testing tools (such as Playwright), fixed OS ports for dev servers, shared local databases or Docker stacks, and heavy CPU/memory workloads (parallel builds and test suites).

Today agents have no shared mechanism to declare that a resource is in use, check contention, or coordinate turns. Unsolicited push notifications broadcast to all active agents are unsuitable because they add noise to sessions that do not use those resources. Instead, coordination should be explicit and opt-in through pull-based MCP tools managed by the daemon.

## Proposed Design Direction

- **Operator-configured resource catalog (`config.yaml`):** Define resources with names, human-readable descriptions for agents, capacity limits, and safety timeouts. Exposing configured names and descriptions prevents naming mismatches across agents (such as `playwright` vs `browser` vs `ui-tests`), and coordination tools can be omitted from `tools/list` when no resources are configured.
- **Unified mutex and semaphore model (`capacity`):**
  - `capacity: 1` acts as an exclusive lock (for example, `playwright` or `local_db`).
  - `capacity: N` bounds concurrency for continuous or fuzzy resources such as CPU and memory (for example, `heavy_compute` with `capacity: 2`) instead of relying on fragile core or RAM accounting by agents.
- **Keyed resources and scope (candidate extension):** Support parameterized resource templates where concrete instances are not enumerated upfront (for example, `port` keyed by `8080` for projects bound to fixed ports), and distinguish `global` host-wide resources from `project`-scoped resources so unrelated projects do not unnecessarily block each other.
- **FIFO queuing with prompt-cache-safe wait timeouts:** Contending callers wait in FIFO order without busy-polling. Wait calls use an operator-configured finite timeout (rather than unbounded agent-chosen waits) so waiting agents do not stall past LLM prompt cache TTLs and incur avoidable re-caching costs.
- **Two candidate acquire/wait flows:**
  - *Bounded blocking `acquire` (with optional non-blocking try mode):* `acquire` waits up to the configured wait timeout; if acquired in time, it returns a lease ID in one call. If still busy on timeout, it returns a queue ticket (held for a short grace window) and brief holder context so the caller can continue waiting via `wait` (refreshing its prompt cache), cancel, or do other work.
  - *Always two-step `acquire` + `wait`:* Non-blocking `acquire` returns either a lease ID or a queue ticket, and a separate bounded `wait` tool waits for acquisition.
- **Safety TTL and session-lifecycle auto-release:** Every lease has a configurable maximum hold duration (safety TTL) to recover from forgotten releases or failures. In addition, Subfleet tracks managed chat and delegated subagent lifecycles and can release leases immediately on stop, failure, or turn completion rather than stalling queued callers until TTL expiry; external MCP clients rely on TTL plus connection-drop cleanup with a reconnect grace window.
- **Session-bound ownership and idempotency:** Bind lease ownership automatically to the caller's MCP session/connection without requiring `orchestrator_token` or `init` (matching `memory_*` tools), because leaf subagents are primary consumers of build, test, and browser resources. Re-acquiring a resource already held by the same owner should be idempotent to prevent self-deadlock after retries or context compaction.
- **Operator visibility (optional scope):** Expose active leases and waiter queues through the Operator API (and potentially Web Workbench with manual force-release for stuck claims).

## Open Questions

- **Resource model:** Should v1 support named pools plus keyed templates (such as `port:<N>`) and `global`/`project` scoping, named pools only, or free-form agent-supplied keys?
- **Acquire and wait contract:** Should `acquire` block up to the configured wait timeout (returning a ticket only on timeout) or stay non-blocking with a mandatory separate `wait` call? What grace window and explicit cancel behavior should apply to queued tickets?
- **Lifecycle auto-release boundary:** Should leases auto-release on normal turn completion for both delegated subagents and managed chats, for delegated subagents only (preserving leases across interactive user turns in main chats), or only on explicit `release`, stop/failure, and TTL?
- **Lease renewal:** Should callers be able to explicitly renew/extend an active lease for legitimately long tasks, or are per-resource TTLs combined with lifecycle auto-release sufficient?
- **Priority scenarios and UI scope:** Which concrete host collisions are highest priority for v1, and should Web Workbench visibility and force-release land in v1 or as a follow-up?
- Formal specifications (`problem.md`, `terms.md`, `prd.md`, `solution.md`) have not yet been authored.
