import {
  createContext,
  useContext,
  useEffect,
  useEffectEvent,
  useState,
  useSyncExternalStore,
} from 'react';
import { ApiError, replaceMonitorDemand } from '../api/client';
import type {
  MonitorInterest,
  MonitorItem,
  MonitorReady,
  MonitorRemoval,
  MonitorUpdate,
  WorkspaceTarget,
} from '../api/types';
import { workspaceCheckoutParams } from '../api/workspace';
import { onWorkspaceVisibility, workspaceVisible } from './workspaceVisibility';

/** Maximum number of interests in one replacement. */
const limit = 512;
/** Maximum request body less room for the connection and revision envelope. */
const selectorBudget = 255 * 1024;
/** Selected checkout rows come before other visible rows. */
const selectedRowPriority = 2;
/** Delay before an open legacy stream is treated as not supporting monitoring. */
const handshakeDelay = 3000;
/** Initial and maximum delay for replaying a failed replacement. */
const firstRetry = 1000;
const maxRetry = 60_000;
/** Most useful observation first when one page exceeds its budget. */
const priority = { worktrees: 2, checkout: 1, file: 0, listing: 1, git: 1, row: 3, search: 4 };
/** Coverage recorded independently of the transport dirty bit. */
export type Coverage = Pick<MonitorItem, 'state' | 'reason' | 'message'> & {
  /** Advances for every current dirty hint. */
  tick: number;
};
/** Unknown coverage and the initial dirty generation. */
const starting: Coverage = { state: 'starting', tick: 0 };
/** No reachable monitor; manual reads remain available. */
const unavailable: Coverage = { state: 'unavailable', tick: 0 };
/** An interest that did not fit the page's bounded demand. */
const overflow: Coverage = {
  state: 'partial',
  reason: 'interest_limit',
  message: 'Too many items are open for live updates.',
  tick: 0,
};
/** Stable empty snapshot for a view outside a monitoring page. */
const empty = new Map<string, Coverage>();

/** A live checkout status row, independent of registration state. */
export type WorktreeRowKey = 'main' | `id:${string}` | `path:${string}`;
/** Converts a view selector into the daemon's owner fields without inventing checkout bindings. */
export function monitorOwner(target: WorkspaceTarget, selected = true) {
  const owner =
    target.kind === 'project' ? { project_key: target.projectKey } : { task_id: target.taskId };
  return { ...owner, ...(selected ? workspaceCheckoutParams(target) : {}) };
}

/** Matches checkout identity independently of panel-specific coverage fields. */
export function matchesMonitorOwner(
  interest: Omit<MonitorInterest, 'key'>,
  owner: ReturnType<typeof monitorOwner>,
) {
  return (
    interest.task_id === owner.task_id &&
    interest.project_key === owner.project_key &&
    interest.worktree_id === owner.worktree_id &&
    interest.session_id === owner.session_id &&
    interest.worktree_path === owner.worktree_path
  );
}

/** Compares a monitor selector with a committed removal. */
export function isMonitorOwnerRemoved(
  interest: Pick<MonitorInterest, 'project_key' | 'worktree_id' | 'task_id' | 'session_id'>,
  item: MonitorRemoval,
) {
  switch (item.kind) {
    case 'project':
      return interest.project_key === item.project_key;
    case 'checkout':
      return interest.project_key === item.project_key && interest.worktree_id === item.worktree_id;
    case 'task':
      return interest.task_id === item.task_id;
    case 'member':
      return interest.session_id === item.session_id;
  }
}

/** Associates a wire key with one uninterrupted admission. */
interface Admission {
  /** Logical selector used by the local consumers. */
  logical: string;
  /** First revision that could produce a hint for this admission. */
  since: number;
}

