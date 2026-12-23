# Glossary: Web Workbench Visual Rebuild

See [`docs/terms.md`](../../../terms.md) for core Subfleet domain terminology. This glossary defines Web Workbench UI concepts used across the visual rebuild specification.

- **Quiet chrome**: Routine navigation, utility, and row-level actions in headers, toolbars, sidebars, and lists that remain visually understated at rest so content and active work stay dominant.
- **Critical-path action**: A primary submission, destructive confirmation, or blocked-state recovery action where the operator explicitly commits a decision or unblocks a workflow (for example, sending or queueing a message, saving a queue edit, confirming Stop or permanent deletion, restoring an archived chat, or reconnecting).
- **Drilled-in view**: A secondary Workbench surface opened from a parent context that supports stepping back one level (Subagent Detail, Diff View, nested File Viewer, and Chats Archive).
- **Chronological stream**: Any live or historical sequence of events rendered in time order inside the center pane: Main Chat Timeline, External Session Timeline, or Subagent Detail Transcript.
- **Live tail**: The bottom-most end of a chronological stream where newly arriving events appear and auto-follow keeps the viewport anchored.
- **Auto-follow**: Automatic scrolling that keeps a chronological stream pinned to its live tail while the operator remains at the bottom, pausing as soon as the operator scrolls upward.
- **Floating stream navigation**: Circular directional jump controls (`↑` Jump to top and `↓` Jump to latest) overlaid inside the scroll viewport rather than occupying header or sub-toolbar space.
- **Session boundary**: The ownership rule defining which agent's events belong in a given chronological stream: each stream displays only the inspected agent's own activity plus direct-child delegation lifecycle milestones (`Start`, `Send`, `Stop`, `Wait`, `Finished`), never nested children's internal workflow transitions or tool steps.
- **Direct-child settlement**: The terminal outcome event (`Finished`, including completed, failed, or stopped status) of an immediate child subagent owned by the currently inspected chat or subagent session.
- **Intermediate step**: A routine execution step between user-visible milestones (reasoning/thinking entries, succeeded generic or foreign tool calls, and succeeded read-only Subfleet status or workflow inspection calls) eligible for grouping when two or more occur consecutively.
- **Step group**: A collapsible summary row aggregating two or more consecutive intermediate steps into one compact line showing tool counts, thought count, latest reasoning preview, duration, and end time.
- **Bounded payload block**: A framed, scrollable content container with a capped default height, an overflow fade, a copy control, and an inline expand/collapse toggle (`Show all` / `Show less`) used for large structured tool inputs, outputs, errors, and wait results.
- **Parent session chip**: The compact interactive control in the Subagent Detail header that navigates up one level to the immediate parent session.
- **Transition ground**: The optional structured reason identifier explaining why a workflow moved from one stage to another when a transition has multiple valid grounds.
- **Queue edit card**: The self-contained editing block rendered inline for a single queued follow-up message inside the `Queue` panel, containing that item's own attachment strip, validation alert, text input, add-attachment trigger, and `Cancel` / `Save` controls.
- **Uniform attachment tile**: A fixed-geometry attachment card used consistently for both valid image previews and invalid/unsupported attachment items, with a single standardized corner remove button.
- **Sidebar layout toggle**: A Top Bar control that opens or closes a docked Workbench side panel (`Chats` or `Activity`/`Changes`), showing an active filled pane icon while open and displaying an unread or active count only while closed.
