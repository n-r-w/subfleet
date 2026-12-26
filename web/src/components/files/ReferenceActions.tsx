import { CopyOutlined, LinkOutlined } from '@ant-design/icons';
import { App, type MenuProps } from 'antd';
import { buildFileReference, isStrictChildPath } from '../../utils/fileReferences';
import { useCopyText } from '../ui/useCopyText';

/** File identity used by inline copy-path row menus. */
export interface ReferenceActionsProps {
  /** Absolute path of the currently actionable file or directory. */
  absPath?: string;
  /** Whether formatted references need a trailing slash. */
  isDir?: boolean;
  /** Registered chat directory that enables relative path copying for strict children. */
  registeredBase?: string;
}

/** Copy-only menu labels for file and folder rows. */
const labels = {
  copyRelative: 'Copy relative path',
  copyAbsolute: 'Copy absolute path',
  copiedRelative: 'Copied relative path',
  copiedAbsolute: 'Copied absolute path',
} as const;

/** Builds copy-only menu choices from the shared reference formatter. */
export function useReferenceActions({ absPath, isDir, registeredBase }: ReferenceActionsProps) {
  const { message } = App.useApp();
  const { copy, manualDialog } = useCopyText();

  async function copyReference(text: string, notice: string) {
    if (await copy(text)) void message.success(notice);
  }

  const items: NonNullable<MenuProps['items']> = [];
  if (absPath && registeredBase && isStrictChildPath(absPath, registeredBase)) {
    const rel = buildFileReference({ absPath, isDir, baseDir: registeredBase, mode: 'relative' });
    items.push({
      key: 'copy-relative',
      icon: <LinkOutlined aria-hidden />,
      label: labels.copyRelative,
      onClick: ({ domEvent }) => {
        domEvent.stopPropagation();
        void copyReference(rel.text, labels.copiedRelative);
      },
    });
  }
  if (absPath) {
    const abs = buildFileReference({ absPath, isDir, baseDir: registeredBase, mode: 'absolute' });
    items.push({
      key: 'copy-absolute',
      icon: <CopyOutlined aria-hidden />,
      label: labels.copyAbsolute,
      onClick: ({ domEvent }) => {
        domEvent.stopPropagation();
        void copyReference(abs.text, labels.copiedAbsolute);
      },
    });
  }

  return {
    items,
    manualDialog,
  };
}
