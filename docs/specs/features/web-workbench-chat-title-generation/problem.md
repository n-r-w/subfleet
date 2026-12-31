# Problem Statement: Automatic Chat Title Generation in Web Workbench

## Key definitions and abbreviations

- **Managed chat**: a Web Workbench conversation owned by Subfleet (`orchestrators` / `managed_chats`) and rendered as a top-level task card in the Chats sidebar and `TaskHeader`.
- **Fallback title**: the synchronous initial title produced by `Message.Title()` from the trimmed first line (up to 256 runes, or `Image` when no text is present) of the first acknowledged user prompt.
- **Manual rename**: an explicit title submitted by the operator through the task rename action (`PATCH /api/v1/web/tasks/{id}`).
- **Title provenance**: persisted classification recording whether a chat's stored title is an automatic fallback, an automatically generated title, or an explicit manual rename.

## Context

Web Workbench lists managed chats grouped by project in the Chats sidebar and shows the active chat title in `TaskHeader`. Operators frequently start chats with structured, multi-paragraph, or pasted prompts whose opening line is a heading, greeting, workflow tag, pasted command, or boilerplate preamble rather than a concise summary of the actual work.

## Observed Problem

- PRM.01: Managed chats derive their automatic title strictly from the truncated first line of the opening prompt, leaving operators with uninformative or misleading labels across the sidebar and header unless they manually rename each chat.
  - PRB.01: An operator starts a managed chat with a multi-line request whose actual subject appears below the first line (for example, opening with context, a stack trace, or an autonomous execution directive). Because `Message.Title()` slices only the first line, the sidebar shows generic boilerplate instead of the real subject, forcing the operator to open chats one by one or rename them manually. Examples: prompts starting with `"Work autonomously until verified commits..."`, `"Here is the CI failure output:"`, or pasted Markdown headings shared across multiple chats.
  - PRB.02: Operators who want better automatic titles have no opt-in way to generate concise titles in the background using a fast, cheap CLI model of their choice (and per-project naming rules) while keeping chat startup instant and ensuring manual renames can never be overwritten.

## Affected Audience

Single-developer operators managing multiple concurrent or long-lived chats in Subfleet Web Workbench.

## Evidence

- `internal/domain/chat/chat.go` (`Message.Title`) truncates strictly at the first newline and caps at 256 runes.
- `internal/repository/execution/chat.go` (`persistAttempt`) writes `r.Messages[0].Title()` to `managed_chats.title` guarded only by `title IS NULL`, with no title provenance tracking.
- `docs/specs/features/web-workbench-chat-title-generation/proposal.md` documents the need for opt-in background title generation from the complete first prompt.
- External reference inspection of `pingdotgg/t3code` (`packages/provider-core/src/server/threadTitleContext.ts`, `textGenerationPrompts.ts`, `textGenerationUtils.ts`, `apps/server/src/orchestration-v2/ThreadTitleRegenerationService.ts`) confirms the same real-world failure modes: first-line truncation noise, prompt injection when summarizing raw requests, model formatting artifacts, and silent failure drops without diagnostics.

## Impact

MEDIUM: Daily navigation friction in busy projects with many parallel chats, requiring repetitive manual renaming to distinguish similar-looking conversations.

## Current State

A newly created managed chat displays its configuration name (`"New chat"` in the UI) until its first turn is acknowledged, when `persistAttempt` writes `Message.Title()` once if `title IS NULL`. Manual rename updates `managed_chats.title` unconditionally. No background title generation, title provenance, or title-generation preferences exist.

## Desired State

Operators can opt in from Web Workbench Settings to automatically generate a clean, concise single-line title in the background from the complete first user prompt using their chosen Subfleet CLI backend, model, and prompt (with per-project prompt overrides), while preserving instant fallback titles, quiet failure recovery, and unconditional precedence of manual renames.

## Problem Boundary

Covers managed chats in Subfleet Web Workbench and their daemon-side settings, storage, and background title generation. Excludes external (unmanaged) sessions, delegated subagent sessions, manual title regeneration UI, and next-prompt composer suggestions (RM51).

## Assumptions

- Operators who enable automatic chat titles understand that one auxiliary CLI invocation runs per newly started chat that has text in its first prompt, spending tokens on the configured backend/model.

## Open Questions

None.
