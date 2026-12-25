# Idea: Web Workbench Unified Visual Interface Rebuild

## Definitions

See [terms.md](terms.md) for Web Workbench UI concepts and [docs/terms.md](../../../terms.md) for core Subfleet terminology.

## Context and Problem

See [problem.md](problem.md). Web Workbench currently combines conflicting button weights, header navigation layouts, stream scroll controls, event ownership rules, tool expansion layouts, and queue/attachment mechanics inherited across separate iterations, while planned improvements are scattered across overlapping and partially contradictory specifications.

## Goal

Unify Web Workbench around one coherent, quiet-chrome visual system, one strictly scoped and scannable chronological stream experience shared across Main Chat, External Sessions, and Subagent Detail (including bounded pagination and jump-to-top/bottom navigation), and clear queue-editing and attachment ergonomics—while preserving every existing Workbench control and consolidating superseded specifications into one authoritative source.

## Affected Scenarios

- Managing active and archived chats across projects, filters, grouping modes, and narrow or desktop viewports.
- Monitoring a Managed Chat or External Session containing intermediate reasoning/tool bursts, workflow transitions, parallel same-role subagent delegations, waits, completions, and backend diagnostics.
- Drilling into a nested Subagent Detail view from Main Chat or the `Activity` tree, navigating back or up to the parent session, and reading long multi-hour transcripts over local or remote links.
- Reviewing local Git changes in Diff View and inspecting linked source or Markdown files (including nested links) in the File Viewer drawer.
- Editing queued follow-up messages with image attachments inside a short or multi-item queue alongside an active unsent draft.

## Scope and Non-Scope

### In Scope

1. **Unified quiet-chrome controls, headers, and Top Bar layout** across Main Chat, External Session, Subagent Detail, Diff View, File Viewer (drawer and loading/error fallbacks), Chats Archive, and sidebars, including compact Subagent Detail parent-session navigation and right-aligned Top Bar sidebar toggles.
2. **Symmetrical floating stream scroll navigation (`↑` and `↓`) and bounded chronological stream loading** across Main Chat, External Session, and Subagent Detail, including backward scroll-up auto-loading and true jump-to-top pagination for long subagent transcripts and conversations, plus stable file-link resolution across paginated windows.
3. **Strict current-agent session boundaries, domain icon vocabulary, and unified event grammar** across Main Chat, External Session, and Subagent Detail (including direct-child `Finished` settlements in nested subagent transcripts, always-visible `Wait` rows, plain-text workflow transition grounds, and uniform `·` row separators).
4. **Collapsible intermediate step groups** for consecutive runs of two or more routine intermediate steps across both timelines.
5. **Compact tool call expansion and bounded scrollable payload blocks** across all generic tool calls, structured Subfleet calls, and wait results.
6. **Self-contained queue editing, long-queue scroll/collapse ergonomics, and uniform readable image attachment tiles** with plain format validation copy.
7. **Authoritative UI guidelines and specification cleanup**: updating `docs/guidelines/ui-controls-and-navigation.md`, `docs/guidelines/ui-time-and-metadata.md`, `docs/roadmap.md`, `docs/specs/issues/issues.md`, and removing superseded planning documents whose scope is absorbed here.

### Preserved Existing Workbench Controls (Non-Regression Scope)

All existing functional controls outside the explicitly changed areas remain intact and operational:
- **Top Bar:** brand mark, live/connecting status pill, `Reconnect` critical recovery button, `Reload config`, `Settings` (`Sending while working`: `Queue` / `Steer` popover), and dark/light theme toggle.
- **Left Sidebar (`Chats` and `Archive`):** `Search chats` / `Search archive`, `+` New chat launch modal trigger, `Grouping` selector (`Project` / `Recent first` / `Activity`), `Filters` toggle with active filter count badge and expandable filter drawer (`All projects`, `Hide external`, `Active workflow only`, `Clear filters`), collapsible project groups with chevron, project icon, count badge, collapsed hidden-activity indicators, per-project `+`, and per-project `⋯` lifecycle menu (`Archive project` / `Delete project permanently` or `Restore project` / `Delete archived`), per-card hover `⋯` lifecycle menu (`Rename` / `Archive` / `Restore` / `Delete permanently`), unread/active indicators, and `Archive <N>` / `Empty archive <N>` footer.
- **Right Sidebar (`Activity` and `Changes`):** `Activity` / `Changes` tabs; in `Activity`: `Search subagents`, status filter (`All` / `Running` / `Completed` / `Failed` / `Stopped`), sort (`Running first` / `Newest` / `Oldest`), reset-filters empty state, nested session tree with disclosure toggle (`chevron` + descendant count) and collapsed active/failed indicators; in `Changes`: branch title, `Main repo` switch when viewing another worktree, `↻` refresh, collapsible directory groups with counts, file rows with staged/unstaged/untracked status and line counts, and other/removed worktree sections.
- **Composer and Viewers:** main composer `+` menu (`Attach images`, `Mention file`, `Commands`), model and thinking selectors, `Send` / `Queue` / `Steer` primary action, live progress indicator (`Preparing…`, `Sending…`, `Working…`, `Waiting for subagents…`), `Archived chat · read-only` / `Archived session · read-only` bar, interactive root workflow popover in Main Chat header, image preview lightbox, and File Viewer line-jump chip, size indicator, `Preview | Raw` switcher, `Copy`, `Download`, `Open in new tab`, and clickable copy-path bar.

