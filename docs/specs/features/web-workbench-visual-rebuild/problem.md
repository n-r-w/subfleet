# Problem Statement: Web Workbench Unified Visual Interface Rebuild

## Key definitions and abbreviations

See [terms.md](terms.md) for all Web Workbench UI terms used in this document (`Quiet chrome`, `Critical-path action`, `Drilled-in view`, `Chronological stream`, `Live tail`, `Auto-follow`, `Floating stream navigation`, `Session boundary`, `Direct-child settlement`, `Intermediate step`, `Step group`, `Bounded payload block`, `Parent session chip`, `Transition ground`, `Queue edit card`, `Uniform attachment tile`, `Sidebar layout toggle`), and [docs/terms.md](../../../terms.md) for general Subfleet domain terms.

## Context

Web Workbench has evolved rapidly from the original read-only Monitor into Subfleet's primary browser interface for managing chats, observing external orchestrators, inspecting multi-level subagent trees, reviewing Git diffs, previewing files, and managing queued follow-ups with image attachments. Because different views were built and refined across separate iterations, visual controls, header layouts, stream navigation, event ownership, tool outputs, and queue editing have diverged into conflicting patterns. At the same time, planned visual improvements and open UI defects have accumulated across multiple overlapping roadmap items and issues whose details partially contradict newer UI guidelines.

## Observed Problem

- PRM.01: Inconsistent chrome, navigation placement, and header layouts across Workbench views force operators to re-learn controls on every screen and waste horizontal header space.
  - PRB.01: Routine header and toolbar buttons use conflicting visual weights across screens. Operators moving between the Top Bar, Main Chat, Subagent Detail, Diff View, File Viewer, and Archive encounter borderless icon buttons in some headers, framed text or bordered icon buttons in others, and arrows (`←`/`→`) overloaded for both stepping back and paging between diff files.
  - PRB.02: Back and dismissal navigation follow incompatible rules across drilled-in views. Operators look at the top-right for `Back` in Subagent Detail and Diff View, at a plain text `← Back to chats` link in Archive, and at the top-left in nested File Viewer; in nested File Viewer, opening a linked document hides `Close`, forcing multiple clicks to dismiss the drawer, and loading/error fallbacks drop back to unstyled text buttons.
  - PRB.03: Docked panel layout controls are split to opposite corners of the Top Bar (`Chats` at the far left, `Activity`/`Changes` at the far right), separating closely related workspace layout controls across the full screen width.
  - PRB.04: The Subagent Detail header overflows on normal desktop and narrow viewports. When inspecting a nested subagent, the parent session link prints the parent's full task description—consuming roughly half the header—while the adjacent metadata strip repeats the parent agent's role as the initiator, squeezing the working directory and timing.

- PRM.02: Chronological streams expose divergent scroll navigation and degrade on long subagent sessions.
  - PRB.05: Main Chat and Subagent Detail use incompatible stream navigation controls that cause layout clutter or header shifts. Scrolling up in Main Chat injects a framed `↓ Latest` button into the view header, shifting adjacent actions, whereas Subagent Detail permanently occupies vertical viewport space with a `TRANSCRIPT (<N> ENTRIES)` bar containing `Top`, `Latest`, and `Expand all`.
  - PRB.06: Opening or refreshing a long-running subagent transcript is slow and heavyweight over remote links. Subagent Detail loads every recorded entry from the start of the session in a single payload, renders the entire transcript live in the browser without virtualization, and re-downloads the full transcript when session status or metadata changes.
  - PRB.07: Operators cannot jump directly to the true beginning of a long conversation or subagent session. Main Chat provides no jump-to-top control and only loads older history page by page on manual upward scrolling, while Subagent Detail lacks bounded pagination altogether.

- PRM.03: Timeline event boundaries, entity icons, and row punctuation are inconsistent across Main Chat, External Sessions, and Subagent Detail.
  - PRB.08: Session boundaries leak child workflow activity upward while omitting direct-child settlements in nested subagents. Main Chat mixes child subagents' internal workflow transitions into the parent conversation using indented strips and role badges, confusing which agent owns which workflow stage; meanwhile, inspecting a parent subagent's own transcript omits its direct children's `Finished` outcomes even though Main Chat displays them.
  - PRB.09: Distinct event domains share ambiguous icons or render as inconsistent pills. Setup/initialization and routine queries reuse the subagent robot icon, while system diagnostics and lifecycle failures appear as ad-hoc colored pills instead of uniform timeline rows.
  - PRB.10: Delegation, wait, workflow, and tool rows break visual scanning rhythm. Subagent completions silently fold into earlier start/send rows instead of appearing in chronological order; routine `Wait` rows disappear in External Sessions even though they appear in Managed Chats; start/send/wait rows omit uniform action verbs; workflow transition grounds render as heavy bordered pills that compete with stage labels; and subagent rows switch from middle-dot (`·`) separators to colons (`:`) between agent role and task description.

