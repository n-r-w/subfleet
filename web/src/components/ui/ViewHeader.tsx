import {
  ArrowLeftOutlined,
  ArrowRightOutlined,
  CloseOutlined,
  MoreOutlined,
  RightOutlined,
} from '@ant-design/icons';
import { Button, Dropdown, type MenuProps } from 'antd';
import {
  type ComponentPropsWithRef,
  type ReactElement,
  type ReactNode,
  type Ref,
  type RefObject,
  useCallback,
  useEffect,
  useRef,
  useState,
} from 'react';
import type { HistoryActions } from '../../state/NavigationHistoryContext';
import { HEADER_ACTION_GAP, ICON_ACTION_WIDTH } from './useElementWidth';
import './ViewHeader.css';

// Default accessible names for shared header navigation and overflow triggers.
const historyLabel = 'Navigation history';
const backLabel = 'Back';
const forwardLabel = 'Forward';
const closeLabel = 'Close';
const moreActionsLabel = 'More actions';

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

/** Two arrows with a 2px gap, a reserved Close slot and the dividers between groups. */
export const HEADER_NAVIGATION_WIDTH = ICON_ACTION_WIDTH * 3 + 2 + 2 * (2 * HEADER_ACTION_GAP + 1);

/** Adjacent browser visits stay in the same slots at both ends of the trail. */
export function HistoryButtons({ back, forward }: HistoryActions) {
  return (
    <nav className="sf-history-buttons" aria-label={historyLabel}>
      <IconButton label={backLabel} icon={<ArrowLeftOutlined />} disabled={!back} onClick={back} />
      <IconButton
        label={forwardLabel}
        icon={<ArrowRightOutlined />}
        disabled={!forward}
        onClick={forward}
      />
    </nav>
  );
}

/** Formats a menu item label with a stacked secondary explanation or current value. */
export function menuItemWithReason(label: string, shortReason?: string, fullReason?: string) {
  const reason = shortReason ?? fullReason;
  if (!reason) return label;
  return (
    <span className="sf-menu-item-reason" title={fullReason ?? reason}>
      <span>{label}</span>
      <small>{reason}</small>
    </span>
  );
}

