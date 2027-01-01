import type { Text } from '@codemirror/state';
import { useCallback, useRef, useState } from 'react';
import { WebFileApiError } from '../../api/client';
import { parseDiskText, serializeDiskText, type TextFormat } from './textFormat';

/** Conflict detail captured when disk content changed before save. */
export interface SaveConflict {
  /** Latest SHA-256 hash observed on disk by the daemon. */
  currentHash: string;
  /** Complete diagnostic message returned by the daemon. */
  message: string;
}

/** External file modification notice surfaced while a local draft is dirty. */
export type ExternalDiskNotice = 'changed' | 'removed' | 'unsupported';

/** Latest authoritative disk snapshot deferred while a local draft remained dirty. */
export interface PendingDiskSnapshot {
  /** Raw UTF-8 disk bytes from the latest inspected snapshot. */
  rawText: string;
  /** Lowercase hex SHA-256 of rawText. */
  hash: string;
}

/** Ephemeral editing state held above editor layout changes without per-keystroke serialization. */
export interface DocumentBufferState {
  /** Last loaded or acknowledged logical LF CodeMirror Text snapshot. */
  savedDoc: Text;
  /** Live logical LF CodeMirror Text snapshot. */
  currentDoc: Text;
  /** Lowercase hex SHA-256 of the exact disk bytes matching savedDoc. */
  savedHash: string;
  /** Disk BOM and EOL metadata preserved across saves. */
  format: TextFormat;
  /** Whether a conditional save request is currently in flight. */
  saving: boolean;
  /** Recoverable non-conflict save diagnostic, if any. */
  saveError?: string;
  /** Structured 409 conflict payload requiring Reload or confirmed Overwrite. */
  conflict?: SaveConflict;
  /** Non-blocking external change, removal, or unsupported-format notice raised while dirty. */
  externalNotice?: ExternalDiskNotice;
  /** Whether disk state diverged while dirty, even after the external-change banner is dismissed. */
  diskDiverged: boolean;
  /** Latest deferred disk snapshot to apply automatically as soon as the buffer becomes clean. */
  pendingDiskSnapshot?: PendingDiskSnapshot;
  /** Monotonic counter incremented when external sync or Discard must replace mounted editor state. */
  externalSyncVersion: number;
}

/** Outcome of reconciling an incoming disk snapshot against the active buffer. */
export type ReconcileOutcome = 'unchanged' | 'synced' | 'dirty-conflict';

/** Successful save response metadata consumed by useDocumentBuffer. */
export interface SaveBufferResult {
  /** New lowercase hex SHA-256 hash of the saved disk bytes. */
  contentHash: string;
}

/** Optional hooks passed to submitSave for host-level typed error handling. */
export interface SubmitSaveOptions {
  /** Optional conflict hash override used for confirmed Overwrite retries. */
  overrideExpectedHash?: string;
  /** Invoked when a non-conflict save fails so hosts can route definitive access loss. */
  onError?: (error: unknown) => void;
}

/** Creates a clean DocumentBufferState from optional raw text, SHA-256 hash, and sync version. */
function createBufferState(rawText = '', hash = '', externalSyncVersion = 0): DocumentBufferState {
  const parsed = parseDiskText(rawText);
  return {
    savedDoc: parsed.doc,
    currentDoc: parsed.doc,
    savedHash: hash,
    format: parsed.format,
    saving: false,
    diskDiverged: false,
    externalSyncVersion,
  };
}

/** Builds a clean reconciled buffer state from an authoritative disk snapshot. */
function applyCleanSnapshot(
  previous: DocumentBufferState,
  rawText: string,
  hash: string,
): DocumentBufferState {
  return createBufferState(rawText, hash, previous.externalSyncVersion + 1);
}

/**
 * Owns logical LF Text snapshots, on-demand disk serialization, submission-snapshot saves,
 * conflict recovery, and live-refresh reconciliation for FileViewer and DiffView.
 */
