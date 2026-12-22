# Technical Solution

## Single-Source Priority Utilities and Composite Workflow Label

1. **Shared CSS priority tiers ([web/src/styles.css](../../../../web/src/styles.css)):**
   - **Tier 1:** fixed `flex: none` on entity icons, disclosure chevrons, `.sf-op-timing`, `.sf-pill`, `.sf-session-meta > .ant-tag`, `.sf-session-toggle`, `.sf-group-indicators`, and `.sf-entry-header-left > b`.
   - **Tier 2 (`.sf-priority-primary`, `.sf-wf-label`, `.sf-workflow-call-title`):** `flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;`.
   - **Tier 3 (`.sf-priority-context`, `.sf-priority-context-pill`):** `flex: 1000 1 0; min-width: 0; max-width: max-content;` with an inner `.sf-pill` so padded context pills clip cleanly to `0px` when squeezed without leaving an empty pill box.
   - **Tier 4 (`.sf-priority-preview`):** `flex: 1 1 0; min-width: 0; max-width: max-content;` so previews consume only remaining width after Tiers 1–3, clamp to `max-content` when short (keeping inline chevrons snug), and yield smoothly to ellipsis before Tiers 1–3 lose width. Secondary previews following a Tier 2 label inherit muted text color (`--sf-text-muted`), while standalone thinking rows retain `--sf-text`.

2. **Shared `WorkflowLabel` component ([web/src/components/WorkflowBadge.tsx](../../../../web/src/components/WorkflowBadge.tsx)):**
   - Renders `.sf-wf-label` with `.sf-wf-label-prefix` (`flex: 0 1000 auto; min-width: 0;`), `.sf-wf-label-sep` (`flex: 0 0 auto; padding-inline: 4px;` with surrounding spaces preserved for accessible names), and `.sf-wf-label-detail` (`flex: 0 1 auto; min-width: 0;`).
   - Reused across `WorkflowBadge` (`Chats.tsx`, `SessionsPane.tsx`), `TaskHeader.tsx` (`.sf-root-workflow`), `SessionHeader.tsx` (`.sf-detail-workflow-tag`), and `History.tsx` (workflow events).

3. **Ad-hoc cap removal ([web/src/workbench.css](../../../../web/src/workbench.css), [web/src/styles.css](../../../../web/src/styles.css)):**
   - Removed `.sf-step :where(summary span).sf-pill { max-width: 24%; }`, `.sf-root-workflow { max-width: 48%; }`, and `.sf-session-stage-step { max-width: 55%; }`.
   - Replaced `.sf-directories button small { flex-shrink: 2; }` with Tier 2 `strong` (`flex: 0 1 auto; min-width: 0;`) and Tier 4 `small` (`flex: 1 1 0; min-width: 0; max-width: max-content;`).
   - Added missing hover `title` attributes on `History.tsx` workflow `basis`/`reason`, role/ground pills, tool rows, thinking rows, and `TaskHeader.tsx` `.sf-root-workflow`.
