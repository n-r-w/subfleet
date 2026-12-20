# ISS.30: Collapsed tool rows show only a name despite available content

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Updated collapsed tool previews to prioritize subject/arguments, falling back to raw text/result with newlines collapsed to spaces and clipping via CSS ellipsis (`web/src/components/History.tsx`, `TranscriptView.tsx`, `web/src/utils/format.ts`).

## Constraints and alternatives

Collapse whitespace only in the preview. Truncate to the available width with an ellipsis, keeping state, copy and timestamp visible. Retain the call subject across result updates. Avoid formatting an entire large result just to show its beginning.

## Verification

Covered by `web/src/components/History.test.tsx`, `TranscriptView.test.tsx`, and `web/src/utils/format.test.ts`.
