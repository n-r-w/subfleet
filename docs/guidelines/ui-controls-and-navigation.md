# UI Buttons, Header Navigation, and Stream Scroll Controls Guidelines

This guideline defines the single canonical convention for button visual hierarchy, asynchronous loading and continuation controls, panel header layout, Top Bar sidebar toggles, step-back and dismissal transitions, stream scroll navigation, and queue editing across Subfleet's Web Workbench.

For dates, times, durations, entity icons, lifecycle status marks, event grammar, and horizontal text truncation priority, see [`ui-time-and-metadata.md`](ui-time-and-metadata.md).

## Indicators vs. Buttons

Classify the element by what the user can do with it, not by whether it responds to a pointer or touch.

- **Indicator:** reports a value or state. A read-only explanation of that same value on hover or tap does not make it a button. Expose the value to assistive technology without adding button semantics, a tab stop, keyboard handlers, or a focus outline.
- **Button:** performs an action, such as changing a setting or opening a panel. Use button semantics, keyboard activation, and visible focus.

For example, a count with a breakdown on hover or tap is an indicator. A count that opens the task list in a drawer is a button.

## 1. Surface Separation: Quiet Chrome vs. Critical Path and Dialogs

Choose a button's visual weight by its **surface and role**, not by ad-hoc per-screen styling.

### Zone A: Quiet Chrome (Headers, Top Bar, Toolbars, Sidebars, List Rows)

All navigation, utility, and routine control buttons inside view headers (`TaskHeader`, `SessionHeader`, `DiffView`, `FileViewerHeader`, `Chats` archive header), `TopBar`, panel toolbars, and list rows use **borderless `26×26px` ghost icon buttons** (`type="text"`):

- **Neutral utility / navigation (`ghost`):** muted icon (`--sf-text-muted`) with transparent background and border at rest, shifting to `--sf-surface-hover` (or a subtle foreground tint when nested inside an already-hovered row) and `--sf-text` on hover (for example, `←` Back, `×` Close, `Archive`, `‹` / `›` Prev/Next file, `↻` Refresh, `Copy`, `Download`, `↗` Open in new tab, `TopBar` reload/settings/theme/sidebar toggles, Composer and Queue edit card `+`, and row `✎` / `×` / `⋮`).
- **Destructive hover on `Delete`:** neutral muted icon at rest so it does not compete visually with active status, shifting to red (`--sf-hl-keyword`) with a soft red tint on hover and while its confirmation popover is open.
- **In-header interrupt and connectivity recovery (`ghost danger`):** `Stop` in active chat and subagent headers and `Reconnect` in `TopBar` when disconnected use the **same borderless `26×26px` ghost icon slot** colored red (`--sf-hl-keyword`), with a soft red hover tint. Do not render a bordered or filled text pill for `Stop` in a header or `Reconnect` in `TopBar`; explicit confirmation popovers/modals (`Stop chat?` / `Stop subagent?`) carry the framed confirmation buttons. While stopping is in flight, render a red loading spinner in the same `26×26px` slot so adjacent controls and titles never shift.
- **Segmented mode toggles:** compact view-mode switchers inside a header (such as `Preview | Raw` in File Viewer) remain inline in the right-hand tool group alongside ghost icon utilities.

### Zone B: Dialogs and Critical Path

Framed and filled text buttons (`Primary`, `Danger`, `Secondary`) are reserved exclusively for confirmation dialogs, forms, and critical-path actions where the user commits a decision or unblocks a primary workflow:

- **Primary (filled accent):** at most **one** primary action per screen, form, or modal (for example, `Send ↵` / `Queue ↵` / `Steer ↵` in the Composer, `Save ↵` in an inline Queue edit card, `Create chat` in the New Chat modal, and blocked-state recovery actions such as `Resume chat`, `Retry launch`, or `Restore` when a chat cannot accept input).
- **Danger (framed red tint):** irreversible or interrupting confirmation actions inside dialogs/popovers (for example, `Stop chat`, `Stop subagent`, `Delete permanently`, `Empty archive`).
- **Secondary (framed neutral text):** secondary dialog/form actions (`Cancel`, `Try again`, `Retry`). Do not use framed `Secondary` buttons for header navigation, icon utilities, or manual stream pagination (`Load earlier entries`).
- **Stable action targets:** asynchronous status changes must not move adjacent actions. Size a split action for its longest expected label and spinner, constrain it to the pane, and keep the menu trigger in place. For compact text buttons with a loading spinner, use `sf-stable-loading` to reserve the icon and gap while keeping the label visible. Anchor cancellation independently of changing progress text.
- **Compact sizing and natural content width:** framed and filled action buttons (`Primary`, `Danger`, `Secondary`) in panels, drawers, modals, and forms use compact sizing (`size="small"`) and natural content width (`width: auto` / `justify-self: start` / `align-self: flex-start`). Never stretch an action button across the full width of a resizable pane, drawer, or form via `block`, `width: 100%`, `flex: 1`, or unguarded CSS Grid `stretch`. Full-width buttons are reserved strictly for narrow sidebar list/footer rows or popover menu items where the button itself represents a row control (such as `Load more` or `Archive` in the Chats sidebar).

