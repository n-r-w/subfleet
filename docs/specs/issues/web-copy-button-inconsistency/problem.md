# Problem Statement

**ISS.12 — Fixed.**

## Key definitions and abbreviations

- **Chat history view (`History`):** The main Web Workbench conversation timeline (`web/src/components/History.tsx`) showing operator prompts and assistant answers.
- **Subagent transcript view (`TranscriptView`):** The collapsible entry list (`web/src/components/TranscriptView.tsx`) used when inspecting a subagent session transcript.

## Context

Both the main chat timeline and the subagent transcript view share `CopyButton` (`web/src/components/CopyButton.tsx`) to copy prompts, answers, and other entries. However, the two views were built at different stages (`RM09` vs `RM12`) and present the copy control differently.

## Observed Problem

- PRM.01: The copy button behaves and appears inconsistently between the main chat timeline and subagent transcripts, hurting discoverability and visual consistency.
  - PRB.01: In the main chat (`History.tsx`), the copy button is always visible next to the timestamp (muted at rest, highlighted on hover; placed in the prompt meta row and answer footer), and the timestamp stays visible.
  - PRB.02: In a subagent transcript (`TranscriptView.tsx`), the copy button is hidden by default (`opacity: 0; pointer-events: none`), positioned absolutely on top of the entry timestamp in the collapsible header, and only appears on hover (while hiding the timestamp) or when expanded on touch devices.

## Affected Audience

Operators switching between the main chat and subagent session transcripts in the Web UI.

## Evidence

- In [History.tsx](../../../../web/src/components/History.tsx#L172-L203) and [workbench.css](../../../../web/src/workbench.css#L469-L476), `.sf-message-meta .sf-message-copy` and `.sf-message-foot .sf-message-copy` render inline beside `<time>` with `opacity: 0.7` (and `1` on hover/focus) without hiding the timestamp.
- In [TranscriptView.tsx](../../../../web/src/components/TranscriptView.tsx#L230-L233) and [styles.css](../../../../web/src/styles.css#L1171-L1200), `.sf-entry-time .sf-message-copy.ant-btn` is positioned absolutely (`right: 0`), hidden by default (`opacity: 0; pointer-events: none`), and fades out `.sf-entry-time > time` on hover/focus.

## Impact

LOW. Operators cannot immediately tell whether a transcript entry is copyable without hovering, and the copy action feels inconsistent across two adjacent message views in the same application.

## Current State

Main chat messages show a persistently visible copy button beside the timestamp, whereas subagent transcript entries hide the copy button until hover and overlay it on top of the timestamp.

## Desired State

Copy buttons across the main chat and subagent transcript views follow a single consistent pattern: visibly rendered at a muted opacity next to the timestamp (highlighted on hover/focus) without hiding or overlapping the timestamp, and with consistent placement relative to the message/entry chrome.

## Problem Boundary

This issue covers copy button placement, visibility, and styling consistency between `History.tsx` / `workbench.css` and `TranscriptView.tsx` / `styles.css`. Clipboard behavior and manual-copy fallback inside `CopyButton.tsx` are out of scope.
