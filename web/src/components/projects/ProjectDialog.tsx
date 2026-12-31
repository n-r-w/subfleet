import { Modal } from 'antd';
import type { ReactNode } from 'react';
import { EntityIcon } from '../ui/EntityIcon';
import { ViewHeader } from '../ui/ViewHeader';

/** A top-anchored project dialog with the Workbench's quiet header. */
export function ProjectDialog({
  title,
  fixed,
  width,
  onClose,
  footer,
  busy,
  className,
  children,
}: {
  /** Accessible title and visible heading. */
  title: string;
  /** Uses the shared fixed-height body for tab and browser transitions. */
  fixed?: boolean;
  /** Optional width for column-based lists. */
  width?: number;
  /** Dismisses the dialog. */
  onClose: () => void;
  /** Explicit dialog actions. */
  footer?: ReactNode;
  /** Keeps a committed operation's result reachable. */
  busy?: boolean;
  /** Optional extra CSS class added alongside sf-project-dialog. */
  className?: string;
  /** Main content, optionally including tabs. */
  children: ReactNode;
}) {
  return (
    <Modal
      open
      title={
        <ViewHeader
          heading={<strong title={title}>{title}</strong>}
          icon={<EntityIcon kind="project" />}
          onClose={busy ? undefined : onClose}
        />
      }
      closable={false}
      keyboard={!busy}
      mask={{ closable: !busy }}
      onCancel={onClose}
      className={className ? `sf-project-dialog ${className}` : 'sf-project-dialog'}
      footer={footer ?? null}
      width={width ?? (fixed ? 620 : 460)}
    >
      {children}
    </Modal>
  );
}