### Asynchronous Loading, Continuation, and Retry Controls

Every control that triggers an asynchronous fetch, incremental page load (`Load more`, `+N more`, `More corrections`), or failed-read retry must protect the user from blind repeat clicks and make progress unambiguous:

- **Immediate in-flight locking:** disable the control immediately while its request is in flight (both interactively and visually, including plain `<button>` link controls) and ignore repeat activations in the handler so rapid clicks never queue duplicate page loads or cancel and restart an active fetch. During an unrelated background refresh of the same list, keep continuation controls disabled without showing an active loading spinner on them.
- **Unmistakable, spatially stable progress feedback:** show a loading spinner directly on the activated control while its user-triggered fetch or retry is in flight. Do not rely on subtle disabled dimming alone, and do not swap the button label to a generic `Loading…` without a spinner. Reserve the spinner slot (for example, with `sf-stable-loading` on compact text buttons) so text and neighboring controls stay stable.
- **Observable outcome and inline error recovery:** show the remaining unloaded count on continuation controls whenever the total is known (for example, `Load more (N)`), and never let a manual continuation silently absorb fetched entries behind a collapsed group or display cap with no visible change on screen. Render continuation errors and their `Retry` trigger inline next to the continuation control rather than in a distant banner at the opposite end of a scrollable list.

### Keep Confirmations Close to the Trigger

Minimize pointer travel between an action and its confirmation. For a simple yes/no decision, anchor a `Popconfirm` to the control the user clicked. Choose the placement that keeps the confirmation button close to the trigger and both choices on screen. If the trigger is inside a hover popover, keep it open while the pointer moves to the confirmation.

Reserve a modal for decisions that need more room, such as reviewing several affected items or entering additional information.

### Interactive Inline Chips vs. Static Tags

Action and navigation triggers embedded in metadata strips or rows (such as the compact parent-session `↰ <agent>` chip, active workflow popover trigger, or inline subagent navigation links) must remain visually distinct from non-interactive badges (role tags, branch pills, numeric counters) via interactive color and hover feedback.

### Links and Directional Icons

Keep shared link tokens (`--sf-link`, `--sf-link-underline-offset`) and base link classes centralized in the shared stylesheets (`web/src/styles.css` and `web/src/workbench.css`) instead of defining per-component link styles.

- **Standalone and inline action links** (for example, `.sf-inline-action`, `.sf-action-link`, and clickable checkout links in `Changes`): render the link text in `--sf-link` at rest and reveal a continuous underline (`text-underline-offset: var(--sf-link-underline-offset)`) on `:hover` and `:focus-visible`. Never render a clickable navigation item in plain inherited text color indistinguishable from adjacent static metadata.
- **Links embedded in prose** (`.sf-file-link` and viewer `a[href]`): render in `--sf-link` and keep underlined at rest so they remain identifiable inside surrounding text.
- **Calm contextual links** in dense metadata or timeline rows (such as delegation targets `.sf-target-link` and active workflow triggers `.sf-root-workflow`): stay quiet at rest and reveal underline (and `--sf-link` where applicable) on `:hover` and `:focus-visible`.
- **Icons and directional arrows are never underlined:** render directional arrows as separate button icons (`ArrowLeftOutlined` / `ArrowRightOutlined` with `iconPlacement`), not inline text characters inside underlined labels. Icons inherit the link's text color unless they carry a fixed semantic entity color (such as `[data-entity="worktree"]`). Never apply `text-decoration: underline` to a flex container holding both an icon and text (which breaks the underline across the gap and puts stray dashes under icons); underline strictly the text label spans (`.sf-link-text` when a label also contains an inline entity icon).

### Situational Inline Actions (Hover-Revealed Chrome)

Situational icon actions bound to a specific title, row, or card must not stay permanently visible at rest and clutter the workspace:

