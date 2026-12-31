# RM69: Unified Editor Selection and Context Menu in File Viewer and Diff View

## Overview

In the File Viewer (`CodeSourceSurface`), two selection mechanics currently collide: ordinary editor text selection (for copying and editing) and a separate sticky line-range state (`selectedRange`) built for copying line references. Finishing any mouse or keyboard text selection populates `selectedRange`, which feeds back into the `lineStart` jump locator and immediately scrolls the start line to the center of the viewport, paints permanent full-line highlight bars that remain stuck across subsequent clicks, and adds an `L<start>-<end> ×` chip to `FileViewerHeader`. Meanwhile, the custom right-click menu in the File Viewer only opens when `selectedRange` is already active and disables itself when right-clicking directly on selected text, while Diff View (`CodeDiffSurface`) exposes no custom context menu or line-reference copying at all.

This feature removes the sticky line-selection state, permanent line highlight, header line chip, and selection-triggered scroll jumps, replacing them with one standard editor selection model and a unified IDE-style right-click context menu shared across File Viewer and Diff View, while preserving native touch copy/paste on mobile and transparent degradation over plain LAN HTTP.

[Interactive mockup](mockup.html)

## Planned Scope

### 1. Single Standard Selection Model (File Viewer and Diff View)

- **Remove sticky line selection:** Retire `selectedRange`, permanent `sf-line-target` full-line highlight decorations, the `L<start>-<end> ×` chip in `FileViewerHeader`, and the narrow-width `Clear line selection` entry in the header overflow (`⋮`) menu.
- **Zero scroll jump on selection:** Keep incoming deep-link jump locators (`lineStart`/`lineEnd`) completely separate from interactive editor selection so selecting text or clicking lines never re-centers the viewport.
- **Caret and selection as one line target:** Inside code and current-side diff editors, the active caret line is already a single-line target (`#L24`), and any multi-line selection is a range target (`#L18-L24`, excluding a trailing column-0 boundary when selection ends at the start of the following line).
- **Standard gutter line selection:** Clicking a line number selects that line as an ordinary editor selection; `Shift+click` extends the selection range. Clicking back into code collapses the selection normally.
- **Incoming deep links (`#L18-L24` from chat or URL):** Scroll once to the target line on arrival (switching Markdown/HTML to `Raw` as today) and apply an ordinary editor selection across the target range so it clears automatically on the first click or edit, without sticky full-line highlight bars or a header chip.

### 2. Unified Desktop Right-Click Context Menu

Open one shared Ant Design context menu on desktop mouse right-click (`pointerType !== 'touch'` / hover-capable pointers) across `CodeSourceSurface` (plain text and `Raw` Markdown/HTML) and `CodeDiffSurface` (both `Split` and `Unified` layouts). Leave rendered `Preview` surfaces (Markdown prose, HTML iframes) and `<a href>` links to the browser.

- **Selection preservation:** Right-clicking inside an active selection preserves it and targets that selection (`Cut`, `Copy`, `#L<start>-L<end>`, `Open in <Editor>` at `start`). Right-clicking outside a selection (or with no selection) moves the caret to the clicked position/line and targets that single line (`#L<line>`).
- **Native browser menu escape hatch:** `Shift+Right-click` bypasses the custom menu and opens the native browser context menu (`Paste`, `Inspect`, browser translation, extensions), matching the existing convention in timeline streams.
- **Editable surfaces (File Viewer when not stale; working-tree side of Diff View):**
  1. **Cut** (`Ctrl+X` / `⌘X`) — disabled when selection is empty; copies via the shared clipboard helper (`navigator.clipboard.writeText` with `execCommand('copy')` fallback) and deletes through a CodeMirror transaction so undo history works.
  2. **Copy** (`Ctrl+C` / `⌘C`) — disabled when selection is empty; works over both HTTPS and plain HTTP.
  3. **Paste** (`Ctrl+V` / `⌘V`):
     - When clipboard read is supported (`navigator.clipboard?.readText`, such as HTTPS, `localhost`, or a future desktop bridge): enabled and inserts text through a CodeMirror transaction (with a non-blocking shortcut hint toast if the user denies permission).
     - When clipboard read is unavailable (for example, plain LAN HTTP where `window.isSecureContext` is `false`): remains visible as a disabled item labeled **`Paste (restricted)`** with a compact OS-appropriate shortcut badge (**`Use Ctrl+V`** on Windows/Linux or **`Use ⌘V`** on macOS) and an explanatory tooltip (`Clipboard read is unavailable over plain HTTP. Press Ctrl+V or Shift+Right-click.`).
  4. **Select all** (`Ctrl+A` / `⌘A`) — selects the document in the clicked editor pane.
  5. *Divider*
  6. **Copy relative line reference** (omitted when file is outside the checkout base) and **Copy absolute line reference** — display the resolved `#L<n>` or `#L<start>-L<end>` tag in the right-aligned slot so the exact target is unambiguous without a header chip.
  7. *Divider*
  8. **Open in `<Editor>`** — displays target line `L<n>` when applicable and keeps the existing editor preset submenu arrow (`useOpenInEditorMenuItem`); omitted when no openable host path exists (for example, deleted files or stale/missing files).
