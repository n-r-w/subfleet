# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md) for feature-specific terms (**center stage**, **inspection view**, **full-width focus mode**, **split diff**, **unified diff**, **hunk**, **unmodified context**, **standalone diff tab**, **path-copy menu**) and [`docs/terms.md`](../../../terms.md) for shared Subfleet terminology.

## Context

Web Workbench uses a three-pane layout on desktop: the Chats sidebar on the left, the active chat or project overview in the center, and a four-tab Inspector (`Activity`, `Changes`, `Files`, `Terminal`) on the right. Operators routinely inspect agent edits, read project and linked files, run verification commands in the embedded terminal, and create hosted pull or merge requests as part of one review loop.

Today, inspection surfaces are split across two different interaction models: selecting a subagent from `Activity` (or opening a file or diff inside Project View) renders inline in the center area while keeping the right Inspector live, whereas opening a diff, browsing a file from `Files`, following a file link from a conversation, or opening the hosted PR/MR creation form in Chat View slides a blocking right-side drawer over the Inspector and most of the conversation.

## Observed Problem

- PRM.01: Diff inspection is constrained to a narrow stacked layout with non-expandable surrounding context, slowing down and degrading code review accuracy.
  - PRB.01: An operator reviews staged, unstaged, or committed code changes in Web Workbench. The diff opens only in a single-column unified view capped to a narrow right-side drawer width, leaving a dimmed, unusable strip of the conversation on the left. Comparing before and after versions of multi-line edits requires scanning vertically up and down instead of comparing left against right side by side.
  - PRB.02: An operator reviewing a changed function needs to inspect surrounding declarations, imports, or callers immediately above, between, or below the edited hunks. Collapsed separators such as `16 unmodified lines` are static and cannot be expanded, and unchanged lines after the final hunk are not reachable at all, forcing the operator to leave the diff and locate the file elsewhere to verify context.
  - PRB.03: An operator reviews files with long lines or wants to keep a diff open on a second monitor beside the live conversation. Long lines always wrap with no option to switch to horizontal scrolling when side-by-side columns narrow, and unlike file previews, diffs cannot be opened in a dedicated standalone browser tab.

- PRM.02: Blocking right-side drawers break spatial continuity and block concurrent use of the right Inspector across `Changes`, `Files`, conversation links, and hosted PR/MR creation.
  - PRB.04: An operator opens a file from `Changes` or `Files` in Chat View and wants to step directly to another file in the same directory or jump across groups (`Staged`, `Changes`, `Committed`). The sliding drawer covers the right Inspector tree itself, hiding the file list and forcing the operator either to close the drawer before selecting the next file or to step blindly with previous/next arrows without seeing neighboring files or current position.
  - PRB.05: An operator inspects a diff or source file and wants to switch the right Inspector to `Terminal` (for example, to run tests or inspect build output alongside the code) or check `Activity`. Because the drawer blocks the Inspector and switching tabs dismisses open diffs, the operator cannot view code or diffs alongside the terminal.
  - PRB.06: An operator opens the hosted PR/MR form from `Changes` to write a title and description. The drawer covers the `Changes` panel, hiding the committed file list and branch status needed to verify what is included in the review.
  - PRB.08: An operator running tests, reading wide command output, or using interactive CLI tools in the right `Terminal` tab is constrained to the narrow Inspector width, causing frequent line wrapping and forcing manual panel resizing with no quick way to expand the terminal across the workspace and return cleanly to the open chat, file, or diff.

- PRM.03: Path-copy controls in File Viewer and Diff headers are visually indistinguishable from path punctuation and cause repeated confusion.
  - PRB.07: An operator looks at the header of an open file or diff to read the path or copy a relative or absolute reference. The two bare monospace controls `./` and `/` placed immediately after the filename resemble stray path fragments rather than copy buttons, causing users to hesitate or misread the header.

## Affected Audience

Operators reviewing agent-authored changes, browsing repository files, following transcript file references, running terminal verification, or creating hosted PRs/MRs in Web Workbench across desktop, laptop, and narrow viewports.

## Evidence

- Direct visual observation of the live Diff View in Web Workbench: the right-side drawer leaves an unusable dimmed slice of clipped chat text on the left, hides the `Changes` tree on the right, renders only stacked unified hunks, displays a non-interactive `16 unmodified lines` bar, and shows bare monospace `./` and `/` controls next to the filename.
- Established product inconsistency across Workbench surfaces: `Activity` -> Subagent Detail and Project View file/diff previews ([Project Workspace PRD](../web-workbench-project-workspace/prd.md)) already keep the right Inspector visible alongside center inspection, whereas Chat View file previews, diffs, transcript links, and hosted PR/MR forms still rely on a blocking right-side drawer ([UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)).

## Impact

HIGH. Diff review and file inspection are core high-frequency operations in every coding task. Cramped unified-only diffs without expandable context increase the chance of missing subtle regressions during review; hiding the Inspector behind blocking drawers adds repeated open/close friction when checking multiple files or running terminal commands alongside code; ambiguous `./` and `/` header text creates recurring visual noise and misclicks on every open file and diff.

## Current State

- In Chat View and External Sessions, opening a file from `Changes`, opening a file from `Files`, clicking a file link in a transcript, or opening the hosted PR/MR form opens a blocking right-side drawer over the right Inspector and a dimmed backdrop over the conversation.
- Diffs render exclusively in unified mode with fixed line wrapping, non-expandable collapsed context separators, no trailing-context expansion, no position counter or keyboard file stepping, and no standalone browser tab route.
- In Project View, file and diff previews render inline in the center pane, while hosted PR/MR forms still open in the right-side drawer.
- The embedded `Terminal` renders only inside the narrow right Inspector width and cannot temporarily expand to full workspace width without dragging the Inspector resize handle.
- Both Diff and File Viewer headers place bare monospace `./` and `/` buttons directly after the filename to copy relative and absolute paths.

## Desired State

Web Workbench uses one consistent, drawer-free center stage across chats, external sessions, and projects so operators inspect diffs, files, transcript links, subagents, and hosted PR/MR forms in place while keeping the right Inspector live and usable (including switching to `Terminal` without losing the open view), with full-width expansion on demand for diffs, file previews, and the embedded terminal. Diff review defaults to comfortable side-by-side comparison with switchable unified view, toggleable line wrapping, on-demand expansion of unchanged context lines, clear file-position paging, standalone tab opening, and immediately recognizable path-copy controls in headers.

## Problem Boundary

Covered:
- Inspection presentation and navigation across Web Workbench views (Chat View, External Sessions, Project View, and standalone diff tab) for diffs, file previews, transcript file links, and hosted PR/MR creation.
- Diff reading ergonomics (split and unified layouts, line wrapping vs. horizontal scrolling, on-demand expansion of unchanged lines, file paging, and full-width focus) and full-width focus expansion for the embedded `Terminal`.
- Header path-copy affordance in File Viewer and Diff View.

Not covered:
- Editing code directly inside the diff or file viewer.
- Changing Git commit/staging/push semantics, hosted review API behavior, or terminal lifecycle ownership.
- Replacing the Workspace Board overlay, global search overlay, or modal dialogs (`New chat`, `Settings`, `Project settings`).
- In-view text search (`Cmd+F` / `Ctrl+F`) internals, which belong to a separate planned feature.

## Assumptions

None.

## Open Questions

None.
