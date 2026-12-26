import { App, type MenuProps } from 'antd';
import { buildFileReference } from '../../utils/fileReferences';
import { useCopyText } from '../ui/useCopyText';

/** File identity and capabilities used by both reference action surfaces. */
export interface ReferenceActionsProps {
  /** Absolute path of the currently actionable file or directory. */
  absPath?: string;
  /** Whether formatted references need a trailing slash. */
  isDir?: boolean;
  /** Registered chat directory that enables relative paths. */
  registeredBase?: string;
  /** Live main draft insertion capability, when available. */
  onInsertReference?: (reference: string) => void;
  /** Optional notification after a successful copy. */
  onCopyFeedback?: () => void;
  /** Inclusive source selection for preview references. */
  lineRange?: { start: number; end: number };
}

/** Visible reference variants and actions shared by the toolbar and rows. */
const labels = {
  copy: 'Copy',
  insert: 'Insert into chat',
  relative: 'Relative path',
  absolute: 'Absolute path',
  copied: 'Copied reference',
  default: ' (default)',
} as const;

/** Builds menu choices and the primary action from the same reference formatter. */
export function useReferenceActions(
  {
    absPath,
    isDir,
    registeredBase,
    onInsertReference,
    onCopyFeedback,
    lineRange,
  }: ReferenceActionsProps,
  markDefault = false,
) {
  const { message } = App.useApp();
  const { copy, manualDialog } = useCopyText();
  const reference = (mode?: 'relative' | 'absolute') =>
    absPath
      ? buildFileReference({ absPath, isDir, baseDir: registeredBase, lineRange, mode })
      : undefined;
  const defaultRef = reference();
  const primary = onInsertReference ? 'insert' : 'copy';

  async function act(action: 'copy' | 'insert', text?: string) {
    if (!text) return;
    if (action === 'insert') {
      onInsertReference?.(text);
    } else if (await copy(text)) {
      if (onCopyFeedback) onCopyFeedback();
      else void message.success(labels.copied);
    }
  }

  const choices = {
    relative: registeredBase ? reference('relative') : undefined,
    absolute: reference('absolute'),
  };
  const makeGroup = (action: 'copy' | 'insert'): NonNullable<MenuProps['items']>[number] => ({
    type: 'group',
    label: labels[action],
    key: action,
    children: (['relative', 'absolute'] as const).flatMap((mode) => {
      const choice = choices[mode];
      return choice
        ? [
            {
              key: `${action}-${mode}`,
              'aria-label': `${labels[action]}: ${labels[mode]}`,
              label: (
                <>
                  {labels[mode]}
                  {markDefault && defaultRef?.resolvedMode === mode && (
                    <small className="sf-ref-default">{labels.default}</small>
                  )}
                </>
              ),
              onClick: ({ domEvent }) => {
                domEvent.stopPropagation();
                void act(action, choice.text);
              },
            },
          ]
        : [];
    }),
  });
  const items = onInsertReference ? [makeGroup('insert'), makeGroup('copy')] : [makeGroup('copy')];

  return {
    defaultRef,
    items,
    manualDialog,
    primaryLabel: labels[primary],
    runPrimary: () => void act(primary, defaultRef?.text),
  };
}
