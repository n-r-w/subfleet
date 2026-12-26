import type { WorkStage, WorkStageCategory } from '../../api/types';

/** Fixed category order and user-facing labels shared by stage controls. */
export const workStageCategories = [
  { id: 'research', label: 'Research' },
  { id: 'active', label: 'Active' },
  { id: 'waiting', label: 'Waiting' },
  { id: 'on_hold', label: 'On hold' },
] as const satisfies readonly { id: WorkStageCategory; label: string }[];

/** Query token for a task with no assignment, never sent as a mutation ID. */
export const UNSTAGED_STAGE_TOKEN = 'none';
/** Assignment and filter label for a missing stage. */
export const NO_STAGE_LABEL = 'No stage';
/** Quiet action label used at both assignment entry points. */
export const SET_STAGE_LABEL = 'Set stage';
/** Search field shared by picker and multi-select. */
export const SEARCH_STAGES_LABEL = 'Filter stages';

/** Waiting and on-hold tasks are eligible for folding in the sidebar. */
export function isParkedStage(category?: WorkStageCategory) {
  return category === 'waiting' || category === 'on_hold';
}

/** Selects matching catalog entries in canonical category order. */
export function matchingStageGroups(stages: readonly WorkStage[], term: string) {
  return workStageCategories.map(({ id, label }) => ({
    id,
    label,
    stages: stages.filter(
      (stage) =>
        stage.category === id &&
        (stage.name.toLowerCase().includes(term) || label.toLowerCase().includes(term)),
    ),
  }));
}

/** Recognizes either visible name for an unassigned task. */
export function matchesNoStage(term: string) {
  return NO_STAGE_LABEL.toLowerCase().includes(term) || 'unstaged'.includes(term);
}
