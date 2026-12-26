import { App as AntApp } from 'antd';
import { useId } from 'react';
import { useCopyText } from '../ui/useCopyText';
import { copyableReferences, type ReferenceActionsProps } from './ReferenceActions';

/** Copy-path control labels and clipboard confirmation copy. */
const copyPathLabels = {
  relativeAction: 'Copy relative path',
  absoluteAction: 'Copy absolute path',
  relativeGlyph: './',
  absoluteGlyph: '/',
  relativeCopied: 'Copied relative path',
  absoluteCopied: 'Copied absolute path',
} as const;

/** Path context for compact icon-only relative and absolute copy controls. */
interface PathCopyButtonsProps extends ReferenceActionsProps {
  /** Shared AntD toast key so adjacent header copy buttons replace each other's notices. */
  noticeKey?: string;
}

/** Compact icon-only buttons copying relative (`./`) and absolute (`/`) paths in viewer headers. */
export function PathCopyButtons({
  absPath,
  baseDir,
  isDir,
  lineRange,
  noticeKey,
}: PathCopyButtonsProps) {
  const { message } = AntApp.useApp();
  const fallbackKey = useId();
  const copyNotice = noticeKey ?? fallbackKey;
  const { copy, manualDialog } = useCopyText();
  const { relative: relativeRef, absolute: absoluteRef } = copyableReferences({
    absPath,
    baseDir,
    isDir,
    lineRange,
  });
  if (!absoluteRef) return null;

  async function copyValue(value: string, notice: string) {
    message.destroy(copyNotice);
    if (await copy(value)) void message.success({ key: copyNotice, content: notice });
  }

  return (
    <>
      {manualDialog}
      <span className="sf-path-copy-group">
        {relativeRef && (
          <button
            type="button"
            className="sf-path-copy-btn"
            aria-label={copyPathLabels.relativeAction}
            title={`${copyPathLabels.relativeAction}: ${relativeRef.text}`}
            onClick={() => void copyValue(relativeRef.text, copyPathLabels.relativeCopied)}
          >
            {copyPathLabels.relativeGlyph}
          </button>
        )}
        <button
          type="button"
          className="sf-path-copy-btn"
          aria-label={copyPathLabels.absoluteAction}
          title={`${copyPathLabels.absoluteAction}: ${absoluteRef.text}`}
          onClick={() => void copyValue(absoluteRef.text, copyPathLabels.absoluteCopied)}
        >
          {copyPathLabels.absoluteGlyph}
        </button>
      </span>
    </>
  );
}