/** Quiet-chrome overflow button that collapses Tier 3 header or toolbar actions into one menu. */
export function ActionOverflowMenu({
  items,
  suppressOpen,
  closeRef,
  buttonRef,
  wrapTrigger,
}: {
  /** Menu entries shown when the overflow trigger is opened; actionable entries provide item onClick. */
  items: NonNullable<MenuProps['items']>;
  /** Keeps the trigger enabled and focusable while preventing dropdown open under another overlay. */
  suppressOpen?: boolean;
  /** Optional ref populated with a closer callback for submenu-title actions that bypass menu onClick. */
  closeRef?: RefObject<(() => void) | null>;
  /** Optional ref to the trigger button for focus restoration from external overlays. */
  buttonRef?: RefObject<HTMLButtonElement | null>;
  /** Optional wrapper around the trigger element (for example, ConfirmItemDelete). */
  wrapTrigger?: (trigger: ReactElement) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const triggerElRef = useRef<HTMLButtonElement | null>(null);
  const popupRef = useRef<HTMLDivElement | null>(null);
  const restoreFrameRef = useRef<number | null>(null);
  const pendingFocusRestoreRef = useRef(false);
  const activeBeforeOpenRef = useRef<Element | null>(null);
  const setTriggerRef = useCallback(
    (node: HTMLButtonElement | null) => {
      triggerElRef.current = node;
      if (buttonRef) buttonRef.current = node;
    },
    [buttonRef],
  );

  useEffect(() => {
    if (!closeRef) return;
    closeRef.current = () => setOpen(false);
    return () => {
      closeRef.current = null;
    };
  }, [closeRef]);

  const visible = open && !suppressOpen;
  const visibleRef = useRef(visible);
  visibleRef.current = visible;

  const scheduleTriggerFocus = useCallback(() => {
    if (restoreFrameRef.current !== null) cancelAnimationFrame(restoreFrameRef.current);
    restoreFrameRef.current = requestAnimationFrame(() => {
      restoreFrameRef.current = null;
      if (!pendingFocusRestoreRef.current) return;
      const el = triggerElRef.current;
      if (!el?.isConnected || el.disabled) {
        pendingFocusRestoreRef.current = false;
        return;
      }
      const active = document.activeElement;
      const movedToNewTarget =
        active?.isConnected &&
        active !== el &&
        active !== activeBeforeOpenRef.current &&
        active !== document.body &&
        active !== document.documentElement &&
        !popupRef.current?.contains(active);
      if (movedToNewTarget) {
        pendingFocusRestoreRef.current = false;
        return;
      }
      el.focus({ preventScroll: true });
    });
  }, []);

  useEffect(() => {
    if (popupRef.current) popupRef.current.inert = !visible;
    if (visible) pendingFocusRestoreRef.current = false;
  }, [visible]);

  useEffect(
    () => () => {
      if (restoreFrameRef.current !== null) cancelAnimationFrame(restoreFrameRef.current);
    },
    [],
  );

  if (items.length === 0) return null;

  const trigger = (
    <Dropdown
      autoFocus
      destroyOnHidden
      open={visible}
      onOpenChange={(next) => {
        if (suppressOpen) return;
        if (next) activeBeforeOpenRef.current = document.activeElement;
        setOpen(next);
      }}
      trigger={['click']}
      placement="bottomRight"
      align={{ overflow: { shiftX: true, adjustY: true } }}
      popupRender={(menu) => (
        <div
          ref={popupRef}
          onFocusCapture={() => {
            // Catch AntD's uncancelled delayed autoFocus if it lands in this closing popup.
            if (!visibleRef.current && pendingFocusRestoreRef.current) scheduleTriggerFocus();
          }}
        >
          {menu}
        </div>
      )}
      menu={{
        items,
        triggerSubMenuAction: 'click',
        expandIcon: (
          <span aria-hidden>
            <RightOutlined />
          </span>
        ),
        onClick: () => {
          setOpen(false);
          pendingFocusRestoreRef.current = true;
          // Restore focus to the trigger when a non-navigating selection drops focus out of the closing menu.
          scheduleTriggerFocus();
        },
      }}
    >
      <IconButton
        ref={setTriggerRef}
        className="sf-overflow-trigger"
        icon={<MoreOutlined />}
        label={moreActionsLabel}
        aria-haspopup="menu"
        aria-expanded={visible}
      />
    </Dropdown>
  );

  return wrapTrigger ? wrapTrigger(trigger) : trigger;
}

/** Keep chronological navigation and the distinct dismissal action together when tools wrap. */
export function HeaderNavigation({
  historyButtons,
  onClose,
  label = closeLabel,
}: {
  /** Browser history for the active view. */
  historyButtons?: ReactNode;
  /** Return directly to the owning surface. */
  onClose?: () => void;
  /** Accessible name of a surface-specific dismissal. */
  label?: string;
}) {
  return (
    <div className="sf-header-navigation">
      {historyButtons}
      {historyButtons && onClose && <span className="sf-view-header-divider" aria-hidden="true" />}
      {onClose && <IconButton label={label} icon={<CloseOutlined />} onClick={onClose} />}
    </div>
  );
}

// Presentation slots for one title row and optional supporting information.
interface ViewHeaderProps {
  /** Title node, including an inline rename form when needed. */
  heading?: ReactNode;
  /** Surface-specific header class. */
  className?: string;
  /** Ref attached to the outer header element for width observation. */
  headerRef?: Ref<HTMLElement>;
  /** Leading entity icon. */
  icon?: ReactNode;
  /** Local return control, for example inside a workflow picker. */
  leading?: ReactNode;
  /** Chronological controls pinned at the trailing edge. */
  historyButtons?: ReactNode;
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
  headerRef,
  icon,
  leading,
  historyButtons,
  onClose,
  tools,
  lifecycle,
  metadata,
  inert,
}: ViewHeaderProps) {
  return (
    <header
      ref={headerRef}
      className={className ? `sf-view-header ${className}` : 'sf-view-header'}
      inert={inert}
    >
      <div className="sf-view-header-row">
        {leading}
        {icon}
        <div className="sf-view-header-title">{heading}</div>
        {(tools || lifecycle) && (
          <div className="sf-view-header-actions">
            {tools && <div className="sf-view-header-group">{tools}</div>}
            {tools && lifecycle && <span className="sf-view-header-divider" aria-hidden="true" />}
            {lifecycle && <div className="sf-view-header-group">{lifecycle}</div>}
          </div>
        )}
        {(historyButtons || onClose) && (
          <HeaderNavigation historyButtons={historyButtons} onClose={onClose} />
        )}
      </div>
      {metadata}
    </header>
  );
}
