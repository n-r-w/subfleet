import { parseLineHash } from '../api/lineHash';
import {
  comparisonKey,
  type DiffSelection,
  grantParameter,
  parseDiffSelection,
  workbenchDiffSelection,
  worktreePathParam,
} from './diffRoute';
import { randomId } from './workbenchJournal';
/** Plain 4-coordinate symbol range (decoupled from CodeLocation API payload). */
export interface PlainCodeRange {
  /** Starting line. */
  line: number;
  /** Starting character. */
  character: number;
  /** Ending line. */
  end_line: number;
  /** Ending character. */
  end_character: number;
}

/** One-shot target position applied when a visit has no saved position snapshot. */
export type NavigationReveal =
  | {
      /** Destination type. */
      kind: 'symbol';
      /** Symbol coordinates. */
      position: PlainCodeRange;
    }
  | {
      /** Destination type. */
      kind: 'lines';
      /** First selected line. */
      lineStart?: number;
      /** Last selected line. */
      lineEnd?: number;
    };

/** Minimal serializable navigation metadata stored under location.state.nav. */
interface NavHistoryState {
  /** Stable identifier for this visit; preserved on preference REPLACE, rotated on PUSH or semantic REPLACE. */
  visitId: string;
  /** Optional initial reveal; preserved on preference REPLACE while unconsumed, omitted once acknowledged. */
  reveal?: NavigationReveal;
}

/** Allocate a unique history identity independent of router replacement keys. */
export function createVisitId() {
  return randomId();
}

/** Only tagged visits participate in ancestry. */
export function readNavState(state: unknown): NavHistoryState | undefined {
  if (!state || typeof state !== 'object' || !('nav' in state)) return;
  const nav = state.nav;
  if (
    nav &&
    typeof nav === 'object' &&
    'visitId' in nav &&
    typeof nav.visitId === 'string' &&
    nav.visitId
  )
    return nav as NavHistoryState;
}

/** URL fields shared by the browser and the router. */
type RouteLocation = Pick<Location, 'pathname' | 'search'> &
  Partial<Pick<Location, 'hash'>> & { /** Router-owned visit metadata. */ state?: unknown };

/** Mutually exclusive center-stage destinations. */
export type WorkbenchInspection =
  | {
      /** Destination type. */
      kind: 'hosted';
      /** Repository root. */
      root?: string;
      /** Review remote. */
      remote?: string;
      /** Proposed branch. */
      sourceBranch?: string;
      /** Destination branch. */
      targetBranch?: string;
    }
  | {
      /** Destination type. */
      kind: 'link';
      /** Raw link traversal. */
      files: string[];
      /** Transcript cursor. */
      source?: string;
      /** Task item. */
      item?: string;
      /** Session slot. */
      slot?: string;
      /** Tool argument. */
      arg?: string;
    }
  | {
      /** Destination type. */
      kind: 'browser';
      /** Browser namespace. */
      scope: 'project' | 'host';
      /** Requested file. */
      path: string;
    }
  | {
      /** Destination type. */
      kind: 'grant';
      /** File grant. */
      token: string;
      /** First selected line. */
      lineStart?: number;
      /** Last selected line. */
      lineEnd?: number;
    }
  | {
      /** Destination type. */
      kind: 'diff';
      /** Compared revisions and file. */
      selection: DiffSelection;
    };

/** Parameters retained when replacing or dismissing an embedded inspection. */
const workspaceParams = ['panel', 'worktree', 'checkout', worktreePathParam, 'tab'];
/** Standalone comparison routes take precedence over task sessions. */
const standaloneDiff = /^\/(tasks|projects)\/[^/]+\/diff\/?$/;
/** Task ancestry excludes any selected session. */
const taskBase = /^\/tasks\/[^/]+/;

/** Decode the inspection used by rendering, ancestry and dirty checking. */
export function parseWorkbenchInspection({
  pathname,
  search,
  hash,
}: RouteLocation): WorkbenchInspection | undefined {
  const p = new URLSearchParams(search);
  const optional = (key: string) => p.get(key) ?? undefined;
  const token = p.get('grant');
  if (token) {
    return { kind: 'grant', token, ...parseLineHash(hash ?? '') };
  }
  if (p.get('review') === '1')
    return {
      kind: 'hosted',
      root: optional('root'),
      remote: optional('remote'),
      sourceBranch: optional('sourceBranch'),
      targetBranch: optional('targetBranch'),
    };
  const scope = p.get('browse'),
    path = p.get('path');
  if ((scope === 'project' || scope === 'host') && path) return { kind: 'browser', scope, path };
  const selection = workbenchDiffSelection(
    p.get('root'),
    p.get('diff'),
    p.get('layer'),
    optional('base'),
    optional('commit'),
  );
  if (selection) return { kind: 'diff', selection };
  const files = p.getAll('file');
  if (files.length && !pathname.startsWith('/projects/'))
    return {
      kind: 'link',
      files,
      source: optional('source'),
      item: optional('item'),
      slot: optional('slot'),
      arg: optional('arg'),
    };
}