- **Desktop hover-capable pointers (`hover: hover`):** hide situational inline actions at rest (`opacity: 0; pointer-events: none`) and reveal them on hover of their owning target, keyboard focus (`:focus-visible` / `:has(:focus-visible)` — avoid `:focus-within` on clickable list rows so pointer clicks that select a row do not keep hover actions pinned after the pointer leaves), or while an associated dropdown, popover, or confirmation state is active (`data-open`). This applies uniformly to chat title rename (`✎`), queued-message row actions (`✎` / `×`), chat card overflow menus (`⋮`), `Files` and `Changes` file/directory row actions, and message or transcript `Copy` controls.
- **Zero clutter, protected fixed signals, and spatial stability:** reserve `0px` at rest for trailing inline actions on list rows, cards, and message timestamps without shifting row height. On rows with truncatable text and fixed status, diff-stat, or attachment signals (such as chat cards with unread dots, queued-message attachment counts, `Files` rows, and `Changes` `STAGED` / `CHANGES` / `COMMITTED` file rows), keep those fixed signals visible and accessible when actions reveal and reserve trailing space only while revealed (shifting fixed trailing signals left beside the actions so lower-priority free text or filenames yield cleanly to native ellipsis `...` without hiding diff stats or using gradient overlays to mask characters). Use vertical overflow icons (`⋮`) rather than horizontal dots (`⋯`) next to truncatable text so action menus never visually collide with text ellipsis. In-place overlays apply only where a fixed-width non-text marker is intentionally swapped out on hover (for example, message `HH:MM` under `Copy`). Where an action is anchored beside a variable-width heading (such as chat title rename `✎`), keep its inline slot anchored immediately after the title text so revealing it never shifts the title or right-hand header controls.
- **Touch devices (`@media (hover: none)`):** keep situational controls visible and interactive without requiring hover, adding trailing clearance where floated controls would otherwise overlap content.
- **Persistent view-level chrome stays visible:** global `TopBar` controls, panel header navigation (`←` Back, `×` Close), view-level lifecycle/context actions (`Stop`, `Archive`, `Delete`, Diff steppers/refresh, File Viewer tools), primary composer or queue-header triggers (`+`, paused `▶`), and project group header actions (`+` / `⋮`) remain visible at rest as quiet chrome. Give project actions fixed slots so hover and focus do not move project names or activity indicators.

### Row context menus

Right-clicking a sidebar project header, chat card, Files row, or Changes file or folder opens its existing `⋮` actions at the pointer without activating the row. Keep the button for keyboard and touch access. Use decorative action icons and separate permanent deletion from other commands. Leave links, selections, editable content, and popover contents to the browser.

An Active sidebar group for a registered project with a directory has two buttons: the leading chevron expands its chats, and the project name opens Project View without changing disclosure. Mark the selected project name as the current page; keep the project icon, badges, and hidden-activity signals with that name. Keep Archive, pathless, and unregistered group headers as one disclosure button. Right-clicking the project name continues to open its existing `⋮` project management menu.

In File Viewer source and both Diff View layouts, right-click inside a selection to keep it or outside to move the caret. Open the same menu at the caret with `ContextMenu` or `Shift+F10`. Leave touch callouts, links, rendered previews, and Shift+right-click to the browser. Group editing commands, reference commands, and **Open in <Editor>** in that order. Omit Cut and Paste on read-only surfaces; when clipboard reads are unavailable on editable surfaces, show disabled **Paste (restricted)** with the platform shortcut. Show the resolved line tag beside reference actions. Use plain paths for baseline and deleted text and for all non-working-tree diffs. Omit editor launch for missing files.

For checkout, file, and source-line rows with an openable path, **Open in <Editor>** launches the remembered editor from the row label. Its submenu arrow opens the editor presets; picking one launches it and remembers it as the default. Keep the File Viewer and Diff View header path menus copy-only.

In a chat context menu, **Set stage** opens a nested picker beside the highlighted item. Keep the parent menu visible until assignment succeeds or the user dismisses it. Keep the button as the anchor for button-initiated assignment and for inline deletion confirmation. Hold sidebar order through the initiating press.

## 2. Top Bar Status and Sidebar Layout Toggles

- **Left vs. right zoning:** keep live daemon, workspace, and resource indicators on the left. Their popovers inspect state or jump to active items. Keep workspace actions, including scope selection, on the right.
- After the brand and divider, place `[Connection] [Global activity]` in equal `26×26px` slots with `16×16px` icons, followed by optional subscription quota:
  - **Connection:** when live, render a non-interactive calm green Wi-Fi status indicator (`role="status"`, `Connected`); while connecting/reconnecting, render a non-interactive `14×14` blue spinner (`Reconnecting…`) in the same `26×26px` slot; when disconnected, switch in place to a transparent `26×26px` `ghost danger` crossed Wi-Fi button (`Reconnect`) that reopens the live stream.
  - **Global activity:** render only while live (hiding while connecting or disconnected so stale cached counts cannot mislead before a daemon restart). Use a borderless `26×26px` activity icon button that stays muted without a badge when idle and shifts to `--sf-hl-value` with a corner numeric count badge (`running chats + active subagents`) when agents are running. Clicking opens a bounded popover listing active managed chats and external sessions across the entire daemon (independent of the active project-group scope, or confirming `Idle` when none are running) with one-click navigation to any active task.
