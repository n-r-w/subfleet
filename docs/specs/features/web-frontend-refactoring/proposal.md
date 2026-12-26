# RM17 Proposal: Web Frontend Structural and Test Refactoring

## Problem

- `styles.css` and `workbench.css` still rely on global selectors and Ant Design overrides, increasing the risk of selector collisions and dead CSS.
- `MonitorShell.tsx` and `state/useWorkbench.ts` still concentrate coordination logic across unrelated concerns.

## Planned Scope

- Incrementally migrate feature styles to scoped CSS Modules.
- Decompose `MonitorShell.tsx` and `state/useWorkbench.ts` (separating persistence and tab isolation from submission and reconciliation).
- Preserve all external behavior and API contracts.

## Sequencing and Overlap

- Do not run in parallel with `RM20` ([web-workbench-launch-controls-and-workflow-descriptions](../web-workbench-launch-controls-and-workflow-descriptions/solution.md)) due to shared `web/src/components/` files and tests; sequence them explicitly.

## Open Questions

Formal refactoring problem statement and decomposition plan have not yet been authored.
