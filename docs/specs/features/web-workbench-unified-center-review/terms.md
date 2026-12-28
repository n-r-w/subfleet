# Feature Glossary: Web Workbench Unified Center Stage and Diff Review

Shared workspace terms (for example, **operator**, **subagent**, **session**) are defined in [`docs/terms.md`](../../../terms.md) and [`docs/specs/features/web-workbench-project-workspace/terms.md`](../web-workbench-project-workspace/terms.md).

- **center stage**: The primary central viewing area of Web Workbench between the left Chats sidebar and the right Inspector, hosting either the active conversation/overview or an active inspection view.
- **inspection view**: A focused detail surface opened in the center stage without leaving the current chat, external session, or project workspace (Subagent Detail, Diff View, File Viewer, or Hosted Review form).
- **full-width focus mode**: A temporary expanded state of an inspection view (`Diff View` or `File Viewer`) or the embedded `Terminal` that covers the workspace area beneath the Top Bar to maximize reading and command-output width, returning to the normal layout on exit without losing the active center view or saved sidebar dock preferences.
- **split diff**: A side-by-side change comparison showing the previous version of a file in the left column and the updated version in the right column with aligned rows.
- **unified diff**: A single-column change comparison stacking removed and added lines sequentially with paired line numbers.
- **hunk**: A contiguous group of changed lines together with its immediate surrounding context lines inside a file diff.
- **unmodified context**: Unchanged lines above the first hunk, between consecutive hunks, or below the final hunk that start collapsed in a diff and can be revealed on demand.
- **standalone diff tab**: A dedicated browser tab displaying a file diff and its collapsible changed-files list without the main Workbench chat or Top Bar chrome.
- **path-copy menu**: A compact copy-action control next to a file's header path that reveals explicit choices for copying relative or absolute file paths (or line references when lines are selected).
