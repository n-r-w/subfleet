# ISS.25: Save and Cancel scroll out of reach during queue editing

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Moved inline edit `Attach`, `Cancel`, and `Save ↵` actions into the single pinned Queue header outside the scroll container, with an auto-growing editor and no extra toolbar or nested scrollbars (`web/src/components/Queue.tsx`, `web/src/styles.css`, `web/src/workbench.css`).

## Constraints and alternatives

Focus the editor on entry. Preserve Enter to save, Shift+Enter for a newline and Escape to cancel. Keep validation errors visible and preserve unsaved text on rejection. Avoid a second full-width toolbar for attachments.

## Verification

Covered by `web/src/components/Composer.test.tsx`.