### Out of Scope

- Embedded bottom terminal functionality (`RM13` PTY sessions and terminal emulator; only top-bar `Chats`/`Activity` toggle grouping is included here).
- Project file browser tab (`RM14`).
- New-chat launch model catalog, per-orchestrator defaults, catalog refresh, and workflow descriptions (`RM20`).
- Context window usage telemetry indicator (`RM25`).
- Backend, driver, and upload ceiling changes for host image limits (`ISS.41` transport/size/count/pixel limits).
- Unrelated backend refactoring, end-to-end test backfill outside this feature, per-agent max wait timeout, and `subfleet watch` removal (`RM16`, `RM24`, `RM26`, `RM27`).
- Full repository-wide frontend restructuring (`RM17` beyond incremental cleanliness in files modified by this feature).

## Requirements

Approved conceptual visual reference: [mockup.html](mockup.html).

### Functional Requirements

#### 1. Quiet Chrome, Panel Headers, and Top Bar Layout

- [X] **FRQ.01 (Surface separation of button styles):**
  - All routine navigation, utility, toolbar, header, and row controls use uniform borderless `26×26px` ghost icon buttons (`←` Back, `×` Close, `Archive`, `Delete`, `Stop`, `‹` / `›` file steppers, `↻` refresh, `Copy`, `Download`, `↗` open in new tab, Top Bar utilities, composer/queue `+`, and row `✎` / `×` / `⋯`), each exposing descriptive `aria-label` and hover `title`.
  - In-header `Stop` renders as a red ghost circle-stop icon (`26×26px`) that shifts to a red loading spinner in the same fixed slot while stopping is in flight; `Delete` stays muted at rest and shifts to red tint on hover or while its confirmation popover is open.
  - Framed and filled text buttons (`Primary`, `Danger`, `Secondary`) are reserved exclusively for confirmation dialogs/popovers, forms, and critical-path actions (`Send ↵` / `Queue ↵` / `Steer ↵`, `Save ↵`, `Cancel`, `Create chat`, `Resume chat`, `Retry launch`, `Restore`, `Reconnect`, and explicit destructive confirmations).
- [X] **FRQ.02 (Unified header anatomy and Back/Close transitions):**
  - Every drilled-in view (Subagent Detail, Diff View, nested File Viewer, and Chats Archive) places a leading `26×26px` ghost `←` Back icon at the top-left directly before the entity icon and title.
  - Trailing top-right controls follow `[Context Tools] | [Lifecycle or × Close]`, rendering a vertical `1px × 16px` divider only when two distinct groups coexist.
  - Diff View uses chevron steppers (`‹` / `›`) rather than arrows for previous/next file paging so paging never collides visually with `←` Back.
  - Multi-step drawers (File Viewer) display leading top-left `←` Back (step back one file) and trailing top-right `×` Close (dismiss the entire drawer in one click) simultaneously, including in loading and error fallback headers.
- [X] **FRQ.03 (Right-aligned Top Bar sidebar toggles with closed-only counts):**
  - Consolidate the `Chats` and `Activity` sidebar toggles into one right-aligned layout group in the Top Bar after the utility divider (`Reload config`, `Settings`, `Toggle theme` `|` `Chats`, `Activity`).
  - Each sidebar toggle renders a filled pane icon with **no numeric count badge** while its panel is open, and an unfilled outline icon with its unread/active count badge **only** while its panel is closed (when count > 0).
- [X] **FRQ.04 (Compact Subagent Detail parent chip and non-duplicated metadata):**
  - The interactive parent-session chip in Subagent Detail displays `↰ <parent agent>` (parent agent role only) and exposes the full parent description solely in its hover tooltip.
  - When a parent-session chip is present, omit the redundant initiator label from the adjacent factual strip.
  - Horizontal truncation in the Subagent Detail metadata strip compresses the working directory path down to zero width (without leaving an orphaned separator `·`) before compressing entity timing (`<Mon> <D>, HH:MM, <dur>`).

#### 2. Symmetrical Floating Scroll Navigation and Bounded Paginated Streams

- [X] **FRQ.05 (Remove header scroll buttons and transcript sub-toolbars):**
  - Remove the `↓ Latest` button from Main Chat headers and remove the `TRANSCRIPT (<N> ENTRIES)` sub-toolbar (`Top`, `Latest`, `Expand all` / `Collapse all`) from Subagent Detail so headers and stream containers stay spatially static during scrolling.
- [X] **FRQ.06 (Symmetrical floating `↑` and `↓` stream navigation):**
  - Render circular (`32×32px`) elevated floating controls centered inside the scroll viewport across Main Chat, External Session, and Subagent Detail:
    - Bottom-center `↓` (Jump to latest): visible whenever the stream overflows and the viewport is **not** at the bottom; clicking jumps directly to the very bottom (live tail) and resumes auto-follow.
    - Top-center `↑` (Jump to top): visible strictly when the stream overflows and the viewport is **neither at the bottom nor at the top**; clicking jumps directly to the **very beginning** of the entire conversation or session transcript (not merely the top of the currently loaded page).
    - When at the bottom (live tail), both `↑` and `↓` are hidden; when at the very top of an overflowing stream, only `↓` is visible.
