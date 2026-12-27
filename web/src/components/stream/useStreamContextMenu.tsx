import { CopyOutlined } from '@ant-design/icons';
import { App as AntApp, type MenuProps } from 'antd';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { PointDropdown, type PointMenuAnchor, useDismissPointMenuOnScroll } from '../ui/ActionRow';
import { useCopyText } from '../ui/useCopyText';

// Labels for the stream row context menu copy action and toast confirmation.
const defaultCopyLabel = 'Copy message';
const copiedNotice = 'Copied';

// Native controls and media preserve the browser context menu on right-click.
const nativeContextMenuTargets = 'a[href], img, input, textarea, select, [contenteditable]';

// Interactive controls handle their own taps on touch devices instead of opening the row menu.
const interactiveTouchTargets =
  'a, button, summary, input, textarea, select, [role="button"], [role="link"]';

// Copyable content resolved on demand for a stream row.
export interface StreamRowCopy {
  /** Text written to the clipboard when the user chooses Copy. */
  text: string;
  /** Menu item label (defaults to "Copy message"). */
  label?: string;
}

// Active context menu state scoped to a single stream view.
interface StreamMenuState {
  /** Stream identifier (task ID or session ID) used to auto-reset on navigation. */
  scopeKey: string;
  /** Viewport coordinates and originating row element for PointDropdown. */
  anchor: PointMenuAnchor;
  /** Full-precision timestamp and optional duration shown as the menu header. */
  timingLabel?: string;
  /** Optional copy action when the row carries copyable text. */
  copy?: StreamRowCopy;
}

// Identifies non-hover pointers where messages and static rows open the menu on tap.
function isTouchPointer() {
  return typeof window !== 'undefined' && window.matchMedia?.('(hover: none)').matches === true;
}

// Identifies standard keyboard shortcuts that invoke a context menu.
function isContextMenuKey(event: KeyboardEvent) {
  return event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10');
}

// Checks whether the user currently has a non-empty text selection.
function hasTextSelection() {
  const selection = window.getSelection();
  return Boolean(selection && !selection.isCollapsed && selection.toString());
}

// Shares right-click (desktop), tap (touch), and keyboard context menus across timeline streams.
export function useStreamContextMenu(
  scopeKey: string,
  forwardScrollerRef: ((node: HTMLElement | Window | null) => void) | undefined,
  resolveCopy: (targetKey: string) => StreamRowCopy | undefined,
) {
  const scrollerNode = useRef<HTMLElement | null>(null);
  const resolveCopyRef = useRef(resolveCopy);
  resolveCopyRef.current = resolveCopy;
  const [menuState, setMenuState] = useState<StreamMenuState | null>(null);
  const activeMenu = menuState?.scopeKey === scopeKey ? menuState : null;
  const { message } = AntApp.useApp();
  const noticeKey = useId();
  const { copy, manualDialog } = useCopyText();

  const dismiss = useCallback(() => {
    setMenuState(null);
  }, []);

  useDismissPointMenuOnScroll(activeMenu?.anchor.origin, dismiss);

  const scrollerRef = useCallback(
    (node: HTMLElement | Window | null) => {
      scrollerNode.current = node instanceof HTMLElement ? node : null;
      forwardScrollerRef?.(node);
    },
    [forwardScrollerRef],
  );

  // Open the context menu for a matched stream row host at the given viewport coordinates.
  const openForHost = useCallback(
    (host: HTMLElement, left: number, top: number) => {
      const targetKey = host.getAttribute('data-timing-target');
      if (!targetKey) return false;
      const timingLabel =
        host.querySelector('.sf-op-timing')?.getAttribute('data-timing-label') ?? undefined;
      const rowCopy = resolveCopyRef.current(targetKey);
      if (!timingLabel && !rowCopy) return false;
      setMenuState({
        scopeKey,
        anchor: { left, top, origin: host },
        timingLabel,
        copy: rowCopy,
      });
      return true;
    },
    [scopeKey],
  );

  // Bind desktop right-click, touch tap, and keyboard context-menu shortcuts inside the stream scroller.
  useEffect(() => {
    const handleContextMenu = (event: MouseEvent) => {
      if (event.defaultPrevented || event.shiftKey) return;
      const target = event.target;
      if (!(target instanceof Element) || !scrollerNode.current?.contains(target)) return;
      if (target.closest(nativeContextMenuTargets) || hasTextSelection()) return;
      const host = target.closest<HTMLElement>('[data-timing-target]');
      if (!host) return;
      if (openForHost(host, event.clientX, event.clientY)) event.preventDefault();
    };

    const handleTouchTap = (event: MouseEvent) => {
      if (event.defaultPrevented || !isTouchPointer()) return;
      const target = event.target;
      if (!(target instanceof Element) || !scrollerNode.current?.contains(target)) return;
      if (target.closest(interactiveTouchTargets) || hasTextSelection()) return;
      const host = target.closest<HTMLElement>('[data-timing-target]');
      if (!host) return;
      openForHost(host, event.clientX, event.clientY);
    };

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        dismiss();
        return;
      }
      if (!isContextMenuKey(event)) return;
      const target = event.target;
      if (!(target instanceof Element) || !scrollerNode.current?.contains(target)) return;
      const host = target.closest<HTMLElement>('[data-timing-target]');
      if (!host) return;
      const rect = target.getBoundingClientRect();
      if (openForHost(host, rect.right, rect.bottom)) event.preventDefault();
    };

    document.addEventListener('contextmenu', handleContextMenu);
    document.addEventListener('click', handleTouchTap);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('contextmenu', handleContextMenu);
      document.removeEventListener('click', handleTouchTap);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [dismiss, openForHost]);

  const handleCopy = useCallback(
    async (text: string) => {
      message.destroy?.(noticeKey);
      if (await copy(text)) void message.success?.({ key: noticeKey, content: copiedNotice });
    },
    [copy, message, noticeKey],
  );

  const items: NonNullable<MenuProps['items']> = [];
  if (activeMenu?.timingLabel) {
    items.push({
      key: 'timing',
      disabled: true,
      className: 'sf-context-timing-item',
      label: <span className="sf-context-timing">{activeMenu.timingLabel}</span>,
    });
  }
  if (activeMenu?.timingLabel && activeMenu.copy) {
    items.push({ type: 'divider' });
  }
  if (activeMenu?.copy) {
    const { text, label } = activeMenu.copy;
    items.push({
      key: 'copy',
      icon: <CopyOutlined />,
      label: label ?? defaultCopyLabel,
      onClick: () => {
        dismiss();
        void handleCopy(text);
      },
    });
  }

  const menuPortal = (
    <>
      {activeMenu && items.length > 0 && (
        <PointDropdown
          anchor={activeMenu.anchor}
          menu={{ items }}
          onOpenChange={(open) => {
            if (!open) dismiss();
          }}
        />
      )}
      {manualDialog}
    </>
  );

  return { scrollerRef, menuPortal };
}
