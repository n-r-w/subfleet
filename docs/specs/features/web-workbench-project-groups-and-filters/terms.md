# Web Workbench project groups and filters glossary

See the [Subfleet glossary](../../../terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [work stages glossary](../web-workbench-work-stages/terms.md) for general daemon, project, work stage, and Workspace board terminology.

- **Project group**: A durable, operator-managed named label in SQLite with a stable identifier that can be assigned to zero, one, or multiple projects (many-to-many). Distinct from a sidebar project section (`WebTaskGroup`), which groups chat cards belonging to a single project.
- **Ungrouped (virtual group)**: A synthetic filter category representing every project with zero assigned project groups, including explicitly registered projects with no group memberships, unregistered/observed directories, and pathless external sessions (`Unknown project`).
- **Global group scope**: The operator's currently selected set of project groups (and/or virtual `Ungrouped`) in `TopBar`, persisted per browser in `localStorage`. When empty (`All groups`), no group restriction applies; when non-empty, union (OR) filtering applies across Chats, Archive, collapsed `Chats` unread/failure badges, Workspace board, and default History search.
- **Sidebar search mode**: An explicit search target selector (`All`, `Projects`, `Chats`) prefixed to the Chats sidebar search input that controls whether the text query matches project names/paths, chat metadata, or both.
- **Stages and folding popover**: A single floating popover anchored to the Chats sidebar filter icon that combines the searchable work-stage multi-select and the parked-item folding preference, replacing the legacy inline filter drawer.
- **Active stage chips**: A compact horizontal strip rendered below the Chats sidebar toolbar displaying each currently selected work-stage filter as a removable chip with one-click clear.