export function useDocumentBuffer(initialRaw = '', initialHash = '') {
  const [state, setState] = useState<DocumentBufferState>(() =>
    createBufferState(initialRaw, initialHash),
  );
  const stateRef = useRef(state);
  stateRef.current = state;
  const pendingSaveRef = useRef<Promise<boolean> | null>(null);

  const commit = useCallback((updater: (previous: DocumentBufferState) => DocumentBufferState) => {
    const next = updater(stateRef.current);
    stateRef.current = next;
    setState(next);
    return next;
  }, []);

  const isDirty = useCallback(() => !stateRef.current.currentDoc.eq(stateRef.current.savedDoc), []);

  /** Reports whether a conditional save request is currently in flight. */
  const isSaving = useCallback(() => pendingSaveRef.current !== null, []);

  /** Returns the active save promise so navigation guards can join an in-flight write without duplicating it. */
  const joinSave = useCallback(() => pendingSaveRef.current, []);

  /** Returns the latest committed logical LF document snapshot synchronously. */
  const getCurrentDoc = useCallback(() => stateRef.current.currentDoc, []);

  /** Updates currentDoc directly from an immutable CodeMirror Text instance without string flattening. */
  const applyDocChange = useCallback(
    (nextDoc: Text) => {
      commit((previous) => {
        if (previous.currentDoc.eq(nextDoc)) return previous;
        // When undo returns the buffer to savedDoc while idle, clear stale conflicts and apply any deferred disk snapshot.
        if (nextDoc.eq(previous.savedDoc)) {
          if (!previous.saving && previous.pendingDiskSnapshot) {
            return applyCleanSnapshot(
              previous,
              previous.pendingDiskSnapshot.rawText,
              previous.pendingDiskSnapshot.hash,
            );
          }
          return {
            ...previous,
            currentDoc: nextDoc,
            saveError: previous.saving ? previous.saveError : undefined,
            conflict: previous.saving ? previous.conflict : undefined,
            externalNotice: undefined,
          };
        }
        return {
          ...previous,
          currentDoc: nextDoc,
          // Keep the pending retry banner mounted while a retry save is still in flight.
          saveError: previous.saving ? previous.saveError : undefined,
        };
      });
    },
    [commit],
  );

  /** Serializes the current logical snapshot on demand using its preserved BOM/EOL format. */
  const serializeCurrent = useCallback(
    () => serializeDiskText(stateRef.current.currentDoc, stateRef.current.format),
    [],
  );

  /**
   * Submits a conditional save capturing the exact submitted snapshot so continued typing while
   * in flight stays dirty after acknowledgement. Skips ordinary saves when logically clean.
   */
  const submitSave = useCallback(
    (
      saveFn: (content: string, expectedHash: string) => Promise<SaveBufferResult>,
      options?: SubmitSaveOptions,
    ): Promise<boolean> => {
      if (pendingSaveRef.current) return Promise.resolve(false);
      const overrideExpectedHash = options?.overrideExpectedHash;
      const snapshot = stateRef.current;
      // Never rewrite untouched files when the buffer is logically clean and no conflict override is requested.
      if (!overrideExpectedHash && snapshot.currentDoc.eq(snapshot.savedDoc)) {
        return Promise.resolve(true);
      }
      const expectedHash = overrideExpectedHash ?? snapshot.savedHash;
      const submittedDoc = snapshot.currentDoc;
      const serialized = serializeDiskText(submittedDoc, snapshot.format);

      commit((previous) => ({
        ...previous,
        saving: true,
      }));

      let settled = false;
      const savePromise = (async (): Promise<boolean> => {
        try {
          const result = await saveFn(serialized, expectedHash);
          commit((previous) => ({
            ...previous,
            savedDoc: submittedDoc,
            savedHash: result.contentHash,
            saving: false,
            saveError: undefined,
            conflict: undefined,
            externalNotice: undefined,
            diskDiverged: false,
            pendingDiskSnapshot: undefined,
            // After saving a mixed-EOL file, separators on disk are now normalized to format.eol.
            format: previous.format.mixedEol
              ? { ...previous.format, mixedEol: false }
              : previous.format,
          }));
          return true;
        } catch (error) {
          if (
            error instanceof WebFileApiError &&
            error.status === 409 &&
            error.code === 'conflict' &&
            error.currentHash
          ) {
            const conflictHash = error.currentHash;
            const conflictMessage = error.message;
            commit((previous) => ({
              ...previous,
              saving: false,
              saveError: undefined,
              diskDiverged: true,
              conflict: { currentHash: conflictHash, message: conflictMessage },
            }));
            return false;
          }
          options?.onError?.(error);
          const message = error instanceof Error ? error.message : String(error);
          commit((previous) => ({
            ...previous,
            saving: false,
            saveError: message,
          }));
          return false;
        } finally {
          settled = true;
          pendingSaveRef.current = null;
        }
      })();
      if (!settled) pendingSaveRef.current = savePromise;
      return savePromise;
    },
    [commit],
  );

  /**
   * Reconciles a refreshed disk snapshot: equal hash is absorbed untouched, clean hash change
   * replaces the buffer in place, and dirty hash change keeps local edits and retains the latest snapshot.
   */
  const reconcileDiskSnapshot = useCallback(
    (rawText: string, hash: string): ReconcileOutcome => {
      const current = stateRef.current;
      if (hash && hash === current.savedHash) {
        if (current.externalNotice || current.diskDiverged || current.pendingDiskSnapshot) {
          commit((previous) => ({
            ...previous,
            externalNotice: undefined,
            diskDiverged: false,
            pendingDiskSnapshot: undefined,
          }));
        }
        return 'unchanged';
      }
      if (pendingSaveRef.current || !current.currentDoc.eq(current.savedDoc)) {
        commit((previous) => ({
          ...previous,
          externalNotice: 'changed',
          diskDiverged: true,
          pendingDiskSnapshot: { rawText, hash },
        }));
        return 'dirty-conflict';
      }
      commit((previous) => applyCleanSnapshot(previous, rawText, hash));
      return 'synced';
    },
    [commit],
  );

  /** Force-replaces the buffer from an authoritative disk reload, discarding unsaved edits. */
  const reloadFromDisk = useCallback(
    (rawText: string, hash: string) => {
      commit((previous) => applyCleanSnapshot(previous, rawText, hash));
    },
    [commit],
  );

  /** Discards local unsaved edits, applying any retained fresh disk snapshot immediately. */
  const discard = useCallback(() => {
    if (pendingSaveRef.current) return;
    commit((previous) => {
      if (previous.pendingDiskSnapshot) {
        return applyCleanSnapshot(
          previous,
          previous.pendingDiskSnapshot.rawText,
          previous.pendingDiskSnapshot.hash,
        );
      }
      return {
        ...previous,
        currentDoc: previous.savedDoc,
        saveError: undefined,
        conflict: undefined,
        externalNotice: undefined,
        externalSyncVersion: previous.externalSyncVersion + 1,
      };
    });
  }, [commit]);

  /** Flags that the underlying comparison or file diverged externally without a text replacement. */
  const markExternallyChanged = useCallback(() => {
    commit((previous) =>
      previous.currentDoc.eq(previous.savedDoc)
        ? previous
        : {
            ...previous,
            externalNotice: 'changed',
            diskDiverged: true,
            pendingDiskSnapshot: undefined,
          },
    );
  }, [commit]);

  /** Flags that the underlying file disappeared on disk while local edits exist. */
  const markRemovedOnDisk = useCallback(() => {
    commit((previous) =>
      previous.currentDoc.eq(previous.savedDoc)
        ? previous
        : {
            ...previous,
            externalNotice: 'removed',
            diskDiverged: true,
            pendingDiskSnapshot: undefined,
          },
    );
  }, [commit]);

  /** Flags that the file on disk changed to an unsupported format (binary/oversized) while dirty. */
  const markUnsupportedOnDisk = useCallback(() => {
    commit((previous) =>
      previous.currentDoc.eq(previous.savedDoc)
        ? previous
        : {
            ...previous,
            externalNotice: 'unsupported',
            diskDiverged: true,
            pendingDiskSnapshot: undefined,
          },
    );
  }, [commit]);

  /** Dismisses a non-blocking external-change notice while retaining unresolved disk divergence. */
  const dismissExternalNotice = useCallback(() => {
    commit((previous) => ({ ...previous, externalNotice: undefined }));
  }, [commit]);

  const dirty = !state.currentDoc.eq(state.savedDoc);

  return {
    state,
    dirty,
    isDirty,
    isSaving,
    joinSave,
    getCurrentDoc,
    applyDocChange,
    serializeCurrent,
    submitSave,
    reconcileDiskSnapshot,
    reloadFromDisk,
    discard,
    markExternallyChanged,
    markRemovedOnDisk,
    markUnsupportedOnDisk,
    dismissExternalNotice,
  };
}