/** Deduplicates demand and tracks current coverage for one page. */
function createMonitor() {
  const registrations = new Map<
    string,
    { interest: MonitorInterest; count: number; selected: number }
  >();
  let wireKeys = new Map<string, Admission>();
  const listeners = new Set<() => void>();
  const removalListeners = new Set<(items: MonitorRemoval[]) => void>();
  let snapshot = empty;
  let reported = snapshot;
  let failure: Coverage | undefined;
  let connection = '';
  let revision = 0;
  let sequence = 0;
  let dirtyGeneration = 0;
  let queued = false;
  let request: AbortController | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let handshake: ReturnType<typeof setTimeout> | undefined;
  let reconnect: (() => void) | undefined;
  let signature = '';
  let grants: ((token: string) => void) | undefined;

  function publish(next: Map<string, Coverage>) {
    snapshot = next;
    // A failed PUT makes coverage uncertain without discarding hints already sent by the stream.
    const problem = failure;
    reported = problem
      ? new Map(
          [...next].map(([key, item]) => [
            key,
            connection && item.reason === overflow.reason ? item : { ...problem, tick: item.tick },
          ]),
        )
      : next;
    for (const listener of listeners) listener();
  }
  function schedule() {
    if (queued) return;
    queued = true;
    queueMicrotask(() => {
      queued = false;
      submit();
    });
  }
  function submit(force = false) {
    if (!connection) {
      publish(
        new Map([...registrations.keys()].map((key) => [key, snapshot.get(key) ?? starting])),
      );
      return;
    }
    const rank = ({ interest, selected }: { interest: MonitorInterest; selected: number }) =>
      interest.kind === 'row' && selected ? selectedRowPriority : priority[interest.kind];
    const ordered = [...registrations.values()].sort((a, b) => rank(a) - rank(b));
    const selected: MonitorInterest[] = [];
    let bytes = 0;
    const utf8 = new TextEncoder();
    for (const { interest } of ordered) {
      bytes += utf8.encode(JSON.stringify(interest)).length + 1;
      if (selected.length >= limit || bytes > selectorBudget) break;
      selected.push(interest);
    }
    const included = new Set(selected);
    const visible = workspaceVisible();
    const next = JSON.stringify([visible, selected]);
    const replace = force || next !== signature;
    // Omitted membership can change without changing the replacement sent on the wire.
    const coverage = new Map<string, Coverage>();
    const admitted = new Map<string, Admission>();
    for (const [logical, { interest }] of registrations) {
      const previous = snapshot.get(logical);
      if (included.has(interest)) {
        admitted.set(interest.key, wireKeys.get(interest.key) ?? { logical, since: revision + 1 });
        coverage.set(
          logical,
          previous && previous.reason === overflow.reason
            ? { ...starting, tick: previous.tick }
            : (previous ?? starting),
        );
      } else
        coverage.set(
          logical,
          previous && previous.reason === overflow.reason
            ? previous
            : { ...overflow, tick: previous?.tick ?? 0 },
        );
    }
    if (replace) wireKeys = admitted;
    if (
      coverage.size !== snapshot.size ||
      [...coverage].some(([key, value]) => snapshot.get(key) !== value)
    )
      publish(coverage);
    if (!replace) return;
    signature = next;
    cancelDemand();
    const controller = new AbortController();
    request = controller;
    if (!Number.isSafeInteger(++revision)) {
      reconnect?.();
      return;
    }
    const body = { connection_id: connection, revision, visible, interests: selected };
    const current = () => request === controller && !controller.signal.aborted;
    const send = async (delay: number) => {
      try {
        await replaceMonitorDemand(body, controller.signal);
        if (current() && failure) {
          failure = undefined;
          publish(snapshot);
        }
      } catch (error) {
        if (!current()) return;
        const status = error instanceof ApiError ? error.status : 0;
        if (status === 404) reconnect?.();
        else if (status === 409) submit(true);
        else {
          fail(error instanceof Error ? error.message : undefined);
          // An equal-body replay is safe even if only the response was lost.
          if (!status || status >= 500)
            retry = setTimeout(() => void send(Math.min(delay * 2, maxRetry)), delay);
        }
      }
    };
    void send(firstRetry);
  }
  function fail(message?: string) {
    failure = { ...unavailable, message };
    publish(snapshot);
  }
  function cancelDemand() {
    clearTimeout(retry);
    request?.abort();
  }
  function close() {
    clearTimeout(handshake);
    connection = '';
    signature = '';
    wireKeys.clear();
    cancelDemand();
  }
  return {
    register(selector: MonitorInterest, selectedRow = false) {
      const logical = selector.key;
      const registration = registrations.get(logical) ?? {
        interest: { ...selector, key: String(++sequence) },
        count: 0,
        selected: 0,
      };
      registration.count++;
      if (selectedRow) registration.selected++;
      registrations.set(logical, registration);
      schedule();
      return () => {
        if (selectedRow) registration.selected--;
        if (--registration.count === 0 && registrations.get(logical) === registration)
          registrations.delete(logical);
        schedule();
      };
    },
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    snapshot: () => reported,
    connected: () => !!connection && !failure,
    opened(restart: () => void, revoke: (token: string) => void) {
      reconnect = restart;
      grants = revoke;
      clearTimeout(handshake);
      handshake = setTimeout(() => {
        if (!connection) fail();
      }, handshakeDelay);
    },
    disconnected() {
      const uncertain = !!connection;
      close();
      fail();
      return uncertain;
    },
    close,
    visible() {
      submit();
    },
    ready({ connection_id }: MonitorReady) {
      close();
      failure = undefined;
      connection = connection_id;
      revision = 0;
      publish(new Map([...snapshot].map(([key, { tick }]) => [key, { ...starting, tick }])));
      submit();
    },
    update(event: MonitorUpdate) {
      if (!connection) return;
      const next = new Map(snapshot);
      for (const { key, dirty, ...coverage } of event.items) {
        const admission = wireKeys.get(key);
        if (!admission || event.revision < admission.since || event.revision > revision) continue;
        const { logical } = admission;
        const interest = registrations.get(logical)?.interest;
        if (interest?.key !== key) continue;
        if (interest.token && coverage.reason === 'grant_invalid') grants?.(interest.token);
        const previous = next.get(logical) ?? starting;
        const reconcile = dirty && workspaceVisible();
        // Carry only the invalidation across replacements; current coverage belongs to the new revision.
        if (event.revision === revision || reconcile)
          next.set(logical, {
            ...(event.revision === revision ? coverage : previous),
            tick: reconcile ? ++dirtyGeneration : previous.tick,
          });
      }
      publish(next);
    },
    onRemoved(listener: (items: MonitorRemoval[]) => void) {
      removalListeners.add(listener);
      return () => {
        removalListeners.delete(listener);
      };
    },
    removed(items: MonitorRemoval[]) {
      for (const listener of removalListeners) listener(items);
      const next = new Map(snapshot);
      for (const [key, { interest }] of registrations) {
        if (!items.some((item) => isMonitorOwnerRemoved(interest, item))) continue;
        registrations.delete(key);
        next.delete(key);
      }
      publish(next);
      submit();
    },
    retryCoverage() {
      if (connection) submit(true);
      else reconnect?.();
    },
  };
}