- [X] **FRQ.07 (Bounded paginated loading and virtualized rendering for Subagent Detail):**
  - Subagent Detail loads the newest bounded page on initial open rather than transferring the complete history from sequence 0, automatically loads older pages seamlessly on scroll-up (with no manual `Load earlier entries` button, matching Main Chat), and renders entries in a virtualized viewport with preserved scroll position and auto-follow.
  - Clicking `↑` (Jump to top) on a paginated Main Chat, External Session, or Subagent Detail loads the true head window from the start of the stream and allows scrolling forward/downward through subsequent pages as well as jumping back to the live tail via `↓` without forcing full intermediate history transfer.
  - Metadata or summary updates for a subagent session (status, waiting flag, timing) do not trigger a full-history re-download of already-loaded transcript pages.
  - File links opened from any paginated Subagent Detail or Main Chat window resolve reliably via a stable entry identifier independent of page window shifts, including after grant expiry/renewal.

#### 3. Strict Session Boundaries, Domain Icons, and Unified Event Grammar

- [X] **FRQ.08 (Strict current-agent session boundaries and nested settlement parity):**
  - Main Chat and External Session timelines display only events owned by the root orchestrator (prompts, answers, reasoning, ordinary/external tools, `Setup`, orchestrator workflow queries/transitions, orchestrator subagent operations, direct-child `Finished` settlements, and system/diagnostic notices).
  - Child subagents' internal workflow transitions, indented child-step wrappers, and role pills on workflow rows never appear in the parent timeline; each subagent's live stage stays on its right-panel `Activity` card and `SessionHeader`, and its own transitions live in Subagent Detail.
  - Subagent Detail transcripts include the selected subagent's own events plus its **direct children's** `Start`, `Send`, `Stop`, `Wait`, and chronological `Finished` settlement rows (never leaking grandchildren's internal steps or workflows).
- [X] **FRQ.09 (Strict domain icon vocabulary):**
  - Maintain distinct `16px` entity icons separating domains across all streams: `tool` exclusively for ordinary/external tools, `setup` for session initialization (`init` / `Setup`), `workflow` for workflow queries and transitions (with read-only queries visually calmer than state transitions), `subagent` for subagent operations (read-only queries visually calmer than lifecycle actions), `wait` for waits, `thinking` for reasoning, and `system` for diagnostics and lifecycle notices/failures.
  - Lifecycle states use the shared [icon and event grammar](../../../guidelines/ui-time-and-metadata.md#5-entity-icons-session-boundaries-lifecycle-status-and-row-grammar); additional qualifiers such as `Timed out`, `Canceled`, and `Inactive` render right-aligned before timing.
- [X] **FRQ.10 (Uniform delegation verbs, chronological `Finished` rows, and always-visible `Wait` rows):**
  - Delegation rows render across Main Chat, External Session, and Subagent Detail with uniform muted verbs and clickable targets: `Start · <role> · <description>`, `Send · <role> · <description>`, `Stop · <role> · <description>`, and `Finished · <role> · <description>`.
  - Subagent turn settlements appear chronologically as explicit `Finished ·` rows (never silently folded into earlier `Start`/`Send` rows) with completion timestamp, the icon outcome state (plus plain muted `Stopped` for stopped settlements, without actor attribution), and expandable summary/error details when present.
  - `Wait · <roles>` rows remain visible in **both** Managed Chats and External Sessions (never suppressing routine completed waits), collapsing repeated roles (`coder ×2, behavior-assessor`), never repeating a single target's full launch description on the collapsed header, and exposing full details in tooltips and expandable target chips.
- [X] **FRQ.11 (Unified `·` row separators and plain-text workflow transition grounds):**
  - Use middle-dot (`·`) separators consistently between structured row segments across all chronological streams (`Start · coder · <description>`, `bash · <preview>`, `read · <preview>`, `Setup · <summary>`, `coding · scope → implement · <ground> · <basis>`), eliminating colon (`:`) separators between role and description.
  - Workflow transition `ground` renders as plain secondary text separated by ` · ` with no bordered pill, retaining Tier 3 horizontal truncation priority above Tier 4 `basis` / `reason` previews.
  - Main Chat and Subagent Detail share identical workflow transition formatting (no redundant `Stage changed` prefix or bracketed `[role]` formatting) and identical `system` diagnostic row styling.

#### 4. Collapsible Intermediate Steps

- [X] **FRQ.12 (Default grouping of consecutive intermediate steps):**
  - Across Main Chat, External Session, and Subagent Detail, every maximal contiguous run of two or more visible intermediate steps (reasoning/thinking entries, succeeded or currently executing live generic/foreign tools, and succeeded or currently executing live read-only Subfleet queries including `Setup`, `workflow_inspect`, `workflow_find`, `workflow_list`, `subagent_status`, `subagent_list`) collapses by default into one step group row.
  - Single isolated intermediate steps (`N = 1`) render directly without a group wrapper; hidden/empty entries are excluded prior to grouping so they never split a contiguous run.
  - Pinned anchor entries never fold into step groups and always break runs: `Prompt`, `Answer`, failed tools/Subfleet calls, orphaned unfinished calls on settled/inactive turns, diagnostics/errors/faults, current-agent workflow lifecycle transitions, delegation actions/waits/completions (`Start`, `Send`, `Stop`, `Wait`, `Finished`), and session/turn lifecycle milestones.
  - Including currently executing (`pending`) foldable calls directly in the adjacent group keeps stream height vertically stable across multi-tool bursts without rows popping in and disappearing on every start/finish. When a grouped `pending` call settles as `succeeded`, it remains inside the group without vertical shift; when it settles as `failed`, it breaks out and stays pinned at top level.
- [X] **FRQ.13 (Step group summary header and nested fold persistence):**
  - Each collapsed group header shows a stacked-steps `16px` entity icon (carrying the shared pulsing blue running indicator while any member call is currently executing), distinct tool counts ordered by descending frequency with first-appearance tie-breaking (`<name> (<count>)`, capped at 4 tools with `+<N> more` and full breakdown in tooltip), thought count (`1 thought` / `<N> thoughts` when > 0), a muted single-line context peek when collapsed and space permits (showing the latest currently executing call preview while active, or the latest reasoning entry once settled), live-ticking or settled elapsed duration (when `>= 1s`), inline disclosure chevron, and right-aligned `HH:MM` (full range in tooltip).
  - Expanding a group reveals its child rows indented along a vertical guide rail in one-line collapsed form (preserving per-row live running indicators, expansion, copy actions, and file links). User-toggled group open/closed states persist across live updates, virtualized scrolling, backward/forward pagination coalescing, and view switches within the browser tab.

#### 5. Compact Tool Call Expansion and Bounded Scrollable Payload Blocks

- [X] **FRQ.14 (Single-line name-only expanded tool headers and lossless body fallback):**
  - Collapsed tool rows show `<tool> · <truncated preview>` on one line; when expanded, the header hides the preview and renders only the tool identity, icon state, chevron, and timing on one non-wrapping line.
  - Expanded tool bodies omit duplicated flattened `tool_subject` / `detail` paragraphs already represented in structured arguments, while retaining a lossless fallback display in the body when a tool carries subject/detail text uncovered by structured arguments.
- [X] **FRQ.15 (Partitioned tool arguments and unified bounded payload blocks):**
  - Short single-line scalar arguments render in a compact sorted key-value layout; multi-line or long arguments render below at full body width inside framed blocks labeled with the argument key.
  - All potentially large payloads, inputs, outputs, and errors across generic tools, structured Subfleet calls (`Prompt`, `Message`, `Error`, raw fallback), workflow call errors/raw fallbacks, wait diagnostics, wait responses, and fallback code outputs share one unified bounded framed block (~`220px` default max height, inner scrolling, real rendered overflow detection including wrapped single-line payloads, theme-aware bottom fade, `Show all` / `Show all (<N> lines)` / `Show less` toggle, and a `26×26px` ghost icon `Copy` button copying complete plain text while preserving clickable file links).
  - Primary conversation entries (`Prompt`, `Answer`) and `thinking` entries remain vertically unbounded.

#### 6. Self-Contained Queue Editing, Long-Queue Ergonomics, and Uniform Attachments

- [X] **FRQ.16 (Self-contained Queue edit card and clean Queue header):**
  - Editing a queued follow-up message renders a self-contained edit box directly inside the `Queue` list for that item, using the same visual structure as the main composer: top attachment strip (when present), local inline validation alert tied to that item, text input, bottom-left `+` button (images / file mention), and bottom-right `Cancel` (secondary) and `Save ↵` (primary).
  - The `Queue <N>` header contains no attach button, `Cancel`, or `Save` controls (retaining only its collapse toggle, count, and a muted `||` indicator and `26×26px` ghost `▶` resume button when paused without an active edit). The bottom main composer stays visible and independent with its own unsent draft and attachments.
  - Non-editing queued rows stay compact with single-line truncated text, a compact image count indicator when attachments are present, and `26×26px` ghost `✎` (Edit) and `×` (Remove) buttons.
- [X] **FRQ.17 (Long-queue scrolling and collapsibility):**
  - The `Queue` panel header (`▾ Queue <N>`) collapses and expands the queue list on click (collapsing to a single compact header strip while preserving an `Editing` badge if collapsed during an edit, and auto-expanding when starting a new edit).
  - The queue list inside `Queue` is vertically bounded with internal scrolling: compact at rest (~`24vh`, max ~`175px`), expanding smoothly while an item is open for editing (~`40vh`, max ~`300px`) with automatic scroll-into-view of the active edit card and bounded internal scrolling on the edit card's textarea and attachment strip so neither `Save ↵` nor the live chat stream above is clipped.
- [X] **FRQ.18 (Uniform attachment tiles and human-readable validation copy):**
  - Both composer attachments and queue-edit attachments render with identical `72×54px` tile geometry (invalid/unsupported tiles expand horizontally up to a safe cap while maintaining exact `54px` height) and an identical `18×18px` circular corner `×` button that never overlaps or obscures filenames or extensions (such as `anim.gif`).
  - Unsupported-format validation messages display plain human-readable format names (`Replace unsupported image. Choose PNG or JPEG.`) instead of raw MIME strings (`image/png`, `image/jpeg`), and place queue-item validation alerts directly inside the edited queue item rather than above the entire composer with an ambiguous `Queue:` prefix.

#### 7. Documentation and Guideline Consolidation

- [X] **FRQ.19 (Authoritative guidelines, register updates, and obsolete spec cleanup):**
  - Update `docs/guidelines/ui-controls-and-navigation.md` (codifying symmetrical floating `↑` / `↓` scroll navigation, right-aligned Top Bar layout toggles, and queue edit controls) and `docs/guidelines/ui-time-and-metadata.md` (codifying compact `↰ <agent>` parent chip, plain-text Tier 3 transition `ground`, uniform `·` row separators, explicit `Finished ·` rows, always-visible `Wait ·`, and dedicated `setup`/`system` icons).
  - Consolidate `docs/roadmap.md` and `docs/specs/issues/issues.md` to reference this unified feature, narrow `ISS.41` to its remaining backend/driver host image limits (`PRB.01`–`PRB.03`) and `RM13` to terminal functionality, and remove obsolete planning folders whose entire scope is absorbed here (`web-workbench-ui-consistency/`, `web-workbench-collapsed-intermediate-steps/`, `web-workbench-tool-call-expansion/`, `web-timeline-event-taxonomy-and-session-boundaries/`).

### Non-Functional Requirements

- [X] **NRQ.01 (Dark/light theme parity, narrow viewport resilience, and accessibility):**
  - Every updated view, header, floating scroll button, step group, bounded payload block, queue edit card, and uniform attachment tile maintains clear contrast in both dark and light themes, clean single-line priority truncation on narrow (`760px`) and desktop viewports without horizontal overflow, and full keyboard operability (`aria-label`, `aria-expanded`, focus-visible outlines).
- [X] **NRQ.02 (Bounded remote payload and startup bundle budgets):**
  - Initial Subagent Detail open and live refreshes remain bounded over constrained remote links, and frontend changes preserve existing startup Brotli transfer budgets and lazy-loading boundaries for heavy viewers and syntax highlighters.
- [X] **NRQ.03 (Scroll stability and non-regression):**
  - Auto-follow, reading-position preservation, pagination prepends/appends, group coalescing, and `Show all` / `Show less` height changes never corrupt viewport position or falsely drop auto-follow; all preserved Workbench controls continue working without regression.
- [X] **NRQ.04 (Verification coverage):**
  - All API, backend projection, pagination, file-link resolution, and frontend UI behaviors are covered by automated unit, component, and end-to-end tests passing full project checks, plus dark/light desktop and narrow visual verification in a real browser.

## Justification of Requirements

- `FRQ.01`–`FRQ.04` resolve `PRM.01` (`PRB.01`–`PRB.04`).
- `FRQ.05`–`FRQ.07` and `NRQ.02`–`NRQ.03` resolve `PRM.02` (`PRB.05`–`PRB.07`).
- `FRQ.08`–`FRQ.11` resolve `PRM.03` (`PRB.08`–`PRB.10`).
- `FRQ.12`–`FRQ.13` resolve `PRM.04` (`PRB.11`).
- `FRQ.14`–`FRQ.15` resolve `PRM.04` (`PRB.12`).
- `FRQ.16`–`FRQ.18` resolve `PRM.05` (`PRB.13`–`PRB.15`).
- `FRQ.19` resolves `PRM.06` (`PRB.16`).

### Superseded or Revised Items from Prior Input Documents

The following items from earlier planning documents are intentionally superseded by later decisions consolidated here:
1. **Framed `Copy` button in bounded tool blocks** (earlier `RM23` solution): replaced with borderless `26×26px` ghost icon `Copy` per `ui-controls-and-navigation.md` Zone A (`FRQ.01`, `FRQ.15`).
2. **Prohibition of `↑` Jump-to-Top** (earlier `ui-controls-and-navigation.md` §3): replaced by symmetrical floating `↑` (mid-stream only, jumping to true beginning via head-window pagination) and `↓` (`FRQ.06`, `FRQ.07`).
3. **Colon (`:`) separator in subagent rows** (earlier `ISS.46` / `Delegation`): replaced by uniform middle-dot (`·`) separators across all streams (`FRQ.11`).
4. **Bordered pill around workflow transition `ground`** (earlier `ISS.45` / `ui-time-and-metadata.md` §6): replaced by plain text separated by ` · ` while keeping Tier 3 truncation priority (`FRQ.11`).
5. **Silent `turn_finished` folding and hiding routine `Wait` rows in External Sessions** (`ui-time-and-metadata.md` §5): superseded by explicit chronological `Finished ·` rows and always-visible `Wait · <roles>` (`FRQ.10`).
6. **Header-mounted paperclip/`+` attach button in `Queue`** (earlier `ISS.41 PRB.06`): replaced by a self-contained inline edit card inside the scrollable, collapsible `Queue` panel with bottom-left `+` and bottom-right `Cancel` / `Save ↵` (`FRQ.16`, `FRQ.17`).
7. **Frontend-only scope assumption** (earlier standalone `RM22`/`RM23` PRDs): expanded to include backend/API support required for nested direct-child `Finished` parity (`FRQ.08`), Subagent Detail pagination, Main Chat head-window pagination, and stable file-link identity (`FRQ.07`).

## Critical Scenarios

- **SCN.01 (Quiet-chrome headers, Back/Close transitions, and drawer fallbacks — verifies `FRQ.01`, `FRQ.02`, `NRQ.01`):**
  - *Precondition:* Active Managed Chat with a running nested subagent, local Git changes across 3 files, a linked Markdown file containing a link to a second file, and 2 archived chats.
  - *Trigger:* Navigate across Main Chat -> Subagent Detail -> Back -> Diff View (`‹`/`›`) -> Back -> File Viewer (nested 2nd file, plus simulated loading/error fallback) -> Archive -> Back.
  - *Expected behavior:* Every routine header/toolbar control renders as a borderless `26×26px` ghost icon with `aria-label` and `title`; in-header `Stop` is a red ghost icon that becomes a red spinner in-place while stopping; `Delete` stays muted at rest and turns red on hover or open confirmation; Subagent Detail, Diff View, nested File Viewer, and Archive all place `←` Back at the leading top-left; Diff View pages with `‹`/`›` chevrons; nested File Viewer keeps both leading `←` Back (steps back one file) and trailing `×` Close (dismisses entire drawer in one click) mounted simultaneously, including in loading and error fallback headers.

- **SCN.02 (Right-aligned Top Bar toggles and preserved sidebar controls — verifies `FRQ.03`, `NRQ.01`, `NRQ.03`):**
  - *Precondition:* Workbench loaded with unread chat outcomes (`1`) and active subagents (`2`), across desktop and narrow (`760px`) viewports in dark and light themes.
  - *Trigger:* Toggle `Chats` and `Activity` buttons in the Top Bar; open `Settings` (`Queue`/`Steer`), expand left `Filters` drawer, collapse/expand project groups, open project/card `⋯` menus, filter/sort `Activity` subagents, collapse a nested subagent subtree, and switch to `Changes`.
  - *Expected behavior:* Top Bar displays `Reload config`, `Settings`, `Theme` `|` `Chats`, `Activity` on the right; each panel toggle shows a filled pane icon with **no** count badge when open, and switches to an outline icon with its count badge **only** when closed. All preserved sidebar filters, grouping modes, project disclosure/add/lifecycle actions, card lifecycle menus, Archive footer, `Activity` filters/sorting/tree disclosure, and `Changes` directory groups remain intact and functional.

- **SCN.03 (Compact Subagent Detail header and narrow truncation — verifies `FRQ.04`, `NRQ.01`):**
  - *Precondition:* Nested `investigator` subagent spawned by `analyst` whose parent description is 80+ characters long, with an active workflow (`subagent-coding · implement`), model/thinking, long working directory path, and timing (`Dec 22, 22:05, 4m`).
  - *Trigger:* Open the subagent in Subagent Detail at desktop width, hover the parent chip, then resize to narrow (`760px`).
  - *Expected behavior:* Parent chip displays compact `↰ analyst` (full parent description appears in the hover tooltip); the adjacent factual strip omits duplicate `analyst` initiator text; at `760px`, the working directory path shrinks cleanly to zero width without leaving a double `· ·` separator while `Dec 22, 22:05, 4m` remains fully visible.

- **SCN.04 (Symmetrical floating `↑` and `↓` scroll navigation — verifies `FRQ.05`, `FRQ.06`, `NRQ.03`):**
  - *Precondition:* Overflowing chronological streams in Main Chat, External Session, and Subagent Detail.
  - *Trigger:* Start at live tail, scroll upward into the middle, scroll to the very top, then click `↓`.
  - *Expected behavior:* Neither a header `↓ Latest` button nor a `TRANSCRIPT (<N> ENTRIES)` sub-toolbar renders; header height and button positions never shift while scrolling. At the bottom (live tail), both `↑` and `↓` are hidden and incoming events auto-follow; in the middle (`!atTop && !atBottom`), both `↑` (top-center) and `↓` (bottom-center) appear and auto-follow pauses; at the very top, `↑` hides while `↓` stays visible; clicking `↓` jumps to the live tail and resumes auto-follow.

- **SCN.05 (Paginated Subagent Detail, true Jump-to-Top `↑`, and metadata-only refresh — verifies `FRQ.06`, `FRQ.07`, `NRQ.02`, `NRQ.03`):**
  - *Precondition:* A multi-page Managed Chat and a multi-hundred-entry Subagent Detail session spanning multiple pages.
  - *Trigger:* Open Subagent Detail, scroll upward near the top of the initial page, scroll to the middle and click `↑` (Jump to top), scroll downward from the head window, click `↓` (Jump to latest), then receive a session metadata/status update with no new transcript events.
  - *Expected behavior:* Initial open loads only the newest bounded page (no `Load earlier entries` button); upward scroll auto-loads older pages seamlessly while preserving reading position; clicking `↑` loads the true head window starting at the very first entry without transferring all skipped middle pages; scrolling downward loads forward pages cleanly; clicking `↓` jumps back to the live tail and resumes auto-follow; metadata-only session updates do not re-download the full transcript.

- **SCN.06 (Paginated file-viewer link resolution and grant renewal — verifies `FRQ.07`):**
  - *Precondition:* Multi-page Main Chat and Subagent Detail containing clickable local file links in an early entry (reached via `↑` head-window jump or upward pagination) across both answer Markdown and tool path arguments.
  - *Trigger:* Open a file link from an early entry, then trigger grant expiration/renewal (such as after daemon restart or grant eviction) and reopen or download the file.
  - *Expected behavior:* The file link resolves via a stable entry identifier independent of page window position or prepends/appends, renews its grant cleanly without loading the entire session history, and displays or downloads the exact referenced file.

- **SCN.07 (Strict Main Chat session boundaries and parallel same-role subagents — verifies `FRQ.08`, `FRQ.09`, `FRQ.10`, `FRQ.11`):**
  - *Precondition:* Orchestrator starts two concurrent `coder` subagents (`Track A`, `Track B`) and one `behavior-assessor`, each running its own `subagent-coding` workflow; orchestrator waits on all three, checks `subagent_status`, stops `Track B`, and receives completions (one succeeded, one failed, one stopped).
  - *Trigger:* Observe Main Chat timeline live and after reload.
  - *Expected behavior:* Main Chat renders strictly orchestrator events on one flush-left chronological axis: `Start · coder · Track A`, `Start · coder · Track B`, `Start · behavior-assessor · ...`, `Wait · coder ×2, behavior-assessor` (pulsing blue dot while active), `Subagents · 3 sessions`, `Stop · coder · Track B`, and chronological `Finished ·` rows (clean icon for succeeded, red corner cross for failed, [stopped corner square](../../../guidelines/ui-time-and-metadata.md#5-entity-icons-session-boundaries-lifecycle-status-and-row-grammar) and plain muted `Stopped` without an actor tooltip for stopped). Zero child `subagent-coding` transitions, zero indented child strips, zero workflow role pills, and zero `:` role/description separators appear.

- **SCN.08 (Nested Subagent Detail direct-child settlements, plain-text `ground`, and External Session waits — verifies `FRQ.08`, `FRQ.09`, `FRQ.10`, `FRQ.11`):**
  - *Precondition:* (a) A subagent executing its own workflow transitions (including a multi-ground transition `Direct implement` with a long `basis`), spawning a direct child (`extractor`), waiting, receiving a backend retry diagnostic, and observing `extractor` finish (while `extractor` itself runs internal steps); (b) an External Session executing routine completed waits and timed-out waits.
  - *Trigger:* Open the parent subagent in Subagent Detail; open the External Session in Main Chat.
  - *Expected behavior:* Subagent Detail shows its own `subagent-coding · prepare → implement · Direct implement · <basis>` transition with plain-text `ground` (no bordered pill, shrinking only after `basis` is exhausted), `Start · extractor · ...`, `Wait · extractor`, chronological `Finished · extractor · ...` (with no grandchildren leaked), and `ⓘ Diagnostic · ...` using identical formatting to Main Chat. External Session displays every routine and timed-out `Wait · <roles>` row without hiding routine waits or repeating a single target's full description on the collapsed row.

- **SCN.09 (Domain icon separation — verifies `FRQ.09`, `FRQ.11`):**
  - *Precondition:* Session starts with `init`, `workflow_list`, `workflow_find`, `read`, failed `bash`, and a backend `Diagnostic`.
  - *Trigger:* Inspect the rows in both Main Chat and Subagent Detail.
  - *Expected behavior:* `Setup · ...` renders with the dedicated `setup` icon; read-only workflow/subagent queries render with calmer `workflow`/`subagent` icons; only `read` and `bash` render with the `tool` icon (failed `bash` with red corner cross) and `·` separator before preview; `Diagnostic · ...` renders with the dedicated `system` icon rather than a colored badge pill.

- **SCN.10 (Collapsible intermediate step groups and live pending settling — verifies `FRQ.12`, `FRQ.13`, `NRQ.03`):**
  - *Precondition:* Stream containing a failed `bash`, 10 alternating `thinking`, succeeded `bash`/`read`/`edit`, and succeeded read-only Subfleet calls (`Setup`, `workflow_inspect`, `subagent_status`), a workflow transition, a single isolated succeeded `read`, and `Answer`; plus a live tail burst with a `pending` `bash` call adjacent to prior foldable steps.
  - *Trigger:* View default collapsed state, expand a group, scroll away and back (virtualized unmount/remount), load an adjacent page whose edge rows coalesce with the top group, and observe the live `pending` `bash` settle (once as `succeeded`, once as `failed`).
  - *Expected behavior:* The 10-step run collapses into one summary row (top 4 tools by descending frequency + `+N more` when >4 distinct tools, thought count, latest reasoning preview, duration, end `HH:MM`); failed `bash`, workflow transition, delegation/wait/`Finished` rows, and isolated single `read` stay ungrouped. Expanding reveals indented one-line child rows and persists across scroll/pagination/session switches. A live `pending` `bash` call adjacent to prior foldable steps joins that collapsed group immediately with no extra bottom row or vertical jump (showing the running pulse indicator on the `steps` icon, live-ticking duration, and active call preview on the collapsed header), stays inside the group on success without vertical shift or dropping auto-follow, and breaks out as a pinned top-level row on failure.

- **SCN.11 (Compact tool expansion, partitioned arguments, and bounded scrollable payload blocks — verifies `FRQ.14`, `FRQ.15`, `NRQ.01`, `NRQ.03`):**
  - *Precondition:* Tool entries covering: (a) multi-line shell command with scalar arg + allowlisted path argument carrying a daemon-authorized file link + 40-line `command` + 25-line `Error`, (b) short scalar-only `read` with 6-line `Result`, (c) subject-only tool without structured args (plus a tool with a unique subject not covered by its args), (d) wrapped 6,000-character single-line JSON output, and (e) structured Subfleet calls (`Start` prompt, `Wait` response/diagnostic, `workflow_inspect` raw output).
  - *Trigger:* Expand each entry across Main Chat and Subagent Detail, click `Copy`, click daemon-authorized file links inside tool arguments, and toggle `Show all` / `Show less`.
  - *Expected behavior:* Expanded headers hide preview text and stay on one non-wrapping line; both timelines omit duplicate flattened detail paragraphs covered by structured arguments while preserving lossless body display whenever a tool has no args or carries a unique subject uncovered by args; scalars render in a compact grid and long/multi-line args render full-width; blocks exceeding ~`220px` (including wrapped single-line JSON) activate inner scroll, bottom fade, and `Show all (<N> lines)` / `Show all` / `Show less` without corrupting virtualized scroll position; short blocks omit fade and toggle; every block header provides a `26×26px` ghost icon `Copy` copying full raw text while preserving clickable file links on authorized arguments. `Prompt`, `Answer`, and `thinking` remain unbounded.

- **SCN.12 (Self-contained Queue edit card, 6-item scrollable/collapsible Queue, and uniform attachments — verifies `FRQ.16`, `FRQ.17`, `FRQ.18`, `NRQ.01`):**
  - *Precondition:* Active Managed Chat with 6 valid queued messages (item #3 has a valid PNG) plus an unsent draft with its own valid PNG in the main composer.
  - *Trigger:* Open item #3 for editing, attach unsupported `anim.gif` locally to item #3, inspect layout and alert, remove `anim.gif` via its corner `×`, click `Save ↵`, click `▾ Queue 6` to collapse, reopen the queue and click `✎` on item #6 (and verify collapsing while an edit is open shows the `Editing` indicator and reopening or restoring an edit expands and scrolls the edited item into view).
  - *Expected behavior:* `▾ Queue 6` header contains no `+`, `Cancel`, or `Save`; if paused outside an edit, the header shows only the muted `||` pause indicator and ghost `▶` resume button alongside its collapse control and count. Opening item #3 expands the queue list's scroll cap and scrolls item #3's self-contained edit card into view; attaching `anim.gif` displays item #3's local alert `Replace unsupported image. Choose PNG or JPEG.`, uniform `72×54px` tiles with non-overlapping `18×18px` corner `×` badges (full `anim.gif` readable), bottom-left `+` (with working `@` file mention and image attachment), and disabled `Save ↵` beside `Cancel`, while the main composer remains live underneath. Removing `anim.gif` clears the alert and enables `Save ↵`; saving compacts the list back to bounded resting height (~`24vh`, max ~`175px`) with a `🖼 1` hint on item #3. Clicking `▾ Queue 6` collapses the queue to one compact bar; reopening and editing item #6 (or starting/restoring an edit while collapsed) expands the list and scrolls item #6 into view.

- **SCN.13 (Bundle budgets, dark/light visual parity, and automated verification — verifies `NRQ.01`, `NRQ.02`, `NRQ.04`):**
  - *Precondition:* Completed implementation built with production frontend bundling and full Go + Web test suites.
  - *Trigger:* Run production web build + budget check, full Go unit/integration/E2E suite, Web unit/component suite, and headless browser visual checks at desktop and narrow (`760px`) widths in dark and light themes.
  - *Expected behavior:* Startup Brotli entry/total budgets and deferred lazy-load boundaries pass; all automated tests pass without flakiness or >10% check-suite wall-time regression; rendered screens match [mockup.html](mockup.html) cleanly across themes and widths.

- **FRQ.19 (Documentation and guideline consolidation):** No runtime scenario. Verified by documentation completeness review, link validation across `docs/`, confirming updated guidelines (`ui-controls-and-navigation.md`, `ui-time-and-metadata.md`), updated registers (`roadmap.md`, `issues.md`), and confirming removal of the four superseded specification directories leaves zero dangling links.

## Open Questions

None.

## References

- [Problem Statement](problem.md)
- [Glossary](terms.md)
- [Conceptual Interactive Mockup](mockup.html)
- [UI Buttons, Header Navigation, and Stream Scroll Controls Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [UI Date, Time, Duration, Icons, Status, and Entity Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
- [Subfleet Roadmap](../../../roadmap.md)
- [Issue Register](../../issues/issues.md)
