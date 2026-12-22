# UI Buttons, Header Navigation, and Stream Scroll Controls Guidelines

This guideline defines the single canonical convention for button visual hierarchy, panel header layout, step-back and dismissal transitions, and stream scroll navigation across Subfleet's Web Workbench.

For dates, times, durations, entity icons, lifecycle status marks, and horizontal text truncation priority, see [`ui-time-and-metadata.md`](ui-time-and-metadata.md).

## 1. Surface Separation: Quiet Chrome vs. Critical Path and Dialogs

Choose a button's visual weight by its **surface and role**, not by ad-hoc per-screen styling.

### Zone A: Quiet Chrome (Headers, Top Bar, Toolbars, Sidebars, List Rows)

All navigation, utility, and routine control buttons inside view headers (`TaskHeader`, `SessionHeader`, `DiffView`, `FileViewerHeader`, `Chats` archive header), `TopBar`, panel toolbars, and list rows use **borderless `26×26px` ghost icon buttons** (`type="text"`):

- **Neutral utility / navigation (`ghost`):** muted icon (`--sf-text-muted`) with transparent background and border at rest, shifting to `--sf-surface-hover` and `--sf-text` on hover (for example, `←` Back, `×` Close, `Archive`, `‹` / `›` Prev/Next file, `↻` Refresh, `Copy`, `Download`, `↗` Open in new tab, `TopBar` reload/theme/sidebar toggles, and Composer `+`).
- **Destructive hover on `Delete`:** neutral muted icon at rest so it does not compete visually with active status, shifting to red (`--sf-hl-keyword`) with a soft red tint on hover and while its confirmation popover is open.
- **In-header interrupt (`ghost danger`):** `Stop` in active chat and subagent headers uses the **same borderless `26×26px` ghost icon slot** (circle-stop icon) colored red (`--sf-hl-keyword`), with a soft red hover tint. Do not render a bordered or filled text pill for `Stop` in a header; the explicit confirmation popover/modal (`Stop chat?` / `Stop subagent?`) carries the framed confirmation buttons. While stopping is in flight, render a red loading spinner in the same `26×26px` slot so adjacent controls and titles never shift.
- **Segmented mode toggles:** compact view-mode switchers inside a header (such as `Preview | Raw` in File Viewer) remain inline in the right-hand tool group alongside ghost icon utilities.

### Zone B: Dialogs and Critical Path

Framed and filled text buttons (`Primary`, `Danger`, `Secondary`) are reserved exclusively for confirmation dialogs, forms, and critical-path actions where the user commits a decision or unblocks a primary workflow:

- **Primary (filled accent):** at most **one** primary action per screen, form, or modal (for example, `Send ↵` / `Queue ↵` / `Steer ↵` in the Composer, `Create chat` in the New Chat modal, and blocked-state recovery actions such as `Resume chat`, `Retry launch`, or `Restore` when a chat cannot accept input).
- **Danger (framed red tint):** irreversible or interrupting confirmation actions inside dialogs/popovers (for example, `Stop chat`, `Stop subagent`, `Delete permanently`, `Empty archive`) and critical connectivity recovery (`Reconnect` in `TopBar` when disconnected).
- **Secondary (framed neutral text):** secondary dialog/form actions (`Cancel`, `Try again`, `Retry`) and in-stream pagination buttons (`Load more`, `Load earlier`). Do not use framed `Secondary` buttons for header navigation or icon utilities.

### Interactive Inline Chips vs. Static Tags

Clickable triggers embedded in metadata strips or rows (such as the parent-session `corner-left-up` chip, active workflow popover trigger, or inline subagent navigation links) must remain visually distinct from non-interactive badges (role tags, branch pills, numeric counters) via interactive color and hover feedback.

## 2. Panel Header Anatomy and Transition Semantics

Every view header follows one consistent left-to-right structure across the entire Web Workbench:

```text
[ ← Back ]  [ Entity Icon ]  Title ...                  [ Context Tools ]  |  [ Lifecycle / × Close ]
```

1. **Leading edge (top-left): `←` Back (step back to parent view).**
   - Any view drilled into from a parent context — Subagent Detail, Diff View, nested File Viewer, and Chats Archive — places a borderless `26×26px` `←` ghost icon button at the far left, directly before the entity icon and title, with an explicit accessible `aria-label` and `title` (`Back` or `Back to chats`).
   - Placing `←` on the left permanently separates navigation from right-side actions (`Stop`, file paging, and dismissal) across the full header width.
   - Never render a text-bordered `← Back` button on the top-right, and never use a plain-text `← Back to chats` link that breaks header alignment.
