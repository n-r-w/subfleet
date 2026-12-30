# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `operator`, `backend`, `orchestrator`, `subagent`, `session`, `turn`), see [docs/terms.md](../../../terms.md). Feature-specific definitions (`subscription`, `quota-capable backend`, `quota group`, `quota window`, `reset time`, `pace`) are recorded in [terms.md](terms.md).

## Context

Subfleet operators run managed chats and delegated subagents across configured Antigravity and Codex backends. Unlike a chat's context window, subscription quota is shared across all work running on the same account: a chat on one backend can delegate subagents on another, and parallel tasks draw from the same short-term and weekly pools.

An earlier feature proposal ([proposal.md](proposal.md)) and conceptual mockup ([mockup.html](mockup.html)) captured the initial intent to surface subscription quotas in Web Workbench.

## Observed Problem

- PRM.01: Operators using Web Workbench have no visibility into subscription quota headroom, burn pace, or reset times across their configured Antigravity and Codex backends, forcing manual host CLI checks or reactive recovery after mid-turn quota failures.
  - PRB.01: Before starting a chat, delegating a large task, or running concurrent sessions, an operator cannot see how much short-term and weekly quota remains on each subscription or when windows reset. Step where it breaks: Web Workbench displays per-chat context usage, connection state, and running agent counts, but provides no subscription quota telemetry. The operator must leave Web Workbench and manually run provider-specific CLI commands on the daemon host (which requires separate shell access when using Workbench remotely). Examples: Choosing whether to run a task on Antigravity or Codex when one weekly budget is nearly spent; checking how long remains until a depleted 5-hour window resets.
  - PRB.02: During active multi-agent work, an operator has no early warning that a subscription or specific model group is burning faster than its refresh cycle or approaching exhaustion. Step where it breaks: Web Workbench exposes neither an at-a-glance bottleneck signal nor a per-group breakdown (such as Antigravity `Gemini Models` versus `Claude and GPT models`), so exhaustion is noticed only when a live chat or delegated subagent fails mid-turn with a provider quota error. Examples: Antigravity's `Gemini Models` 5-hour window hits 0% while `Claude and GPT models` or Codex still has ample quota, causing avoidable failed turns and manual retries.

## Affected Audience

- Subfleet operators working in Web Workbench locally or remotely with configured Antigravity and/or Codex subscription backends.

## Evidence

- [proposal.md](proposal.md) and [mockup.html](mockup.html) document the operator need for at-a-glance quota, pace, and reset visibility in Web Workbench.
- Current Web Workbench exposes no subscription quota view, telemetry indicator, or daemon quota API; checking limits requires running provider CLI tools directly on the host.
- Standard local provider interfaces (`agy usage --json` and Codex app-server rate-limit RPCs) confirm that subscription limits are multi-window and multi-group (for example, Antigravity `Gemini Models` and `Claude and GPT models` each with `5h` and `weekly` buckets, and Codex plans with one or more rolling windows and optional credit balances), none of which are surfaced in Workbench today.

## Impact

- **HIGH (Workflow disruption and remote operability):** Operators, especially when accessing Web Workbench remotely, cannot check remaining limits or reset times without host CLI access and face avoidable mid-turn quota failures during multi-agent work.

## Current State

- Web Workbench shows per-chat context window usage, connection state, and running agent counts, but no subscription quota information.
- Operators must run provider CLI commands manually on the daemon host to inspect remaining allowances and reset schedules.

## Desired State

Operators using Web Workbench (locally or remotely) can see remaining subscription quota, burn pace, and reset times across their subscriptions at a glance and inspect per-group breakdowns directly in the interface, without manual host CLI checks or discovering exhaustion only after a turn fails.

## Problem Boundary

Covered:
- Visibility in Web Workbench into subscription quota headroom, pace, reset times, and per-group breakdowns for configured quota-capable Antigravity and Codex backends.

Not covered:
- Discovering or probing CLI binaries outside Subfleet's active backend configuration.
- Managing provider login flows, billing, or plan upgrades, or enforcing hard quota budgets or throttling in Subfleet.
- Per-chat, per-subagent, or per-session token and cost accounting (tracked separately by `RM43` and `RM47`).
- Accessing, reading, copying, mounting, or passing Antigravity authentication tokens outside standard `agy` CLI invocations.

## Assumptions

- ASM.01: Standard provider CLI and protocol interfaces (`agy` usage output and Codex app-server account/rate-limit RPCs) remain the sole authorized mechanisms for retrieving subscription quota data.
- ASM.02: Usage driven by external orchestrators or tools outside Subfleet is not directly triggered by daemon turn completions and becomes visible on subsequent refreshes or active-session provider updates.

## Open Questions

None.
