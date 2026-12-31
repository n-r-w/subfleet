import { SaveOutlined, UndoOutlined } from '@ant-design/icons';
import { type App as AntApp, Button, type MenuProps, Popconfirm } from 'antd';
import { IconButton } from '../ui/ViewHeader';
import './codeEditor.css';

/** Shared labels for dirty Save/Discard header controls and confirmation prompts. */
const DIRTY_ACTION_LABELS = {
  unsaved: 'Unsaved changes',
  save: 'Save',
  saveTitle: 'Save (Ctrl/Cmd+S)',
  discard: 'Discard changes',
  discardConfirm: 'Discard unsaved changes?',
  discardOk: 'Discard',
} as const;

/** Shared Priority+ header layout widths reserved for dirty controls, divider, and indicator dot. */
export const DIRTY_ACTION_WIDTHS = {
  save: 68,
  saveCompact: 32,
  discardFull: 78,
  divider: 13,
  dot: 14,
} as const;

/** Props for shared inline dirty Save and Discard header actions. */
export interface DirtyHeaderActionsProps {
  /** Whether a save request is currently in flight. */
  saving: boolean;
  /** Whether Save is disabled by host recovery policy (for example, an unresolved conflict). */
  saveDisabled: boolean;
  /** When true, renders the icon-only compact Save button. */
  compactSave: boolean;
  /** When true, renders the inline Discard control (otherwise omitted when overflowed). */
  showInlineDiscard: boolean;
  /** When true, renders the labeled Discard button instead of the icon-only variant. */
  showFullDiscard: boolean;
  /** Invoked when Save is clicked; omit to hide Save. */
  onSave?: () => void;
  /** Invoked when Discard is confirmed; omit to hide Discard. */
  onDiscard?: () => void;
}

/** Options for constructing the overflow-menu Discard item with modal confirmation. */
export interface DiscardOverflowItemOptions {
  /** Whether an in-flight save disables Discard. */
  saving: boolean;
  /** Invoked after the user confirms discarding unsaved edits. */
  onDiscard: () => void;
  /** AntD modal.confirm instance owned by the host header. */
  confirm: ReturnType<typeof AntApp.useApp>['modal']['confirm'];
}

/** Renders the subtle unsaved-changes dot next to the active document title. */
export function DirtyIndicatorDot() {
  return (
    <span
      className="sf-dirty-dot"
      role="img"
      title={DIRTY_ACTION_LABELS.unsaved}
      aria-label={DIRTY_ACTION_LABELS.unsaved}
    />
  );
}

/** Renders the shared Save button and inline Discard confirmation trigger for dirty headers. */
export function DirtyHeaderActions({
  saving,
  saveDisabled,
  compactSave,
  showInlineDiscard,
  showFullDiscard,
  onSave,
  onDiscard,
}: DirtyHeaderActionsProps) {
  return (
    <>
      {onSave && (
        <Button
          type="primary"
          size="small"
          className={
            compactSave
              ? 'sf-dirty-save-btn sf-dirty-save-compact sf-stable-loading'
              : 'sf-dirty-save-btn sf-stable-loading'
          }
          icon={<SaveOutlined />}
          loading={saving}
          disabled={saveDisabled}
          aria-label={DIRTY_ACTION_LABELS.save}
          title={DIRTY_ACTION_LABELS.saveTitle}
          onClick={onSave}
        >
          {compactSave ? null : DIRTY_ACTION_LABELS.save}
        </Button>
      )}
      {onDiscard && showInlineDiscard && (
        <Popconfirm
          title={DIRTY_ACTION_LABELS.discardConfirm}
          okText={DIRTY_ACTION_LABELS.discardOk}
          okButtonProps={{ danger: true, size: 'small' }}
          cancelButtonProps={{ size: 'small' }}
          placement="bottomRight"
          onConfirm={onDiscard}
        >
          {showFullDiscard ? (
            <Button
              size="small"
              type="text"
              className="sf-dirty-discard-btn"
              icon={<UndoOutlined />}
              aria-label={DIRTY_ACTION_LABELS.discard}
              title={DIRTY_ACTION_LABELS.discard}
              disabled={saving}
            >
              {DIRTY_ACTION_LABELS.discardOk}
            </Button>
          ) : (
            <IconButton
              icon={<UndoOutlined />}
              label={DIRTY_ACTION_LABELS.discard}
              tone="quiet-danger"
              disabled={saving}
            />
          )}
        </Popconfirm>
      )}
    </>
  );
}

/** Builds the overflow-menu Discard item with modal confirmation matching the inline Popconfirm. */
export function createDiscardOverflowItem({
  saving,
  onDiscard,
  confirm,
}: DiscardOverflowItemOptions): NonNullable<MenuProps['items']>[number] {
  return {
    key: 'discard',
    danger: true,
    disabled: saving,
    icon: <UndoOutlined aria-hidden />,
    label: DIRTY_ACTION_LABELS.discard,
    onClick: () => {
      confirm({
        title: DIRTY_ACTION_LABELS.discardConfirm,
        okText: DIRTY_ACTION_LABELS.discardOk,
        okButtonProps: { danger: true, size: 'small' },
        cancelButtonProps: { size: 'small' },
        onOk: onDiscard,
      });
    },
  };
}
