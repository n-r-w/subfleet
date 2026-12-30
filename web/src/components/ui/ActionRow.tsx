import { Dropdown, type DropdownProps } from 'antd';
import {
  type ComponentPropsWithoutRef,
  type CSSProperties,
  createContext,
  type KeyboardEvent,
  type MouseEvent,
  useContext,
  useEffect,
  useState,
} from 'react';
import { createPortal } from 'react-dom';

/** Drives shared tree indentation via the canonical --sf-tree-depth CSS variable. */
export function treeDepthStyle(depth: number): CSSProperties {
  return { '--sf-tree-depth': depth } as CSSProperties;
}

/** A viewport point and the underlying control that owns the menu. */
export interface PointMenuAnchor {
  /** Horizontal client coordinate. */
  left: number;
  /** Vertical client coordinate. */
  top: number;
  /** Stable control for keyboard cancellation and scroll containment. */
  origin: HTMLElement;
}

/** Dismisses a floating menu when a scroll moves its underlying control. */
export function useDismissPointMenuOnScroll(origin: HTMLElement | undefined, dismiss: () => void) {
  useEffect(() => {
    if (!origin) return;
    // Scrolling another pane does not invalidate this menu's position.
    const dismissOnScroll = (event: Event) => {
      if (event.target instanceof Node && event.target.contains(origin)) dismiss();
    };
    window.addEventListener('scroll', dismissOnScroll, true);
    return () => window.removeEventListener('scroll', dismissOnScroll, true);
  }, [origin, dismiss]);
}

/** A floating copy or action menu without a visible, layout-bearing trigger. */
export function PointDropdown({
  anchor,
  menu,
  onOpenChange,
}: Pick<DropdownProps, 'menu' | 'onOpenChange'> & {
  /** Current viewport anchor. */
  anchor: PointMenuAnchor;
}) {
  const { top, left } = anchor;
  // AntD skips alignment for zero-size triggers. The point must not intercept clicks.
  return createPortal(
    <Dropdown menu={menu} autoFocus open trigger={['click']} onOpenChange={onOpenChange}>
      <span
        aria-hidden
        style={{ position: 'fixed', width: 1, height: 1, pointerEvents: 'none', top, left }}
      />
    </Dropdown>,
    document.body,
  );
}

/** A menu is either closed, attached to the overflow button, or at a viewport point. */
type Anchor = null | 'button' | PointMenuAnchor;

/** Each action row owns one menu regardless of how it was opened. */
const RowMenu = createContext<{
  /** Current activation target. */
  anchor: Anchor;
  /** Switches between triggers or dismisses the menu. */
  setAnchor: (anchor: Anchor) => void;
} | null>(null);

/** Only row chrome handles secondary clicks, never portal content or native editing targets. */
export function ActionRow(props: ComponentPropsWithoutRef<'div'>) {
  const [anchor, setAnchor] = useState<Anchor>(null);
  useDismissPointMenuOnScroll(anchor && anchor !== 'button' ? anchor.origin : undefined, () =>
    setAnchor(null),
  );
  return (
    <RowMenu.Provider value={{ anchor, setAnchor }}>
      {/* biome-ignore lint/a11y/noStaticElementInteractions: Row container intercepts context menu and Escape focus return for its child controls. */}
      <div
        {...props}
        onKeyDownCapture={(event: KeyboardEvent<HTMLElement>) => {
          if (event.key === 'Escape' && anchor && anchor !== 'button')
            anchor.origin.focus({ preventScroll: true });
        }}
        onContextMenu={(event: MouseEvent<HTMLElement>) => {
          const target = event.target;
          const selection = window.getSelection();
          if (
            event.defaultPrevented ||
            !(target instanceof Element) ||
            !event.currentTarget.contains(target) ||
            target.closest('a[href], input, textarea, select, [contenteditable], pre, code') ||
            (selection && !selection.isCollapsed && selection.containsNode(target, true))
          )
            return;
          event.preventDefault();
          const origin =
            target.closest<HTMLElement>('button, summary') ??
            event.currentTarget.querySelector<HTMLElement>('button, summary') ??
            event.currentTarget;
          setAnchor({ left: event.clientX, top: event.clientY, origin });
        }}
      />
    </RowMenu.Provider>
  );
}

/** Keeps row affordances and lazy queries active for either trigger. */
export function useRowMenu() {
  const row = useContext(RowMenu);
  if (!row) throw new Error('Row menu requires an ActionRow');
  return {
    point: row.anchor && row.anchor !== 'button' ? row.anchor : null,
    open: !!row.anchor,
    setOpen: (next: boolean) => row.setAnchor(next ? 'button' : null),
  };
}

/** Keep the overflow button mounted as the focus and follow-up popover anchor. */
export function RowDropdown(props: DropdownProps) {
  const { point, open } = useRowMenu();
  return (
    <>
      <Dropdown {...props} trigger={['click']} open={open && !point} />
      {point && (
        <PointDropdown anchor={point} menu={props.menu} onOpenChange={props.onOpenChange} />
      )}
    </>
  );
}
