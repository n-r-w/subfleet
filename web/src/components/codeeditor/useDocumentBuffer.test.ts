import { Text } from '@codemirror/state';
import { act, renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { WebFileApiError } from '../../api/client';
import { useDocumentBuffer } from './useDocumentBuffer';

describe('useDocumentBuffer', () => {
  // Logical Text.eq derives dirty state and clears it on undo-to-clean even on mixed-EOL files.
  it('derives dirty state via Text.eq and clears dirty when reverted to saved logical text', () => {
    // Arrange a mixed-EOL file loaded into the buffer.
    const { result } = renderHook(() => useDocumentBuffer('one\r\ntwo\nthree', 'hash-1'));
    expect(result.current.dirty).toBe(false);
    expect(result.current.state.format.mixedEol).toBe(true);

    // Act by applying an edit and then reverting to the original logical LF lines.
    act(() => result.current.applyDocChange(Text.of(['one', 'edited', 'three'])));
    expect(result.current.dirty).toBe(true);
    expect(result.current.isDirty()).toBe(true);

    act(() => result.current.applyDocChange(Text.of(['one', 'two', 'three'])));

    // Assert dirty clears automatically without serializing or mutating disk format.
    expect(result.current.dirty).toBe(false);
    expect(result.current.isDirty()).toBe(false);
    expect(result.current.state.format.mixedEol).toBe(true);
  });

  // Typing during an in-flight save stays dirty after acknowledgement advances savedDoc to submittedDoc.
  it('preserves post-submit typing as dirty when an in-flight save succeeds', async () => {
    // Arrange a dirty buffer and a deferred save promise.
    const { result } = renderHook(() => useDocumentBuffer('alpha\r\n', 'hash-1'));
    act(() => result.current.applyDocChange(Text.of(['alpha1', ''])));

    let resolveSave!: (value: { contentHash: string }) => void;
    const saveFn = vi.fn(
      () =>
        new Promise<{ contentHash: string }>((resolve) => {
          resolveSave = resolve;
        }),
    );

    // Act: start save, attempt overlapping save, and keep typing while in flight.
    let firstPromise!: Promise<boolean>;
    act(() => {
      firstPromise = result.current.submitSave(saveFn);
    });
    const secondResult = await act(() => result.current.submitSave(saveFn));
    expect(secondResult).toBe(false);
    expect(saveFn).toHaveBeenCalledOnce();
    expect(saveFn).toHaveBeenCalledWith('alpha1\r\n', 'hash-1');

    act(() => result.current.applyDocChange(Text.of(['alpha12', ''])));

    // Complete the first save.
    await act(async () => {
      resolveSave({ contentHash: 'hash-2' });
      expect(await firstPromise).toBe(true);
    });

    // Assert savedDoc/savedHash advanced to the submitted snapshot while newer typing stays dirty.
    expect(result.current.state.savedHash).toBe('hash-2');
    expect(result.current.state.savedDoc.toString()).toBe('alpha1\n');
    expect(result.current.state.currentDoc.toString()).toBe('alpha12\n');
    expect(result.current.dirty).toBe(true);
  });

  // 409 conflict preserves the draft, exposes currentHash, and allows confirmed overwrite retry.
  it('captures 409 conflict currentHash and retries against it on confirmed overwrite', async () => {
    // Arrange a dirty buffer and a save function that first returns 409 conflict, then succeeds.
    const { result } = renderHook(() => useDocumentBuffer('hello', 'hash-1'));
    act(() => result.current.applyDocChange(Text.of(['hello edited'])));
    const saveFn = vi
      .fn()
      .mockRejectedValueOnce(
        new WebFileApiError(409, {
          code: 'conflict',
          error: 'File changed on disk',
          current_hash: 'hash-disk',
        }),
      )
      .mockResolvedValueOnce({ contentHash: 'hash-3' });

    // Act: first save hits conflict; second save retries using conflict.currentHash.
    const firstOk = await act(() => result.current.submitSave(saveFn));
    expect(firstOk).toBe(false);
    expect(result.current.state.conflict).toEqual({
      currentHash: 'hash-disk',
      message: 'File changed on disk',
    });
    expect(result.current.state.currentDoc.toString()).toBe('hello edited');

    const retryOk = await act(() =>
      result.current.submitSave(saveFn, {
        overrideExpectedHash: result.current.state.conflict?.currentHash,
      }),
    );

    // Assert retry succeeded with the conflict hash and cleared dirty/conflict state.
    expect(retryOk).toBe(true);
    expect(saveFn).toHaveBeenLastCalledWith('hello edited', 'hash-disk');
    expect(result.current.state.savedHash).toBe('hash-3');
    expect(result.current.state.conflict).toBeUndefined();
    expect(result.current.dirty).toBe(false);
  });

  // Live refresh absorbs equal hashes, syncs clean changes, and protects dirty drafts from external edits/removal.
  it('reconciles live disk snapshots without clobbering dirty drafts', () => {
    // Arrange a clean buffer.
    const { result } = renderHook(() => useDocumentBuffer('v1', 'h1'));
    const initialSync = result.current.state.externalSyncVersion;

    // Act & Assert: equal hash is absorbed without bumping externalSyncVersion.
    let outcome = '';
    act(() => {
      outcome = result.current.reconcileDiskSnapshot('v1', 'h1');
    });
    expect(outcome).toBe('unchanged');
    expect(result.current.state.externalSyncVersion).toBe(initialSync);

    // Act & Assert: changed hash while clean syncs in place.
    act(() => {
      outcome = result.current.reconcileDiskSnapshot('v2', 'h2');
    });
    expect(outcome).toBe('synced');
    expect(result.current.state.currentDoc.toString()).toBe('v2');
    expect(result.current.state.savedHash).toBe('h2');
    expect(result.current.state.externalSyncVersion).toBe(initialSync + 1);

    // Act & Assert: changed hash while dirty preserves draft and raises external notice.
    act(() => result.current.applyDocChange(Text.of(['local draft'])));
    act(() => {
      outcome = result.current.reconcileDiskSnapshot('v3', 'h3');
    });
    expect(outcome).toBe('dirty-conflict');
    expect(result.current.state.currentDoc.toString()).toBe('local draft');
    expect(result.current.state.externalNotice).toBe('changed');

    // Act & Assert: removal on disk while dirty raises removed notice and keeps draft intact.
    act(() => result.current.markRemovedOnDisk());
    expect(result.current.state.externalNotice).toBe('removed');
    expect(result.current.state.currentDoc.toString()).toBe('local draft');
  });

  // Clean submitSave without override skips network calls, and undo-to-clean clears stale conflicts.
  it('skips clean submitSave calls and clears conflict when edits undo back to savedDoc', async () => {
    // Arrange a clean mixed-EOL buffer.
    const { result } = renderHook(() => useDocumentBuffer('hello\r\nworld\n', 'hash-1'));
    const saveFn = vi.fn().mockRejectedValueOnce(
      new WebFileApiError(409, {
        code: 'conflict',
        error: 'file changed on disk before save',
        current_hash: 'hash-2',
      }),
    );

    // Act: submitSave while clean.
    const cleanOk = await act(() => result.current.submitSave(saveFn));

    // Assert clean save returned true without invoking saveFn.
    expect(cleanOk).toBe(true);
    expect(saveFn).not.toHaveBeenCalled();

    // Act: edit, hit a 409 conflict, then undo back to the saved logical document.
    act(() => result.current.applyDocChange(Text.of(['edited', 'world', ''])));
    const conflictOk = await act(() => result.current.submitSave(saveFn));
    expect(conflictOk).toBe(false);
    expect(result.current.state.conflict?.currentHash).toBe('hash-2');

    act(() => result.current.applyDocChange(Text.of(['hello', 'world', ''])));
    const postUndoOk = await act(() => result.current.submitSave(saveFn));

    // Assert conflict cleared on undo-to-clean and no second PUT was sent while clean.
    expect(result.current.dirty).toBe(false);
    expect(result.current.state.conflict).toBeUndefined();
    expect(result.current.state.diskDiverged).toBe(true);
    expect(postUndoOk).toBe(true);
    expect(saveFn).toHaveBeenCalledOnce();
  });

  // Dismissing an external-change banner retains disk divergence and applies fresh bytes on discard or undo.
  it('reconciles retained disk snapshots on Discard and undo-to-clean after Keep my edits', () => {
    // Arrange a dirty buffer that receives an external update and dismisses its banner.
    const { result } = renderHook(() => useDocumentBuffer('version-a', 'h1'));
    act(() => result.current.applyDocChange(Text.of(['draft-a'])));
    act(() => {
      expect(result.current.reconcileDiskSnapshot('version-b', 'h2')).toBe('dirty-conflict');
    });
    act(() => result.current.dismissExternalNotice());
    expect(result.current.state.externalNotice).toBeUndefined();
    expect(result.current.state.diskDiverged).toBe(true);

    // Act: discard after Keep my edits.
    act(() => result.current.discard());

    // Assert buffer reconciled to version-b / h2 instead of stale version-a / h1.
    expect(result.current.dirty).toBe(false);
    expect(result.current.state.currentDoc.toString()).toBe('version-b');
    expect(result.current.state.savedHash).toBe('h2');
    expect(result.current.state.diskDiverged).toBe(false);

    // Arrange another external change while dirty, dismiss banner, then undo back to savedDoc.
    act(() => result.current.applyDocChange(Text.of(['draft-b'])));
    act(() => {
      expect(result.current.reconcileDiskSnapshot('version-c', 'h3')).toBe('dirty-conflict');
    });
    act(() => result.current.dismissExternalNotice());

    // Act: undo back to version-b.
    act(() => result.current.applyDocChange(Text.of(['version-b'])));

    // Assert undo-to-clean reconciled immediately to version-c / h3.
    expect(result.current.dirty).toBe(false);
    expect(result.current.state.currentDoc.toString()).toBe('version-c');
    expect(result.current.state.savedHash).toBe('h3');
    expect(result.current.state.diskDiverged).toBe(false);
  });

  // Non-conflict WebFileApiError saves record the message and deliver the original typed error to onError.
  it('delivers the original typed save error to onError on non-conflict save failures', async () => {
    // Arrange a dirty buffer whose save fails with grant_invalid.
    const { result } = renderHook(() => useDocumentBuffer('alpha', 'h1'));
    act(() => result.current.applyDocChange(Text.of(['beta'])));
    const typedError = new WebFileApiError(404, {
      code: 'grant_invalid',
      error: 'The file link is no longer available.',
    });
    const saveFn = vi.fn().mockRejectedValueOnce(typedError);
    const onError = vi.fn();

    // Act by submitting save with an error handler.
    const ok = await act(() => result.current.submitSave(saveFn, { onError }));

    // Assert the error message is recorded and the exact typed error instance reached onError.
    expect(ok).toBe(false);
    expect(result.current.state.saveError).toBe('The file link is no longer available.');
    expect(onError).toHaveBeenCalledOnce();
    expect(onError).toHaveBeenCalledWith(typedError);
  });

  // Retrying a failed save or confirming a conflict overwrite keeps diagnostic state mounted while saving is in flight.
  it('retains saveError and conflict while a retry or overwrite save is pending and updates on settlement', async () => {
    // Arrange a dirty buffer that first fails with a recoverable save error.
    const { result } = renderHook(() => useDocumentBuffer('hello', 'h1'));
    act(() => result.current.applyDocChange(Text.of(['hello v2'])));

    const firstFail = vi.fn().mockRejectedValueOnce(new Error('disk temporarily busy'));
    await act(() => result.current.submitSave(firstFail));
    expect(result.current.state.saveError).toBe('disk temporarily busy');

    // Act: start a deferred retry save and inspect state while in flight.
    let rejectRetry!: (error: unknown) => void;
    const retrySave = vi.fn(
      () =>
        new Promise<{ contentHash: string }>((_, reject) => {
          rejectRetry = reject;
        }),
    );
    let retryPromise!: Promise<boolean>;
    act(() => {
      retryPromise = result.current.submitSave(retrySave);
    });

    // Assert saveError remains populated while saving is true, even after continued dirty typing.
    expect(result.current.state.saving).toBe(true);
    expect(result.current.state.saveError).toBe('disk temporarily busy');
    act(() => result.current.applyDocChange(Text.of(['hello v2 extra'])));
    expect(result.current.state.saving).toBe(true);
    expect(result.current.state.saveError).toBe('disk temporarily busy');
    expect(result.current.state.currentDoc.toString()).toBe('hello v2 extra');

    // Act: settle the retry with a 409 conflict.
    await act(async () => {
      rejectRetry(
        new WebFileApiError(409, {
          code: 'conflict',
          error: 'file changed on disk',
          current_hash: 'h-disk',
        }),
      );
      expect(await retryPromise).toBe(false);
    });

    // Assert saveError cleared, conflict became active, and post-retry typing survived intact.
    expect(result.current.state.saving).toBe(false);
    expect(result.current.state.saveError).toBeUndefined();
    expect(result.current.state.currentDoc.toString()).toBe('hello v2 extra');
    expect(result.current.state.conflict).toEqual({
      currentHash: 'h-disk',
      message: 'file changed on disk',
    });

    // Act: start a deferred overwrite save and inspect state while in flight.
    let resolveOverwrite!: (value: { contentHash: string }) => void;
    const overwriteSave = vi.fn(
      () =>
        new Promise<{ contentHash: string }>((resolve) => {
          resolveOverwrite = resolve;
        }),
    );
    let overwritePromise!: Promise<boolean>;
    act(() => {
      overwritePromise = result.current.submitSave(overwriteSave, {
        overrideExpectedHash: result.current.state.conflict?.currentHash,
      });
    });

    // Assert conflict stays populated while saving is true so Overwrite stays mounted and spinning.
    expect(result.current.state.saving).toBe(true);
    expect(result.current.state.conflict).toEqual({
      currentHash: 'h-disk',
      message: 'file changed on disk',
    });

    // Act: resolve overwrite cleanly.
    await act(async () => {
      resolveOverwrite({ contentHash: 'h-saved' });
      expect(await overwritePromise).toBe(true);
    });

    // Assert conflict and saveError are cleared on success.
    expect(result.current.state.saving).toBe(false);
    expect(result.current.state.conflict).toBeUndefined();
    expect(result.current.state.saveError).toBeUndefined();
    expect(result.current.state.savedHash).toBe('h-saved');
  });

  // Exposes the active save promise for navigation guards and blocks discard while a save is pending.
  it('exposes isSaving and joinSave during an in-flight save and ignores discard until settled', async () => {
    // Arrange a dirty buffer with a deferred save response.
    const { result } = renderHook(() => useDocumentBuffer('alpha', 'h1'));
    act(() => result.current.applyDocChange(Text.of(['beta'])));
    let resolveSave!: (value: { contentHash: string }) => void;
    const saveFn = vi.fn(
      () =>
        new Promise<{ contentHash: string }>((resolve) => {
          resolveSave = resolve;
        }),
    );

    // Act: start a save, inspect isSaving/joinSave, and attempt discard while in flight.
    let savePromise!: Promise<boolean>;
    act(() => {
      savePromise = result.current.submitSave(saveFn);
    });
    expect(result.current.isSaving()).toBe(true);
    const joined = result.current.joinSave();
    expect(joined).toBe(savePromise);
    act(() => result.current.discard());
    expect(result.current.state.currentDoc.toString()).toBe('beta');

    // Act: resolve the save and assert both predicates clear.
    await act(async () => {
      resolveSave({ contentHash: 'h2' });
      expect(await joined).toBe(true);
    });

    // Assert post-settlement state is clean and idle.
    expect(result.current.isSaving()).toBe(false);
    expect(result.current.joinSave()).toBeNull();
    expect(result.current.dirty).toBe(false);
    expect(result.current.state.savedHash).toBe('h2');
  });

  // A live disk snapshot arriving after Undo during an in-flight save must not erase Undo or clear saving.
  it('retains Undo and saving state when a changed disk snapshot arrives before save acknowledgement', async () => {
    // Arrange: edit A -> B, start a deferred save, then undo back to A while PUT is still pending.
    const { result } = renderHook(() => useDocumentBuffer('A', 'h1'));
    act(() => result.current.applyDocChange(Text.of(['B'])));
    let resolveSave!: (value: { contentHash: string }) => void;
    const saveFn = vi.fn(
      () =>
        new Promise<{ contentHash: string }>((resolve) => {
          resolveSave = resolve;
        }),
    );
    let savePromise!: Promise<boolean>;
    act(() => {
      savePromise = result.current.submitSave(saveFn);
    });
    act(() => result.current.applyDocChange(Text.of(['A'])));

    // Act: a monitor refresh reads the newly written B before the PUT response settles.
    let outcome = '';
    act(() => {
      outcome = result.current.reconcileDiskSnapshot('B', 'h2');
    });

    // Assert: Undo (A) and saving state survive the monitor refresh instead of resetting to B.
    expect(outcome).toBe('dirty-conflict');
    expect(result.current.state.currentDoc.toString()).toBe('A');
    expect(result.current.state.saving).toBe(true);
    expect(result.current.isSaving()).toBe(true);

    // Act: acknowledge the PUT and assert A stays dirty against the newly saved baseline B.
    await act(async () => {
      resolveSave({ contentHash: 'h2' });
      expect(await savePromise).toBe(true);
    });
    expect(result.current.state.currentDoc.toString()).toBe('A');
    expect(result.current.state.savedDoc.toString()).toBe('B');
    expect(result.current.dirty).toBe(true);
    expect(result.current.isSaving()).toBe(false);
  });
});
