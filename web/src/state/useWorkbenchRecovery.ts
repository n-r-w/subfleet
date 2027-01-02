import { useLayoutEffect, useRef } from 'react';
import { fetchOriginalImage } from '../api/client';
import type { ImagePart } from '../api/types';
import {
  blocking,
  matchesTaskKey,
  type Operation,
  operationOwner,
  randomId,
  steeringEditKey,
} from './workbenchJournal';
import type { WorkbenchJournalStore } from './workbenchJournalStore';

// Restores recoverable content without replacing newer edits or crossing task selections.
export function useWorkbenchRecovery(store: WorkbenchJournalStore, taskId?: string) {
  const save = store.save;
  const selected = useRef<{ task: string }>(undefined);
  useLayoutEffect(() => {
    selected.current = taskId ? { task: taskId } : undefined;
    return () => {
      selected.current = undefined;
    };
  }, [taskId]);

  // Detect recovery state even when its task is not in the current inventory.
  function tracksTask(id: string) {
    const { created, drafts, edits, failed, pending, stops } = store.getLocal();
    if (
      created === id ||
      store.tracksTyping(id) ||
      drafts[id] ||
      edits[id] ||
      edits[steeringEditKey(id)]
    )
      return true;
    const ids = new Set([id]);
    return (
      Object.values(pending).some((op) => operationOwner(op) === id) ||
      [failed, stops].some((entries) =>
        Object.keys(entries ?? {}).some((key) => matchesTaskKey(key, ids)),
      )
    );
  }

  function consume(id: string, op: Operation, restore: boolean) {
    const state = store.getLocal();
    const remaining = state.failed?.[id]?.filter((item) => item.id !== op.id) ?? [];
    let drafts = state.drafts;
    if (restore && op.source && !drafts[id]) {
      const { source } = op;
      const restored =
        source.command?.kind === 'prompt_bound'
          ? { ...source, command: { ...source.command, restoring: true } }
          : source;
      drafts = { ...drafts, [id]: restored };
    }
    save({ ...state, drafts, failed: { ...state.failed, [id]: remaining } }, true);
  }

  /** Restores original image parts as independent files without overwriting subsequent typing. */
  async function restoreDraft(
    id: string,
    text: string,
    manifest: readonly ImagePart[],
    uncertain: boolean,
    signal?: AbortSignal,
  ) {
    const selection = selected.current;
    if (selection?.task !== id || signal?.aborted) return false;
    const draft = store.getLocal().drafts[id];
    const occupied = 'Clear the current draft before restoring this message.';
    const superseded = 'Draft changed while restoring. Check the draft, then try again.';
    if (draft?.text || draft?.images.length || blocking(store.getLocal(), id))
      throw new Error(occupied);
    // Observe the hot channel: typing and clearing can leave the same empty draft reference.
    let changed = false;
    const unsubscribe = store.subscribeEditor('drafts', id, () => {
      changed = true;
    });
    try {
      const images = await Promise.all(
        manifest.map(async (part) => {
          const bytes = await fetchOriginalImage(id, part.id, signal);
          return { id: randomId(), file: new File([bytes], part.id, { type: part.media_type }) };
        }),
      );
      if (signal?.aborted || selected.current !== selection) return false;
      if (changed || blocking(store.getLocal(), id)) throw new Error(superseded);
      store.draft(id, { text, images, ...(uncertain ? { uncertain } : {}) });
      return true;
    } finally {
      unsubscribe();
    }
  }

  function acknowledgeCreation() {
    save({ ...store.getLocal(), created: undefined });
  }

  return { tracksTask, consume, restoreDraft, acknowledgeCreation };
}
