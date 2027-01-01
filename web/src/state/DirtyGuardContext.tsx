import { App as AntApp, Button } from 'antd';
import {
  createContext,
  type PropsWithChildren,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  type Location,
  type NavigationType,
  UNSAFE_DataRouterContext,
  useBlocker,
  useLocation,
} from 'react-router';

/** Dialog copy and action labels for navigating away from unsaved edits. */
const guardLabels = {
  title: 'Unsaved changes',
  bodyDefault: 'Save or discard your changes before leaving?',
  bodyNamed: (name: string) => `Save or discard your changes to ${name} before leaving?`,
  save: 'Save',
  discard: 'Discard',
  cancel: 'Cancel',
};

/** Active editor contract registered with the host dirty-navigation guard. */
export interface DirtyGuardHandler {
  /** Keep drafts during all transitions within the same pathname. */
  routeOnly?: boolean;
  /** Reports whether the active buffer currently differs from its saved snapshot. */
  isDirty: () => boolean;
  /** Reports whether an existing save for this handler is already in flight. */
  isSaving?: () => boolean;
  /** Saves the active draft and resolves true only when the save succeeds cleanly. */
  save: () => Promise<boolean>;
  /** Discards local edits and resets the buffer back to the saved snapshot. */
  discard: () => void;
  /** Optional filename or surface label shown in the confirmation prompt. */
  label?: string;
}

/** Host-level navigation confirmation and active-editor registration contract. */
interface DirtyGuardContextValue {
  /** Runs proceed immediately when clean, or prompts Save / Discard / Cancel when dirty. */
  confirmNavigation: (proceed: () => void, onCancel?: () => void, leavingRoute?: boolean) => void;
  /** Reports whether any registered editor currently holds unsaved edits. */
  hasDirty: (leavingRoute?: boolean) => boolean;
  /** Registers an active editor handler and returns its unregister callback. */
  register: (handler: DirtyGuardHandler) => () => void;
}

/** Default pass-through guard used when no DirtyGuardProvider is mounted in isolated tests. */
const defaultGuard: DirtyGuardContextValue = {
  confirmNavigation: (proceed) => proceed(),
  hasDirty: () => false,
  register: () => () => {},
};

/** Context sharing the active dirty-navigation guard across Workbench and standalone routes. */
const DirtyGuardContext = createContext<DirtyGuardContextValue>(defaultGuard);

/** Reports whether a router transition stays on the same mounted inspection without discarding edits. */
function isNonDestructiveTransition(
  currentLocation: Location,
  nextLocation: Location,
  historyAction: NavigationType,
): boolean {
  if (currentLocation.pathname !== nextLocation.pathname) return false;
  if (currentLocation.search === nextLocation.search) {
    // Standalone file viewer hash jumps stay on the same mounted file without remounting.
    if (currentLocation.pathname.startsWith('/files/')) return true;
    // Non-POP hash/state updates on the same route do not clear local previews.
    return historyAction !== 'POP';
  }
  // Non-POP Inspector tab switches only alter the `panel` search parameter.
  if (historyAction !== 'POP') {
    const currentParams = new URLSearchParams(currentLocation.search);
    const nextParams = new URLSearchParams(nextLocation.search);
    currentParams.delete('panel');
    nextParams.delete('panel');
    currentParams.sort();
    nextParams.sort();
    return currentParams.toString() === nextParams.toString();
  }
  return false;
}

/** Bridges React Router data-router blocking (including browser Back/Forward) into DirtyGuardProvider. */
function RouterBlockerBridge({
  hasDirty,
  confirmNavigation,
}: {
  /** Checks whether any active editor holds unsaved changes. */
  hasDirty: (leavingRoute?: boolean) => boolean;
  /** Prompts Save / Discard / Cancel and calls proceed or cancel accordingly. */
  confirmNavigation: (proceed: () => void, onCancel?: () => void, leavingRoute?: boolean) => void;
}) {
  const { pathname } = useLocation();
  const blocker = useBlocker(({ currentLocation, nextLocation, historyAction }) => {
    if (!hasDirty(currentLocation.pathname !== nextLocation.pathname)) return false;
    return !isNonDestructiveTransition(currentLocation, nextLocation, historyAction);
  });

  useEffect(() => {
    if (blocker.state !== 'blocked') return;
    confirmNavigation(
      () => blocker.proceed(),
      () => blocker.reset(),
      pathname !== blocker.location.pathname,
    );
  }, [blocker, confirmNavigation, pathname]);

  return null;
}

