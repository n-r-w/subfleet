# Problem Statement

## Key definitions and abbreviations

See [managed Pi background work terms](terms.md).

## Context

A Workbench user asks the managed Pi orchestrator to delegate part of a task and continue independent work.

## Observed Problem

- PRM.01: Subfleet accepts background work but the model must explicitly call `subagent_wait` to obtain results. If the model finishes its own work without calling it, the chat can return to idle while required answers remain unread.
  - PRB.01: A review finishes after the orchestrator's own analysis. The user can receive an answer without the review and must prompt the orchestrator again to use it.
- PRM.02: The user cannot reliably distinguish active work from waiting for background commands.
  - PRB.02: While a command is still running, the chat can show the same working status whether the orchestrator is processing input or waiting for the command.

## Affected Audience

Users of managed Pi chats in Workbench.

## Evidence

The [delegation contract](../../../mcp-contract.md) separates acceptance, status and answer retrieval. Workbench's `chatProgress` in `web/src/components/task/TaskActivity.tsx` uses the outstanding wait flag for its waiting label.

## Impact

High for delegated work: the answer can omit a requested contribution. Unclear progress also makes it harder to decide whether to intervene.

## Current State

Background commands and delegated tasks have different delivery behavior. A live subagent does not by itself cause Pi to resume.

## Desired State

As a Workbench user, I can let the orchestrator finish delegated work without prompting it again, see when it is waiting and redirect or stop it.

## Problem Boundary

Managed Pi chats only. Other clients and subagents acting as callers are outside this problem.

## Assumptions

No frequency estimate is available.

## Open Questions

None.
