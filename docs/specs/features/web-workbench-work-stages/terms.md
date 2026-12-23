# Web Workbench work stages glossary

See the [Subfleet glossary](../../../terms.md) and the [Web Workbench glossary](../web-workbench/terms.md) for general daemon, operator, orchestrator, managed chat, external session, and workflow terminology.

- **Work stage**: An optional, operator-managed label describing where a chat or external session stands in the operator's own work lifecycle (for example, `Research`, `Implementing`, `Waiting PR review`, or `Blocked`). Independent of live execution status, unread markers, active MCP workflows, and archive state.
- **Stage category**: One of four fixed semantic buckets to which every work stage belongs (`Research`, `Active`, `Waiting`, `On hold`). Defines the stage's visual icon shape and color token, sidebar ordering tier, board column placement, and whether the stage is treated as parked in the sidebar.
- **Parked stage**: A work stage belonging to the `Waiting` or `On hold` category, representing work that is not ready to archive but cannot be advanced by the operator right now.
- **Unstaged task**: A managed chat or external session with no assigned work stage.
- **Workspace board**: A temporary full-width two-dimensional overlay opened below the top bar that organizes active tasks across project swimlanes (rows) and stage categories (columns), with an optional inline `Unstaged` leftmost column and a single-project Kanban focus mode, dismissed via `×`, `Escape`, or selecting a task.
- **Project swimlane**: A collapsible horizontal row on the Workspace board belonging to one project, aligning that project's unstaged and staged tasks side by side across stage categories.
- **Stage picker**: A compact bounded popover with instant text filtering used to assign or clear a task's work stage from the chat header, board card, or sidebar item menu.
- **Manage stages**: A Web Workbench dialog allowing the operator to create, rename, reorder within categories, change category, or delete custom work stages.
