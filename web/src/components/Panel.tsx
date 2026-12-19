import { CloseOutlined, PushpinFilled, PushpinOutlined } from '@ant-design/icons';
import { Button } from 'antd';
import { type ReactNode, useLayoutEffect, useRef } from 'react';
import type { usePanels } from '../state/usePanels';

export function Panel({
  panel,
  title,
  children,
  inert,
}: {
  panel: ReturnType<typeof usePanels>['chats'];
  children: ReactNode;
  title?: ReactNode;
  inert: boolean;
}) {
  const { side, visible, pinned, fixed, close, pin } = panel;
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
  const label = (pinned ? 'Unpin ' : 'Pin ') + side;
  return (
    <aside
      ref={ref}
      aria-label={side}
      tabIndex={-1}
      hidden={!visible}
      inert={inert}
      className={`sf-side ${overlay ? 'sf-float' : ''}`}
    >
      <header className="sf-row">
        <strong>{title ?? side}</strong>
        <Button
          size="small"
          type="text"
          aria-pressed={pinned}
          aria-label={label}
          title={
            pinned && !fixed ? 'Pinned. Will dock when space is available. Click to unpin.' : label
          }
          onClick={pin}
          icon={pinned ? <PushpinFilled /> : <PushpinOutlined />}
        />
        <Button
          size="small"
          type="text"
          aria-label={`Close ${side}`}
          onClick={close}
          icon={<CloseOutlined />}
        />
      </header>
      {children}
    </aside>
  );
}
