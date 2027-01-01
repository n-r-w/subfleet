# Problem Statement

## Key definitions and abbreviations

- **Global Search:** the Web Workbench search overlay that searches conversation history across the current chat, a project, project groups, or all projects.
- **Exact mode (`Exact`):** the Global Search toggle that requests literal case-insensitive substring matching instead of default ranked full-text or hybrid search.

## Context

Operators use Global Search in Web Workbench to locate past messages, identifiers, error strings, or phrases across accumulated chats and delegated subagent sessions. Default ranked search works at interactive speed on accumulated local history, and operators turn on `Exact` when they need verbatim substring matches.

## Observed Problem

- PRM.01: Turning on `Exact` in Global Search makes interactive search appear stalled for operators with large accumulated local histories, preventing them from completing literal lookups across projects or chats.
  - PRB.01: Open Global Search over accumulated local history, enter a query, and enable `Exact`. The overlay remains in a loading state for 15 seconds or longer without returning results, whereas running the same lookup without `Exact` returns at tolerable interactive speed.

## Affected Audience

Web Workbench operators who use Global Search with `Exact` enabled after accumulating substantial local chat and subagent history.

## Evidence

Observed during interactive Web Workbench use on an accumulated local history (~2.4 GB durable history across ~1.67k chats and delegated sessions): enabling `Exact` in Global Search left the search unanswered after ~15 seconds of waiting, while disabling `Exact` returned at usable interactive speed.

## Impact

HIGH. Exact substring search across history becomes practically unusable on mature local histories, forcing operators to fall back to approximate ranked search or abandon cross-chat literal lookups. No data loss or corruption occurs.

## Current State

Global Search without `Exact` returns results at interactive latency. Enabling `Exact` causes queries (especially across `All projects` or when few or no recent matches exist) to wait 15+ seconds without completing within interactive expectations.

## Desired State

Global Search with `Exact` returns exact case-insensitive substring results at interactive speed on mature multi-gigabyte local histories, both for default `Messages` searches and when auxiliary categories (`Thinking`, `Tool calls`, `Tool output`) are enabled.

## Problem Boundary

Covers interactive Global Search with `Exact` enabled (and any shared literal-fallback path used by cross-conversation search) across all supported scopes, content categories, and time filters. Single-conversation `In-Chat Find` and agent single-conversation tools (`memory_get`, `memory_scan`, `memory_sketch`) are outside the reported interactive Global Search symptom, although shared read-path bottlenecks may affect them as well.

## Assumptions

- Local developer histories naturally grow to thousands of conversations and gigabytes of recorded tool output over normal long-term usage.

## Open Questions

No open questions at the problem level; solution trade-offs and open design choices are tracked in [analysis.md](analysis.md).
