# ISS.26: Scrolling hides queue controls and obscures message boundaries

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Keep the header outside the scrolling list. Use the existing count badge beside Queue, not a dot-separated number. Show a meaningful paused reason separately when needed. Keep any queue-wide action in the header.

## Constraints and alternatives

Separate items with thin dividers and consistent padding. Align each action column with its own message, not between adjacent screenshots. Bound list height without obscuring the composer or forcing horizontal scrolling.

## Verification scenarios

- SCN.01: Compare one, three and ten mixed text/image messages. Scroll from first to last and verify stable header, correct count, visible boundaries and no overlap with the composer.
- SCN.02: Edit, remove and append while scrolled. Check the visible message stays identifiable, the count updates, and the empty queue leaves no blank panel.

## Open questions

QST.01: Should a count of one be hidden as in other lists, or remain visible for the queue?
