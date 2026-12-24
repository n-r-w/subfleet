# Web Workbench worktrees glossary

See the [Subfleet glossary](../../../terms.md) and the [Web Workbench glossary](../web-workbench/terms.md) for daemon, operator, orchestrator, managed chat, external session, worktree, and workflow terminology.

- **Registered project**: A first-class persisted project record in Subfleet (explicitly added by the operator or created when a folder is opened) that owns project-level configuration such as a default worktree setup script and linked worktrees, remaining accessible in Web Workbench even when it has no active chats.
- **Main checkout**: The primary working tree directory of a Git repository where the project originally lives, distinct from any linked worktree.
- **Linked worktree**: An additional working tree attached to a Git repository, checked out in its own directory on its own branch while sharing Git history and common metadata with the main checkout.
- **Managed worktree**: A linked worktree created through Subfleet inside Subfleet's configured worktree storage root and tracked in the project's worktree list.
- **Imported worktree**: A linked worktree created outside Subfleet and explicitly registered by the operator in a project's worktree list without transferring disk deletion ownership to Subfleet.
- **Ephemeral agent worktree**: A temporary linked worktree created autonomously by an agent or delegated subagent during task execution (for example, to isolate a subtask before merging and deleting it), excluded from the project's explicit worktree list.
- **Base reference (base ref)**: A remote-tracking or local Git branch reference used as the starting commit when creating a new branch in a linked worktree.
- **Worktree initialization**: Optional one-time preparation run when creating a managed worktree via a project shell setup script (for example, copying local untracked files such as `.env` or `.vscode` from the main checkout and installing dependencies).
