import { CloseOutlined } from '@ant-design/icons';
import type { ReactNode } from 'react';
import { IconButton } from '../ui/ViewHeader';

/** Shared board chrome, available before loading the board implementation. */
export const WORKSPACE_BOARD = 'Workspace board';
export const CLOSE_WORKSPACE_BOARD = 'Close workspace board';

/** Compact columns glyph for the top bar and board heading. */
export function BoardIcon() {
  return (
    <svg
      aria-hidden="true"
      width="16"
      height="16"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
    >
      <rect x="1.5" y="2.5" width="3" height="11" rx="0.7" />
      <rect x="6.5" y="2.5" width="3" height="7.5" rx="0.7" />
      <rect x="11.5" y="2.5" width="3" height="9.5" rx="0.7" />
    </svg>
  );
}

/** Keeps dismissal in the same position during loading, failure, and normal use. */
export function BoardHeader({
  title = WORKSPACE_BOARD,
  children,
  onClose,
}: {
  /** Focused project name, when applicable. */
  title?: string;
  /** Context controls loaded with the board. */
  children?: ReactNode;
  /** Dismisses the cover without navigating. */
  onClose: () => void;
}) {
  return (
    <header className="sf-board-header sf-view-header">
      <BoardIcon />
      <h1 className="sf-view-header-title" title={title}>
        {title}
      </h1>
      {children}
      <span className="sf-view-header-divider" aria-hidden="true" />
      <IconButton icon={<CloseOutlined />} label={CLOSE_WORKSPACE_BOARD} onClick={onClose} />
    </header>
  );
}
