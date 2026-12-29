import { onWorkspaceVisibility, workspaceVisible } from './workspaceVisibility';

// Active duration labels share the same wall-clock cadence.
const TICK_MS = 1000;

// Supplies one cached wall-clock sample to all visible, active timing leaves.
class LiveClockStore {
  // Latest published wall-clock sample, stable between ticks.
  private now = Date.now();
  // Active leaves interested in the next sample.
  private readonly subscribers = new Set<() => void>();
  // One interval for the entire workspace.
  private interval?: ReturnType<typeof setInterval>;
  // Visibility observation is needed only while at least one leaf is active.
  private releaseVisibility?: () => void;

  // Returns the cached sample for React's external-store comparison.
  getSnapshot = () => this.now;

  // Starts observation on first use and releases it after the last leaf leaves.
  subscribe = (listener: () => void) => {
    this.subscribers.add(listener);
    if (!this.releaseVisibility) {
      this.releaseVisibility = onWorkspaceVisibility(this.sync);
      this.sync();
    }
    return () => {
      this.subscribers.delete(listener);
      if (this.subscribers.size) return;
      this.releaseVisibility?.();
      this.releaseVisibility = undefined;
      this.sync();
    };
  };

  // Publishes only a changed clock sample.
  private tick = () => {
    const now = Date.now();
    if (now === this.now) return;
    this.now = now;
    for (const listener of this.subscribers) listener();
  };

  // Stops while hidden or idle and catches up before starting the next interval.
  private sync = () => {
    if (!this.subscribers.size || !workspaceVisible()) {
      clearInterval(this.interval);
      this.interval = undefined;
    } else if (this.interval === undefined) {
      this.interval = setInterval(this.tick, TICK_MS);
      this.tick();
    }
  };
}

// Workspace-wide clock used by leaf timing hooks.
export const liveClock = new LiveClockStore();
