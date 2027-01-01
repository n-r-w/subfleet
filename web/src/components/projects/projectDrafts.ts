import { createContext, useCallback, useContext, useLayoutEffect, useRef, useState } from 'react';
import { useDirtyGuardRegistration } from '../../state/DirtyGuardContext';

/** Preserve the distinction between an explicit value and inheriting the same text. */
export function editOverride<T extends string | boolean | null>(
  previous: Record<string, T>,
  key: string,
  next: T,
  saved: string | null,
) {
  const edits = { ...previous };
  if (next === saved) delete edits[key];
  else edits[key] = next;
  return edits;
}

/** Editable project tabs. Git namespaces share one tab indicator. */
type Tab = 'general' | 'setup' | 'git' | 'titles' | 'suggestions';
/** Each form owns its saved snapshot, validation and error display. */
interface Draft {
  /** Destination for a failed save. */
  tab: Tab;
  /** Resolves after the server accepts the edits, rejects on failure. */
  save: () => Promise<unknown>;
  /** Restores the latest saved values. */
  discard: () => void;
}
/** Only mounted project forms participate; global preferences keep their own controls. */
export const ProjectDrafts = createContext<((draft: Draft) => () => void) | null>(null);

/** Register only dirty forms, keeping callbacks current without re-registering on every edit. */
export function useProjectDraft(
  tab: Tab,
  dirty: boolean,
  save: Draft['save'],
  discard: Draft['discard'],
) {
  const register = useContext(ProjectDrafts);
  const current = useRef({ save, discard });
  useLayoutEffect(() => {
    current.current = { save, discard };
  });
  useLayoutEffect(() => {
    if (dirty && register)
      return register({
        tab,
        save: () => current.current.save(),
        discard: () => current.current.discard(),
      });
  }, [tab, dirty, register]);
}

/** Coordinates explicit Save and navigation confirmation over the same set of edits. */
export function useProjectDrafts(select: (tab: Tab) => void) {
  // Navigation checks the live registry before React commits the cleared form state.
  const drafts = useRef(new Set<Draft>());
  // The user may change checkout or Inspector panel while a save is in flight.
  const reveal = useRef(select);
  useLayoutEffect(() => {
    reveal.current = select;
  });
  const [dirtyTabs, setDirtyTabs] = useState(new Set<string>());
  const syncTabs = useCallback(
    () => setDirtyTabs(new Set(Array.from(drafts.current, (item) => item.tab))),
    [],
  );
  const [saving, setSaving] = useState(false);
  const pending = useRef<Promise<boolean> | null>(null);
  const register = useCallback(
    (draft: Draft) => {
      drafts.current.add(draft);
      syncTabs();
      return () => {
        drafts.current.delete(draft);
        syncTabs();
      };
    },
    [syncTabs],
  );
  function save() {
    if (pending.current) return pending.current;
    setSaving(true);
    const batch = [...drafts.current];
    pending.current = Promise.allSettled(batch.map((item) => item.save()))
      .then((results) => {
        for (const [index, draft] of batch.entries())
          if (results[index]?.status === 'fulfilled') drafts.current.delete(draft);
        syncTabs();
        const failed = batch[results.findIndex((result) => result.status === 'rejected')];
        if (failed) reveal.current(failed.tab);
        return !failed && !drafts.current.size;
      })
      .finally(() => {
        pending.current = null;
        setSaving(false);
      });
    return pending.current;
  }
  function discard() {
    for (const item of drafts.current) item.discard();
  }

  useDirtyGuardRegistration(
    {
      routeOnly: true,
      label: 'Project settings',
      isDirty: () => drafts.current.size > 0,
      save,
      discard,
    },
    dirtyTabs.size > 0,
  );
  return { register, dirtyTabs, save, discard, saving };
}