- Right-hand order: `[Project groups] [Search] [Board] | [Reload config] [Settings] [Toggle theme] | [Chats] [Inspector]`. Name the right toggle and its tooltip for the available views: `Activity, Changes, Files, and Terminal` for chats, `Changes, Files, and Terminal` for Git Project View, and `Files and Terminal` for folders.
  - **Project groups:** use a neutral layers icon at every width. Show a corner count of selected groups only while filtered. Include the full scope in the tooltip and accessible name. Keep search, All groups, multi-select with project counts, Only, conditional Ungrouped, Manage groups… and Reset inside the popover.
- **No silent clipping on narrow bars:** never clip interactive `TopBar` controls with `overflow: hidden`. Drive `TopBar` compaction from one measured bar-width owner:
  - Below `480px`: collapse the three daemon utilities into a single `⋮` menu between Board and the sidebar divider. Omit the quota divider to keep controls clickable down to `320px`.
  - Below `680px`: keep `TopBarQuota` in its icon tier.
  - At `680px` and above: step `TopBarQuota` from compact pill to full layout once the measured bar width clears the multi-subscription budget.
- **Closed-only numeric badges:** render each sidebar toggle with a **filled pane icon and no numeric count badge** while its panel is open, and switch to an **outline pane icon with its unread/active count badge only while closed** (when count > 0). The closed `Chats` unread/failure badge counts only non-archived items inside the active global project-group scope.
- During full-width focus, both toggles use their closed appearance, including their badges. Activating either restores the workspace layout and reveals that sidebar.
- Preserve responsive panel behavior: docked sidebars on desktop (`>= 920px`) and dismissible overlay drawers with backdrop/`Escape` dismissal on narrower viewports (`< 920px`). On desktop, explicit project selection opens the Inspector if closed; route loads and checkout switches leave manual closure intact. On narrow screens, selecting the project name dismisses Chats without opening Inspector.

## 3. Panel Header Anatomy and Transition Semantics

Every view header follows one consistent left-to-right structure across the entire Web Workbench:

```text
[ ← Back ]  [ Entity Icon ]  Title ...                  [ Context Tools ]  |  [ Lifecycle / × Close ]
```

1. **Leading edge (top-left): `←` Back (step back one history entry).**
   - Any view opened above the main task or project screen — Subagent Detail, Diff View, File Viewer, Hosted Review, and Chats Archive — places a borderless `26×26px` `←` ghost icon button at the far left, directly before the entity icon and title, with an explicit accessible `aria-label` and `title` (`Back` or `Back to chats`).
   - Across Workbench navigation (Subagent Detail, Diff View, File Viewer, and Hosted Review), `←` Back always steps back one entry in the unified browser history (matching browser `Back` and preserving browser `Forward`; on a direct cold URL with no prior Workbench entry, it returns safely to the base task, session, or project screen without exiting Workbench).
   - Placing `←` on the left permanently separates step-by-step history navigation from right-side actions (`Stop`, file paging, and dismissal) across the full header width.
   - Never render a text-bordered `← Back` button on the top-right, and never use a plain-text `← Back to chats` link that breaks header alignment.
2. **Trailing edge (top-right): Context tools, optional divider, and lifecycle/dismissal controls.**
   - **Left of divider (context tools and actions):** active-work `Stop`, Find, and copy-reference controls in subagent sessions; display controls, file steppers, and refresh in Diff View; `Open in <Editor>`, `Git blame`, `Preview | Raw`, `Copy file contents`, `Download`, and `Open in new tab` in File Viewer. On source-capable files (`text`, `markdown`, `html`), keep **Git blame** off by default immediately after `Open in <Editor>` and render it as a focusable disabled control with an explanatory tooltip (`title=""` suppressed to avoid duplicate tooltips) when unavailable (`Preview` mode, out of date, empty, outside a Git repository, missing Git CLI, unborn repository, or untracked), omitting it on non-source previews (`image`, `pdf`, `binary`, `oversized`); delay its in-place loading spinner (~150 ms) in the same `26×26px` slot so fast responses do not flash, and dismiss an open Commit Details popover on `Escape` before center focus or inspection navigation while restoring focus to the triggering blame cell.
   - **Vertical divider (`1px × 16px`, `--sf-border`):** render between two distinct right-hand groups (for example, between `Stop` and `Archive`/`Delete`, or between context tools and `×` Close). Omit when only one group is present.
   - **Far right (lifecycle or dismissal):** `Archive` and `Delete` on tasks; `×` Close on overlays, drawers, modals, and every Workbench view opened above the main task or project screen.
   - **Consistent `←` Back vs `×` Close roles:** every Workbench view opened above the main task or project screen (Subagent Detail, File Viewer, Diff View, and Hosted Review, starting from depth 1) always shows both `←` Back on the left (step back one transition in history) and `×` Close on the far right (dismiss all stacked sessions and inspections and return directly to the main task or project screen, preserving browser `Forward` when that base screen precedes the stack in history). Standalone tabs (`/files/...`, `.../diff`) have no parent Workbench screen: they omit both controls on the initial cold entry, show `←` Back once drilled deeper, and add `×` Close at drill depth >= 2 to return directly to the originating standalone file or diff (keeping the standalone Changes drawer toggle visible alongside `×` Close).
