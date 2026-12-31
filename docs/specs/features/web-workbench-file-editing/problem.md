# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md) and [`docs/terms.md`](../../../terms.md).

- **File Viewer**: The Web Workbench file inspection surface (`FileViewer`), displayed either inline in the center inspection stage or in a standalone `/files/:token` browser tab.
- **Diff View**: The Web Workbench Git diff surface (`DiffView`), displayed either inline in the center inspection stage or in a standalone diff browser tab.
- **Working-tree file**: The current file on disk in the active checkout (as distinct from Git index blobs, `HEAD`, or historical commits).
- **Source-capable file**: A regular UTF-8 text file within the File Viewer inline byte limit (`text`, `markdown`, or `html` preview kinds).

## Context

Developers working in Subfleet Web Workbench inspect code, configuration, and documentation continuously through the center inspection stage (`FileViewer` and `DiffView`), standalone viewer tabs, live filesystem/Git monitoring, Git blame, line selection, and right-click reference menus. Two additional capabilities—unified in-view find (`RM53`) and symbol-level code navigation (`RM65`)—operate on the exact same `FileViewer` and `DiffView` code surfaces.

## Observed Problem

- **PRM.01**: Developers reviewing files or working-tree diffs in Web Workbench cannot make quick edits and save changes in place, forcing repeated context switches to an external desktop editor or terminal.
  - **PRB.01**: Read-only `FileViewer` blocks small in-place edits. When a developer inspects a source file, configuration file, or Markdown/HTML document in `FileViewer` and spots a typo, config tweak, or small bug fix, `FileViewer` renders static read-only HTML rows (`highlight.js`) with no editing or save capability. The developer must leave the browser, open an external editor, apply the edit, save, and wait for live refresh in Workbench.
  - **PRB.02**: Read-only `DiffView` blocks editing working-tree changes while reviewing them. When reviewing an agent's unstaged or untracked working-tree changes in `DiffView`, the developer cannot adjust a line directly alongside the comparison baseline; they must open the file externally or switch views, losing the visual diff context while making minor fixes.
- **PRM.02**: The current `FileViewer` and `DiffView` surfaces rely on two separate, read-only rendering engines (`highlight.js` paginated HTML tables for files and read-only `@pierre/diffs` Shadow DOM for diffs), while `DraftEditor` already ships a third engine (`CodeMirror 6`). Adding in-view find (`RM53`), file/diff editing (`RM64`), and LSP code navigation (`RM65`) on top of fragmented read-only renderers would force implementing search, highlighting, coordinate mapping, and interaction layers multiple times across incompatible DOMs.
  - **PRB.03**: Duplicated cross-cutting features across renderers. Implementing `RM53` on `CodeViewer`'s 2,000-line paginated tables and `@pierre/diffs`'s open Shadow DOM—only to introduce an editor engine afterward for `RM64` and symbol hit-testing for `RM65`—would require building and maintaining parallel search, highlight, selection, and coordinate-mapping engines for read mode versus edit mode.
  - **PRB.04**: Artificial pagination and highlight cutoffs on large files. `CodeViewer` splits files above 2,000 lines into manual pages and drops syntax highlighting above 256 KiB or 10,000 lines, degrading continuous reading, editing, and searching in larger files well within the 2 MiB inline preview cap.

## Affected Audience

- Solo developers reviewing, editing, searching, and navigating project and host source files inside Subfleet Web Workbench across desktop and narrow viewports.

## Evidence

- `docs/specs/features/web-workbench-file-editing/proposal.md` defines the need to edit and save open text files directly in `FileViewer` and on the working-tree side of `DiffView` (with the comparison version read-only) while leaving an architectural extension point for future completion providers.
- `docs/specs/features/web-workbench-code-navigation/proposal.md` defines symbol-level Go to Definition (`Ctrl/Cmd+click`) and Find References (right-click) on the same code surfaces.
- `web/src/components/fileviewer/CodeViewer.tsx` and `web/src/components/fileviewer/highlight.ts` render read-only `<table>` rows paginated at `MAX_VISIBLE_LINES = 2000` with `highlight.js` capped at 256 KiB / 10,000 lines.
- `web/src/components/changes/DiffPatchPart.tsx` renders read-only `@pierre/diffs` `<FileDiff>` Shadow DOM widgets fed by two-phase `/diff` + `/diff/contents` fetches.
- `api/operator/main.tsp` exposes read-only file inspection (`GET /files/{token}`, `POST /files/open`) and diff reads, with no general file-save endpoint.

## Impact

- **HIGH (Review-to-fix latency):** Small edits during agent code review require launching an external editor and leaving diff context on every fix.
- **HIGH (Engineering maintenance and rework risk):** Implementing `RM53`, `RM64`, and `RM65` without first unifying the `FileViewer`/`DiffView` code engine duplicates search, highlighting, and symbol coordinate logic across incompatible renderers.
- **MEDIUM (Large-file ergonomics):** Manual 2,000-line paging interrupts continuous reading and editing on files under the 2 MiB limit.

## Current State

- `FileViewer` renders read-only `highlight.js` HTML tables with manual 2,000-line paging, Git blame cells, line selection, and live refresh.
- `DiffView` renders read-only `@pierre/diffs` diffs in Split or Unified layouts with lazy context expansion via `/diff/contents`.
- Neither surface supports editing, dirty-buffer tracking, save conflict handling, in-view find, or symbol navigation.
- `CodeMirror 6` (`@codemirror/view`, `@codemirror/state`, `@codemirror/commands`, `@codemirror/autocomplete`) is already installed and bundled for the chat draft composer.

## Desired State

- `FileViewer` (source mode) and `DiffView` (working-tree editable diffs and read-only diffs) run on one unified, virtualized code-editor architecture so developers can edit and save open text files directly in `FileViewer` or on the working-tree side of `DiffView` while keeping comparison versions read-only, preserving Git blame, live refresh, line selection, and adaptive headers—and allowing unified find (`RM53`), code navigation (`RM65`), and future AI completion providers to be built once on the same engine.

## Problem Boundary

Covered:
- Direct editing and saving of authorized UTF-8 text files (`text`, `markdown`, `html` in source/`Raw` view) in `FileViewer` (center inspection stage and standalone `/files/:token` tab).
- Direct editing and saving of the current working-tree file on the modified side of `DiffView` (center inspection stage and standalone diff tab), while keeping all comparison baselines and non-working-tree diffs (`staged`, `committed`, `commit`, deleted files) read-only.
- Establishing the shared code-engine foundation used by `RM64`, `RM53`, and `RM65` plus an extension point for future completion providers.

Excluded:
- AI autocomplete, ghost-text model calls, or LSP completion providers in the initial editing release (only the editor extension point is established).
- Creating, renaming, or deleting files from the editor surface, or editing binary/image/PDF/oversized (`> 2 MiB`) files.
- Editing Markdown or HTML in rendered `Preview` mode (WYSIWYG).
- Multi-user collaborative editing or SQLite storage of unsaved drafts.

## Assumptions

- Target browsers are modern Chromium, Firefox, and Safari versions already supported by Web Workbench and `CodeMirror 6`.
- Subfleet operates as a local single-developer daemon where file writes use existing checkout/host admission policies and OS permissions.

## Open Questions

None.
