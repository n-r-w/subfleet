import type { PlainCodeRange } from './navigationHistory';

/** Editor and preview state for a single file visit. */
export interface FileEntryPosition {
  /** Viewer discriminator. */
  kind: 'file';
  /** Mounted document identity. */
  documentKey: string;
  /** Visible file surface. */
  mode: 'preview' | 'raw';
  /** Vertical viewport offset. */
  scrollTop: number;
  /** Source horizontal offset. */
  scrollLeft: number;
  /** Editor selection in document offsets. */
  selection?: { anchor: number; head: number };
  /** Departing symbol when following a jump. */
  originRange?: PlainCodeRange;
}

/** Outer viewport and working editor state across all comparison sections. */
export interface DiffEntryPosition {
  /** Viewer discriminator. */
  kind: 'diff';
  /** Mounted document identity. */
  documentKey: string;
  /** Vertical viewport offset. */
  scrollTop: number;
  /** Working editor horizontal offset. */
  editorScrollLeft: number;
  /** Whether all unchanged context is visible. */
  expanded: boolean;
  /** Reopened unchanged-region offsets per section key (for CodeMirror merge uncollapseUnchanged). */
  uncollapsedBlocks?: Record<string, number[]>;
  /** Editor selection in document offsets. */
  selection?: { anchor: number; head: number };
  /** Departing symbol when following a jump. */
  originRange?: PlainCodeRange;
}

/** Snapshot owned by one committed visit. */
export type EntryPosition = FileEntryPosition | DiffEntryPosition;

/** Tab-local snapshot mirror. */
const storageKey = 'subfleet:nav-positions';

/** Retains only positions reachable through the navigation trail. */
export class NavigationPositionStore {
  /** Independent snapshots even for repeated visits to the same document. */
  private entries = new Map<string, EntryPosition>();
  /** Ignore stale snapshots if the document has changed. */
  get(visitId: string, documentKey: string) {
    const value = this.entries.get(visitId);
    return value?.documentKey === documentKey ? value : undefined;
  }
  /** Capture the latest viewport before departure. */
  set(visitId: string, position: EntryPosition) {
    this.entries.set(visitId, position);
  }
  /** Drop evicted and overwritten visits. */
  pruneToVisitIds(liveIds: ReadonlySet<string>) {
    for (const id of this.entries.keys()) if (!liveIds.has(id)) this.entries.delete(id);
  }
  /** Restore the optional tab mirror on mount. */
  hydrate(storage: Pick<Storage, 'getItem'> | null) {
    try {
      const raw = storage?.getItem(storageKey);
      if (raw) this.entries = new Map(JSON.parse(raw));
    } catch {
      /* Unavailable or unreadable storage leaves memory authoritative. */
    }
  }
  /** Persist without making navigation depend on storage quota. */
  flush(storage: Pick<Storage, 'setItem'> | null) {
    try {
      storage?.setItem(storageKey, JSON.stringify([...this.entries]));
    } catch {
      /* Memory remains available. */
    }
  }
}
