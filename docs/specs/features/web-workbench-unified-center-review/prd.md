# Idea: Web Workbench Unified Center Stage and Diff Review

## Definitions

See [terms.md](terms.md), [`docs/terms.md`](../../../terms.md), and [`docs/specs/features/web-workbench-project-workspace/terms.md`](../web-workbench-project-workspace/terms.md).

## Context and Problem

See [problem.md](problem.md).

## Goal

Eliminate blocking right-side drawers across Web Workbench by rendering all inspection surfaces (Diff View, File Viewer from `Files` and conversation links, Hosted Review PR/MR forms, and Subagent Detail) in one unified center stage alongside a live right Inspector, while upgrading diff review with side-by-side comparison, toggleable line wrapping, on-demand expansion of unmodified context, file-position paging, standalone tab opening, and an unambiguous path-copy menu.

## Affected Scenarios

- Reviewing staged, unstaged, committed, or single-commit Git changes side by side in Chat View, Project View, or a dedicated standalone browser tab, expanding surrounding unmodified lines on demand, and toggling between wrapped lines and horizontal scrolling.
- Stepping across changed or project files directly from the right `Changes` or `Files` tree without closing overlays, switching the right Inspector to `Terminal` to run verification commands beside an open diff or file, and temporarily expanding the terminal to full workspace width for wide output or interactive CLI tools before returning to the open view.
- Following single or nested file links from a chat or subagent transcript, returning step by step with `←` Back or dismissing the viewer stack with `×` Close, and expanding wide diffs or previews into full-width focus mode on demand.
- Drafting and submitting a hosted pull or merge request in the center stage while keeping the right `Changes` panel visible to check branch state and committed files.
- Copying relative or absolute file paths (or selected line references) from Diff View and File Viewer headers using an immediately recognizable copy-path control.

## Scope and Non-Scope

### In Scope

- Replacing all right-side sliding inspection drawers across Chat View, External Sessions, and Project View with one unified center stage inside the central workspace pane (preserving underlying chat/overview scroll position and unsent drafts).
- Preserving the active center inspection view across right Inspector tab switches (`Activity`, `Changes`, `Files`, `Terminal`).
- Standardizing inspection header navigation (`←` Back at depth 1, simultaneous `←` Back and `×` Close at nested depth > 1, layered `Escape` dismissal) and adding full-width focus mode (`Expand to full width` / `Restore width`) for Diff View, File Viewer, and the embedded `Terminal`.
- Centering and width-bounding the Hosted Review (PR/MR) form inside the center stage across both Chat View and Project View.
- Upgrading Diff View with `Split | Unified` mode switching (desktop default `Split` with automatic `Unified` fallback on narrow viewing areas), toggleable `Word wrap` vs. horizontal scrolling (default `Wrap`), on-demand lazy expansion of unmodified context lines (above first hunk, between hunks, trailing lines after final hunk, and expand/collapse entire file), file position counter (`<current>/<total>`) with `[` / `]` keyboard stepping, and `Open in new tab` standalone diff route with a collapsible right-side `Changes` list.
- Replacing the bare `./` and `/` path-copy controls in Diff View and File Viewer headers (center stage and standalone tabs) with one compact path-copy menu button.
- Updating Web Workbench UI guidelines to document the drawer-free center stage, diff controls, standalone diff tab, and path-copy menu.

### Out of Scope

- Inline code editing inside Diff View or File Viewer.
- Duplicating `Stage` / `Unstage` buttons inside the Diff View header (the right `Changes` panel stays live beside the diff).
- Replacing the Workspace Board overlay, Global Search overlay, or modal dialogs (`New chat`, `Settings`, `Project settings`).
- Modifying Git write semantics, hosted review API semantics, or terminal session ownership rules.
- In-view text search (`Cmd+F` / `Ctrl+F`) behavior, covered separately by `RM53`.

## Requirements

### Functional Requirements

- [X] FRQ.01: Render all Web Workbench inspection views (`Diff View`, `File Viewer` opened from `Files` or conversation/transcript links, `Hosted Review` PR/MR forms, and `Subagent Detail`) inline inside the **center stage** across Chat View, External Sessions, and Project View, removing all right-side sliding inspection drawers. Opening an inspection view preserves the scroll position and unsent draft state of the underlying conversation or overview; on desktop (`>= 920px`), the left `Chats` sidebar and right `Inspector` stay visible and interactive, and on narrow viewports (`< 920px`), opening a file or diff from a floating Inspector overlay dismisses that overlay immediately.
- [X] FRQ.02: Switching tabs in the right Inspector (`Activity`, `Changes`, `Files`, `Terminal`) keeps the currently open center inspection view mounted and active (for example, allowing an operator to switch from `Changes` or `Files` to `Terminal` while keeping the diff or file visible in the center stage). The center stage changes or returns to the underlying view only when the operator explicitly selects another inspection target, toggles the already-active item off in the Inspector, activates `←` Back or `×` Close, presses `Escape`, switches to a different chat or project, or switches checkouts/worktrees in `Changes`.
- [X] FRQ.03: Apply uniform inspection header navigation and dismissal rules across all center-stage views (Chat View, External Sessions, and Project View):
  - place a leading `←` Back ghost icon button at the top-left of every inspection header (returning one step up the stack: to the underlying chat, project overview, Subagent Detail, or prior nested file);
  - omit a redundant trailing `×` Close button when the inspection stack is one level deep, and show both leading `←` Back (step back one level) and trailing `×` Close (dismiss the viewer stack back to the parent conversation, subagent, or project overview) simultaneously whenever nested depth exceeds one (including in loading and error fallback headers);
  - clicking an already-active item in `Changes`, `Files`, or `Activity` closes its center inspection view back to the underlying view;
  - handle `Escape` in strict outer-to-inner order: first dismiss any open header menu or popover, next exit full-width focus mode back to the three-pane center stage, and next step back one level in the inspection stack.
