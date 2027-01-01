# Unified Checkout Control Terminology

See the [Subfleet glossary](../../../terms.md), [Web Workbench glossary](../web-workbench/terms.md), [Web Workbench worktrees glossary](../web-workbench-worktrees/terms.md), and [Project Workspace terminology](../web-workbench-project-workspace/terms.md) for `operator`, `orchestrator`, `subagent`, `worktree`, `main checkout`, `linked worktree`, `managed worktree`, `imported worktree`, and `Project View`.

- **Active checkout**: The Git working tree (main checkout or linked worktree) currently selected for inspection in a chat's right Inspector or in Project View.
- **Unregistered live worktree**: A linked Git worktree attached to the same repository and present on disk that has not been added to the project's worktree list in Subfleet (neither created through Subfleet nor manually imported).
- **Checkout-scoped Inspector tabs**: The three Inspector tabs whose content operates on a working directory (**Changes**, **Files**, and **Terminal**), as distinct from the conversation-scoped **Activity** tab.
- **Comparison base**: The Git branch or reference against which the **Changes** panel computes committed changes (`Committed`) for the active checkout.
- **Local default branch**: The repository's local primary branch (for example, `master` or `main`), distinct from its remote-tracking counterpart.
- **Remote default branch**: The remote-tracking reference representing the default branch on the repository's primary remote (for example, `origin/master` or `origin/main`).
