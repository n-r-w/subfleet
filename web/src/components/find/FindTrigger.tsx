import { Tooltip } from 'antd';
import {
  type MouseEvent,
  type ReactNode,
  type Ref,
  type RefObject,
  Suspense,
  useCallback,
  useRef,
} from 'react';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { FindInViewIcon } from '../ui/SearchIcons';
import { IconButton } from '../ui/ViewHeader';

/** Default chunk-load error copy shown if the deferred find bar fails to load. */
const findLoadErrorTitle = 'Find could not be loaded.';
/** Accessible dismissal label for the chunk-error fallback bar. */
const closeFindLabel = 'Close find';

/** Props for the unified quiet-chrome header find button across all searchable surfaces. */
export interface FindTriggerButtonProps {
  /** Ref forwarded to the underlying icon button for safe focus restoration. */
  ref?: Ref<HTMLButtonElement>;
  /** Accessible button label identifying the searched surface. */
  label: string;
  /** Optional tooltip override; defaults to "<label> (Ctrl+F)". */
  title?: string;
  /** Pressed visual and aria-pressed state while the surface's find bar is open. */
  pressed: boolean;
  /** Optional reason explaining why find is temporarily unavailable (renders focusable disabled control). */
  disabledReason?: string;
  /** Invoked on click when enabled. */
  onClick: (event: MouseEvent<HTMLButtonElement>) => void;
}

/** Unified 26x26 quiet-chrome header find trigger shared by chats, subagents, files, and diffs. */
export function FindTriggerButton({
  ref,
  label,
  title,
  pressed,
  disabledReason,
  onClick,
}: FindTriggerButtonProps) {
  if (disabledReason) {
    return (
      <Tooltip title={disabledReason} trigger={['hover', 'focus']}>
        <IconButton
          ref={ref}
          className="sf-find-trigger"
          label={label}
          title=""
          aria-disabled="true"
          icon={<FindInViewIcon />}
          onClick={(event) => event.preventDefault()}
        />
      </Tooltip>
    );
  }
  return (
    <IconButton
      ref={ref}
      className="sf-find-trigger"
      label={label}
      title={title ?? `${label} (Ctrl+F)`}
      aria-pressed={pressed}
      icon={<FindInViewIcon />}
      onClick={onClick}
    />
  );
}

/** Props for the lazy find-bar boundary mounted strictly while find is open. */
export interface FindBarBoundaryProps {
  /** Mounts children strictly while true so find code and styles stay off cold loads. */
  open: boolean;
  /** Closes find if the deferred chunk fails to load. */
  onClose: () => void;
  /** Lazy surface-specific find bar adapter. */
  children: ReactNode;
}

/** Isolates deferred find-bar loading and chunk failures without affecting host editors. */
export function FindBarBoundary({ open, onClose, children }: FindBarBoundaryProps) {
  if (!open) return null;
  return (
    <ChunkErrorBoundary
      errorTitle={findLoadErrorTitle}
      navigation={<IconButton label={closeFindLabel} icon="×" onClick={onClose} />}
    >
      <Suspense fallback={null}>{children}</Suspense>
    </ChunkErrorBoundary>
  );
}

/** Checks whether an element is currently connected, visible, and eligible to receive focus. */
function isFocusableTarget(element: HTMLElement | null): element is HTMLElement {
  if (!element || element === document.body || !element.isConnected) return false;
  if (element.closest('[inert], [hidden], [aria-hidden="true"]')) return false;
  if (element.matches(':disabled, [aria-disabled="true"]')) return false;
  return true;
}

/** Shared focus management for opening, refocusing, and safely restoring focus on find close. */
export interface FindFocusHandle {
  /** Ref attached to the floating find input. */
  fieldRef: RefObject<HTMLInputElement | null>;
  /** Ref attached to the header FindTriggerButton as safe focus fallback. */
  triggerRef: RefObject<HTMLButtonElement | null>;
  /** Records the element that opened find when transitioning from closed to open. */
  rememberInvoker: (invoker: HTMLElement | null) => void;
  /** Focuses the find input without scrolling and selects its current query text. */
  focusAndSelect: () => void;
  /** Restores focus safely to the invoker, header trigger, or optional fallback callback. */
  restoreFocus: (fallback?: () => void) => void;
}

/** Coordinates find-input refocus/select and safe focus restoration across close paths. */
export function useFindFocus(): FindFocusHandle {
  const fieldRef = useRef<HTMLInputElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const invokerRef = useRef<HTMLElement | null>(null);

  const rememberInvoker = useCallback((invoker: HTMLElement | null) => {
    invokerRef.current = invoker;
  }, []);

  const focusAndSelect = useCallback(() => {
    const input = fieldRef.current;
    if (!input || input.closest('[inert]')) return;
    input.focus({ preventScroll: true });
    input.select();
  }, []);

  const restoreFocus = useCallback((fallback?: () => void) => {
    const invoker = invokerRef.current;
    invokerRef.current = null;
    if (isFocusableTarget(invoker)) {
      invoker.focus({ preventScroll: true });
      return;
    }
    if (isFocusableTarget(triggerRef.current)) {
      triggerRef.current.focus({ preventScroll: true });
      return;
    }
    fallback?.();
  }, []);

  return { fieldRef, triggerRef, rememberInvoker, focusAndSelect, restoreFocus };
}
