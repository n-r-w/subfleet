# ISS.36: Make the history scrollbar blend into the chat

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Inspect the actual scrolling element in the rendered timeline, not just the surrounding history panel. Check whether the visible strip comes from the native track, a gutter or the container background. Compare the computed styling with the composer and selection lists.

Reuse the existing scrollbar color token and transparent track on the timeline scroller. Prefer native CSS scrollbar properties. Where supported, round the thumb and leave a small visual inset at its ends without adding empty space to the message list. Keep the thumb distinguishable from the background and provide hover feedback.

## Constraints and alternatives

Retain native scroll, drag, keyboard and accessibility behavior. Do not mask the edges with overlays, change the virtual list’s height or hide the scrollbar. Respect system settings such as forced colors. Check adjacent panes for consistency before extending any shared rule beyond the reported view.

## Verification scenarios

- SCN.01: Recreate the dark screenshot with Changes open. Inspect the header and composer boundaries at the top, middle and bottom of a long history. No contrasting strip should end abruptly at either boundary.
- SCN.02: Compare light and dark themes with persistent and overlay scrollbars where available. Confirm that the thumb remains visible and usable, and that no track appears when content fits.
- SCN.03: Drag to both ends, use the keyboard and select Latest. Check the first and last messages remain fully reachable and that opening or closing the side pane does not cover the scrollbar.

## Open questions

QST.01: Is a transparent native track sufficient on the affected platform, or is an additional browser-specific thumb style necessary?