3. **Distinct glyphs for item paging vs. Back navigation.**
   - Use chevron icons (`‹` / `›`) for previous/next item stepping (such as Diff View files) rather than arrow icons (`←` / `→`), so item paging is never confused with `←` Back.
4. **Loading and error fallback headers.**
   - Loading and error headers keep the same Back/Close actions and positions as the loaded view.

### Responsive Action Priority and Overflow (`⋮`)

Symmetric to the 4-tier text truncation model in [`ui-time-and-metadata.md`](ui-time-and-metadata.md), every horizontal chrome bar — both top bars (`TopBar`, `ViewHeader`) and bottom bars (`Composer` toolbar, queue edit footers, and pane status/read-only footers) — follows four invariants so interactive controls never disappear and primary titles or selectors never collapse to zero width:

1. **No silent clipping:** never apply `overflow: hidden` to cut off interactive buttons, selectors, or status triggers.
2. **Protected primary slot:** in view headers with a title or filename, actions yield before the title loses legible width; leading navigation (`←` Back), dismissal (`×` Close), primary submit controls, and fixed status indicators never shrink off-screen.
3. **Container-driven thresholds:** `TopBar` adapts to its bar width (and subscription count for `TopBarQuota`); pane headers (`ViewHeader`) and bottom toolbars (`Composer`) adapt to their own container width rather than viewport media queries so narrow desktop split panes behave identically to narrow screens.
4. **Three action priority tiers (deterministic collapse):**
   - **Tier 1 (Pinned, always 1-tap):** navigation (`←` Back, `×` Close, sidebar toggles), live status (`Connection`, `Activity`, compact `Quota`, `ContextUsageRing`), and urgent or primary-flow actions (`Stop`, `Resume chat` / `Retry launch` / `Restore`, `Find in conversation`, `Preview | Raw`, Diff change steppers `↑` / `↓`, Diff file steppers `‹ n/m ›`, active checkout switcher, Composer `+` and primary submit).
   - **Tier 2 (Compactable before hiding):** wide labels and secondary badges simplify to compact icon-only controls first before anything moves into an overflow menu (`Subfleet` text -> icon, `TopBarQuota` micro-bars -> compact pill -> ring icon, `Open in <Editor>` -> icon + caret, `New chat` -> `+` icon button, **Composer primary submit (`Send ↵` / `Steer ↵` / `Queue ↵` / `Compact ↵` / `Run command ↵`) -> compact `28×26px` icon-only primary button with a distinct glyph per mode below `420px`** to protect `Model` and `Thinking` width, file size badge hidden).
   - **Tier 3 (Overflow into a single `⋮` menu):** infrequent, utility, or management actions fold into a trailing `26×26px` `⋮` ghost icon button when space runs out. Multi-action view headers (`TaskHeader`, `FileViewerHeader`, `DiffView`, `ProjectWorkspace`) use **gradual Priority+ budgeting** computed from the measured bar width, the controls actually rendered for the current state, and a protected minimum title slot: lower-priority actions move into `⋮` first while higher-priority actions remain inline, a lone `<= 26px` icon never collapses into an equal-width `⋮` trigger, and both remaining inline controls and overflow menu entries preserve their natural visual order:
     - **`TopBar` (`< 480px`):** `Reload config`, `Settings` (keeping modal ownership and focus restoration on the active trigger), and `Toggle theme`.
     - **`TaskHeader` (priority order: `Open in <Editor>` -> `New chat in checkout` -> `Choose workflow` -> `Archive` -> `Delete permanently`):** folds lowest-priority actions first into `⋮`; once any action overflows, hides the inline touch rename pencil and adds `Rename chat` at the top of `⋮`; when `Delete permanently` overflows, anchors `ConfirmItemDelete` to `⋮` just as the sidebar menu does.
     - **`FileViewerHeader` (priority order: `Open in <Editor>` -> `Copy file contents` -> `Git blame` -> `Refresh` -> `Expand/Restore width` -> `Download` -> `Open in new tab`):** hides the size badge (Tier 2) before overflowing actions, keeps `Preview | Raw` pinned when rendered, and preserves disabled `Git blame` reasons inline inside `⋮`.
     - **`DiffView` (priority order: `Open in <Editor>` -> `Word wrap` -> `Expand/Collapse context` -> `Refresh diff` -> `Open in Files` -> `Expand/Restore width` -> `Open in new tab`):** keeps change steppers (`↑` / `↓`, text diffs only) and file steppers (`‹ n/m ›`) pinned, omits the directory prefix ahead of the filename once actions overflow or width drops below `460px` (keeping the full path in `title` and `PathCopyMenu`), and preserves disabled `Open in Files` reasons inline inside `⋮`.
     - **`ProjectWorkspace`:** keep the ghost `+` visible, narrow the checkout switcher first, then move `Open in <Editor>` into `⋮` while preserving its missing-checkout disabled reason.
     - Compact top or bottom bars whose full action set already fits with comfortable breathing room once Tier 2 compaction applies (such as `SessionHeader`, `Composer` toolbar with icon-only submit, and `PendingGroup` inline edit toolbar) stay inline without adding a `⋮` menu.
   - **Explicit bar-nature exceptions:** dynamic tab strips (`Terminal`) scroll only the tab strip internally (`overflow-x: auto`) while keeping trailing actions (`+`, `Expand`) pinned; headers and footers containing text inputs, alerts, or read-only status notices (`BoardHeader` search/scope, inline `Rename`, unavailable-model alerts in `Composer`, `ArchivedBar`/`RemovedWorktreeBar`, and `Terminal` bottom diagnostics) wrap cleanly rather than clipping or squeezing controls.

