import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  createWorkStage,
  deleteWorkStage,
  fetchWorkStages,
  reorderWorkStages,
  setTaskWorkStage,
  updateWorkStage,
} from '../api/client';
import type { UpdateWorkStageRequest } from '../api/types';

/** Catalog key shared by every stage consumer. */
const catalogKey = ['workStages'] as const;

/** Observes the stage catalog without loading it until a consumer needs it. */
export function useWorkStages(enabled: boolean) {
  return useQuery({
    queryKey: catalogKey,
    queryFn: ({ signal }) => fetchWorkStages(signal),
    enabled,
  });
}

/** Refreshes dependent projections without fetching inactive views. */
function useStageMutation<Result, Variables>(
  mutationFn: (variables: Variables) => Promise<Result>,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => {
      for (const queryKey of [catalogKey, ['tasks'], ['task'], ['board']]) {
        void client.invalidateQueries({ queryKey });
      }
    },
  });
}

/** Assigns or clears an active task's stage. */
export function useSetTaskWorkStage() {
  return useStageMutation(({ id, stageId }: { id: string; stageId?: string }) =>
    setTaskWorkStage(id, stageId),
  );
}

/** Adds a catalog entry. */
export function useCreateWorkStage() {
  return useStageMutation(createWorkStage);
}

/** Renames or recategorizes a catalog entry. */
export function useUpdateWorkStage() {
  return useStageMutation(({ id, body }: { id: string; body: UpdateWorkStageRequest }) =>
    updateWorkStage(id, body),
  );
}

/** Reorders a category. */
export function useReorderWorkStages() {
  return useStageMutation(reorderWorkStages);
}

/** Removes a stage and clears its assignments. */
export function useDeleteWorkStage() {
  return useStageMutation(deleteWorkStage);
}
