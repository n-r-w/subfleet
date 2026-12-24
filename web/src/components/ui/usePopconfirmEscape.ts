import { useEffect, useEffectEvent } from 'react';

// Dismisses a portaled confirmation before the shell handles Escape.
export function usePopconfirmEscape(open: boolean, dismiss: () => void) {
  const onEscape = useEffectEvent((event: KeyboardEvent) => {
    if (event.key !== 'Escape' || event.defaultPrevented) return;
    event.preventDefault();
    dismiss();
  });
  useEffect(() => {
    if (!open) return;
    document.addEventListener('keydown', onEscape);
    return () => document.removeEventListener('keydown', onEscape);
  }, [open]);
}
