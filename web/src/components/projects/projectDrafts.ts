import { createContext, useCallback, useContext, useLayoutEffect, useRef, useState } from 'react';
import { useDirtyGuardRegistration } from '../../state/DirtyGuardContext';

/** Compare a sparse edit (string, boolean, or null reset) against its saved baseline and clear when unchanged. */
export function editOverride<T extends string | boolean | null>(
  previous: Record<string, T>,
  key: string,
  next: T,
  saved: T,
) {
  const edits = { ...previous };
  if (next === saved) delete edits[key];
  else edits[key] = next;
  return edits;
}

/** Resolved string setting snapshot used to derive sparse global and project overrides. */
interface StringSettingBaseline {
  /** Field identifier within its namespace. */
  key: string;
  /** Whether the current scope explicitly overrides inherited or default values. */
  explicit: boolean;
  /** Effective resolved field value. */
  value: { string_value?: string };
  /** Built-in default (global scope) or inherited global value (project scope). */
  inherited_value: { string_value?: string };
}

/** Updates a sparse string edit while distinguishing project overrides from reverting a global default. */
export function editStringOverride<T extends string | boolean | null>(
  previous: Record<string, T>,
  field: StringSettingBaseline,
  next: string | null,
  project?: string,
) {
  const inherited = field.inherited_value.string_value ?? '';
  // In global scope, restoring a non-explicit field back to its built-in default clears the draft.
  const normalized = !project && !field.explicit && next === inherited ? null : next;
  const saved = field.explicit ? (field.value.string_value ?? '') : null;
  return editOverride(previous, field.key, normalized as T, saved as T);
}

/** Editable settings tabs participating in coordinated drafts. Git namespaces share one tab indicator. */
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
/** Mounted settings forms register into their host's shared draft coordinator. */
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
export function useProjectDrafts(select: (tab: Tab) => void, label = 'Project settings') {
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
  const isDirty = useCallback(() => drafts.current.size > 0, []);
  const isSaving = useCallback(() => pending.current !== null, []);
  function save() {
    if (pending.current) return pending.current;
    if (!drafts.current.size) return Promise.resolve(true);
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
    if (pending.current) return;
    for (const item of drafts.current) item.discard();
  }

  useDirtyGuardRegistration(
    {
      routeOnly: true,
      label,
      isDirty,
      isSaving,
      save,
      discard,
    },
    dirtyTabs.size > 0,
  );
  return { register, dirtyTabs, isDirty, save, discard, saving };
}
