# ISS.35: Wrap long lines in the diff viewer

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Enabled native `overflow: 'wrap'` on `@pierre/diffs` `PatchDiff` in `web/src/components/Changes.tsx` so long lines wrap cleanly without altering patch records or line numbering.

## Check the containing layout

Compare the final characters of a known long line in the response and in the rendered view. Resize the pane while the diff is open. If text still clips, identify which container refuses to shrink or hides overflow. Adjust only that boundary. Inspect the independent plain-text fallback, including whitespace preservation and long tokens with no natural break points.

Prefer wrapping by default. A separate preference or a second diff renderer is unnecessary unless a concrete review workflow requires it.

## Verification

Verified via `web/src/components/Workbench.test.tsx` and headless Chromium inspection.
