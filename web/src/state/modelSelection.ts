import type { ModelChoice, Selection } from '../api/types';

/** Timeout error surfaced when a manual model catalog refresh exceeds the 25s limit. */
export const modelRefreshTimedOutMessage = 'Model refresh timed out after 25s';

/** Joins model and optional thinking tier for compact display and inline alerts. */
export function formatSelection(selection?: Pick<Selection, 'model' | 'thinking'>): string {
  return [selection?.model, selection?.thinking].filter(Boolean).join(' · ');
}

/** Reports whether a model/thinking selection is supported by a loaded model catalog. */
export function isSelectionSupported(
  models: readonly ModelChoice[],
  selection?: Selection,
): boolean {
  if (!selection?.model) return false;
  const choice = models.find((item) => item.model === selection.model);
  if (!choice) return false;
  return selection.thinking
    ? choice.thinking.includes(selection.thinking)
    : choice.thinking.length === 0 || Boolean(choice.model_only);
}