- **Read-only surfaces (stale File Viewer, non-working staged/committed diffs, Diff Split left/baseline pane, Unified deleted chunks):**
  - Omit **Cut** and **Paste** completely (permanently disallowed in read-only contexts).
  - Keep **Copy** (including copying DOM-selected text from Unified `cm-deletedChunk` widgets) and **Select all**.
  - On Diff **baseline** surfaces (Split left pane `a`, Unified `cm-deletedChunk`, and wholly deleted files), copy **plain file paths** (`Copy relative path` / `Copy absolute path`) without `#L...` line numbers, because baseline line numbers belong to an older revision and would point to shifted or nonexistent lines in the current file on disk. Omit **Open in `<Editor>`** for deleted files.

### 3. Mobile / Touch Behavior and Header `PathCopyMenu`

- **Preserve native OS touch callout:** On touch devices (`pointerType === 'touch'` or `@media (hover: none)`), never intercept long-press `contextmenu` on code or diff text so native iOS/Android `Cut | Copy | Paste | Select All` bars continue to work over plain LAN HTTP.
- **Header `PathCopyMenu` dynamic selection awareness:**
  - When no text/line range is selected, `PathCopyMenu` in both `FileViewerHeader` and `DiffView` offers `Copy relative path` and `Copy absolute path` (whole file).
  - When an ordinary editor selection is active on a current-side surface (for example, after selecting code on mobile or tapping a line number in the gutter), `PathCopyMenu` reads the active CodeMirror selection on demand (which persists across header button blur) and shows `Copy relative line reference` and `Copy absolute line reference` above a divider followed by whole-file `Copy relative path` and `Copy absolute path`, using middle-truncated path previews so the `#L...` suffix remains visible on narrow mobile widths.
- **Header `Open in <Editor>`:** Continues launching the file at the active editor line when a current-side source file is open.

## Coordination Notes

- **Guidelines update:** When implemented, update `docs/guidelines/ui-controls-and-navigation.md` (`Row context menus`, `FileViewerHeader` responsive overflow rules, and `Center-stage inspection`) to replace the legacy `RM44` highlighted-row menu and `L...` line chip rules.
- **Alignment with `RM65` (Code navigation):** `RM65` will extend this same unified desktop editor context menu with **Go to Definition** / **Find References** when host LSP navigation is added.
- **Alignment with diff overview scrollbar:** Coordinate edits in `CodeDiffSurface.tsx` and `DiffView.tsx` if diff overview scrollbar changes are in flight.

## Open Questions

Full formal specifications (`problem.md`, `terms.md`, `prd.md`, `solution.md`) have not yet been authored. Remaining low-impact details to verify during implementation:

- **QST.01 (LOW):** In `CodeDiffSurface` for read-only non-working diffs (`Staged`, `Committed`, or historical `Commit` layers), should the right-hand (`after`) pane keep `#L...` line references (matching the after-side snapshot) or restrict `#L...` strictly to working-tree diffs?
- **QST.02 (LOW):** On keyboard `ContextMenu` / `Shift+F10` inside `CodeSourceSurface` or `CodeDiffSurface`, should the custom context menu open anchored at the active caret coordinates?