/** Creates precisely one monitor per mounted page. */
export function useLiveWorkspace() {
  const [monitor] = useState(createMonitor);
  useEffect(() => {
    const unsubscribe = onWorkspaceVisibility(monitor.visible);
    return () => {
      unsubscribe();
      monitor.close();
    };
  }, [monitor]);
  return monitor;
}

/** Provider shared by exposed consumers of the page's monitor stream. */
export const LiveWorkspaceProvider = createContext<ReturnType<typeof useLiveWorkspace> | null>(
  null,
);

/** Registers a supported visible selector and observes only its own coverage. */
export function useMonitorInterest(selector?: Omit<MonitorInterest, 'key'>, selectedRow = false) {
  const monitor = useContext(LiveWorkspaceProvider);
  const key = selector && JSON.stringify(selector);
  useEffect(() => {
    if (key && monitor) return monitor.register({ ...JSON.parse(key), key }, selectedRow);
  }, [key, monitor, selectedRow]);
  return useSyncExternalStore(
    monitor?.subscribe ?? noSubscribe,
    () => (key && monitor?.snapshot().get(key)) || starting,
  );
}

/** Registers a roster of rows without recreating surviving subscriptions on membership changes. */
export function useMonitorRows(
  owners: Pick<MonitorInterest, 'project_key' | 'worktree_id' | 'worktree_path'>[],
  selectedId?: WorktreeRowKey,
) {
  const monitor = useContext(LiveWorkspaceProvider);
  const [disposers] = useState(() => new Map<string, () => void>());
  const keys = JSON.stringify(owners.map((owner) => JSON.stringify({ ...owner, kind: 'row' })));
  const selected =
    selectedId &&
    owners.find(
      (owner) =>
        (owner.worktree_id
          ? `id:${owner.worktree_id}`
          : owner.worktree_path
            ? `path:${owner.worktree_path}`
            : 'main') === selectedId,
    );
  const selectedKey = selected && JSON.stringify({ ...selected, kind: 'row' });
  useEffect(() => {
    if (!monitor) return;
    const next = new Set<string>(JSON.parse(keys));
    for (const [key, dispose] of disposers) {
      if (next.has(key)) continue;
      dispose();
      disposers.delete(key);
    }
    for (const key of next) {
      if (!disposers.has(key)) disposers.set(key, monitor.register({ ...JSON.parse(key), key }));
    }
  }, [monitor, keys, disposers]);
  useEffect(() => {
    // Change priority without dropping the surviving row's wire key.
    if (selectedKey && monitor)
      return monitor.register({ ...JSON.parse(selectedKey), key: selectedKey }, true);
  }, [monitor, selectedKey]);
  useEffect(() => {
    if (!monitor) return;
    return () => {
      for (const dispose of disposers.values()) dispose();
      disposers.clear();
    };
  }, [monitor, disposers]);
  return useSyncExternalStore(monitor?.subscribe ?? noSubscribe, () =>
    (JSON.parse(keys) as string[]).map((key) => monitor?.snapshot().get(key)?.tick ?? 0).join(','),
  )
    .split(',')
    .map(Number);
}

/** Delivers committed removals even when the consumer is suspended. */
export function useMonitorRemoval(remove: (items: MonitorRemoval[]) => void) {
  const monitor = useContext(LiveWorkspaceProvider);
  const handle = useEffectEvent(remove);
  useEffect(() => monitor?.onRemoved((items) => handle(items)), [monitor]);
}

/** Whether a current stream can supply the post-admission/reveal dirty hint. */
export function useMonitorConnected() {
  const monitor = useContext(LiveWorkspaceProvider);
  return useSyncExternalStore(
    monitor?.subscribe ?? noSubscribe,
    monitor?.connected ?? notConnected,
  );
}

/** Standalone consumers without EventSource use local reconciliation. */
const notConnected = () => false;

/** Subscription fallback for independent views and tests. */
const noSubscribe = () => () => {};
/** Selects current coverage for scoped notices without creating extra demand. */
export function useMonitorCoverage() {
  const monitor = useContext(LiveWorkspaceProvider);
  const coverage = useSyncExternalStore(
    monitor?.subscribe ?? noSubscribe,
    monitor?.snapshot ?? (() => empty),
  );
  return { coverage, retryCoverage: monitor?.retryCoverage };
}