- PRM.04: High-volume intermediate steps and unbounded expanded tool blocks obscure key milestones in active and completed runs.
  - PRB.11: Autonomous runs execute long streaks of consecutive thinking entries, succeeded read/search/generic tool calls, and succeeded read-only Subfleet status/workflow queries. Rendering every intermediate step as a full top-level row buries user prompts, assistant answers, workflow transitions, delegation milestones, and failures under dozens of routine rows.
  - PRB.12: Expanding a tool call disrupts spatial stability and floods the viewport. Tool headers keep or wrap collapsed preview text when opened, Subagent Detail duplicates long detail text above structured arguments, scalar and multi-line arguments share one cramped layout, and large tool inputs, outputs, and errors expand to full unbounded height instead of using a bounded scrollable container with copy and expand controls.

- PRM.05: Queued-message editing and image attachment feedback are confusing and visually inconsistent.
  - PRB.13: Editing a queued message disconnects its controls from the edited field. The image attachment trigger (rendered as a paperclip icon instead of `+`), `Cancel`, and `Save` sit in the shared `Queue` panel header rather than on the edited message itself, making it unclear whether the attach button adds a new queue item or attaches to the edited message, and contrasting with the composer right below.
  - PRB.14: Long queues with many follow-up messages lack collapse ergonomics and safe scroll bounds during editing. A fixed low scroll cap clips an expanded inline edit card and its controls, while operators reading a busy live stream have no way to temporarily collapse a multi-item queue.
  - PRB.15: Image attachment tiles and validation messages hinder error recovery. Queued-message previews use smaller tile dimensions than composer previews; unsupported files (for example, `anim.gif`) render as a different chip shape whose corner `×` button overlaps and hides the filename extension; and validation banners expose raw MIME strings (`image/png or image/jpeg`) instead of readable format names (`PNG or JPEG`) while labeling composer errors with `Queue:` directly above the `Queue` header.