/** Compact 3-action confirmation footer preserving Save / Discard / Cancel semantics. */
function DirtyGuardFooter({
  handler,
  onDone,
}: {
  /** Active dirty editor handler being confirmed. */
  handler: DirtyGuardHandler;
  /** Closes the modal and optionally continues the guarded transition. */
  onDone: (shouldProceed: boolean) => void;
}) {
  const [saving, setSaving] = useState(false);

  async function handleSave() {
    if (saving) return;
    setSaving(true);
    try {
      const ok = await handler.save();
      onDone(ok && !handler.isDirty());
    } catch {
      onDone(false);
    } finally {
      setSaving(false);
    }
  }

  return (
    <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 16 }}>
      <Button size="small" disabled={saving} onClick={() => onDone(false)}>
        {guardLabels.cancel}
      </Button>
      <Button
        size="small"
        danger
        disabled={saving}
        onClick={() => {
          handler.discard();
          onDone(true);
        }}
      >
        {guardLabels.discard}
      </Button>
      <Button
        size="small"
        type="primary"
        className="sf-stable-loading"
        loading={saving}
        onClick={() => void handleSave()}
      >
        {guardLabels.save}
      </Button>
    </div>
  );
}

/** Mounts a central host navigation guard above all replaceable file and diff viewers. */
export function DirtyGuardProvider({ children }: PropsWithChildren) {
  const { modal } = AntApp.useApp();
  const dataRouter = useContext(UNSAFE_DataRouterContext);
  const handlersRef = useRef<DirtyGuardHandler[]>([]);
  const promptingRef = useRef(false);

  const register = useCallback((handler: DirtyGuardHandler) => {
    handlersRef.current.push(handler);
    return () => {
      const index = handlersRef.current.indexOf(handler);
      if (index >= 0) handlersRef.current.splice(index, 1);
    };
  }, []);

  const dirtyHandlers = useCallback(
    (leavingRoute = false) =>
      handlersRef.current.filter((item) => (leavingRoute || !item.routeOnly) && item.isDirty()),
    [],
  );
  const hasDirty = useCallback(
    (leavingRoute = false) => dirtyHandlers(leavingRoute).length > 0,
    [dirtyHandlers],
  );
  const confirmNavigation = useCallback(
    (proceed: () => void, onCancel?: () => void, leavingRoute = false) => {
      const remaining = dirtyHandlers(leavingRoute);
      function next() {
        const active = remaining.pop();
        if (!active) {
          proceed();
          return;
        }
        if (promptingRef.current) {
          onCancel?.();
          return;
        }
        // Join an in-flight save instead of offering Discard over a write already sent to the server.
        if (active.isSaving?.()) {
          promptingRef.current = true;
          void active.save().then(
            (ok) => {
              promptingRef.current = false;
              if (ok && !active.isDirty()) next();
              else onCancel?.();
            },
            () => {
              promptingRef.current = false;
              onCancel?.();
            },
          );
          return;
        }
        promptingRef.current = true;
        let settled = false;
        const instance = modal.confirm({
          title: guardLabels.title,
          content: active.label ? guardLabels.bodyNamed(active.label) : guardLabels.bodyDefault,
          closable: true,
          mask: { closable: false },
          keyboard: true,
          onCancel: () => {
            if (settled) return;
            settled = true;
            promptingRef.current = false;
            onCancel?.();
          },
          footer: (
            <DirtyGuardFooter
              handler={active}
              onDone={(shouldProceed) => {
                if (settled) return;
                settled = true;
                promptingRef.current = false;
                instance.destroy();
                if (shouldProceed) next();
                else onCancel?.();
              }}
            />
          ),
        });
      }
      next();
    },
    [modal, dirtyHandlers],
  );

  const value = useMemo(
    () => ({ confirmNavigation, hasDirty, register }),
    [confirmNavigation, hasDirty, register],
  );
  return (
    <DirtyGuardContext.Provider value={value}>
      {dataRouter && (
        <RouterBlockerBridge hasDirty={hasDirty} confirmNavigation={confirmNavigation} />
      )}
      {children}
    </DirtyGuardContext.Provider>
  );
}

/** Returns the host dirty-navigation guard for destructive route and panel transitions. */
export function useDirtyGuard() {
  return useContext(DirtyGuardContext);
}

/** Registers an active editor with the host guard and attaches beforeunload strictly while dirty. */
export function useDirtyGuardRegistration(handler: DirtyGuardHandler | null, dirty: boolean) {
  const { register } = useContext(DirtyGuardContext);
  const handlerRef = useRef<DirtyGuardHandler | null>(handler);
  handlerRef.current = handler;

  const hasHandler = handler !== null;

  useEffect(() => {
    if (!hasHandler) return;
    return register({
      get routeOnly() {
        return handlerRef.current?.routeOnly;
      },
      isDirty: () => Boolean(handlerRef.current?.isDirty()),
      isSaving: () => Boolean(handlerRef.current?.isSaving?.()),
      save: () => handlerRef.current?.save() ?? Promise.resolve(false),
      discard: () => handlerRef.current?.discard(),
      get label() {
        return handlerRef.current?.label;
      },
    });
  }, [hasHandler, register]);

  useEffect(() => {
    if (!dirty) return;
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [dirty]);
}
