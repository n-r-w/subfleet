# ISS.26: Scrolling hides queue controls and obscures message boundaries

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Pinned the Queue header, recovery `Resume`, and overflow diagnostic banner outside a single scrolling message list with clear item boundaries (`web/src/components/Queue.tsx`, `web/src/styles.css`, `web/src/workbench.css`).

## Constraints and alternatives

Separate items with thin dividers and consistent padding. Align each action column with its own message, not between adjacent screenshots. Bound list height without obscuring the composer or forcing horizontal scrolling.

## Verification

Covered by `web/src/components/Composer.test.tsx`.