- [X] FRQ.04: Render the `Hosted Review` (PR/MR creation) view inside the center stage across both Chat View and Project View with its form content centered inside a readable maximum width (preventing inputs and text areas from stretching across ultra-wide monitors) while keeping the right `Changes` panel live beside it and preserving existing draft persistence across openings and checkout switches.
- [X] FRQ.05: Provide a quiet-chrome **full-width focus mode** toggle (`Expand to full width` / `Restore width`) in the header context-tools group of center-stage `Diff View` and `File Viewer`, as well as in the embedded `Terminal` header when at least one terminal session is open:
  - activating it expands the active view (`Diff View`, `File Viewer`, or `Terminal`) across the entire workspace area beneath the Top Bar without changing saved sidebar dock preferences, while Top Bar sidebar toggles reflect that both sidebars are currently hidden;
  - expanding `Terminal` keeps a single live terminal viewport mounted and refits its columns and rows to the expanded workspace width without disturbing whatever view (`Chat`, `Diff View`, `File Viewer`, `Hosted Review`, or `Subagent Detail`) is open in the center stage underneath;
  - activating `Restore width` restores the prior workspace layout unchanged (including any open center-stage view when returning from expanded `Terminal`); activating either Top Bar sidebar toggle during focus mode exits focus mode and reveals that sidebar;
  - pressing `Escape` exits full-width focus mode for `Diff View` and `File Viewer`, whereas while focus is inside the terminal viewport `Escape` continues passing directly to the shell rather than exiting focus mode; switching chats/projects or closing the last terminal session exits terminal focus mode automatically;
  - omit the toggle on narrow viewports (`< 920px`), in standalone browser tabs, on `Diff View`/`File Viewer` whenever neither sidebar is currently open (unless full-width focus mode is already active), and on `Terminal` when no terminal session is open (unless already expanded).
- [X] FRQ.06: Provide a compact `Split | Unified` segmented switcher in the `Diff View` header (center stage and standalone diff tab) with **split diff** as the default on desktop, persisted per browser. Whenever the rendered diff viewing area is too narrow for two readable columns (including narrow viewports or laptop widths with both sidebars open), automatically render **unified diff** and omit the `Split | Unified` switcher without overwriting the saved preference; automatically restore **split diff** when the viewing area widens (for example, by collapsing `Chats` or enabling full-width focus mode).
- [X] FRQ.07: Keep line wrapping enabled by default in `Diff View` and provide a quiet-chrome `Word wrap` toggle button in the header (persisted per browser) to switch between soft line wrapping and horizontal scrolling. In split mode with horizontal scrolling active, left and right code panes scroll cleanly as columns with a clear horizontal scroll affordance when overflowing (without independent per-line clipping) while preserving row-to-row vertical alignment across unchanged, changed, and filler rows.
- [X] FRQ.08: Enable interactive on-demand expansion of **unmodified context** in textual diffs across all supported scopes (`Staged`, `Unstaged`, `Committed`, single `Commit`, and combined local diff) for both task-scoped and project-scoped checkouts:
  - collapsed separators above the first hunk, between hunks, and below the final hunk (when trailing unchanged lines exist) allow expanding lines incrementally (upward, downward, or all lines in the gap);
  - a quiet-chrome header toggle expands or collapses all unmodified lines in the displayed file at once;
  - full before/after file contents are fetched lazily only when the operator first requests expansion (keeping initial diff loads compact) and obey the same checkout authorization, protected-path, binary, stale-checkout, and file-size bounds as patch reads;
  - pure additions, pure deletions, binary/non-text previews, and oversized revisions omit non-functional expansion controls; if an on-demand context load fails, report the error inline without losing the already-rendered hunks and provide clean recovery on refresh.
