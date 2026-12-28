import { CloseOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { type ReactNode, useLayoutEffect, useRef } from 'react';
import type { usePanels } from '../../state/usePanels';

/** Shared visibility and sizing state for either side panel. */
type PanelState = ReturnType<typeof usePanels>['chats'];

/** Accessible name shared by the right landmark and its controls. */
const inspectorLabel = 'Inspector';

/** Docked resize handle; its side remains the internal layout identifier. */
function Splitter({ panel, label }: { panel: PanelState; label: string }) {
  const { side, width, min, max, resize, reset } = panel;
  const direction = side === 'Chats' ? 1 : -1;
  const drag = useRef<number | null>(null);
  return (
    <hr
      aria-orientation="vertical"
      aria-label={`Resize ${label} panel`}
      tabIndex={0}
      aria-valuemin={min}
      aria-valuemax={max}
      aria-valuenow={width}
      className="sf-splitter"
      data-side={side}
      onDoubleClick={reset}
      onKeyDown={(event) => {
        if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
        event.preventDefault();
        resize(width + direction * (event.key === 'ArrowRight' ? 10 : -10));
      }}
      onPointerDown={(event) => {
        if (event.button !== 0) return;
        event.currentTarget.setPointerCapture(event.pointerId);
        drag.current = width - direction * event.clientX;
      }}
      onPointerMove={(event) => {
        if (drag.current !== null) resize(drag.current + direction * event.clientX);
      }}
      onLostPointerCapture={() => {
        drag.current = null;
      }}
    />
  );
}

/** Keeps the pane mounted across responsive layout and cover changes. */
export function Panel({
  panel,
  title,
  children,
  inert,
  expanded = false,
}: {
  /** Saved dock visibility and sizing. */
  panel: PanelState;
  /** Content remains in place when the pane changes layout. */
  children: ReactNode;
  /** Docked or floating panel chrome. */
  title?: ReactNode;
  /** Whether another surface covers the pane. */
  inert: boolean;
  /** Occupies the workspace without the dock chrome. */
  expanded?: boolean;
}) {
  const { side, visible, fixed, close } = panel;
  const label = side === 'Activity' ? inspectorLabel : side;
  const ref = useRef<HTMLElement>(null);
  const overlay = visible && !fixed;
  useLayoutEffect(() => {
    if (!overlay) return;
    const previous = document.activeElement;
    ref.current?.focus();
    return () => {
      if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
    };
  }, [overlay]);
  return (
    <aside
      ref={ref}
      aria-label={label}
      tabIndex={-1}
      hidden={!visible && !expanded}
      data-expanded={expanded || undefined}
      style={fixed && !expanded ? { flexBasis: panel.width } : undefined}
      inert={inert}
      className={`sf-side${side === 'Activity' ? ' sf-panel-right' : ''}${overlay ? ' sf-float' : ''}`}
    >
      {!expanded && (title || overlay) && (
        <header className="sf-row">
          <strong>{title ?? side}</strong>
          {overlay && (
            <Button
              size="small"
              type="text"
              aria-label={`Close ${label}`}
              onClick={close}
              icon={<CloseOutlined />}
            />
          )}
        </header>
      )}
      {children}
      {!expanded && fixed && visible && <Splitter panel={panel} label={label} />}
    </aside>
  );
}
