import {
  createContext,
  createElement,
  type ReactNode,
  useContext,
  useEffect,
  useRef,
  useState,
} from 'react';
import { fetchAvailableFiles } from '../api/client';
import { FileGrantEpoch } from './fileGrantEpoch';
import { onWorkspaceVisibility, workspaceVisible } from './workspaceVisibility';

// The maximum age for reusing a checked grant.
export const AVAILABILITY_TTL_MS = 30_000;

// Bound request lines, viewport collection time, and background retry traffic.
const BATCH_SIZE = 128;
const FRAME_MS = 16;
const RETRY_MS = 1_000;

// Limit cached tokens and retained, inactive source occurrences.
const CACHE_CAP = 2_048;

// A valid grant for an absent file must not be renewed like an expired grant.
type Status = 'pending' | 'available' | 'missing' | 'expired';

// The entry identity also fences responses from superseded checks.
type Entry = {
  /** Latest availability outcome. */
  state: Status;
  /** Probe completion time, not the last time the row was visited. */
  checkedAt: number;
  /** Grant epoch that owns this entry. */
  epoch: number;
  /** Last subscription or release, for idle eviction. */
  lastAccessed: number;
};

// A source may refer to a token more than once.
type Counts = ReadonlyMap<string, number>;

// Signals that the subscribed snapshot may have changed.
type Listener = () => void;

// Coordinates availability checks for a mounted workspace.
export class FileAvailabilityStore {
  /** Count actually observed occurrences independently of virtual row lifetimes. */
  private sources = new Map<string, Counts>();
  /** Sources are either actively observed or retained since their last release. */
  private activeSources = new Map<string, number>();
  /** Release times give dormant source counts their own freshness and LRU order. */
  private idleSources = new Map<string, number>();
  /** Keep the latest accepted result or pending check for each token. */
  private entries = new Map<string, Entry>();
  /** Only mounted references receive token updates. */
  private listeners = new Map<string, Set<Listener>>();
  /** Checks collected for the next visible viewport pass. */
  private queued = new Set<string>();
  /** Requests to abort together at a continuity reset. */
  private requests = new Set<AbortController>();
  /** Failed checks waiting for a retry without delaying newly queued entries. */
  private retries = new Map<string, Entry>();
  /** Pending frame flush, if any. */
  private frameTimer?: ReturnType<typeof setTimeout>;
  /** Pending retry wake, if any. */
  private retryTimer?: ReturnType<typeof setTimeout>;
  /** Release the browser visibility listener at teardown. */
  private stopVisibility?: () => void;
  /** Current grant continuity generation. */
  private currentEpoch = 0;
  /** Suppresses post-teardown scheduling when parent cleanup runs before child unmounts. */
  private disposed = false;

  constructor(private readonly now: () => number = Date.now) {}

  /** The current continuity generation, also used to scope source renewal. */
  get epoch() {
    return this.currentEpoch;
  }

  /** Read the current status without starting network work during render. */
  state(token: string): Status {
    return this.entries.get(token)?.state ?? 'pending';
  }

  /** A failed probe awaiting retry must not block renewal of other settled tokens. */
  isRetrying(token: string) {
    return this.retries.has(token);
  }

