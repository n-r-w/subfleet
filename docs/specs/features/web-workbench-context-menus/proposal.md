# RM44 Proposal: Web Workbench Right-Click Context Menus

## Overview

Add right-click (`contextmenu`) support across Web Workbench surfaces that already expose row-level overflow (`⋮`) menus so desktop mouse operators can invoke item actions directly from anywhere on a row instead of targeting a small trailing button.

## Initial Scope

1. **Sidebar project headers:** Open the project lifecycle menu via right-click on the project header row, sharing the same actions and lazy summary query as the `⋮` button.
2. **Sidebar chat cards:** Open the chat lifecycle menu via right-click anywhere on a chat card (where `⋮` is hover-revealed on desktop).
3. **File browser rows:** Open the file and directory reference menu via right-click on rows in the right-inspector file browser.
4. **UI guidelines update:** Document right-click context menu conventions in `docs/guidelines/ui-controls-and-navigation.md`.

## Design Notes and Constraints

- **Keep `⋮` buttons:** Right-click is a desktop mouse accelerator; keep existing `⋮` triggers for discoverability, keyboard navigation, and touch devices.
- **Preserve native browser context menus where expected:** Do not intercept `contextmenu` on selectable text (chat messages, code blocks, diffs, inputs) or standard `<a href>` links (such as transcript file references and Workspace board cards) where native copy, paste, or "Open link in new tab" actions apply.
- **Secondary popover anchoring:** Chat card actions that open follow-up popovers (such as work-stage selection and delete confirmation) need predictable anchoring when triggered via right-click away from the trailing `⋮` button.
- **Live-reorder stability:** Extend pointer-down list freezing in the sidebar (`useFrozenWhilePressed`) to cover secondary-button presses so live updates do not shift rows between right-click press and menu open.

## Open Questions

- Should the project header right-click menu include "New chat" alongside the lifecycle actions currently inside `⋮`?
- Should right-click menus also cover additional surfaces (for example, queued messages, changed-file rows, or Workspace board cards without breaking native link navigation)?
- Formal requirements (`problem.md`, `terms.md`, `prd.md`, `solution.md`) have not yet been authored.
