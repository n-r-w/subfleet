import { CheckOutlined, CloseOutlined, CopyOutlined, WarningOutlined } from '@ant-design/icons';
import { App, Button, Popover } from 'antd';
import { useEffect, useEffectEvent, useRef, useState } from 'react';
import type { WebFileBlameCommit } from '../../api/types';
import { formatCalendarDateTime, formatFullCalendarDateTime } from '../../utils/time';
import { ReadStatus } from '../ui/ReadIssue';
import { useCopyText } from '../ui/useCopyText';
import { IconButton } from '../ui/ViewHeader';
import './BlameGutter.css';

/** Labels used by the commit and working-tree disclosures. */
const labels = {
  commit: 'Commit details',
  uncommitted: 'Uncommitted local changes',
  emptySubject: '(no commit message)',
  close: 'Close',
  copy: 'Copy SHA',
  copied: 'Copied',
  copiedNotice: 'Copied commit SHA',
  previous: 'Previously',
};

/** Explains why an uncommitted line has no commit attribution. */
const workingTreeLine = (line: number) =>
  `Line ${line} was modified in the working tree and is not yet attributed to a commit.`;

/** Attribution and the source element that owns its details. */
interface PopoverProps {
  /** Commit metadata, absent for local changes. */
  commit?: WebFileBlameCommit;
  /** Original source line that triggered this disclosure. */
  line: number;
  /** Focus destination after keyboard dismissal (may unmount if virtualized). */
  origin?: HTMLElement | null;
  /** Safe focus fallback when the triggering gutter element unmounts while scrolling. */
  fallbackFocus?: () => void;
  /** Optional viewport anchor coordinates for floating placement outside table cells. */
  point?: { left: number; top: number };
  /** Shared viewer copy feedback slot. */
  copyNotice?: string;
  /** Clears the active attribution. */
  onClose: () => void;
}

/** Focuses the first control once the portaled dialog mounts. */
function focusCloseButton(button: HTMLButtonElement | HTMLAnchorElement | null) {
  button?.focus({ preventScroll: true });
}

/** Anchors one details panel to the active gutter cell or accessible trigger. */
export function BlamePopover({
  commit,
  line,
  origin,
  fallbackFocus,
  point,
  copyNotice,
  onClose,
}: PopoverProps) {
  const { message } = App.useApp();
  const { copy, manualDialog } = useCopyText();
  const [copied, setCopied] = useState(false);
  const content = useRef<HTMLDivElement>(null);

  function closeAndRestoreFocus() {
    if (origin?.isConnected && !origin.closest('[aria-hidden="true"]')) {
      origin.focus({ preventScroll: true });
    } else if (fallbackFocus) {
      fallbackFocus();
    } else if (origin?.isConnected) {
      origin.focus({ preventScroll: true });
    }
    onClose();
  }
  const outside = useEffectEvent((event: PointerEvent) => {
    if (manualDialog || !(event.target instanceof Node)) return;
    if (!content.current?.contains(event.target) && !origin?.contains(event.target)) onClose();
  });
  const onEscape = useEffectEvent((event: KeyboardEvent) => {
    if (manualDialog || event.key !== 'Escape' || event.defaultPrevented) return;
    event.preventDefault();
    event.stopPropagation();
    closeAndRestoreFocus();
  });
  useEffect(() => {
    const pointerDown = (event: PointerEvent) => outside(event);
    const keyDown = (event: KeyboardEvent) => onEscape(event);
    document.addEventListener('pointerdown', pointerDown);
    document.addEventListener('keydown', keyDown);
    return () => {
      document.removeEventListener('pointerdown', pointerDown);
      document.removeEventListener('keydown', keyDown);
    };
  }, []);

  async function copyOID(oid: string) {
    if (!(await copy(oid))) return;
    setCopied(true);
    void message.success({ key: copyNotice, content: labels.copiedNotice });
  }

  return (
    <Popover
      open
      trigger={[]}
      placement="bottomLeft"
      content={
        <div
          ref={content}
          role="dialog"
          aria-label={commit ? labels.commit : labels.uncommitted}
          className="sf-blame-popover"
        >
          <div className="sf-blame-pop-top">
            <strong>
              {commit
                ? commit.subject.trim()
                  ? commit.subject
                  : labels.emptySubject
                : labels.uncommitted}
            </strong>
            <IconButton
              label={labels.close}
              icon={<CloseOutlined aria-hidden />}
              ref={focusCloseButton}
              onClick={closeAndRestoreFocus}
            />
          </div>
          {commit ? (
            <>
              <div className="sf-blame-pop-meta">
                <span>{commit.author}</span>
                <span aria-hidden>·</span>
                <time
                  dateTime={commit.authored_at}
                  title={formatFullCalendarDateTime(commit.authored_at)}
                >
                  {formatCalendarDateTime(commit.authored_at)}
                </time>
              </div>
              <div className="sf-blame-pop-foot">
                <code className="sf-blame-sha" title={commit.oid}>
                  {commit.short_oid}
                </code>
                <Button
                  size="small"
                  className={`sf-blame-copy${copied ? ' copied' : ''}`}
                  icon={copied ? <CheckOutlined aria-hidden /> : <CopyOutlined aria-hidden />}
                  onClick={() => void copyOID(commit.oid)}
                >
                  {copied ? labels.copied : labels.copy}
                </Button>
              </div>
              {commit.previous_path && (
                <div className="sf-blame-rename">
                  {labels.previous}{' '}
                  <span style={{ whiteSpace: 'pre-wrap' }}>{commit.previous_path}</span>
                </div>
              )}
            </>
          ) : (
            <div className="sf-blame-pop-meta">{workingTreeLine(line)}</div>
          )}
          {manualDialog}
        </div>
      }
    >
      <span
        className="sf-blame-pop-anchor"
        style={
          point
            ? {
                position: 'fixed',
                left: point.left,
                top: point.top,
                width: 1,
                height: 1,
                pointerEvents: 'none',
              }
            : undefined
        }
        aria-hidden
      />
    </Popover>
  );
}

/** Recovery labels for unavailable attribution, independent of file inspection. */
const errorLabels = {
  unavailable: 'Git blame unavailable',
  summary: 'Git blame could not be loaded for this file.',
  show: 'Details',
  hide: 'Hide details',
  retry: 'Retry',
};

/** Leaves source readable while exposing the complete blame failure on demand. */
export function BlameErrorBar({
  background,
  diagnostic,
  onRetry,
}: {
  /** Monitor updates only report availability. */
  background?: boolean;
  diagnostic: string;
  onRetry: () => void;
}) {
  const [expanded, setExpanded] = useState(false);
  if (background)
    return (
      <div>
        <ReadStatus stale={false} label={errorLabels.unavailable} />{' '}
        <Button size="small" onClick={onRetry}>
          {errorLabels.retry}
        </Button>
      </div>
    );
  return (
    <div role="alert" className="sf-blame-error">
      <div className="sf-blame-error-bar">
        <div className="sf-blame-error-main">
          <WarningOutlined aria-hidden className="sf-blame-error-icon" />
          <span>{errorLabels.summary}</span>
          <button
            type="button"
            className="sf-blame-error-disclosure"
            aria-expanded={expanded}
            onClick={() => setExpanded(!expanded)}
          >
            {expanded ? errorLabels.hide : errorLabels.show}
          </button>
        </div>
        <Button size="small" onClick={onRetry}>
          {errorLabels.retry}
        </Button>
      </div>
      {expanded && <div className="sf-blame-error-details">{diagnostic}</div>}
    </div>
  );
}
