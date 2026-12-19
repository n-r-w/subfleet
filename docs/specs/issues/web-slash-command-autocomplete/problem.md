# Problem Statement

**ISS.17 — Fixed.**

## Key definitions and abbreviations

- **Slash-command autocomplete:** The popup triggered by typing `/` in the Web Workbench composer (`DraftEditor.tsx`) listing built-in Subfleet actions (`/new`, `/workflow`, `/stop`) and commands advertised by the active backend.

## Context

When operators type `/` in Web Workbench, `DraftEditor.tsx` previously passed `{ label: c.name, detail: c.source }` directly to CodeMirror's default fuzzy autocomplete matcher.

## Observed Problem

- PRM.01: Slash-command suggestions leak internal source labels onto every row and order matches inconsistently.
  - PRB.01: In Antigravity ACP sessions, every row renders a redundant italic `ACP` suffix (`/ui-ux ACP`, `/squirrel ACP`, `/llm-instructions ACP`). In Pi sessions, built-in rows similarly render a redundant `Subfleet` suffix (`/new Subfleet`, `/stop Subfleet`, `/workflow Subfleet`), and extension commands expose `extension`.
  - PRB.02: Typing `/ui` relies on CodeMirror's default fuzzy matcher, which ranks loose subsequence hits like `/llm-instructions` above contiguous substring hits like `/antigravity-guide`.

## Affected Audience

Operators invoking slash commands in Web Workbench across ACP, Pi, and Codex managed chats.

## Evidence

- Operator screenshots from Antigravity ACP (`/ui-ux ACP`, `/squirrel ACP`, `/llm-instructions ACP`, `/antigravity-guide ACP`) and Pi (`/new Subfleet`, `/stop Subfleet`, `/workflow Subfleet`).
- `DraftEditor.tsx` previously mapped `commands` with `detail: c.source` and omitted custom ranking (`filter: false`).

## Impact

MEDIUM. Redundant internal tags add visual noise to every suggestion row, and loose fuzzy ranking buries exact/prefix/substring commands.

## Current State

Internal `source` tags (`ACP`, `Subfleet`, `extension`) are shown on every slash-command row, and matches use CodeMirror's default fuzzy ordering.

## Desired State

Slash-command autocomplete omits internal backend/protocol `source` tags (showing concise human hints only for built-in Subfleet actions `/new`, `/workflow`, `/stop`) and ranks matches deterministically: exact -> prefix -> word-boundary -> contiguous substring -> lower-priority fuzzy fallback, with matched characters highlighted.

## Problem Boundary

This issue covers slash-command ranking, display metadata, and tooltip styling in `web/src/components/commands.ts`, `DraftEditor.tsx`, `styles.css`, and frontend tests.

## Open Questions

No open questions.
