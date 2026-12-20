# Web Workbench project, chat, and session archiving and deletion glossary

See the [Subfleet glossary](../../../terms.md) and the [Web Workbench glossary](../web-workbench/terms.md) for general session, subagent, managed chat, external orchestrator, and workflow terminology.

- **Active workspace list**: The default list of non-archived managed chats and external sessions displayed in the left sidebar of Web Workbench.
- **Archive**: A separate read-only space within the left sidebar that holds archived managed chats and external sessions out of the active workspace list (and out of default `sfw` / `/api/v1/projects` views) until restored or permanently deleted.
- **Archived item**: A managed chat or external session moved to the Archive. Its transcript, activity, and changes remain readable, while new messages cannot be sent until it is restored.
- **Permanent deletion**: Irreversible removal of a managed chat, external session, or all items belonging to a project (together with their delegated subagents, workflow runs, activity, operations, and uploaded image blobs) from Subfleet storage, without modifying repository files or local Git changes on disk.
- **Project group**: A derived set of top-level tasks sharing the same canonical project key (`project_key`), including the synthetic `Unknown project` group for pathless external tasks.
- **Project-level action**: An archive, restore, or permanent deletion operation targeting a project's tasks by canonical `project_key` regardless of current sidebar search, pagination, or filters.
