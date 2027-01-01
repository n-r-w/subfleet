import { App as AntApp, Button } from 'antd';
import {
  createContext,
  type PropsWithChildren,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { type Location, useBlocker, useLocation } from 'react-router';
import { useNavigationHistory } from './NavigationHistoryContext';
import { navigationDocumentKey } from './navigationHistory';

/** Dialog copy and action labels for navigating away from unsaved edits. */
const guardLabels = {
  title: 'Unsaved changes',
  bodyDefault: 'Save or discard your changes before leaving?',
  bodyNamed: (name: string) => `Save or discard your changes to ${name} before leaving?`,
  save: 'Save',
  saveAll: 'Save all',
  discardAll: 'Discard all',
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
  /** Starts or joins a save for the active draft and resolves true when that write succeeds. */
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
function isNonDestructiveTransition(currentLocation: Location, nextLocation: Location) {
  return (
    currentLocation.pathname === nextLocation.pathname &&
    navigationDocumentKey(currentLocation) === navigationDocumentKey(nextLocation)
  );
}

/** Opening a router decision returns a disposer for superseded prompts. */
type OpenDecision = (
  proceed: () => void,
  onCancel?: () => void,
  leavingRoute?: boolean,
  isLive?: () => boolean,
) => undefined | (() => void);

/** Bind the active modal to exactly one blocked router transition. */
function RouterBlockerBridge({
  hasDirty,
  confirmNavigation,
}: {
  /** Identify endangered drafts before blocking. */
  hasDirty: DirtyGuardContextValue['hasDirty'];
  /** Opens one prompt for this transition. */
  confirmNavigation: OpenDecision;
}) {
  const { pathname } = useLocation();
  const { clearPending } = useNavigationHistory();
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      hasDirty(currentLocation.pathname !== nextLocation.pathname) &&
      !isNonDestructiveTransition(currentLocation, nextLocation),
  );
  const decisionIdRef = useRef(0);
  const blockerRef = useRef(blocker);
  useLayoutEffect(() => {
    blockerRef.current = blocker;
    if (blocker.state !== 'blocked') return;
    const id = ++decisionIdRef.current;
    const live = () => id === decisionIdRef.current && blockerRef.current.state === 'blocked';
    const dispose = confirmNavigation(
      () => {
        if (live()) blocker.proceed();
      },
      () => {
        if (!live()) return;
        clearPending();
        blocker.reset();
      },
      pathname !== blocker.location.pathname,
      live,
    );
    return () => {
      decisionIdRef.current++;
      dispose?.();
    };
  }, [blocker, pathname, confirmNavigation, clearPending]);
  return null;
}

/** Reports whether a handler still holds unsaved edits or an in-flight write requiring protection. */
function isProtectedHandler(handler: DirtyGuardHandler): boolean {
  return handler.isDirty() || Boolean(handler.isSaving?.());
}

/** Runs or joins saves for a batch of handlers and reports whether all succeeded with no protected state left. */
async function saveAndVerifyClean(handlers: DirtyGuardHandler[]): Promise<boolean> {
  const results = await Promise.allSettled(handlers.map(async (handler) => handler.save()));
  return (
    results.every((result) => result.status === 'fulfilled' && result.value) &&
    handlers.every((handler) => !isProtectedHandler(handler))
  );
}

/** Compact 3-action confirmation footer preserving Save / Discard / Cancel semantics. */
function DirtyGuardFooter({
  handlers,
  isLive,
  onSaving,
  onDone,
}: {
  /** All endangered drafts. */
  handlers: DirtyGuardHandler[];
  /** Only the active prompt can mutate drafts. */
  isLive: () => boolean;
  /** Lock dialog dismissal until saves settle. */
  onSaving: () => void;
  /** Closes the modal and optionally continues the guarded transition. */
  onDone: (shouldProceed: boolean) => void;
}) {
  const [saving, setSaving] = useState(false);

  async function handleSave() {
    if (saving || !isLive()) return;
    setSaving(true);
    onSaving();
    const ok = await saveAndVerifyClean(handlers);
    if (isLive()) onDone(ok);
  }

  return (
    <div
      style={{
        display: 'flex',
        flexWrap: 'wrap',
        justifyContent: 'flex-end',
        gap: 8,
        marginTop: 16,
      }}
    >
      <Button size="small" disabled={saving} onClick={() => onDone(false)}>
        {guardLabels.cancel}
      </Button>
      <Button
        size="small"
        danger
        disabled={saving}
        onClick={() => {
          if (!isLive()) return;
          for (const handler of handlers) handler.discard();
          onDone(true);
        }}
      >
        {handlers.length > 1 ? guardLabels.discardAll : guardLabels.discard}
      </Button>
      <Button
        size="small"
        type="primary"
        className="sf-stable-loading"
        loading={saving}
        onClick={() => void handleSave()}
      >
        {handlers.length > 1 ? guardLabels.saveAll : guardLabels.save}
      </Button>
    </div>
  );
}

/** Mounts a central host navigation guard above all replaceable file and diff viewers. */
export function DirtyGuardProvider({ children }: PropsWithChildren) {
  const { modal } = AntApp.useApp();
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
      handlersRef.current.filter(
        (item) => (leavingRoute || !item.routeOnly) && isProtectedHandler(item),
      ),
    [],
  );
  const hasDirty = useCallback(
    (leavingRoute = false) => dirtyHandlers(leavingRoute).length > 0,
    [dirtyHandlers],
  );
  const confirmNavigation = useCallback(
    (
      proceed: () => void,
      onCancel?: () => void,
      leavingRoute = false,
      ownsDecision: () => boolean = () => true,
    ) => {
      const initialHandlers = dirtyHandlers(leavingRoute);
      if (!initialHandlers.length) {
        proceed();
        return;
      }
      if (promptingRef.current) {
        onCancel?.();
        return;
      }
      promptingRef.current = true;
      let settled = false;
      let saving = false;
      let instance: ReturnType<typeof modal.confirm> | null = null;
      const live = () => !settled && ownsDecision();
      function dispose() {
        if (settled) return;
        settled = true;
        promptingRef.current = false;
        instance?.destroy();
        instance = null;
      }
      function done(accepted: boolean) {
        if (!live()) return;
        dispose();
        if (accepted) proceed();
        else onCancel?.();
      }
      function step(handlers: DirtyGuardHandler[]) {
        if (!live()) return;
        if (!handlers.length) {
          done(true);
          return;
        }
        // Join in-flight saves instead of offering Discard over writes already sent to the server.
        const savingHandlers = handlers.filter((handler) => handler.isSaving?.());
        if (savingHandlers.length > 0) {
          void saveAndVerifyClean(savingHandlers).then((ok) => {
            if (!live()) return;
            if (!ok) {
              done(false);
              return;
            }
            step(dirtyHandlers(leavingRoute));
          });
          return;
        }
        const labels = handlers
          .map((handler) => handler.label)
          .filter((label): label is string => !!label);
        const [first] = labels;
        const confirmInstance = modal.confirm({
          title: guardLabels.title,
          content: (
            <div style={{ overflowWrap: 'anywhere' }}>
              {labels.length > 1 ? (
                <>
                  {guardLabels.bodyDefault}
                  <ul style={{ margin: '8px 0 0', paddingLeft: 18 }}>
                    {labels.map((label) => (
                      <li key={label}>{label}</li>
                    ))}
                  </ul>
                </>
              ) : first ? (
                guardLabels.bodyNamed(first)
              ) : (
                guardLabels.bodyDefault
              )}
            </div>
          ),
          closable: true,
          keyboard: true,
          mask: { closable: false },
          onCancel: () => {
            if (!saving) done(false);
          },
          footer: (
            <DirtyGuardFooter
              handlers={handlers}
              isLive={live}
              onSaving={() => {
                saving = true;
                confirmInstance.update({ closable: false, keyboard: false });
              }}
              onDone={done}
            />
          ),
        });
        instance = confirmInstance;
      }
      step(initialHandlers);
      return dispose;
    },
    [modal, dirtyHandlers],
  );

  const value = useMemo(
    () => ({ confirmNavigation, hasDirty, register }),
    [confirmNavigation, hasDirty, register],
  );
  return (
    <DirtyGuardContext.Provider value={value}>
      <RouterBlockerBridge hasDirty={hasDirty} confirmNavigation={confirmNavigation} />
      {children}
    </DirtyGuardContext.Provider>
  );
}

/** Returns the host dirty-navigation guard for destructive route and panel transitions. */
export function useDirtyGuard() {
  return useContext(DirtyGuardContext);
}

/** Registers an active editor with the host guard and attaches beforeunload while edits or saves are pending. */
export function useDirtyGuardRegistration(
  handler: DirtyGuardHandler | null,
  protectUnload: boolean,
) {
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
    if (!protectUnload) return;
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [protectUnload]);
}
