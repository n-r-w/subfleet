# ISS.29: Thinking previews expose Markdown delimiters and flatten line boundaries

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Rendered collapsed thinking previews with inline emphasis, collapsed newlines to spaces, and clipped via CSS ellipsis (no "first meaningful line" heuristic); expanded thinking preserves line breaks and inline formatting (`web/src/components/Thinking.tsx`, `TranscriptEntryBody.tsx`, `web/src/utils/format.ts`). Also suppressed internal `event_kind` leakage on empty thinking entries (`EXT.01`).

## Constraints and alternatives

Keep expanded content readable without changing copied text. Avoid removing Markdown characters with a blanket replacement: filenames, code and literal asterisks must survive. Do not introduce nested interactive controls in disclosure triggers.

## Verification

Covered by `web/src/components/History.test.tsx`, `TranscriptView.test.tsx`, and `web/src/utils/format.test.ts`.
