import { CloseOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { type ReactNode, useLayoutEffect, useRef } from 'react';
import type { usePanels } from '../../state/usePanels';

type PanelState = ReturnType<typeof usePanels>['chats'];

function Splitter({ panel }: { panel: PanelState }) {
  const { side, width, min, max, resize, reset } = panel;
  const direction = side === 'Chats' ? 1 : -1;
  const drag = useRef<number | null>(null);
  return (
    <hr
      aria-orientation="vertical"
      aria-label={`Resize ${side} panel`}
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
}: {
  panel: PanelState;
  children: ReactNode;
  title?: ReactNode;
  inert: boolean;
}) {
  const { side, visible, fixed, close } = panel;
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
      aria-label={side}
      tabIndex={-1}
      hidden={!visible}
      style={fixed ? { flexBasis: panel.width } : undefined}
      inert={inert}
      className={`sf-side${side === 'Activity' ? ' sf-panel-right' : ''}${overlay ? ' sf-float' : ''}`}
    >
      {(title || overlay) && (
        <header className="sf-row">
          <strong>{title ?? side}</strong>
          {overlay && (
            <Button
              size="small"
              type="text"
              aria-label={`Close ${side}`}
              onClick={close}
              icon={<CloseOutlined />}
            />
          )}
        </header>
      )}
      {children}
      {fixed && visible && <Splitter panel={panel} />}
    </aside>
  );
}
