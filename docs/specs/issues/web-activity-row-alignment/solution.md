# ISS.28: Flat thinking rows shift icons, text and timestamps

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Aligned flat and expandable activity rows along identical disclosure, icon, preview, and timestamp axes (`web/src/components/History.tsx`, `TranscriptView.tsx`, `TaskActivity.tsx`, `Thinking.tsx`, `web/src/workbench.css`).

## Constraints and alternatives

Keep the time column fixed while the preview truncates. Compare transcript rows before reusing presentation rules across views. Avoid a per-icon pixel offset that breaks at other zoom levels.

## Verification

Covered by `web/src/components/History.test.tsx` and `TranscriptView.test.tsx`.