  /** Observe the given occurrence counts for a mounted source. */
  subscribe(source: string, counts: Counts, listener: Listener) {
    this.disposed = false;
    this.stopVisibility ??= onWorkspaceVisibility(() => this.schedule());
    const now = this.now();
    const releasedAt = this.idleSources.get(source);
    const previous =
      releasedAt === undefined || now - releasedAt < AVAILABILITY_TTL_MS
        ? this.sources.get(source)
        : undefined;
    this.idleSources.delete(source);
    this.sources.set(source, counts);
    this.activeSources.set(source, (this.activeSources.get(source) ?? 0) + 1);
    const changed: string[] = [];
    for (const [token, count] of counts) {
      const listeners = this.listeners.get(token) ?? new Set();
      listeners.add(listener);
      this.listeners.set(token, listeners);
      const entry = this.entries.get(token);
      const introduced = count > (previous?.get(token) ?? 0);
      if (
        !entry ||
        entry.epoch !== this.epoch ||
        (entry.state !== 'pending' && now - entry.checkedAt >= AVAILABILITY_TTL_MS) ||
        introduced
      ) {
        if (!this.queued.has(token)) {
          this.enqueue(token);
          changed.push(token);
        }
      } else {
        entry.lastAccessed = now;
      }
    }
    this.notify(changed);
    this.schedule();
    return () => {
      const remaining = (this.activeSources.get(source) ?? 1) - 1;
      if (remaining) this.activeSources.set(source, remaining);
      else {
        this.activeSources.delete(source);
        if (!this.disposed) this.idleSources.set(source, this.now());
      }
      for (const token of counts.keys()) {
        const listeners = this.listeners.get(token);
        listeners?.delete(listener);
        if (!listeners?.size) this.listeners.delete(token);
        const entry = this.entries.get(token);
        if (entry) entry.lastAccessed = this.now();
      }
      if (!this.disposed) this.schedule();
    };
  }

  /** Recheck a revoked token without aborting unrelated tokens in the same request. */
  invalidate(token: string) {
    this.drop(token);
    if (!this.listeners.has(token)) return;
    this.enqueue(token);
    this.notify([token]);
    this.schedule();
  }

  /** Discard previous-epoch results and recheck all mounted grants. */
  setEpoch(next: number) {
    if (next === this.epoch) return;
    this.currentEpoch = next;
    this.clearChecks();
    for (const source of this.idleSources.keys()) this.sources.delete(source);
    this.idleSources.clear();
    for (const token of this.listeners.keys()) this.enqueue(token);
    this.notify(this.listeners.keys());
    this.schedule();
  }

  /** Release pending work on provider teardown. The store can be mounted again. */
  dispose() {
    this.disposed = true;
    this.clearChecks();
    this.sources.clear();
    this.idleSources.clear();
    this.stopVisibility?.();
    this.stopVisibility = undefined;
  }

  /** Clear all checks without removing mounted subscriptions. */
  private clearChecks() {
    clearTimeout(this.frameTimer);
    clearTimeout(this.retryTimer);
    this.frameTimer = this.retryTimer = undefined;
    for (const request of this.requests) request.abort();
    this.requests.clear();
    this.retries.clear();
    this.queued.clear();
    this.entries.clear();
  }

  /** Mark the token pending with a new response identity. */
  private enqueue(token: string) {
    this.retries.delete(token);
    this.entries.set(token, {
      state: 'pending',
      checkedAt: 0,
      epoch: this.epoch,
      lastAccessed: this.now(),
    });
    this.queued.add(token);
  }

  /** Notify each affected row once even when many of its grants changed. */
  private notify(tokens: Iterable<string>) {
    const listeners = new Set<Listener>();
    for (const token of tokens) {
      for (const listener of this.listeners.get(token) ?? []) listeners.add(listener);
    }
    for (const listener of listeners) listener();
  }

  /** Collect committed rows in one frame, and resume queued work on reveal. */
  private schedule() {
    if (
      this.disposed ||
      this.frameTimer !== undefined ||
      (!this.queued.size && !this.idleSources.size) ||
      !workspaceVisible()
    )
      return;
    this.frameTimer = setTimeout(() => {
      this.frameTimer = undefined;
      if (!workspaceVisible()) return;
      const tokens = [...this.queued].filter((token) => {
        if (this.listeners.has(token)) return true;
        this.drop(token);
        return false;
      });
      this.queued.clear();
      this.prune();
      for (let i = 0; i < tokens.length; i += BATCH_SIZE)
        void this.probe(tokens.slice(i, i + BATCH_SIZE));
    }, FRAME_MS);
  }