### External editor controls

Place **Open in <Editor>** in the header’s context tools as a `26px` quiet-chrome split control. The editor half launches immediately; the caret opens presets and an inline local/SSH connection override. Reserve a fixed label slot so changing presets or hovering never moves adjacent controls. Use compact icon-plus-caret controls in File Viewer and Diff View, and collapse chat and project header labels with a container query when the header is narrow. When a compact header moves **Open in <Editor>** into the `⋮` overflow menu, expose the same local/SSH connection override through a **Connection settings…** entry inside its submenu (keeping sidebar and tree row menus preset-only). Retain accessible names when labels are hidden. Keep a focusable explanation when the checkout is known to be unavailable, and omit the control when there is no absolute host path.

### Center-stage inspection

Open files, diffs, and Hosted Review inline in the center stage, not in an inspection drawer. Keep docked sidebars usable, and keep the underlying conversation, draft, or overview at its previous position. Switching Inspector tabs leaves the current inspection open. Selecting another item replaces it; reselecting the active item returns to its parent. Opening an inspection from a narrow floating Inspector dismisses that overlay.

In Diff View, group `Split | Unified`, `Word wrap`, and `Expand/Collapse context`, followed by a divider, compact in-file change steppers (`↑` / `↓`, wrap-around across all rendered text sections, `Alt+Shift+F5` / `Alt+F5` working even while editing in CodeMirror, disabled with `No changes` when identical, omitted on non-text diffs), another divider, **Open in Files**, file steppers with a `<current>/<total>` counter, and refresh in the header. When a text diff overflows vertically, replace the diff scrollport's native vertical scrollbar with a `14px` right-edge overview scrollbar combining a translucent draggable viewport thumb with proportional diff markers (green for additions, red for deletions, split red/green for modifications, and subtle horizontal dividers between stacked sections). Place **Open in Files** immediately before `Previous file` / `Next file` in the Workbench diff header (closing the diff, opening the file in `FileViewer`, and positioning it in `Files > Project`, opening the docked `Files` sidebar on desktop without covering the file with a floating drawer on narrow screens) and keep **Show in Files** first in the shared Changes file menu (revealing the file in `Files > Project` without opening a preview); when the file is deleted, outside Project Files, or Project Files is unavailable, keep it visible as disabled with a focusable tooltip in the diff header and an inline reason in the Changes menu, and omit it in standalone diff tabs where no Files panel exists. Favor Unified when the diff area is too narrow for split columns. `[` and `]` step between files while the diff is exposed. Show the branch in the metadata bar. On narrow panes, keep `←` Back, the path with its copy control, change steppers (`↑` / `↓`), and file steppers inline while moving secondary display and utility tools into the shared `⋮` overflow menu. `Open in new tab` opens a dedicated diff view with a collapsible, read-only Changes list.

