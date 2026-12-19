# ISS.28: Flat thinking rows shift icons, text and timestamps

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Use the same row geometry for flat and expandable content: disclosure slot, icon, flexible preview and time. Reserve the disclosure width without adding an inert focusable button. Apply outer padding once.

## Constraints and alternatives

Keep the time column fixed while the preview truncates. Compare transcript rows before reusing presentation rules across views. Avoid a per-icon pixel offset that breaks at other zoom levels.

## Verification scenarios

- SCN.01: Render tool, flat thought, expandable thought and tool together. Compare column positions before and after toggling details; the timestamp endpoints should coincide.
- SCN.02: Repeat with a long path, a failed tool, zoom and a narrow panel. Verify no horizontal overflow or clickable arrow on a flat thought.

## Open questions

QST.01: Which transcript rows represent the same nesting level as the managed activity rows?
