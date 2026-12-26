import { Dropdown, type DropdownProps } from 'antd';
import {
  type ComponentPropsWithoutRef,
  createContext,
  type KeyboardEvent,
  type MouseEvent,
  useContext,
  useEffect,
  useState,
} from 'react';
import { createPortal } from 'react-dom';

/** Viewport coordinates for a row context menu. */
interface MenuPoint {
  /** Horizontal client coordinate. */
  left: number;
  /** Vertical client coordinate. */
  top: number;
}

/** AntD skips alignment for zero-size triggers. The point must not intercept clicks. */
function pointStyle(point: MenuPoint) {
  return { position: 'fixed', width: 1, height: 1, pointerEvents: 'none', ...point } as const;
}

/** A menu is either closed, attached to the overflow button, or at a viewport point. */
type Anchor =
  | null
  | 'button'
  | {
      /** Pointer location used by the floating dropdown. */
      point: MenuPoint;
      /** Stable row control for keyboard cancellation and scroll containment. */
      origin: HTMLElement;
    };

/** Each action row owns one menu regardless of how it was opened. */
const RowMenu = createContext<{
  /** Current activation target. */
  anchor: Anchor;
  /** Switches between triggers or dismisses the menu. */
  setAnchor: (anchor: Anchor) => void;
} | null>(null);

/** Only row chrome handles secondary clicks, never portal content or native editing targets. */
export function ActionRow({
  as: Row = 'div',
  ...props
}: ComponentPropsWithoutRef<'div'> & {
  /** Use a native summary when the row itself toggles a disclosure. */
  as?: 'div' | 'summary';
}) {
  const [anchor, setAnchor] = useState<Anchor>(null);
  useEffect(() => {
    if (!anchor || anchor === 'button') return;
    // Streams in other panes can auto-scroll while an operator is using this menu.
    function dismissOnScroll(event: Event) {
      if (event.target instanceof Node && event.target.contains(origin)) setAnchor(null);
    }
    const { origin } = anchor;
    window.addEventListener('scroll', dismissOnScroll, true);
    return () => window.removeEventListener('scroll', dismissOnScroll, true);
  }, [anchor]);

  return (
    <RowMenu.Provider value={{ anchor, setAnchor }}>
      <Row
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
            target.closest('button') ??
            (Row === 'summary'
              ? event.currentTarget
              : (event.currentTarget.querySelector('button') ?? event.currentTarget));
          setAnchor({ point: { left: event.clientX, top: event.clientY }, origin });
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
    point: row.anchor && row.anchor !== 'button' ? row.anchor.point : null,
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
      {point &&
        createPortal(
          <Dropdown
            menu={props.menu}
            autoFocus
            open
            trigger={['click']}
            onOpenChange={props.onOpenChange}
          >
            <span aria-hidden style={pointStyle(point)} />
          </Dropdown>,
          document.body,
        )}
    </>
  );
}
