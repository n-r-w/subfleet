# Requirements

1. **Canonical 4-tier priority guideline:**
   - Codify the four-tier horizontal information priority and truncation order in [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) Section 6:
     - **Tier 1 (fixed signals):** entity icons/status, right-aligned timing, inline disclosure chevrons, discrete state/role badges, and branch-toggle counters never truncate.
     - **Tier 2 (structured identity and state transition):** workflow and stage/transition labels, tool/operation names, wait targets, and project folder names remain intact while lower tiers shrink. Inside composite workflow labels, the `workflow_id` prefix truncates before the distinguishing stage, transition, or successor target.
     - **Tier 3 (contextual qualifiers):** transition ground tags and secondary structural context yield only after Tier 4 is exhausted.
     - **Tier 4 (free-text previews):** workflow `basis`/`reason`, call detail previews, workspace parent paths, and thinking snippets compress smoothly to ellipsis down to zero width first while keeping inline chevrons snug after short text.
2. **Consistent application across Web Workbench surfaces:**
   - Apply the shared priority rules across Main Chat timeline rows (`History.tsx`), workflow read calls in Main Chat and Subagent Transcript (`WorkflowCallBody.tsx`), Main Chat header (`TaskHeader.tsx`), Subagent Detail header (`SessionHeader.tsx`), Chats and Activity cards (`WorkflowBadge.tsx`, `SessionsPane.tsx`), and workspace directory rows (`Launch.tsx`).
   - Remove ad-hoc percentage caps (`max-width: 24%`, `48%`, `55%`) that clip primary or stage text prematurely.
3. **On-demand access to truncated text:**
   - Expose full untruncated values in `title` attributes across truncatable Tier 2, Tier 3, and Tier 4 elements (including workflow `basis`/`reason`, `ground`, tool rows, and `TaskHeader` root workflow).
4. **Automated regression coverage:**
   - Add Vitest coverage verifying the tier flex-allocation rules, composite workflow-label structure, accessibility of composite button labels, and hover tooltips.
