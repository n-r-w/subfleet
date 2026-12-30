import { CopyOutlined, LinkOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { App as AntApp, type MenuProps } from 'antd';
import { useCallback, useEffect, useEffectEvent, useId, useRef, useState } from 'react';
import { fetchBlockReferences } from '../../api/client';
import {
  COPY_CALL_REFERENCE,
  COPY_REFERENCE,
  COPY_RESULT_REFERENCE,
} from '../memory/referenceLabels';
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

// Explain the scope and availability of the row action without changing its size.
const disabledReferenceHint = 'References are available for readable content after the turn ends.';
const blockReferenceHint = 'Copy a reference to this specific block.';

// Coordinates are the same ones used for search navigation in each stream.
interface ReferenceRow {
  reference: string; // Containing conversation.
  cursor: number; // First displayed activity.
  /** Canonical block anchor when a later observation is rendered in isolation. */
  referenceCursor?: number;
  slot: number; // Position within a shared activity.
  tool: boolean; // Reserve the call item during loading.
  revision: string; // Refresh open menus at turn boundaries.
}

// Active context menu state scoped to a single stream view.
interface StreamMenuState {
  /** Stream identifier (task ID or session ID) used to auto-reset on navigation. */
  scopeKey: string;
  targetKey: string; // Resolve the current row even after live updates.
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
  resolveRow: (key: string) => ReferenceRow | undefined,
) {
  const scrollerNode = useRef<HTMLElement | null>(null);
  const [menuState, setMenuState] = useState<StreamMenuState | null>(null);
  const activeMenu = menuState?.scopeKey === scopeKey ? menuState : null;
  const { message } = AntApp.useApp();
  const noticeKey = useId();
  const { copy, manualDialog } = useCopyText();

  const row = activeMenu ? resolveRow(activeMenu.targetKey) : undefined;
  // Resolve only the open row; a new turn revision enables copying without reopening the menu.
  const { data: refs, error } = useQuery({
    queryKey: ['block-references', row],
    enabled: !!row,
    gcTime: 0,
    retry: false,
    queryFn: ({ signal }) =>
      row &&
      fetchBlockReferences(
        {
          memory_ref: row.reference,
          anchor_cursor: row.referenceCursor ?? row.cursor,
          anchor_slot: row.slot,
        },
        signal,
      ),
  });
  useEffect(() => {
    if (error) void message.error(error.message);
  }, [error, message]);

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
  const openForHost = useEffectEvent((host: HTMLElement, left: number, top: number) => {
    const targetKey = host.getAttribute('data-timing-target');
    if (!targetKey) return false;
    const timingLabel =
      host.querySelector('.sf-op-timing')?.getAttribute('data-timing-label') ?? undefined;
    const rowCopy = resolveCopy(targetKey);
    if (!timingLabel && !rowCopy && !resolveRow(targetKey)) return false;
    setMenuState({
      targetKey,
      scopeKey,
      anchor: { left, top, origin: host },
      timingLabel,
      copy: rowCopy,
    });
    return true;
  });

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
  }, [dismiss]);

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
  if (activeMenu?.timingLabel && (activeMenu.copy || row)) {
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

  if (row) {
    const addReference = (label: string, token?: string) => {
      items.push({
        key: label,
        icon: <LinkOutlined aria-hidden="true" />,
        label,
        className: 'sf-reference-action',
        title: token ? blockReferenceHint : disabledReferenceHint,
        disabled: !token,
        onClick: () => {
          if (!token) return;
          dismiss();
          void handleCopy(token);
        },
      });
    };
    // Reserve the same actions for live blocks, but only server-issued tokens can enable them.
    if (refs?.length) {
      for (const { block_kind: kind, memory_ref: token } of refs) {
        const label =
          kind === 'tool_call'
            ? COPY_CALL_REFERENCE
            : kind === 'tool_output'
              ? COPY_RESULT_REFERENCE
              : COPY_REFERENCE;
        addReference(label, token);
      }
    } else if (row.tool) {
      addReference(COPY_CALL_REFERENCE);
      // A folded result may not have its own visible field on the call or workflow card.
      addReference(COPY_RESULT_REFERENCE);
    } else addReference(COPY_REFERENCE);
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