In source and diff editors, use ordinary text selection for gutter clicks and Shift-click ranges. A deep link selects and reveals its lines once in source mode. Interactive selections never trigger navigation, persistent highlights, or header chips. Keep whole-file paths in the header copy menu (`PathCopyMenu`); for selected source or current working-tree text, put line references above a divider and retain the suffix in narrow previews. A caret alone targets the editor context menu and header editor launch, not header path copying.

On desktop, place `Expand to full width` / `Restore width` in the Diff and File Viewer header tools and next to `+` in the Terminal. Omit the viewer toggle in standalone tabs and when neither sidebar is open, except while already expanded. Omit the Terminal toggle when no terminal session is open, except while already expanded. Full-width focus is temporary and does not change saved sidebar preferences. `Escape` dismisses a menu or dialog first, then the Board or floating sidebar, then center focus, then one inspection level. It does not navigate away from expanded Terminal, and keystrokes inside the terminal viewport remain with the shell.

### Project Files and live inspection

Show Git file markers in a fixed trailing slot: green `U` or `A`, yellow `M` or `R`, and red `!` for conflicts. Use a matching small dot on folders with descendant changes, with conflicts taking priority over edits and edits over additions. Include ignored entries in the tree and path search and use muted styling; ignored content alone does not mark its parent as changed.

Show a single compact coverage notice per affected view. Keep the content usable, disclose the reason in Details, and offer Retry without adding a global status bar. Mark retained missing files or comparisons as out of date. When interactive HTML source changes, keep the current document running and offer Reload alongside the preview; Raw continues to show the current source.

### Project Workspace header and previews

Keep project identity and checkout metadata visible above the overview and inline previews, except in center focus. Use a 26px ghost **New chat** icon and keep the checkout switcher in the header whenever multiple checkouts are available. Place project tabs below the header, with shared Save and Discard actions outside horizontal tab scrolling (bottom bar in narrow panes). Hide the tabs and actions during inline previews without losing drafts. Keep the Hosted Review form centered in a readable, width-bounded column in both Project and Chat views, with the Inspector still usable.

## 4. Stream Scroll Navigation (Symmetrical Floating Viewport Controls)

All chronological streams — Main Chat, External Session, and Subagent Detail — share one unified virtualized, paginated scroll navigation model:

- **No header scroll controls, no stream sub-toolbars, and no manual load buttons:**
  - Do not render `↓ Latest` inside `TaskHeader` (or any view header).
  - Do not render a secondary `TRANSCRIPT (<N> ENTRIES)` toolbar (`Top`, `Latest`, `Expand all` / `Collapse all`) above the subagent transcript.
  - Do not render manual `Load earlier entries` / `Earlier activity` buttons; older and newer pages load automatically on scroll, reserving inline status UI strictly for a loading spinner or fetch-error retry.
- **History scrollbar:** use the shared [history overlay](../specs/features/web-workbench-stream-scrollbar/prd.md) at the right edge of the stream, without changing nested scrollbars or reserving header space.
- **Symmetrical floating `↑` (Jump to top) and `↓` (Jump to latest) controls:**
  - Render circular (`32×32px`) elevated floating buttons (`--sf-float-bg`, subtle border, soft shadow) centered inside the scroll viewport:
    - **Bottom-center `↓` (Jump to latest):** visible whenever the stream overflows (or newer unloaded pages exist) and the viewport is **not** at the bottom; clicking jumps directly to the live tail (reloading the tail page if detached at an earlier window) and resumes auto-follow.
    - **Top-center `↑` (Jump to top):** visible strictly when the stream overflows and the viewport is **neither at the bottom nor at the top**; clicking jumps directly to the **true beginning** of the entire conversation or subagent transcript (loading the head window from `after=0` when paginated, rather than only the top of the currently loaded page).
    - **Edge states:** when the viewport is at the live bottom (including when the stream does not overflow), both `↑` and `↓` are hidden; when a single-page stream stops overflowing, auto-follow resumes automatically for subsequent output. When at the true top of an overflowing stream, `↑` is hidden while `↓` stays visible.
  - Because both buttons float inside the scroll viewport rather than occupying header space, scrolling never shifts titles or header controls.

## 5. Queue Editing and Attachment Controls

