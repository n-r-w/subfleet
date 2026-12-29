import { CopyOutlined, LinkOutlined } from '@ant-design/icons';
import { App, type MenuProps } from 'antd';
import type { ReactNode } from 'react';
import { buildFileReference, isStrictChildPath } from '../../utils/fileReferences';
import { useOpenInEditorMenuItem } from '../editor/OpenInEditorMenuItem';
import { useCopyText } from '../ui/useCopyText';

/** File identity and optional line range shared by path copy surfaces. */
export interface ReferenceActionsProps {
  /** Absolute path of the currently actionable file or directory. */
  absPath?: string;
  /** Whether formatted references need a trailing slash. */
  isDir?: boolean;
  /** Base directory that enables relative path copying for strict children. */
  baseDir?: string;
  /** Inclusive line range appended to both references. */
  lineRange?: { start: number; end: number };
}

/** Resolves the same eligible references for the toolbar and context menus. */
export function copyableReferences(options: ReferenceActionsProps) {
  const { absPath, baseDir } = options;
  if (!absPath) return {};
  const target = { ...options, absPath };
  return {
    relative:
      baseDir && isStrictChildPath(absPath, baseDir)
        ? buildFileReference({ ...target, mode: 'relative' })
        : undefined,
    absolute: buildFileReference({ ...target, mode: 'absolute' }),
  };
}

/** Menu command labels and feedback for whole paths and line references. */
const pathLabels = {
  relative: ['Copy relative path', 'Copied relative path'],
  absolute: ['Copy absolute path', 'Copied absolute path'],
} as const;
/** Command labels and feedback for selected source lines. */
const lineLabels = {
  relative: ['Copy relative line reference', 'Copied relative line reference'],
  absolute: ['Copy absolute line reference', 'Copied absolute line reference'],
} as const;

/** Builds copy-only menu choices from the shared reference formatter. */
export function useCopyReferenceItems(
  options: ReferenceActionsProps,
  noticeKey?: string,
  renderLabel?: (label: string, referenceText: string) => ReactNode,
) {
  const { message } = App.useApp();
  const { copy, manualDialog } = useCopyText();

  async function copyValue(text: string, notice: string) {
    if (noticeKey) message.destroy(noticeKey);
    if (await copy(text)) void message.success({ key: noticeKey, content: notice });
  }

  const references = copyableReferences(options);
  const labels = options.lineRange ? lineLabels : pathLabels;
  const items: NonNullable<MenuProps['items']> = [];
  for (const mode of ['relative', 'absolute'] as const) {
    const reference = references[mode];
    if (!reference) continue;
    const [label, notice] = labels[mode];
    items.push({
      key: `copy-${mode}`,
      icon: mode === 'relative' ? <LinkOutlined aria-hidden /> : <CopyOutlined aria-hidden />,
      label: renderLabel ? renderLabel(label, reference.text) : label,
      onClick: ({ domEvent }) => {
        domEvent.stopPropagation();
        void copyValue(reference.text, notice);
      },
    });
  }

  return { items, copyValue, manualDialog };
}

/** Adds an editor command to actionable rows without altering the copy-only path dropdown. */
export function useReferenceActions(
  {
    omitEditor,
    onAction,
    ...options
  }: ReferenceActionsProps & {
    /** Keep copy actions without offering to open a missing file. */
    omitEditor?: boolean;
    /** Dismiss the menu when the default editor or a preset is launched. */
    onAction?: () => void;
  },
  noticeKey?: string,
) {
  const actions = useCopyReferenceItems(options, noticeKey);
  const open = useOpenInEditorMenuItem({
    absPath: omitEditor ? undefined : options.absPath,
    isDir: options.isDir ?? false,
    line: options.lineRange?.start,
    onAction,
  });
  if (open) actions.items.unshift(open, { type: 'divider' });
  return actions;
}
