import { Button } from 'antd';

/** Stable labels for shared form draft save and discard actions. */
const DRAFT_ACTION_LABELS = {
  discard: 'Discard',
  save: 'Save',
  saveTitlePrefix: 'Save changes in ',
} as const;

/** Joins labels of dirty draft scopes in visible tab order. */
export function joinDirtyScopeLabels(
  scopes: ReadonlyArray<{ key: string; label: string }>,
  dirtyKeys: ReadonlySet<string>,
): string {
  return scopes
    .filter((scope) => dirtyKeys.has(scope.key))
    .map((scope) => scope.label)
    .join(', ');
}

/** Props for the canonical fixed-width form Save button. */
export interface SaveButtonProps {
  /** Whether the controlled form or tab set has unsaved edits. */
  dirty: boolean;
  /** Whether a save request is currently in flight. */
  saving?: boolean;
  /** Optional tooltip summarizing which scopes will be saved. */
  title?: string;
  /** Invoked when Save is activated. */
  onClick?: () => void;
}

/** Shared Save button that keeps constant width across clean, dirty, multi-tab, and loading states. */
export function SaveButton({ dirty, saving = false, title, onClick }: SaveButtonProps) {
  return (
    <Button
      size="small"
      type={dirty || saving ? 'primary' : 'default'}
      className="sf-stable-loading"
      disabled={!dirty && !saving}
      loading={saving}
      title={title}
      onClick={onClick}
    >
      {DRAFT_ACTION_LABELS.save}
    </Button>
  );
}

/** Props for the paired Discard and Save controls of a shared draft host. */
export interface DraftActionsProps {
  /** Whether any registered draft holds unsaved edits. */
  dirty: boolean;
  /** Whether a coordinated save is currently in flight. */
  saving: boolean;
  /** Renders Save when true; omit on clean instant-apply tabs. */
  showSave?: boolean;
  /** Comma-separated dirty scope labels formatted into the Save tooltip. */
  dirtyNames?: string;
  /** Saves all dirty drafts. */
  onSave: () => void;
  /** Discards all dirty drafts back to their last saved state. */
  onDiscard: () => void;
}

/** Renders the shared Discard + Save action pair for multi-tab settings surfaces. */
export function DraftActions({
  dirty,
  saving,
  showSave = true,
  dirtyNames,
  onSave,
  onDiscard,
}: DraftActionsProps) {
  const saveTitle = dirtyNames ? `${DRAFT_ACTION_LABELS.saveTitlePrefix}${dirtyNames}` : undefined;
  return (
    <>
      {dirty && (
        <Button size="small" disabled={saving} onClick={onDiscard}>
          {DRAFT_ACTION_LABELS.discard}
        </Button>
      )}
      {showSave && <SaveButton dirty={dirty} saving={saving} title={saveTitle} onClick={onSave} />}
    </>
  );
}
