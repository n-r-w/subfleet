import {
  createContext,
  type PropsWithChildren,
  useContext,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { type Location, useLocation, useNavigate, useNavigationType } from 'react-router';
import { toCodePosition } from '../components/codenav/host';
import type { CodePosition } from '../components/codenav/types';
import {
  type BrowserHistoryBounds,
  buildTrailEntry,
  createVisitId,
  defaultBrowserHistoryBounds,
  hydrateTrail,
  type NavigationReveal,
  type NavigationTrail,
  popTrailEntry,
  pushTrailEntry,
  readNavState,
  resolveStandaloneDiffAnchors,
  resolveStandaloneFileAnchors,
  resolveWorkbenchAnchors,
  semanticReplaceTrailEntry,
} from './navigationHistory';
import { type EntryPosition, NavigationPositionStore } from './navigationPositions';

/** Tab-scoped chronological mirror. */
const trailKey = 'subfleet:nav-trail';
/** Some browser policies prohibit even accessing sessionStorage. */
function tabStorage() {
  try {
    return window.sessionStorage;
  } catch {
    return null;
  }
}

/** Preserve independent arrival data alongside visit metadata. */
function extraState(state: unknown) {
  return state && typeof state === 'object' && !Array.isArray(state) ? state : {};
}

/** Both new visits and semantic replacements allocate independent positions. */
function freshState(reveal?: NavigationReveal, extra?: Record<string, unknown>) {
  return { ...extra, nav: { visitId: createVisitId(), ...(reveal ? { reveal } : {}) } };
}

/** Selection to restore only if a symbol jump actually commits. */
interface JumpOrigin {
  /** Source visit to update. */
  fromVisitId: string;
  /** Required destination. */
  toVisitId: string;
  /** Captured departing viewport. */
  snapshot: EntryPosition;
}
/** Transient work tied to one committed transition. */
interface VisitCommand {
  /** Close may explicitly traverse or replace; ordinary commands require a push. */
  action?: 'PUSH' | 'POP' | 'REPLACE';
  /** Only this visit can execute the command. */
  targetVisitId: string;
  /** Apply the post-navigation action. */
  run: () => void;
}

/** State and stable operations scoped to one mounted router. */
function createSession(
  location: Location,
  storage: Storage | null,
  getBounds: () => BrowserHistoryBounds,
) {
  const nav = readNavState(location.state) ?? { visitId: createVisitId() };
  const positions = new NavigationPositionStore();
  positions.hydrate(storage);
  let raw = null;
  try {
    raw = storage?.getItem(trailKey) ?? null;
  } catch {
    /* Memory-only tab. */
  }
  let trail = hydrateTrail(raw, buildTrailEntry(location, nav.visitId), getBounds());
  let current = location;
  const consumedReveals = new Set<string>();
  let origin: JumpOrigin | undefined;
  let command:
    | (VisitCommand & { /** Visit staging the transition. */ fromVisitId: string })
    | undefined;
  let capture: (() => void) | undefined;
  function mirror() {
    try {
      storage?.setItem(trailKey, JSON.stringify(trail));
    } catch {
      /* Memory-only tab. */
    }
  }
  function clearPending() {
    origin = undefined;
    command = undefined;
  }
  return {
    /** Read live traversal bounds. */
    getBounds,
    /** Hydrated first visit. */
    initial: { location, trail, nav },
    /** Apply staged work only on its matching arrival. */
    commit(next: Location, nextTrail: NavigationTrail, action: string) {
      const from = trail.entries[trail.cursor]?.visitId;
      const to = nextTrail.entries[nextTrail.cursor]?.visitId;
      const arrival = current !== next;
      current = next;
      trail = nextTrail;
      // Child layout cleanups capture ordinary departure positions before this override.
      if (arrival && origin && origin.fromVisitId === from && origin.toVisitId === to)
        positions.set(from, origin.snapshot);
      const live = new Set(trail.entries.map((entry) => entry.visitId));
      positions.pruneToVisitIds(live);
      for (const id of consumedReveals) if (!live.has(id)) consumedReveals.delete(id);
      mirror();
      if (!arrival) return;
      const run =
        command &&
        command.fromVisitId === from &&
        action === (command.action ?? 'PUSH') &&
        command.targetVisitId === to
          ? command.run
          : undefined;
      clearPending();
      run?.();
    },
    /** Capture the mounted viewport before flushing tab state. */
    pagehide() {
      capture?.();
      mirror();
      positions.flush(storage);
    },
    /** Stable operations shared across visits. */
    actions: {
      /** Snapshots keyed by retained visit. */
      positions,
      /** One-shot locators already applied. */
      consumedReveals,
      /** Cancel pending work on a blocked departure. */
      clearPending,
      /** Bind departure capture to this jump, not to an unrelated navigation. */
      stageSymbolJump(destination: CodePosition, snapshot: EntryPosition) {
        const state = freshState({ kind: 'symbol', position: toCodePosition(destination) });
        const fromVisitId = trail.entries[trail.cursor]?.visitId;
        origin = fromVisitId ? { fromVisitId, toVisitId: state.nav.visitId, snapshot } : undefined;
        return state;
      },
      /** Tie an action to one transition from the committed visit. */
      stageCommand(value: VisitCommand) {
        const fromVisitId = trail.entries[trail.cursor]?.visitId;
        command = fromVisitId ? { ...value, fromVisitId } : undefined;
      },
      /** Keep only the active viewer capture until it unmounts. */
      registerActiveCapture(fn: () => void) {
        capture = fn;
        return () => {
          if (capture === fn) capture = undefined;
        };
      },
      /** Suppress replay on subsequent arrivals. */
      acknowledgeReveal(visitId: string) {
        consumedReveals.add(visitId);
      },
      /** Allocate a new history entry. */
      buildPushState: freshState,
      /** Replace a destination without inheriting its snapshot. */
      buildSemanticReplaceState: freshState,
    },
  };
}

/** Current visit and router-scoped services. */
function historyValue(
  session: ReturnType<typeof createSession>,
  visit: ReturnType<typeof createSession>['initial'],
) {
  return {
    ...session.actions,
    /** Ancestry including the rendering destination. */
    trail: visit.trail,
    /** Retain the visit and any unapplied reveal. */
    buildPreferenceReplaceState(next: Location) {
      const existing = readNavState(next.state) ?? visit.nav;
      return {
        ...extraState(next.state),
        nav: session.actions.consumedReveals.has(existing.visitId)
          ? { visitId: existing.visitId }
          : existing,
      };
    },
    /** Current position owner. */
    visitId: visit.nav.visitId,
    /** Initial locator for this visit. */
    reveal: visit.nav.reveal,
    // Render the arriving visit immediately, but recheck eviction at action time.
    getLiveWorkbenchAnchors: (resolvedTaskKey?: string) =>
      resolveWorkbenchAnchors(visit.trail, session.getBounds(), resolvedTaskKey),
    /** File controls within live retention. */
    getLiveStandaloneFileAnchors: () =>
      resolveStandaloneFileAnchors(visit.trail, session.getBounds()),
    /** Comparison controls within live retention. */
    getLiveStandaloneDiffAnchors: () =>
      resolveStandaloneDiffAnchors(visit.trail, session.getBounds()),
  };
}

/** No shared mutable history between isolated viewer roots. */
const HistoryContext = createContext<ReturnType<typeof historyValue> | null>(null);

/** Project committed router locations before rendering their viewers. */
export function NavigationHistoryProvider({
  children,
  getBrowserBounds = defaultBrowserHistoryBounds,
  storage = tabStorage(),
}: PropsWithChildren<{
  /** Read current same-origin traversal limits. */
  getBrowserBounds?: () => BrowserHistoryBounds;
  /** Optional per-tab persistence. */
  storage?: Storage | null;
}>) {
  const location = useLocation();
  const action = useNavigationType();
  const navigate = useNavigate();
  const [session] = useState(() => createSession(location, storage, getBrowserBounds));
  const [visit, setVisit] = useState(session.initial);
  const seeded = useRef(false);
  if (visit.location !== location) {
    const nav = readNavState(location.state) ?? { visitId: createVisitId() };
    const entry = buildTrailEntry(location, nav.visitId);
    const trail =
      action === 'PUSH'
        ? pushTrailEntry(visit.trail, entry)
        : action === 'REPLACE'
          ? semanticReplaceTrailEntry(visit.trail, entry)
          : popTrailEntry(visit.trail, entry, getBrowserBounds());
    setVisit({ location, nav, trail });
  }
  useLayoutEffect(() => {
    session.commit(location, visit.trail, action);
    if (!seeded.current && location === session.initial.location && !readNavState(location.state)) {
      seeded.current = true;
      void navigate(location, {
        replace: true,
        state: { ...extraState(location.state), nav: visit.nav },
      });
    }
  }, [action, location, navigate, session, visit]);
  useLayoutEffect(() => {
    window.addEventListener('pagehide', session.pagehide);
    return () => window.removeEventListener('pagehide', session.pagehide);
  }, [session]);
  const value = useMemo(() => historyValue(session, visit), [session, visit]);
  return <HistoryContext.Provider value={value}>{children}</HistoryContext.Provider>;
}

/** Access the router's shared visit and capture lifetime. */
export function useNavigationHistory() {
  const history = useContext(HistoryContext);
  if (!history) throw Error('useNavigationHistory requires NavigationHistoryProvider');
  return history;
}
