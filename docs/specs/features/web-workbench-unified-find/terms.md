# Terms and Definitions

See also the [Subfleet glossary](../../../terms.md), the [Web Workbench glossary](../web-workbench/terms.md), the [Session Memory and Search glossary](../session-memory-and-search/terms.md), and the [File Editing glossary](../web-workbench-file-editing/terms.md).

- **In-view find**: Searching for text within the currently active Workbench reading or editing surface (a managed chat, a subagent session, an opened file, or a Git diff) without leaving that surface.
- **Find bar**: The compact, non-modal search control anchored inside a scrollable view for entering a query, viewing match counts or status, and stepping through matches.
- **Center inspection stage**: The inline center-stage Workbench panel (`CenterInspectionStage`) displaying opened files, Git diffs, or Hosted Review while keeping docked sidebars usable.
- **File viewer**: The Workbench surface that displays and edits an inspected file's content, presented either inside the center inspection stage or in a standalone `/files/:token` browser tab.
- **Source view**: The virtualized `CodeMirror 6` textual presentation of a file used for text/code files and for Markdown or HTML files switched to `Raw` mode (`RM64`).
- **Rendered preview**: The formatted visual presentation of a Markdown or HTML file when `Preview` mode is active.
- **Diff viewer**: The Workbench surface (`DiffView`) inside the center inspection stage or standalone diff browser tab (`/tasks/:taskId/diff`, `/projects/:projectKey/diff`) that displays a file's `Staged`, `Unstaged`/`Untracked`, `Committed`, or single-`Commit` Git comparisons on the unified `CodeMirror 6` diff surface (`RM64`).
- **Active match**: The currently selected match for the active find query, stepped to by navigation controls and scrolled into view.
- **Standard find shortcut**: The platform-standard keyboard gesture for searching within the active document (`Cmd+F` on macOS, `Ctrl+F` on Linux and Windows).
- **Global history search**: Cross-conversation search invoked from the Top Bar (`Cmd+K` / `Ctrl+K`) to locate passages across chats and projects, distinct from in-view find.
