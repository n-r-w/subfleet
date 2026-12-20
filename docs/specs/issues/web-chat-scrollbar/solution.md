# ISS.36: Make the history scrollbar blend into the chat

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Scoped transparent scrollbar track styling to the `.sf-timeline` scroller in `web/src/styles.css` so the track blends seamlessly into the chat background while preserving native scroll behavior.

## Constraints and alternatives

Retain native scroll, drag, keyboard and accessibility behavior. Do not mask the edges with overlays, change the virtual list’s height or hide the scrollbar. Respect system settings such as forced colors. Check adjacent panes for consistency before extending any shared rule beyond the reported view.

## Verification

Verified visually via headless Chromium inspection.