/** Replace the locator, leaving line fragments to the route hash. */
export function buildWorkbenchSearch(search: string, inspection?: WorkbenchInspection) {
  const current = new URLSearchParams(search),
    p = new URLSearchParams();
  for (const key of workspaceParams) {
    const value = current.get(key);
    if (value !== null) p.set(key, value);
  }
  function add(values: Record<string, string | undefined>) {
    for (const [key, value] of Object.entries(values)) if (value !== undefined) p.set(key, value);
  }
  switch (inspection?.kind) {
    case 'grant':
      p.set('grant', inspection.token);
      break;
    case 'browser':
      add({ browse: inspection.scope, path: inspection.path });
      break;
    case 'hosted': {
      const { root, remote, sourceBranch, targetBranch } = inspection;
      add({ review: '1', root, remote, sourceBranch, targetBranch });
      break;
    }
    case 'link': {
      const { source, item, slot, arg, files } = inspection;
      add({ source, item, slot, arg });
      for (const file of files) p.append('file', file);
      break;
    }
    case 'diff': {
      const { root, layer, base, commit } = inspection.selection;
      add({ diff: inspection.selection.path, root, layer, base, commit });
      break;
    }
  }
  return p.toString();
}

/** A malformed standalone route has no comparison identity. */
function standaloneComparisonKey(owner: string, p: URLSearchParams) {
  const selection = parseDiffSelection(p);
  return selection && comparisonKey(owner, selection);
}
/** Normalize the active workspace independently of inspector preferences. */
export function parseCheckoutSelection(pathname: string, p: URLSearchParams) {
  const value = (key: string) => {
    const v = p.get(key);
    return v?.trim() ? v : undefined;
  };
  const checkout = value('checkout'),
    path = value(worktreePathParam),
    session = value('worktree');
  if (pathname.startsWith('/projects/'))
    return checkout
      ? ({ kind: 'id', worktreeId: checkout } as const)
      : path
        ? ({ kind: 'path', worktreePath: path } as const)
        : undefined;
  if (session) return { kind: 'session', sessionId: session } as const;
  if (path) return { kind: 'path', worktreePath: path } as const;
  return checkout === 'root' ? ({ kind: 'root' } as const) : undefined;
}
/** Distinguish the implicit Detail owner from an explicit root override. */
function checkoutTag(pathname: string, p: URLSearchParams) {
  const selection = parseCheckoutSelection(pathname, p);
  let tag = pathname.startsWith('/projects/') ? 'main' : 'default';
  switch (selection?.kind) {
    case 'session':
      tag = `session:${selection.sessionId}`;
      break;
    case 'id':
      tag = `id:${selection.worktreeId}`;
      break;
    case 'path':
      tag = `path:${selection.worktreePath}`;
      break;
    case 'root':
      tag = 'root';
      break;
  }
  return tag;
}
/** Qualify the selector with the owning view, including the transcript route. */
function ownerKey(pathname: string, tag: string) {
  return `${pathname}::${tag}`;
}

/** Identify the document, not its scroll target, preferences or router visit. */
export function navigationDocumentKey(location: Pick<Location, 'pathname' | 'search'>): string {
  const { pathname, search } = location;
  if (pathname.startsWith('/files/')) return pathname;
  const p = new URLSearchParams(search),
    owner = ownerKey(pathname, checkoutTag(pathname, p));
  if (standaloneDiff.test(pathname))
    return JSON.stringify([owner, p.get('grant') || standaloneComparisonKey(owner, p)]);
  const inspection = parseWorkbenchInspection(location);
  switch (inspection?.kind) {
    case 'hosted':
      return JSON.stringify([owner, inspection.kind, inspection.root, inspection.remote]);
    case 'grant':
      return JSON.stringify([owner, inspection.kind, inspection.token]);
    case 'diff':
      return comparisonKey(owner, inspection.selection);
    default:
      return JSON.stringify([owner, inspection]);
  }
}

/** Compact summary of one committed visit in this tab's history trail. */
interface TrailEntry {
  /** Matches location.state.nav.visitId. */
  visitId: string;
  /** Normalized route kind. */
  routeKind: 'workbench' | 'standalone-file' | 'standalone-diff';
  /** Owner pathname and tagged checkout selector. */
  ownerKey: string;
  /** Base task key for session parent matching (e.g. "/tasks/t1"), present on task and task-session routes. */
  taskKey?: string;
  /** Selector on return to the main chat. */
  taskCheckoutKey?: string;
  /** True when the visit is a subagent session without an inspection. */
  isSession: boolean;
  /** True when an embedded inspection is open on a Workbench route. */
  isInspection: boolean;
  /** True when a standalone diff route is displaying a symbol-jumped granted file (?grant=...). */
  isStandaloneGrant: boolean;
  /** A symbol jump within the comparison rather than an explicit file selection. */
  isSameDocJump?: boolean;
  /** Normalized comparison key on standalone diff routes (excluding grant). */
  standaloneDiffKey?: string;
}

