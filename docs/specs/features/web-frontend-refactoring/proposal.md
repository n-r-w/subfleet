# RM17: Web Frontend Structural and Test Refactoring

## Problem

Global feature selectors and Ant Design overrides in `styles.css` and `workbench.css` made unrelated views sensitive to changes in the cascade. `MonitorShell.tsx` and `state/useWorkbench.ts` combined view composition with navigation, live updates and durable operation handling.

## Implemented scope

- `MonitorShell` composes the sidebar, center, inspector and search views. Shell hooks coordinate conversation selection, layout, workspace, live updates, removals, changes and navigation within the same mounted workspace.
- `useWorkbench` connects the tab-local journal to recovery, submission, receipt polling and reconciliation. The journal owns the tab lease and persistence lifecycle. Storage keys, stored records and Operator API contracts are unchanged.
- The composer, queue, draft completions, attachments, activity popover, launch and project dialogs, worktree removal and file viewer use scoped CSS Modules. Vitest processes these modules so rendered elements and test selectors use the same class mappings.

The CSS migration is incremental. Theme tokens, shared layout and controls, and feature rules outside these slices remain in the existing stylesheets. Lazy views load their feature styles with their code.
