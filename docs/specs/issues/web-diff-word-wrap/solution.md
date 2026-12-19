# ISS.35: Wrap long lines in the diff viewer

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Use the installed renderer’s native `overflow: 'wrap'` option in the existing unified PatchDiff configuration. Keep line numbering and change highlighting under the renderer’s control. Do not insert hard line breaks into patch data or split one source line into multiple diff records.

## Check the containing layout

Compare the final characters of a known long line in the response and in the rendered view. Resize the pane while the diff is open. If text still clips, identify which container refuses to shrink or hides overflow. Adjust only that boundary. Inspect the independent plain-text fallback, including whitespace preservation and long tokens with no natural break points.

Prefer wrapping by default. A separate preference or a second diff renderer is unnecessary unless a concrete review workflow requires it.

## Verification scenarios

- SCN.01: Review an addition and deletion whose only difference is the final word beyond the original right edge. Both endings must be visible without horizontal scrolling.
- SCN.02: Use an indented line, a long URL and a continuous identifier. Verify continuation alignment, preserved whitespace, stable line numbers, readable gutters and no overlap with the next change.
- SCN.03: Toggle the side pane, narrow and widen the viewport, and switch between staged and unstaged patches. Wrapping must recompute without refreshing the page.
- SCN.04: Compare copied text with the original logical line. Check plain-text fallback separately. Verify visually in a browser with the actual renderer, not only a stubbed component.

## Open questions

QST.01: Does the native option handle unbroken tokens and all panel widths in the installed version, or is a targeted layout change also needed?