/** Project the current route to just the facts needed for traversal. */
export function buildTrailEntry(
  { pathname, search, state }: RouteLocation,
  visitId: string,
): TrailEntry {
  const p = new URLSearchParams(search);
  const routeKind = pathname.startsWith('/files/')
    ? 'standalone-file'
    : standaloneDiff.test(pathname)
      ? 'standalone-diff'
      : 'workbench';
  const tag = checkoutTag(pathname, p);
  const owner = ownerKey(pathname, tag);
  const isStandaloneGrant = routeKind === 'standalone-diff' && !!p.get(grantParameter);
  const taskKey = routeKind === 'workbench' ? taskBase.exec(pathname)?.[0] : undefined;
  const isInspection =
    routeKind === 'workbench' && !!parseWorkbenchInspection({ pathname, search });
  return {
    visitId,
    routeKind,
    ownerKey: owner,
    taskKey,
    taskCheckoutKey: tag === 'root' ? 'default' : tag,
    isInspection,
    isSession:
      !isInspection &&
      (pathname.startsWith('/sessions/') ||
        !!(taskKey && /^\/(?:sessions\/)?[^/]+\/?$/.test(pathname.slice(taskKey.length)))),
    isStandaloneGrant,
    isSameDocJump:
      routeKind === 'standalone-diff' &&
      !isStandaloneGrant &&
      readNavState(state)?.reveal !== undefined,
    standaloneDiffKey:
      routeKind === 'standalone-diff' ? standaloneComparisonKey(owner, p) : undefined,
  };
}

/** Same-origin history available to the tab. */
export interface BrowserHistoryBounds {
  /** Verified number of retained predecessors. */
  currentIndex?: number;
  /** Whether the browser still retains a successor, when known. */
  canGoForward?: boolean;
}

/** Read fresh bounds immediately before traversal. */
export function defaultBrowserHistoryBounds(): BrowserHistoryBounds {
  const navigation = (
    window as Window & {
      navigation?: { currentEntry?: { index: number } | null; canGoForward: boolean };
    }
  ).navigation;
  const currentIndex = navigation?.currentEntry?.index;
  return currentIndex !== undefined && currentIndex >= 0
    ? { currentIndex, canGoForward: navigation?.canGoForward }
    : window.history.length <= 1
      ? { currentIndex: 0, canGoForward: false }
      : {};
}

/** Maximum tab-local ancestry including forward visits. */
const trailLimit = 100;
/** Ordered visits with the active browser slot. */
export interface NavigationTrail {
  /** Retained chronological visits. */
  entries: TrailEntry[];
  /** Index of the committed location. */
  cursor: number;
}

/** Reconcile a reload with retained ancestry, never assuming an unknown predecessor. */
export function hydrateTrail(
  rawJson: string | null,
  currentEntry: TrailEntry,
  bounds: BrowserHistoryBounds,
): NavigationTrail {
  if (rawJson) {
    try {
      const saved = JSON.parse(rawJson);
      if (
        Array.isArray(saved?.entries) &&
        saved.entries.length <= trailLimit &&
        saved.entries.every((e: TrailEntry) => typeof e?.visitId === 'string')
      )
        return popTrailEntry(saved, currentEntry, bounds);
    } catch {
      /* Cold start after an unreadable mirror. */
    }
  }
  return { entries: [currentEntry], cursor: 0 };
}

/** A push branches from the current slot, dropping all forward history. */
export function pushTrailEntry(trail: NavigationTrail, entry: TrailEntry): NavigationTrail {
  const entries = [...trail.entries.slice(0, trail.cursor + 1), entry].slice(-trailLimit);
  return { entries, cursor: entries.length - 1 };
}

/** Replace one slot without disturbing its successors. */
export function semanticReplaceTrailEntry(
  trail: NavigationTrail,
  entry: TrailEntry,
): NavigationTrail {
  const entries = trail.entries.slice();
  entries[trail.cursor] = entry;
  return { ...trail, entries };
}

/** Re-anchor unknown arrivals and drop only demonstrably evicted predecessors. */
export function popTrailEntry(
  trail: NavigationTrail,
  currentEntry: TrailEntry,
  bounds: BrowserHistoryBounds,
): NavigationTrail {
  const idx = trail.entries.findIndex((entry) => entry.visitId === currentEntry.visitId);
  if (idx < 0) return { entries: [currentEntry], cursor: 0 };
  const cursor = retainedBackDepth(idx, bounds);
  return { entries: trail.entries.slice(idx - cursor), cursor };
}