2. **Trailing edge (top-right): Context tools, optional divider, and lifecycle/dismissal controls.**
   - **Left of divider (context tools and actions):** active-work `Stop` in chats/subagents; `‹` / `›` file steppers and `↻` refresh in Diff View; `Preview | Raw`, `Copy`, `Download`, and `Open in new tab` in File Viewer.
   - **Vertical divider (`1px × 16px`, `--sf-border`):** render between two distinct right-hand groups (for example, between `Stop` and `Archive`/`Delete`, or between file tools and `×` Close). Omit when only one group is present.
   - **Far right (lifecycle or dismissal):** `Archive` and `Delete` on tasks; `×` Close on overlays, drawers, and modals.
   - **Coexistence of `←` Back and `×` Close in drawers:** when a drawer (such as File Viewer) supports multi-step navigation, keep `←` Back on the top-left (step back one file) and `×` Close on the top-right (dismiss the entire drawer in one click) simultaneously rather than hiding `×` when `←` appears.
3. **Distinct glyphs for item paging vs. Back navigation.**
   - Use chevron icons (`‹` / `›`) for previous/next item stepping (such as Diff View files) rather than arrow icons (`←` / `→`), so item paging is never confused with `←` Back.
4. **Loading and error fallback headers.**
   - Fallback headers rendered during lazy-chunk loading or error recovery must preserve the same ghost icon navigation (`←` on the left when applicable, `×` on the right) rather than reverting to unstyled text buttons.

## 3. Stream Scroll Navigation (Floating Viewport Control)

All chronological streams — Main Chat, External Session, and Subagent Detail — share one unified scroll navigation model:

- **No header scroll controls and no stream sub-toolbars:**
  - Do not render `↓ Latest` inside `TaskHeader` (or any view header).
  - Do not render a secondary `TRANSCRIPT (<N> ENTRIES)` toolbar above the subagent transcript.
  - Do not render `Expand all` / `Collapse all` or `Top` (`↑`) controls. Chronological streams are tail-oriented and paginated (with subagent transcript pagination tracked in `RM28`), so a `Top` jump cannot reliably reach the start of multi-hour sessions without pulling hours of history, and `Expand all` degrades usability on large transcripts.
- **Shared floating `↓` (Jump to latest) button:**
  - Render one circular (`32×32px`) elevated floating button (`--sf-float-bg`, subtle border, soft shadow) centered near the bottom edge of the scroll viewport — positioned directly above the Composer in managed chats and above the bottom viewport edge in read-only streams (External Session, Subagent Detail).
  - **Auto-follow visibility:** hidden while the viewport is at the live tail (auto-following); appears smoothly when scrolled away from the bottom, acting as a non-intrusive cue that auto-follow is paused; clicking scrolls to the latest entry and resumes auto-follow.
  - Because the button floats inside the scroll container rather than occupying header space, scrolling never shifts titles or header buttons.

## 4. Spatial Stability and Accessibility

- **Zero scroll-induced layout shift:** header height, title truncation width, and right-hand button positions must remain completely static during scrolling and live streaming updates.
- **Uniform icon grid and accessible labels:** every icon-only ghost button uses a `26×26px` hit target and must provide both `aria-label` and `title` describing its exact action (for example, `Back`, `Stop subagent`, `Previous file`, `Jump to latest`, `Close`).
- **Keyboard and hover consistency:** all buttons expose clear focus-visible outlines and consistent hover states in both dark and light themes.

## 5. Relationship to Planned Features

- [`RM21`](../roadmap.md#rm21planned-web-workbench-ui-consistency-audit-and-unified-controls-headers-and-stream-navigation) implements this guideline across all Web Workbench views and extracts shared header and floating scroll-navigation primitives (aligning with `RM17`).
- [`RM28`](../roadmap.md#rm28planned-subagent-transcript-backward-pagination-and-virtualization) aligns subagent transcript loading and rendering with Main Chat (`History`) via cursor-based backward pagination and virtualization so multi-hour autonomous subagents stay bounded and share the same stream mechanics.
- Upcoming timeline features (`RM22`, `RM23`) and new panels (`RM13`, `RM14`) must follow the quiet-chrome header rules and floating stream navigation defined here without reintroducing stream sub-toolbars or header scroll buttons.