  /** Settle only entries still owned by this request, including in mixed revocation batches. */
  private async probe(tokens: string[]) {
    const request = new AbortController();
    this.requests.add(request);
    const checked = tokens.map((token) => [token, this.entries.get(token)] as const);
    try {
      const result = await fetchAvailableFiles(tokens, request.signal);
      const available = new Set(result.available);
      const expired = new Set(result.expired);
      const changed: string[] = [];
      for (const [token, entry] of checked) {
        if (!entry || this.entries.get(token) !== entry) continue;
        entry.state = expired.has(token)
          ? 'expired'
          : available.has(token)
            ? 'available'
            : 'missing';
        entry.checkedAt = this.now();
        changed.push(token);
      }
      this.notify(changed);
    } catch {
      const changed: string[] = [];
      for (const [token, entry] of checked) {
        if (!entry || this.entries.get(token) !== entry) continue;
        if (this.listeners.has(token)) {
          this.retries.set(token, entry);
          changed.push(token);
        } else this.drop(token);
      }
      this.notify(changed);
      this.scheduleRetry();
    } finally {
      this.requests.delete(request);
    }
  }

  /** Retry failed HTTP reads without caching them as missing. */
  private scheduleRetry() {
    if (this.retryTimer !== undefined || !this.retries.size) return;
    this.retryTimer = setTimeout(() => {
      this.retryTimer = undefined;
      for (const [token, entry] of this.retries) {
        if (this.entries.get(token) !== entry) continue;
        if (this.listeners.has(token)) this.queued.add(token);
        else this.drop(token);
      }
      this.retries.clear();
      this.schedule();
    }, RETRY_MS);
  }

  /** Remove a token from all check queues, invalidating any captured request entry. */
  private drop(token: string) {
    this.entries.delete(token);
    this.queued.delete(token);
    this.retries.delete(token);
  }

  /** Expire idle entries, then trim the least recently seen unobserved data. */
  private prune() {
    const now = this.now();
    const idle: [string, Entry][] = [];
    for (const pair of this.entries) {
      const [token, entry] = pair;
      if (this.listeners.has(token)) continue;
      if (now - entry.lastAccessed >= AVAILABILITY_TTL_MS) this.drop(token);
      else idle.push(pair);
    }
    const overflow = this.entries.size - CACHE_CAP;
    if (overflow > 0) {
      idle.sort((a, b) => a[1].lastAccessed - b[1].lastAccessed);
      for (const [token] of idle.slice(0, overflow)) this.drop(token);
    }
    let retained = 0;
    for (const [source, releasedAt] of [...this.idleSources].reverse()) {
      const counts = this.sources.get(source);
      if (now - releasedAt >= AVAILABILITY_TTL_MS || retained >= CACHE_CAP) {
        this.sources.delete(source);
        this.idleSources.delete(source);
        continue;
      }
      const kept = new Map<string, number>();
      for (const [token, count] of counts ?? []) {
        if (retained >= CACHE_CAP) break;
        if (!this.entries.has(token)) continue;
        kept.set(token, count);
        retained++;
      }
      if (!kept.size) {
        this.sources.delete(source);
        this.idleSources.delete(source);
      } else if (kept.size !== counts?.size) this.sources.set(source, kept);
    }
  }
}

// One shared cache per provided workspace, not a process-wide singleton.
const StoreContext = createContext<FileAvailabilityStore | undefined>(undefined);

/** Owns and tears down the cache shared by the shell and its descendant views. */
export function FileAvailabilityProvider({ children }: { children: ReactNode }) {
  const [store] = useState(() => new FileAvailabilityStore());
  useEffect(() => () => store.dispose(), [store]);
  return createElement(StoreContext.Provider, { value: store }, children);
}

/** Returns the workspace cache, or an isolated cache for standalone consumers. */
export function useFileAvailabilityStore() {
  const shared = useContext(StoreContext);
  const epoch = useContext(FileGrantEpoch);
  const fallback = useRef<FileAvailabilityStore | undefined>(undefined);
  let store = shared ?? fallback.current;
  if (!store) {
    store = new FileAvailabilityStore();
    fallback.current = store;
  }
  useEffect(() => {
    if (!shared) store.setEpoch(epoch);
  }, [epoch, shared, store]);
  useEffect(() => {
    if (!shared) return () => store.dispose();
  }, [shared, store]);
  return store;
}
