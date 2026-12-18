import { Button, type ButtonProps } from 'antd';
import { useRef } from 'react';

// Only activate the operation (and draft) under the pointer when the
// gesture began. Keyboard activation uses the currently focused action.
export function IntentButton({
  intent,
  source,
  onClick,
  ...props
}: ButtonProps & { intent: string; source?: object }) {
  const pressed = useRef<{ intent: string; source?: object } | null>(null);
  return (
    <Button
      size="small"
      {...props}
      onPointerDown={() => {
        pressed.current = { intent, source };
      }}
      onPointerCancel={() => {
        pressed.current = null;
      }}
      onClick={(event) => {
        const down = pressed.current;
        pressed.current = null;
        if (event.detail && (down?.intent !== intent || down.source !== source)) return;
        onClick?.(event);
      }}
    />
  );
}
