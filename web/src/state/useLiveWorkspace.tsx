import { createContext, useContext, useEffect, useState, useSyncExternalStore } from 'react';
import { ApiError, replaceMonitorDemand } from '../api/client';
import type {
  MonitorInterest,
  MonitorItem,
  MonitorReady,
  MonitorRemoval,
  MonitorUpdate,
  WorkspaceTarget,
} from '../api/types';
import { onWorkspaceVisibility, workspaceVisible } from './workspaceVisibility';

/** Maximum number of interests in one replacement. */
const limit = 512;
/** Maximum request body less room for the connection and revision envelope. */
const selectorBudget = 255 * 1024;
/** Selected checkout rows come before other visible rows. */
const selectedRowPriority = 2;
/** Delay before an open legacy stream is treated as not supporting monitoring. */
const handshakeDelay = 3000;
/** Most useful observation first when one page exceeds its budget. */
const priority = { file: 0, listing: 1, git: 1, row: 3, search: 4 };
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

/** Converts a view selector into the daemon's owner fields without inventing checkout bindings. */
export function monitorOwner(target: WorkspaceTarget, selected = false) {
  return target.kind === 'project'
    ? { project_key: target.projectKey, worktree_id: target.worktreeId }
    : { task_id: target.taskId, session_id: selected ? target.sessionId : undefined };
}

/** Compares a monitor selector with a committed removal. */
function isRemoved(interest: MonitorInterest, item: MonitorRemoval) {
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

/** Deduplicates demand and tracks current coverage for one page. */
function createMonitor() {
  const registrations = new Map<
    string,
    { interest: MonitorInterest; count: number; selected: number }
  >();
  const wireKeys = new Map<string, string>();
  const listeners = new Set<() => void>();
  let snapshot = empty;
  let connection = '';
  let revision = 0;
  let sequence = 0;
  let queued = false;
  let failed = false;
  let request: AbortController | undefined;
  let handshake: ReturnType<typeof setTimeout> | undefined;
  let reconnect: (() => void) | undefined;
  let signature = '';
  let grants: ((token: string) => void) | undefined;

  function publish(next: Map<string, Coverage>) {
    snapshot = next;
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
        new Map(
          [...registrations.keys()].map((key) => [
            key,
            snapshot.get(key) ?? (failed ? unavailable : starting),
          ]),
        ),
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
    if (!force && next === signature) return;
    signature = next;
    request?.abort();
    const controller = new AbortController();
    request = controller;
    ++revision;
    if (!Number.isSafeInteger(revision)) {
      reconnect?.();
      return;
    }
    wireKeys.clear();
    const coverage = new Map<string, Coverage>();
    for (const [logical, registration] of registrations) {
      if (included.has(registration.interest)) {
        wireKeys.set(registration.interest.key, logical);
        const previous = snapshot.get(logical);
        coverage.set(
          logical,
          previous && previous.reason === overflow.reason
            ? { ...starting, tick: previous.tick }
            : (previous ?? starting),
        );
      } else coverage.set(logical, { ...overflow, tick: snapshot.get(logical)?.tick ?? 0 });
    }
    publish(coverage);
    void replaceMonitorDemand(
      { connection_id: connection, revision, visible, interests: selected },
      controller.signal,
    ).catch((error: unknown) => {
      if (request !== controller || controller.signal.aborted) return;
      if (error instanceof ApiError && error.status === 404) reconnect?.();
      else if (error instanceof ApiError && error.status === 409) submit(true);
      else fail(error instanceof Error ? error.message : undefined);
    });
  }
  function fail(message?: string) {
    failed = true;
    publish(
      new Map(
        [...registrations.keys()].map((key) => [
          key,
          { ...unavailable, message, tick: snapshot.get(key)?.tick ?? 0 },
        ]),
      ),
    );
  }
  function close() {
    clearTimeout(handshake);
    connection = '';
    signature = '';
    wireKeys.clear();
    request?.abort();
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
    snapshot: () => snapshot,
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
      failed = false;
      connection = connection_id;
      revision = 0;
      publish(new Map([...snapshot].map(([key, { tick }]) => [key, { ...starting, tick }])));
      submit();
    },
    update(event: MonitorUpdate) {
      if (!connection) return;
      const next = new Map(snapshot);
      for (const { key, dirty, ...coverage } of event.items) {
        const logical = wireKeys.get(key);
        const interest = logical === undefined ? undefined : registrations.get(logical)?.interest;
        if (interest?.key === key && interest.token && coverage.reason === 'grant_invalid')
          grants?.(interest.token);
        if (logical === undefined || interest?.key !== key || event.revision !== revision) continue;
        // Visible replacement already marks retained keys dirty; do not reconcile the hidden cut twice.
        next.set(logical, {
          ...coverage,
          tick: (next.get(logical)?.tick ?? 0) + Number(dirty && workspaceVisible()),
        });
      }
      publish(next);
    },
    removed(items: MonitorRemoval[]) {
      const next = new Map(snapshot);
      for (const [key, { interest }] of registrations) {
        if (!items.some((item) => isRemoved(interest, item))) continue;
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
