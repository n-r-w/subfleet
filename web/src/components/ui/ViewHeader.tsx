import { ArrowLeftOutlined, CloseOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import type { ComponentPropsWithRef, ReactNode } from 'react';
import './ViewHeader.css';

// Default accessible names for the two distinct navigation actions.
const backLabel = 'Back';
const closeLabel = 'Close';

/** Accessible labels for switching between full and normal workspace width. */
export const focusWidthLabels = { expand: 'Expand to full width', restore: 'Restore width' };

// Accessible, fixed-size chrome for an icon-only action or link.
export function IconButton({
  label,
  title = label,
  tone,
  className,
  ...props
}: Omit<ComponentPropsWithRef<typeof Button>, 'aria-label' | 'type' | 'size' | 'danger'> & {
  /** Name announced by assistive technologies. */
  label: string;
  /** Destructive actions can be red continuously or only while engaged. */
  tone?: 'danger' | 'quiet-danger';
}) {
  return (
    <Button
      {...props}
      type="text"
      size="small"
      aria-label={label}
      title={title || undefined}
      data-tone={tone}
      className={className ? `sf-icon-btn ${className}` : 'sf-icon-btn'}
    />
  );
}

// Presentation slots for one title row and optional supporting information.
interface ViewHeaderProps {
  /** Title node, including an inline rename form when needed. */
  heading?: ReactNode;
  /** Surface-specific header class. */
  className?: string;
  /** Leading entity icon. */
  icon?: ReactNode;
  /** Step back one level in the containing view. */
  onBack?: () => void;
  /** Accessible name for a contextual Back action. */
  backTitle?: string;
  /** Dismiss the whole view independently of Back. */
  onClose?: () => void;
  /** Contextual actions to the left of the divider. */
  tools?: ReactNode;
  /** Lifecycle actions to the right of the divider. */
  lifecycle?: ReactNode;
  /** Content on a separate row below the title and actions. */
  metadata?: ReactNode;
  /** Whether another surface covers the header. */
  inert?: boolean;
}

// Renders consistent navigation and keeps a divider only between occupied groups.
export function ViewHeader({
  heading,
  className,
  icon,
  onBack,
  backTitle = backLabel,
  onClose,
  tools,
  lifecycle,
  metadata,
  inert,
}: ViewHeaderProps) {
  const end = onClose ? (
    <IconButton label={closeLabel} icon={<CloseOutlined />} onClick={onClose} />
  ) : (
    lifecycle
  );
  return (
    <header className={className ? `sf-view-header ${className}` : 'sf-view-header'} inert={inert}>
      <div className="sf-view-header-row">
        {onBack && <IconButton label={backTitle} icon={<ArrowLeftOutlined />} onClick={onBack} />}
        {icon}
        <div className="sf-view-header-title">{heading}</div>
        {(tools || end) && (
          <div className="sf-view-header-actions">
            {tools && <div className="sf-view-header-group">{tools}</div>}
            {tools && end && <span className="sf-view-header-divider" aria-hidden="true" />}
            {end && <div className="sf-view-header-group">{end}</div>}
          </div>
        )}
      </div>
      {metadata}
    </header>
  );
}
