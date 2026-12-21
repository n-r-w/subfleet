# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Wait Handling glossary](../workbench-headers-and-wait-handling/terms.md).

- **Configured wait limit**: Optional positive integer limit in seconds (`max_wait_seconds`) configured for a delegated role (`agents.<name>`) or managed orchestrator launch profile (`orchestrator.managed.<name>`).
- **Effective wait policy**: Combined `default` and optional `maximum` wait duration applied to a specific MCP caller on `tools/list` and `subagent_wait`.
- **Prompt cache TTL**: Idle duration after which an LLM provider evicts a conversation's cached prompt prefix, causing the next turn to pay full uncached input token pricing.

## Context

In Subfleet, both managed Workbench orchestrators and delegated subagents with nested delegation rights call `subagent_wait` to wait for child subagents to settle. Many LLM providers maintain prompt KV caches with short idle lifetimes (for example, 5 minutes). When a calling agent stays blocked inside `subagent_wait` longer than its model's prompt cache TTL, the cached conversation prefix expires before the wait completes, and the next turn after waking up re-sends the entire context at full uncached input pricing.

Because different roles and managed Workbench profiles run on different models and providers with different cache TTLs, a single global default (`1800s`) or a driver-only protocol ceiling (`3540s` on Codex and Pi, `150s` on Antigravity ACP) cannot protect models whose prompt cache expires sooner.

## Observed Problem

- **PRM.01**: Operators cannot configure a maximum `subagent_wait` duration per delegated role (`agents.<name>`) or managed orchestrator profile (`orchestrator.managed.<name>`), causing calling agents backed by models with short prompt cache TTLs to remain idle inside `subagent_wait` past cache expiration and repeatedly pay full uncached context cost.
  - **PRB.01**: Delegated role waiting past its model's prompt cache TTL. A delegated subagent (for example, `coder`) launches a child subagent and calls `subagent_wait`. Because delegated sessions always receive `default: 1800` with no `maximum` in `tools/list` and server validation, the model either omits `timeout_seconds` or selects a long wait (10-30 minutes), misses its provider's prompt cache on wakeup, and pays full uncached input token cost for its entire context.
  - **PRB.02**: Managed Workbench orchestrator on a long-timeout backend waiting past its model's prompt cache TTL. A managed chat launched on Codex, Pi, or a generic ACP backend advertises `default: 1800` with either `maximum: 3540` or no maximum. Even when that managed profile uses a model with a 5-minute prompt cache TTL, the operator has no configuration setting to tighten its wait cap below the driver's technical limit, causing repeated cache evictions during delegated work.

## Affected Audience

- Operators configuring delegated roles (`agents.<name>`) and managed Workbench orchestrator profiles (`orchestrator.managed.<name>`) backed by models with short prompt cache TTLs.
- Delegated subagents with nested delegation grants and managed Workbench orchestrators calling `subagent_wait`.

## Evidence

- [docs/specs/features/workbench-headers-and-wait-handling/prd.md](../workbench-headers-and-wait-handling/prd.md) and [docs/mcp-contract.md](../../../mcp-contract.md) define `subagent_wait` with a fixed `1800s` default and hardcoded per-driver host limits (`150s` for Antigravity ACP, `3540s` for Codex and Pi, unbounded elsewhere) applied only to managed orchestrators.
- [docs/examples/config.full.yaml](../../../examples/config.full.yaml) and `internal/config/` expose no wait-timeout setting on `agents.<name>` or `orchestrator.managed.<name>`.

## Impact

- **HIGH (Token cost)**: Repeated full-context prompt cache misses during long-running delegated turns can multiply input token expenditure several-fold on models with short prompt cache TTLs.
- **MEDIUM (Operational reliability)**: Prompt-only instructions asking a model to pass a smaller `timeout_seconds` are soft guidance that models routinely ignore or forget unless backed by per-caller MCP schema bounds (`default` and `maximum`) and server-side rejection.

## Current State

- `subagent_wait` defaults to `1800s` whenever no tighter host wait limit applies.
- Hardcoded driver wait limits (`150s` on Antigravity ACP, `3540s` on Codex and Pi) apply only to managed Workbench orchestrators.
- Delegated roles (`agents.<name>`) always advertise `default: 1800` and no `maximum`, and accept any positive `timeout_seconds`.
- Managed orchestrator profiles (`orchestrator.managed.<name>`) cannot tighten their wait limit below the underlying driver's ceiling.

## Desired State

Operators can optionally declare a maximum `subagent_wait` duration on individual delegated roles (`agents.<name>`) and managed orchestrator profiles (`orchestrator.managed.<name>`), so every MCP caller belonging to that role or profile automatically sees and enforces its own tighter `default` and `maximum` wait timeout without exceeding any driver-imposed safety ceiling.

## Problem Boundary

- Covers Subfleet-launched callers whose role or launch profile is owned by Subfleet: delegated roles (`agents.<name>`) and managed Workbench orchestrator profiles (`orchestrator.managed.<name>`).
- Excludes external (unmanaged) orchestrators connecting directly to `subfleet mcp`, where Subfleet does not own caller launch profiles and distinguishing external callers would require out-of-band workarounds.
- Excludes changing provider cache policies, adding synthetic LLM keep-alive pings outside normal tool turns, or allowing configuration to exceed a driver's technical MCP timeout ceiling.

## Assumptions

- Operators set configured wait limits with enough headroom below their provider's prompt cache TTL to absorb model generation and tool round-trip latency (for example, `240s` for a 5-minute TTL).
- When `subagent_wait` returns on timeout, the calling agent resumes promptly (for example, issuing the next `subagent_wait`), keeping its provider prompt cache warm.

## Open Questions

No open questions.