- [X] FRQ.09: Show the current file's position (`<current>/<total>`) between the `‹` (`Previous file`) and `›` (`Next file`) buttons in `Diff View` (reflecting the active scope and path filter) and support `[` (previous file) and `]` (next file) keyboard navigation whenever focus is outside text inputs or editable fields. Keep `Stage` / `Unstage` actions in the right `Changes` panel rather than duplicating them in the diff header, and display the checkout branch indicator on the diff metadata bar rather than in the top header row so the header preserves space for file paths and peer controls.
- [X] FRQ.10: Provide a quiet-chrome `Open in new tab` (`↗`) button in center-stage `Diff View` that opens the current diff in a **standalone diff tab** (new browser tab without the Workbench Top Bar or Chats sidebar). The standalone diff tab provides the full diff viewer (`Split | Unified`, `Word wrap`, context expansion, file paging, refresh, and path-copy menu) together with a collapsible **right-side** `Changes` file list (with path filter and direct file selection) scoped to the same task or project checkout. Opening or reloading a standalone diff URL directly re-verifies checkout authorization and displays clear inline diagnostics if the target task, project, checkout, or file is unavailable.
- [X] FRQ.11: Replace the bare `./` and `/` path-copy controls in both `Diff View` and `File Viewer` headers (center stage and standalone tabs) with one compact quiet-chrome **path-copy menu** button (copy icon plus downward caret, distinct tooltip `Copy file path` / `Copy line reference` versus `File Viewer`'s `Copy file contents`) placed immediately after the file path. Opening the menu shows only eligible actions with explicit labels and middle-truncated path previews preserving the distinguishing filename (and full path on hover): `Copy relative path` (when inside the checkout/project base) and `Copy absolute path`, switching automatically to `Copy relative line reference` and `Copy absolute line reference` when source lines are selected in `File Viewer`. Selecting an item copies the value (with existing manual-copy fallback) and shows confirmation feedback.

### Non-Functional Requirements

- [X] NRQ.01: Conform all new and updated surfaces to [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) and [`docs/guidelines/ui-time-and-metadata.md`](../../../guidelines/ui-time-and-metadata.md) (updating the guidelines as part of delivery), ensure crisp legibility in both dark and light themes across desktop and narrow viewports, and keep header layouts compatible with planned peer controls (`Open in editor`, `Show in Files`, and unified in-view find).
- [X] NRQ.02: Preserve initial transfer bounds over constrained links by loading full before/after file versions strictly on demand for context expansion within existing size limits, and preserve startup bundle budgets by deferring diff rendering, standalone diff tab, file viewer, and hosted review behind lazy loading with inline load-failure recovery.
- [X] NRQ.03: Define all new or modified Operator API operations through the project's typed API contract, reusing shared checkout authorization and path-safety checks across task and project targets without duplicating backend policy logic.

## Justification of Requirements

- `FRQ.01`–`FRQ.05` resolve `PRM.02` (`PRB.04`–`PRB.06`, `PRB.08`) by removing blocking right-side drawers across every inspection surface, unifying Chat View, External Sessions, and Project View around one center stage, keeping `Changes`, `Files`, and `Terminal` live alongside open previews, and solving cramped laptop and narrow-terminal widths cleanly via full-width focus mode without losing the open center view.
- `FRQ.06`–`FRQ.10` resolve `PRM.01` (`PRB.01`–`PRB.03`) by making side-by-side comparison the desktop default with responsive unified fallback, adding wrap/scroll control, enabling lazy on-demand expansion of all unmodified context lines, exposing file position and keyboard stepping, and providing a standalone diff tab for multi-monitor review.
- `FRQ.11` resolves `PRM.03` (`PRB.07`) by replacing visually confusing `./` and `/` text fragments with an explicit copy-path menu across both Diff View and File Viewer.
- `NRQ.01`–`NRQ.03` preserve visual consistency, dual-theme quality, startup/remote transfer budgets, and API contract integrity.
- Omitted by choice: `Stage`/`Unstage` header controls in Diff View were intentionally omitted because keeping the right `Changes` panel visible eliminates the need to duplicate Git mutation controls inside the diff header.

## Critical Scenarios

See [scenarios.md](scenarios.md).

## Open Questions

None.

## Technical Supplement

No technical supplement is required here; system structure and implementation details will be recorded in `architecture.md` and `solution.md`.

## References

- [problem.md](problem.md)
- [terms.md](terms.md)
- [Interactive Conceptual Mockup](mockup.html)
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md)
- [`docs/guidelines/ui-time-and-metadata.md`](../../../guidelines/ui-time-and-metadata.md)
- [`docs/specs/features/web-workbench-project-workspace/prd.md`](../web-workbench-project-workspace/prd.md)
- [`docs/specs/features/web-workbench-git-operations/prd.md`](../web-workbench-git-operations/prd.md)
- [`docs/specs/features/web-workbench-open-in-editor/prd.md`](../web-workbench-open-in-editor/prd.md)
- [`docs/specs/features/web-workbench-show-in-files/proposal.md`](../web-workbench-show-in-files/proposal.md)