- **Shared pending-message groups:** **Queue** and **Steering** use the same collapsible header, count badge, and `Editing` badge when collapsed during an edit. Only Queue shows the muted `Queue paused` indicator and `26×26px` ghost `▶` button (`Resume queue`) when paused without an active edit. At widths of `420px` or less, hide the pause indicator but keep `Resume queue` available. Keep attachment, `Cancel`, and `Save` controls out of both headers.
- **Self-contained inline edit card:** render editing controls inside the selected pending message, mirroring the main composer (`Attachments` strip at top, local inline validation for unavailable images, published count limits, or invalid files, bounded editor, bottom-left `26×26px` ghost `+` for images and `@` file mentions, and bottom-right secondary `Cancel` + primary `Save ↵`). Keep the main composer visible and independent.
- **Dynamic bounded list scroll:** scroll each pending-message list internally (compact at rest `~24vh` / `175px` max, expanding to `~40vh` / `300px` max while editing). Queue and Steering share a combined height budget; while editing, cap the other list at `77px`. Scroll the edited card into view.
- **Acceptance time and Sending:** show the original acceptance time in message metadata; editing or moving a message into history does not reset it. A Steering item already being sent shows a single non-interactive `Sending` pill in its metadata. Do not offer edit or withdrawal once sending starts.
- **Delivery exceptions:** show the affected message’s status (`Not delivered`, `Canceled`, or `Delivery uncertain`), acceptance time, and a separate **Restore draft** action in its metadata. Reveal the full diagnostic on demand rather than adding a permanent paragraph. Restore copies the text and images without sending or replacing an occupied draft; uncertain delivery warns about possible duplicate work.
- **Off-screen exception cue:** offer a dismissible cue in the open chat when the affected message is out of view, including when its pending group is collapsed. Selecting the cue reveals the affected message in its group or in history. Do not use workspace unread markers for this cue.
- **Uniform attachment tiles:** render valid previews and invalid/unsupported attachments in the Composer and pending-message edit cards with uniform `72×54px` tile geometry (invalid tiles may widen to a safe cap while maintaining `54px` height) and one `18×18px` circular corner `×` button that never overlaps filenames or extensions.

## 6. Spatial Stability and Accessibility

- **Zero scroll-induced layout shift:** header height, title truncation width, and right-hand button positions must remain completely static during scrolling and live streaming updates.
- **Aligned single-line pane footers:** adjacent single-line bottom strips across workbench panes (such as sidebar `Archive` / `Empty archive` and main-pane read-only bars `ArchivedBar` / `RemovedWorktreeBar`) share one canonical height token (`--sf-pane-footer-height`) and flex vertical centering so their top borders align continuously across pane dividers, while distinct multi-line input surfaces (such as the Composer) keep their own natural height.
- **Unified file and change tree rows:** hierarchical file and directory trees across inspector panes (`Files` and `Changes`) share one centralized geometry definition in `web/src/styles.css` (`--sf-tree-row-height: 22px` on hover-capable desktop pointers and `28px` on `@media (hover: none)` touch devices, `--sf-tree-indent: 16px`, `--sf-tree-padding-x: 4px`, `--sf-tree-row-gap: 5px`, `--sf-tree-chevron-width: 12px`, `.sf-tree-row`, `.sf-tree-chevron`, and `--sf-tree-depth`). Scale inline tree-row `.sf-icon-btn` actions to `--sf-tree-row-height` so hover reveals never change row height. Keep `0px` vertical gaps between consecutive directory and file rows (reserving section spacing strictly for top-level group dividers such as `STAGED` / `CHANGES` / `COMMITTED`), reserve the fixed leading chevron slot on both folders and files so peer icons align vertically, and avoid per-component row heights, vertical button paddings, or custom indent multipliers.
- **Uniform icon grid and accessible labels:** every icon-only ghost button uses a `26×26px` hit target and must provide both `aria-label` and `title` describing its exact action (for example, `Back`, `Stop subagent`, `Previous file`, `Jump to top`, `Jump to latest`, `Close`).
- **Keyboard and hover consistency:** all buttons expose clear focus-visible outlines and consistent hover states in both dark and light themes.

## 7. Relationship to Planned Features

- [`RM21`](../roadmap.md#rm21implemented-web-workbench-unified-visual-interface-rebuild) implements this guideline across all Web Workbench views together with unified stream pagination, virtualization, event taxonomy, collapsible intermediate step groups, compact bounded tool expansion, and self-contained queue editing (see [`docs/specs/features/web-workbench-visual-rebuild/`](../specs/features/web-workbench-visual-rebuild/prd.md)).
- The right Inspector's **Files** (`RM14`) and **Terminal** (`RM13`) tabs follow the quiet-chrome header rules and use the existing Inspector toggle. All Inspector tabs share the wider resize range introduced with `RM13`; Terminal adds neither a bottom panel nor a separate Top Bar toggle.