- PRM.06: Planned visual UI work is fragmented across overlapping, partially contradictory specifications.
  - PRB.16: Interdependent Web Workbench visual changes are split across separate planned roadmap entries and open issues (`RM21`, `RM22`, `RM23`, `RM28`, `ISS.41`, `ISS.46`, and `RM13`'s top-bar layout relocation). Earlier documents still specify superseded patterns (such as framed `Copy` buttons, prohibiting `↑` jump-to-top controls, or separate non-unified stream implementations), risking contradictory implementations and repeated rewrites of the same views if executed piecemeal.

## Affected Audience

Developers and operators using Subfleet Web Workbench locally or over remote links to run managed chats, monitor external orchestrators, inspect nested subagent transcripts, review diffs and files, and manage queued follow-ups with image attachments.

## Evidence

- Guidelines and roadmap/issue registers:
  - [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md)
  - [`docs/guidelines/ui-time-and-metadata.md`](../../../guidelines/ui-time-and-metadata.md)
  - [`docs/roadmap.md`](../../../roadmap.md) (`RM13`, `RM17`, `RM21`, `RM22`, `RM23`, `RM28`)
  - [`docs/specs/issues/issues.md`](../../issues/issues.md) (`ISS.41`, `ISS.46`)
- Current Web Workbench UI and state behavior:
  - Header and navigation divergence: [`web/src/components/TopBar.tsx`](../../../../web/src/components/TopBar.tsx), [`web/src/components/TaskHeader.tsx`](../../../../web/src/components/TaskHeader.tsx), [`web/src/components/SessionHeader.tsx`](../../../../web/src/components/SessionHeader.tsx), [`web/src/components/MonitorShell.tsx`](../../../../web/src/components/MonitorShell.tsx), [`web/src/components/Changes.tsx`](../../../../web/src/components/Changes.tsx), [`web/src/components/fileviewer/FileViewerHeader.tsx`](../../../../web/src/components/fileviewer/FileViewerHeader.tsx), [`web/src/components/ChatListControls.tsx`](../../../../web/src/components/ChatListControls.tsx)
  - Stream navigation, pagination, and transcript divergence: [`web/src/components/History.tsx`](../../../../web/src/components/History.tsx), [`web/src/components/TranscriptView.tsx`](../../../../web/src/components/TranscriptView.tsx), [`web/src/state/useSessionDetail.ts`](../../../../web/src/state/useSessionDetail.ts), [`api/operator/main.tsp`](../../../../api/operator/main.tsp)
  - Event ownership, icons, delegation/wait formatting, and tool expansion: [`web/src/components/EntityIcon.tsx`](../../../../web/src/components/EntityIcon.tsx), [`web/src/components/Delegation.tsx`](../../../../web/src/components/Delegation.tsx), [`web/src/state/taskHistory.ts`](../../../../web/src/state/taskHistory.ts), [`web/src/components/ToolArgumentsList.tsx`](../../../../web/src/components/ToolArgumentsList.tsx), [`web/src/components/TranscriptEntryBody.tsx`](../../../../web/src/components/TranscriptEntryBody.tsx), [`web/src/components/WaitResultsList.tsx`](../../../../web/src/components/WaitResultsList.tsx), [`internal/repository/inspection/task_activity.go`](../../../../internal/repository/inspection/task_activity.go), [`internal/repository/inspection/session_history.go`](../../../../internal/repository/inspection/session_history.go)
  - Queue editing and image attachment defects: [`web/src/components/Queue.tsx`](../../../../web/src/components/Queue.tsx), [`web/src/components/Composer.tsx`](../../../../web/src/components/Composer.tsx), [`web/src/components/Attachments.tsx`](../../../../web/src/components/Attachments.tsx), [`web/src/styles.css`](../../../../web/src/styles.css)

## Impact

HIGH. Visual inconsistency, noisy timelines, clipped headers, confusing queue editing, and unbounded subagent transcript loads affect every daily Web Workbench workflow, slow down remote inspection of multi-hour sessions, and make piecemeal UI implementation error-prone until consolidated under one canonical specification.

## Current State

- Workbench headers, buttons, back/close transitions, and stream scroll controls differ across Main Chat, External Session, Subagent Detail, Diff View, File Viewer, and Archive.
- Top Bar splits `Chats` and `Activity` toggles to opposite edges; Subagent Detail prints full parent descriptions in the parent chip alongside a duplicate initiator label.
- Main Chat virtualizes and paginates backward only (with no jump-to-top); Subagent Detail loads and renders complete session transcripts in full DOM without pagination or virtualization and refetches full history on metadata updates.
- Main Chat mixes child subagent workflow events and hides routine waits in External Sessions, folds subagent settlements silently, omits dedicated setup/system icons, puts borders around workflow transition grounds, and mixes `·` and `:` row separators; nested Subagent Detail omits direct-child settlements.
- Intermediate reasoning and routine tool calls appear individually at top level; expanded tool calls wrap headers, duplicate detail text, and render unbounded outputs.
- Queue editing places `Attach image` (paperclip), `Cancel`, and `Save` in the shared `Queue` header with a fixed low scroll cap and no queue collapse; composer and queue attachments use mismatched tile geometries, corner `×` overlaps unsupported filenames, and format errors show raw MIME types.
- Specifications for these overlapping changes are scattered across multiple planned roadmap entries and open issues.

## Desired State

Operators experience one visually coherent, quiet-chrome Web Workbench across all views and narrow/desktop viewports: unified headers and right-aligned sidebar toggles; compact parent-session navigation; smooth, bounded, virtualized chronological streams with symmetrical floating jump-to-top and jump-to-latest navigation; strict per-agent session boundaries with uniform entity icons, explicit delegation/wait/settlement rows, plain-text transition grounds, and consistent `·` separators; collapsed intermediate step groups and compact bounded tool expansions; self-contained queue editing with collapsible/scrollable long-queue handling and uniform readable attachment tiles; and one authoritative set of specifications and guidelines with all superseded drafts removed.

## Problem Boundary

Web Workbench visual interface, navigation, chronological stream loading/rendering (Main Chat, External Session, and Subagent Detail), direct-child settlement visibility in nested subagents, queue editing and attachment UI, and consolidation/cleanup of superseded Web UI specifications and guidelines.

Out of boundary: embedded bottom terminal (`RM13` PTY/terminal functionality beyond top-bar layout toggle placement), project file browser (`RM14`), launch model catalog/defaults/refresh (`RM20`), context window telemetry (`RM25`), backend/driver host image limit policy (`ISS.41` transport/size/count ceilings), and unrelated backend refactoring or `subfleet watch` removal (`RM16`, `RM24`, `RM26`, `RM27`).

## Assumptions

No assumptions. All observed behaviors and document overlaps are directly verified against the current repository state.

## Open Questions

No open questions at the problem-definition level. All visual design choices and scope boundaries have been settled prior to documenting the consolidated problem.
