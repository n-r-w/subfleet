# ISS.53: Tool names, queries and recorded inputs in chat history

## Key definitions and abbreviations

See [issue terms](terms.md).

## Context

Operators scan collapsed activity groups to see what an agent did, then open a call to inspect its inputs and outcome.

## Observed Problem

- PRM.01: Operators cannot quickly distinguish the operation from its target.
  - PRB.01: In a group containing three web searches, each quoted query appears as a separate tool with count one. The long labels crowd out the rest of the summary.
  - PRB.02: In individual rows, the query appears first with escaped quotes and an “on Web” suffix, then again with ordinary quotes. It is unclear which characters were part of the search.
- PRM.02: An operator investigating a tool call can see inputs different from those supplied.
  - PRB.03: When a third-party tool uses an argument such as `command_line`, history can show it as `command`. If both names occur, one value can be missing.

## Affected Audience

Operators reviewing managed chats and delegated sessions, especially repeated calls and failed operations.

## Evidence

- The reported Web Workbench capture shows `fetch/fetch (3)`, `execute (3)` and separate query labels. One label starts with `"\"knights-analytics/hugot\" rerank`; the adjacent preview starts with `"knights-analytics/hugot" rerank`.
- PRB.03 is a static finding, not a reported production incident. See [argument handling at the reviewed revision](../../../../internal/infra/antigravity/mcptool/call.go) (`UnwrapLazy`, `NormalizeArgs`, `promoteKey`; reviewed at `ce13024d`).

## Impact

MEDIUM. Summaries obscure repeated work and recorded inputs can mislead diagnosis. There is no evidence that Subfleet changed the actual executed query or command.

## Current State

Some operations already have a stable name and a separate target. Others appear under a description of a single invocation. The recorded argument names are not always those of the invoked tool.

## Desired State

As an operator, I can identify repeated operations at a glance and inspect what each call actually received, even when the exact tool name is unknown.

## Problem Boundary

Tool calls, their updates and results in live and persisted history. Ordinary message text and the behavior of the tools themselves are not at issue.

## Assumptions

The capture does not establish a backend version, wire format or exact native tool name. The frequency of conflicting argument names is unknown.

## Open Questions

No missing fact prevents describing the problem. The [requirements](prd.md#open-questions) distinguish the observed symptom from a backend-specific reproduction.