/** Only visits retained by both the tab mirror and the browser are reachable. */
export function retainedBackDepth(cursor: number, bounds: BrowserHistoryBounds) {
  return Math.min(cursor, bounds.currentIndex ?? cursor);
}

/** Newest-first, including the oldest reachable slot. */
function predecessors(trail: NavigationTrail, bounds: BrowserHistoryBounds) {
  const maxBack = retainedBackDepth(trail.cursor, bounds);
  return trail.entries.slice(trail.cursor - maxBack, trail.cursor + 1).reverse();
}

/** Verified traversal and visible controls for the embedded stage. */
interface WorkbenchAnchors {
  /** Distance to a proven immediate owner visit (session, task, or project). */
  basePopOffset: number | null;
  /** Distance to a proven main task or project base screen across stacked sessions and inspections. */
  rootClosePopOffset: number | null;
  /** A retained predecessor exists. */
  canStepBack: boolean;
}

/** Resolve immediate owner and root task/project anchors across contiguous Workbench visits. */
export function resolveWorkbenchAnchors(
  trail: NavigationTrail,
  bounds: BrowserHistoryBounds,
  resolvedTaskKey?: string,
): WorkbenchAnchors {
  const visits = predecessors(trail, bounds);
  const current = visits[0];
  const owner = current?.ownerKey;
  let run = 0;
  let basePopOffset: number | null = null;
  for (const entry of visits) {
    if (entry.routeKind !== 'workbench' || entry.ownerKey !== owner) break;
    if (!entry.isInspection) {
      basePopOffset = run;
      break;
    }
    run++;
  }
  const targetTask = current?.taskKey ?? resolvedTaskKey;
  let rootClosePopOffset: number | null = null;
  if (current?.routeKind === 'workbench' && (current.isInspection || current.isSession)) {
    for (const [offset, entry] of visits.entries()) {
      if (entry.routeKind !== 'workbench') break;
      if (targetTask) {
        const sameTaskOrBareSession =
          entry.taskKey === targetTask || (offset === 0 && !current.taskKey);
        if (!sameTaskOrBareSession) break;
        if (
          !entry.isInspection &&
          !entry.isSession &&
          entry.taskKey === targetTask &&
          entry.taskCheckoutKey === current.taskCheckoutKey
        ) {
          rootClosePopOffset = offset;
          break;
        }
      } else {
        if (entry.ownerKey !== owner) break;
        if (!entry.isInspection && !entry.isSession) {
          rootClosePopOffset = offset;
          break;
        }
      }
    }
  }
  return {
    basePopOffset,
    rootClosePopOffset,
    canStepBack: visits.length > 1,
  };
}

/** Standalone viewer traversal controls. */
interface StandaloneAnchors {
  /** Escape can unwind a drill without paging between comparisons. */
  canEscape: boolean;
  /** Verified distance to the origin for Close. */
  closePopOffset: number | null;
  /** Back replaces a direct grant with its comparison. */
  coldGrantStrip?: boolean;
  /** Close strips a cold grant stack when no undrilled diff precedes it in history. */
  coldGrantClose?: boolean;
}

/** Standalone files drill from the first retained visit. */
export function resolveStandaloneFileAnchors(
  trail: NavigationTrail,
  bounds: BrowserHistoryBounds,
): StandaloneAnchors {
  const drillDepth = retainedBackDepth(trail.cursor, bounds);
  return {
    canEscape: drillDepth >= 1,
    closePopOffset: drillDepth >= 2 ? drillDepth : null,
  };
}

/** Stop at a different comparison, counting same-document jumps as visits. */
export function resolveStandaloneDiffAnchors(
  trail: NavigationTrail,
  bounds: BrowserHistoryBounds,
): StandaloneAnchors & { coldGrantStrip: boolean; coldGrantClose: boolean } {
  const visits = predecessors(trail, bounds);
  if (!visits[0]?.standaloneDiffKey)
    return { canEscape: false, closePopOffset: null, coldGrantStrip: false, coldGrantClose: false };
  let origin: number | undefined;
  let run = 0;
  for (const entry of visits) {
    if (entry.routeKind !== 'standalone-diff') break;
    if (!entry.isStandaloneGrant) {
      if (entry.standaloneDiffKey !== visits[0]?.standaloneDiffKey) break;
      origin = run;
      if (!entry.isSameDocJump) break;
    }
    run++;
  }
  return {
    canEscape: origin !== 0,
    closePopOffset: origin !== undefined && origin >= 2 ? origin : null,
    coldGrantStrip: origin === undefined && run === 1,
    coldGrantClose: origin === undefined && run >= 2,
  };
}
