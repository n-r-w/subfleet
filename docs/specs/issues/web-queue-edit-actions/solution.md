# ISS.25: Save and Cancel scroll out of reach during queue editing

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Replace the row’s Edit and Remove icons with compact Save and Cancel controls in the same trailing column. Give them accessible names, keyboard focus and tooltips. Keep the controls visible while the editor content scrolls. Leave the composer draft untouched.

## Constraints and alternatives

Focus the editor on entry. Preserve Enter to save, Shift+Enter for a newline and Escape to cancel. Keep validation errors visible and preserve unsaved text on rejection. Avoid a second full-width toolbar for attachments.

## Verification scenarios

- SCN.01: On a short viewport, edit a long message with multiple images. Scroll the editor to the final line and check both actions remain reachable and do not cover text.
- SCN.02: Test keyboard-only save and cancel, a rejected save and switching to the next item. Confirm the main composer never submits the edit.

## Open questions

QST.01: Which existing compact attachment control should be reused while editing?
