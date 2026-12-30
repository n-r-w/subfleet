import { isCancelledError, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { ApiError, fetchTask } from '../api/client';
import { bootIdFromCut } from '../api/streamCut';
import type { TaskSnapshot } from '../api/types';
import {
  emptyHistoryPosition,
  estimateHistoryAppend,
  type HistoryLanding,
  mergeHistoryWindow,
  readHistoryWindow,
} from './historyPosition';
import { nextReadSequence } from './readSequence';
import { retireTaskDetails } from './sourceFiles';
import { replaceTimeline, type TaskState, taskState } from './taskHistory';
import {
  attachTask,
  joinTaskPage,
  mergeTaskFacts,
  overlayTask,
  overlayTaskPosition,
  reconcileRetainedActions,
  retainTaskCut,
  revalidateTaskWindow,
  skippedCutCorrections,
  unsettledTaskEdge,
} from './taskWindow';

// Item target for task history paging and reconciliation.
const PAGE_SIZE = 50;
// An attached recovery may bridge at most this many short backward pages.
const MAX_GAP_PAGES = 2;

/** A reset rejects the transport watermark; only a proven reconnect may bridge. */
export type TaskRecovery = 'detached' | 'reconnect' | 'changed' | 'reset';

// Owns one targeted recovery read and its acceptance outcome.
interface RecoveryRead {
  /** Target that owns this read. */
  id: string;
  /** Protocol reason, including whether the old cursor was rejected. */
  reason: TaskRecovery;
  /** Shared result for triggers belonging to the same recovery. */
  result?: Promise<boolean>;
  /** Set only after the current read accepts a fresh cut. */
  accepted: boolean;
  /** One coalesced metadata signal that arrived during the read. */
  trailing?: { after: number; result: Promise<boolean> };
  /** Whether a reset, selection change, or history replacement retired this read. */
  superseded?: boolean;
}

// Adjacent reads extend the current cut; explicit navigation replaces it.
type TaskPageMode = 'older' | 'newer' | 'top' | 'latest' | 'seek' | 'around';

/** The current subscribed daemon and the boundary for accepting a subsequent REST read. */
export type TaskStreamProof = {
  /** Identity of the subscribed daemon. */
  bootId: string;
  /** Grant epoch of this subscription. */
  grantEpoch: number;
  /** Reads started at or before this sequence do not prove freshness. */
  afterRead: number;
};

/** Checks whether metadata was read under the current subscription's proof boundary. */
function provesTaskSnapshot(
  proof: TaskStreamProof | undefined,
  digest: string | undefined,
  seq: number,
  epoch: number,
) {
  return (
    !!proof &&
    epoch === proof.grantEpoch &&
    seq > proof.afterRead &&
    bootIdFromCut(digest) === proof.bootId
  );
}

/** Default epoch for readers without a grant lifecycle. */
const initialGrantEpoch = () => 0;

// Keep the root loaded for a selected session; callers can defer reads without changing its identity.
export function useTask(
  id?: string,
  historyActive = true,
  readEnabled = true,
  getGrantEpoch = initialGrantEpoch,
  savedFollowing?: (taskId: string) => boolean | undefined,
) {
  const client = useQueryClient();
  const key = ['task', id];
  const recovery = useRef<RecoveryRead>(undefined);
  const recoveryOwner = useRef<string | undefined>(undefined);
  const follower = useRef<{ id: string; sample: () => boolean }>(undefined);
  const lastFailure = useRef<TaskRecovery>(undefined);
  const registerFollowing = useCallback((taskId: string, sample: () => boolean) => {
    const registration = { id: taskId, sample };
    follower.current = registration;
    return () => {
      if (follower.current === registration) follower.current = undefined;
    };
  }, []);
  const [loading, setLoading] = useState<string>();
  const [failure, setFailure] = useState<{ id: string; error: Error }>();
  const [resumeVersion, setResumeVersion] = useState(0);
  const [landing, setLanding] = useState<HistoryLanding>();
  const visibleEnd = useRef(0);
  const activePage = useRef<
    | {
        /** Explicit replacement mode used in the page request key, if any. */
        replacement: Exclude<TaskPageMode, 'older' | 'newer'> | undefined;
        /** Generation used to address and fence the request. */
        generation: number;
        /** A proof-bearing refresh displaced while this replacement was in flight. */
        discardedProof?: TaskStreamProof;
        /** A rejected or disconnected cut for which this replacement owns recovery. */
        discardedRecovery?: TaskRecovery;
      }
    | undefined
  >(undefined);
  const [snapshotRead, setSnapshotRead] = useState<{
    /** Task whose metadata was read. */
    id: string;
    /** Whether the selected task is past its initial read. */
    mounted: boolean;
    /** Latest read result. */
    result?: 'ready' | Error;
  }>();
  const proofRef = useRef<TaskStreamProof | undefined>(undefined);
  const read = snapshotRead?.id === id ? snapshotRead : undefined;
  // Only a matching stream cut or a read started under that subscription can enable controls.
  const acceptStream = (proof?: TaskStreamProof, expectedCut?: TaskState) => {
    proofRef.current = proof;
    if (!id) return false;
    const cached = client.getQueryData<TaskState>(['task', id]);
    const ready =
      !!proof &&
      !!expectedCut?.metadataDigest &&
      !!cached &&
      cached.metadataDigest === expectedCut.metadataDigest &&
      cached.grantEpoch === proof.grantEpoch;
    setSnapshotRead((prev) => ({
      id,
      // Revocation must not promote a cached pre-sync snapshot over the current fleet card.
      mounted: (!!proof && !!cached) || (prev?.id === id && prev.mounted),
      result: ready
        ? 'ready'
        : prev?.id === id && prev.result instanceof Error
          ? prev.result
          : undefined,
    }));
    return ready;
  };
  useLayoutEffect(() => {
    proofRef.current = undefined;
    recovery.current = undefined;
    recoveryOwner.current = id;
    lastFailure.current = undefined;
    visibleEnd.current = 0;
    activePage.current = undefined;
    setLoading(undefined);
    // The old task's keyed stream also loses its retry action.
    setFailure(undefined);
    setSnapshotRead(undefined);
    setLanding(undefined);
    const unsubscribe = client.getQueryCache().subscribe((event) => {
      if (event.type !== 'updated') return;
      const [family, task] = event.query.queryKey;
      if (!id || family !== 'task' || task !== id) return;
      const { action } = event;
      if (action.type === 'success' && !action.manual) {
        const cached = client.getQueryData<TaskState>(['task', id]);
        const ready =
          cached &&
          provesTaskSnapshot(
            proofRef.current,
            cached.metadataDigest,
            cached.metadataSeq,
            cached.grantEpoch,
          );
        setSnapshotRead((prev) => ({
          id,
          mounted: true,
          result: ready || (prev?.id === id && prev.result === 'ready') ? 'ready' : undefined,
        }));
      }
      if (action.type === 'error')
        setSnapshotRead((prev) => ({
          id,
          mounted: prev?.id === id && prev.mounted,
          result: action.error,
        }));
    });
    return () => {
      unsubscribe();
      recoveryOwner.current = undefined;
      if (recovery.current) recovery.current.superseded = true;
      void client.cancelQueries({ queryKey: ['taskPage', id] });
    };
  }, [client, id]);
  // Retry only the current proof whose authoritative read the replacement fenced out.
  const reconcileDiscardedProof = useCallback(
    (discarded: TaskStreamProof | undefined) => {
      const proof = proofRef.current;
      if (!proof || proof !== discarded) return;
      const queryKey = ['task', id];
      const cached = client.getQueryData<TaskState>(queryKey);
      if (
        cached &&
        !provesTaskSnapshot(proof, cached.metadataDigest, cached.metadataSeq, cached.grantEpoch)
      )
        void client.refetchQueries({ queryKey, exact: true });
    },
    [client, id],
  );
  const onReconnect = useCallback(
    function request(reason: TaskRecovery = 'detached', resumeDisplaced = false): Promise<boolean> {
      if (!id || recoveryOwner.current !== id) return Promise.resolve(false);
      const prior = recovery.current;
      const queryKey = ['task', id];
      // A positively classified reconnect supersedes metadata requested under the old stream.
      const supersedes =
        reason === 'reset' || (reason === 'reconnect' && prior?.reason === 'changed');
      if (
        !resumeDisplaced &&
        prior?.id === id &&
        !prior.superseded &&
        prior.result &&
        (!supersedes || prior.reason === 'reset')
      ) {
        if (reason !== 'changed' || prior.reason === 'reset') return prior.result;
        // Metadata committed after the in-flight cut may need one trailing read.
        const after = nextReadSequence();
        if (prior.trailing) prior.trailing.after = after;
        else {
          const result = prior.result.then((accepted) => {
            if (prior.superseded || recoveryOwner.current !== id) return false;
            const cached = client.getQueryData<TaskState>(queryKey);
            return (cached?.metadataSeq ?? 0) > (prior.trailing?.after ?? 0)
              ? accepted
              : request('changed');
          });
          prior.trailing = { after, result };
        }
        return prior.trailing.result;
      }
      if (prior) prior.superseded = true;
      const job: RecoveryRead = { id, reason, accepted: false };
      recovery.current = job;
      job.result = (async () => {
        try {
          if (reason !== 'changed') {
            // Cancel without reverting live data, then record only activity overtaking this read.
            await client.cancelQueries({ queryKey, exact: true }, { revert: false, silent: true });
            if (recovery.current !== job || job.superseded) return false;
            client.setQueryData<TaskState>(
              queryKey,
              (cached) => cached && { ...cached, handoff: [] },
            );
          }
          await client.refetchQueries({ queryKey, exact: true }, { throwOnError: true });
          if (job.accepted && recovery.current === job && !job.superseded) {
            lastFailure.current = undefined;
            // No stream callback owns this retry, so publish the accepted cut through its version.
            if (resumeDisplaced) setResumeVersion((value) => value + 1);
            return true;
          }
        } catch (error) {
          // The task query owns the original error and its retry UI.
          if (
            !isCancelledError(error) &&
            recovery.current === job &&
            !job.superseded &&
            reason !== 'changed'
          )
            lastFailure.current = reason;
        } finally {
          if (recovery.current === job) {
            recovery.current = undefined;
            if (!job.accepted && !job.superseded && reason !== 'changed')
              client.setQueryData<TaskState>(queryKey, (cached) =>
                cached?.handoff ? { ...cached, handoff: undefined } : cached,
              );
          }
        }
        return false;
      })();
      return job.result;
    },
    [client, id],
  );

  // Only the current ticket may hand an unwon cut back to the same task's reader.
  const finishPage = useCallback(
    (ticket: NonNullable<typeof activePage.current>) => {
      if (activePage.current !== ticket || recoveryOwner.current !== id) return;
      activePage.current = undefined;
      setLoading(undefined);
      if (ticket.discardedRecovery) void onReconnect(ticket.discardedRecovery, true);
      else reconcileDiscardedProof(ticket.discardedProof);
    },
    [id, onReconnect, reconcileDiscardedProof],
  );
  useLayoutEffect(() => {
    if (historyActive) return;
    setLanding(undefined);
    const request = activePage.current;
    if (!request?.replacement) return;
    void client.cancelQueries({
      queryKey: ['taskPage', id, request.generation, request.replacement],
    });
    finishPage(request);
  }, [client, id, historyActive, finishPage]);

  const current = () => client.getQueryData<TaskState>(key);
  // Preserve a fresh metadata sample when no replacement is pending, but never merge its rows.
  const replaceFencedRead = (state: TaskState, page: TaskSnapshot, seq: number, epoch: number) => {
    const proof = proofRef.current;
    if (!proof || !provesTaskSnapshot(proof, page.metadata_digest, seq, epoch)) return state;
    const replacement = activePage.current;
    if (!replacement?.replacement) return overlayTask(state, page, seq, epoch);
    replacement.discardedProof = proof;
    return state;
  };
  const query = useQuery({
    queryKey: key,
    enabled: readEnabled && !!id,
    staleTime: Infinity,
    queryFn: async ({ signal }) => {
      if (!id) throw new Error('No task selected');
      const seq = nextReadSequence();
      const grantEpoch = getGrantEpoch();
      const started = current();
      const job = recovery.current;
      const reason = job?.id === id ? job.reason : lastFailure.current;
      const recovering = reason === 'detached' || reason === 'reset' || reason === 'reconnect';
      if (started && (started.has_after || started.revalidateEnd !== undefined) && !recovering) {
        const { firstCursor, lastCursor } = started.loadedBounds;
        const mutable = started.revalidateEnd ?? unsettledTaskEdge(started);
        const end =
          mutable ??
          (started.dirty
            ? Math.min(lastCursor, Math.max(firstCursor, visibleEnd.current || lastCursor))
            : undefined);
        const page = await fetchTask(
          id,
          end ? { before: end + 1, limit: PAGE_SIZE } : { limit: 1 },
          signal,
        );
        const cached = current() ?? started;
        if (cached.windowGen !== started.windowGen)
          return replaceFencedRead(cached, page, seq, grantEpoch);
        const state = overlayTask(cached, page, seq, grantEpoch);
        if (job) job.accepted = !signal.aborted;
        const overtaken = cached.transportCursor > page.cursor;
        if (
          !end ||
          cached.loadedBounds.firstCursor !== firstCursor ||
          cached.loadedBounds.lastCursor !== lastCursor ||
          cached.snapshotCursor > page.cursor ||
          overtaken
        ) {
          const retained =
            end && overtaken && grantEpoch === getGrantEpoch()
              ? reconcileRetainedActions(state, page, true)
              : state;
          return cached.snapshotCursor > page.cursor
            ? retained
            : overlayTaskPosition(retained, page, seq);
        }
        return revalidateTaskWindow(state, page, end, seq);
      }
      const initialTail = await fetchTask(id, {}, signal);
      let page = initialTail;
      const through = started?.loadedBounds.lastCursor ?? 0;
      const disjoint = () => through > 0 && (page.timeline[0]?.cursor ?? Infinity) > through;
      const separated = () => through > 0 && (page.timeline[0]?.cursor ?? Infinity) > through + 1;
      const rankGap =
        initialTail.count_before -
        (started?.historyWindow.position.before ?? 0) -
        (started?.historyWindow.position.within ?? 0);
      const valid = () =>
        !signal.aborted &&
        grantEpoch === getGrantEpoch() &&
        !job?.superseded &&
        recovery.current === job &&
        current()?.windowGen === started?.windowGen;
      if (reason === 'reconnect' && !started?.has_after && rankGap <= MAX_GAP_PAGES * PAGE_SIZE) {
        // Only a positively opened subscription may bridge. Never promote a partial bridge.
        for (
          let reads = 0;
          reads < MAX_GAP_PAGES && page.has_before && disjoint() && valid();
          reads++
        ) {
          const before = page.timeline[0]?.cursor;
          if (before === undefined) break;
          let gap: TaskSnapshot;
          try {
            gap = await fetchTask(id, { before, limit: PAGE_SIZE }, signal);
          } catch (error) {
            if (signal.aborted || (error instanceof ApiError && error.status === 404)) throw error;
            break;
          }
          if (!valid() || !gap.timeline.length || (gap.timeline[0]?.cursor ?? before) >= before)
            break;
          page = combineTail(gap, page);
        }
      }
      const cached = current();
      if (!valid())
        return cached
          ? replaceFencedRead(cached, initialTail, seq, grantEpoch)
          : taskState(initialTail, undefined, seq, grantEpoch);
      const rejected = reason === 'reset';
      let accepted: TaskState;
      if (!cached) {
        accepted = { ...taskState(initialTail, undefined, seq, grantEpoch), windowGen: 1 };
      } else if (recovering && (rejected || cached.has_after || disjoint())) {
        const following =
          follower.current?.id === id
            ? follower.current.sample()
            : (savedFollowing?.(id) ?? !cached.has_after);
        accepted = following
          ? attachTask(cached, initialTail, seq, undefined, grantEpoch, true, rejected)
          : retainTaskCut(cached, initialTail, seq, grantEpoch, rejected);
      } else if (!recovering && rankGap > 0 && separated()) {
        // Keep the live edge and its ranks together: incoming placements still have to fill this span.
        accepted = overlayTask(cached, page, seq, grantEpoch, true);
      } else {
        accepted = refreshTail(cached, page, seq, grantEpoch);
        if (recovering)
          accepted = {
            ...accepted,
            handoff: undefined,
            transportCursor: Math.max(page.cursor, accepted.transportCursor),
          };
      }
      if (job) job.accepted = true;
      if (!job && lastFailure.current) {
        lastFailure.current = undefined;
        setResumeVersion((value) => value + 1);
      }
      return accepted;
    },
  });
  const revisions = query.data?.toolRevisions;
  useEffect(() => {
    if (id && revisions?.size) retireTaskDetails(client, id, revisions);
  }, [client, id, revisions]);
  const { fetchStatus } = query;
  const revalidatePending = query.data?.revalidatePending;
  useEffect(() => {
    if (
      !revalidatePending ||
      !id ||
      !readEnabled ||
      loading === id ||
      fetchStatus !== 'idle' ||
      recovery.current
    )
      return;
    const queryKey = ['task', id];
    const cached = client.getQueryData<TaskState>(queryKey);
    if (!cached?.revalidatePending || cached.revalidateEnd === undefined) return;
    // Consume this cut's request before fetching, even if the authoritative action is still pending.
    client.setQueryData<TaskState>(queryKey, { ...cached, revalidatePending: undefined });
    void onReconnect('changed');
  }, [client, fetchStatus, id, loading, onReconnect, readEnabled, revalidatePending]);

  // Explicit jumps supersede other page reads; adjacent reads must still match their original edge.
  async function navigate(mode: TaskPageMode, index?: number, intent?: AbortSignal, land = false) {
    const started = current();
    if (!id || !started) return;
    const { firstCursor, lastCursor } = started.loadedBounds;
    const older = mode === 'older';
    const newer = mode === 'newer';
    const jumping = !older && !newer;
    const job = recovery.current;
    const interrupted = job?.reason ?? lastFailure.current;
    const discardedRecovery = jumping
      ? interrupted === 'reset' || interrupted === 'detached'
        ? interrupted
        : activePage.current?.discardedRecovery
      : undefined;
    const rejected = discardedRecovery === 'reset';
    const replacingCut = discardedRecovery !== undefined;
    const gen = started.windowGen + Number(jumping);
    if (
      (jumping && !historyActive) ||
      (!jumping && activePage.current) ||
      (older && (!firstCursor || !started.has_before)) ||
      (newer && (!lastCursor || !started.has_after))
    )
      return;
    const ticket: NonNullable<typeof activePage.current> = {
      replacement: jumping ? mode : undefined,
      generation: gen,
      discardedProof: activePage.current?.discardedProof,
      discardedRecovery,
    };
    if (job && (job.reason === 'reset' || job.reason === 'detached') && replacingCut) {
      // Retire both the job and its query so a late HTTP error cannot invalidate the new cut.
      job.superseded = true;
      void client.cancelQueries({ queryKey: key, exact: true }, { revert: false, silent: true });
    }
    activePage.current = ticket;
    setLoading(id);
    setFailure(undefined);
    if (jumping) setLanding(undefined);
    const seq = nextReadSequence();
    const grantEpoch = getGrantEpoch();
    client.setQueryData<TaskState>(key, {
      ...started,
      windowGen: gen,
      handoff: newer || mode === 'latest' || mode === 'seek' ? [] : started.handoff,
    });
    try {
      const page = await client.fetchQuery({
        queryKey: ['taskPage', id, gen, mode, index, firstCursor, lastCursor],
        queryFn: ({ signal }) =>
          fetchTask(
            id,
            mode === 'around' && index !== undefined
              ? { around_cursor: index, limit: PAGE_SIZE }
              : index !== undefined
                ? { seek: index, limit: PAGE_SIZE }
                : {
                    before: older ? firstCursor : undefined,
                    after: newer ? lastCursor : mode === 'top' ? 0 : undefined,
                    limit: PAGE_SIZE,
                  },
            intent ? AbortSignal.any([signal, intent]) : signal,
          ),
        gcTime: 0,
      });
      let cached = current();
      if (
        !cached ||
        intent?.aborted ||
        grantEpoch !== getGrantEpoch() ||
        activePage.current !== ticket ||
        cached.windowGen !== gen ||
        (older && cached.loadedBounds.firstCursor !== firstCursor) ||
        (newer && cached.loadedBounds.lastCursor !== lastCursor)
      )
        return;
      const skipped = replacingCut && (rejected || page.cursor > cached.transportCursor);
      let installed: TaskState | undefined;
      if (mode === 'latest' || (!page.has_after && (newer || mode === 'seek'))) {
        const mutable = cached.revalidateEnd ?? unsettledTaskEdge(cached);
        if (newer && (cached.dirty || mutable !== undefined)) {
          const end = mutable ?? Math.min(lastCursor, visibleEnd.current || lastCursor);
          const refreshSeq = nextReadSequence();
          const patch = await client.fetchQuery({
            queryKey: ['taskPage', id, gen, 'reconcile', end],
            queryFn: ({ signal }) => fetchTask(id, { before: end + 1, limit: PAGE_SIZE }, signal),
            gcTime: 0,
          });
          const latest = current();
          if (
            !latest ||
            activePage.current !== ticket ||
            latest.windowGen !== gen ||
            grantEpoch !== getGrantEpoch() ||
            latest.loadedBounds.lastCursor !== lastCursor
          )
            return;
          cached = revalidateTaskWindow(
            overlayTask(latest, patch, refreshSeq, grantEpoch),
            patch,
            end,
            refreshSeq,
          );
        }
        const joined = newer ? joinTaskPage(cached, page, false, seq) : undefined;
        const attached = attachTask(cached, page, seq, joined, grantEpoch, false, rejected);
        installed = client.setQueryData<TaskState>(
          key,
          skipped && !rejected
            ? { ...attached, skippedCut: skippedCutCorrections(page) }
            : attached,
        );
        if (replacingCut || cached.transportCursor < page.cursor)
          setResumeVersion((value) => value + 1);
      } else if (jumping) {
        installed = client.setQueryData<TaskState>(key, {
          ...overlayTask(
            rejected ? { ...cached, snapshotCursor: 0 } : cached,
            page,
            seq,
            grantEpoch,
          ),
          ...pickWindow(taskState(page, cached, seq)),
          skippedCut: skipped ? skippedCutCorrections(page) : cached.skippedCut,
          transportCursor: rejected
            ? page.cursor
            : replacingCut
              ? Math.max(cached.transportCursor, page.cursor)
              : cached.transportCursor,
          // Retire reads started while the replacement was still pending.
          windowGen: gen + 1,
          handoff: undefined,
          dirty: false,
          revalidateEnd: undefined,
          revalidatePending: undefined,
        });
        if (replacingCut) setResumeVersion((value) => value + 1);
      } else {
        client.setQueryData(key, {
          ...joinTaskPage(overlayTask(cached, page, seq, grantEpoch), page, older, seq),
          handoff: recovery.current ? cached.handoff : undefined,
        });
      }
      if (replacingCut) {
        lastFailure.current = undefined;
        ticket.discardedRecovery = undefined;
      }
      // Only a replacement that won metadata can prove a manual cache write.
      if (
        jumping &&
        installed?.metadataSeq === seq &&
        provesTaskSnapshot(proofRef.current, installed.metadataDigest, seq, installed.grantEpoch)
      )
        setSnapshotRead({ id, mounted: true, result: 'ready' });
      const placement =
        mode === 'around' && land
          ? page.history_indices[
              page.timeline.findIndex(
                (row) => row.cursor === (page.resolved_anchor_cursor ?? index),
              )
            ]
          : undefined;
      const rank = mode === 'seek' ? index : placement;
      if (rank !== undefined)
        setLanding({ id, generation: gen + 1, target: { index: rank, version: seq } });
      return mode === 'around' ? (page.resolved_anchor_cursor ?? true) : true;
    } catch (error) {
      const applicable =
        activePage.current === ticket && current()?.windowGen === gen && !isCancelledError(error);
      if (applicable && mode !== 'around') setFailure({ id, error: error as Error });
      client.setQueryData<TaskState>(key, (cached) =>
        cached?.windowGen === gen ? { ...cached, handoff: undefined } : cached,
      );
      if (applicable && mode === 'around') throw error;
    } finally {
      finishPage(ticket);
    }
  }
  return {
    query,
    onReconnect,
    acceptStream,
    resumeVersion,
    registerFollowing,
    confirmed: read?.result === 'ready',
    mounted: read?.mounted ?? false,
    readError: read?.result instanceof Error ? read.result : query.error,
    loadOlder: async () => (await navigate('older')) === true || undefined,
    loadNewer: async () => (await navigate('newer')) === true || undefined,
    jumpToTop: async () => (await navigate('top')) === true || undefined,
    jumpToLatest: async () => (await navigate('latest')) === true || undefined,
    seekHistory: async (index: number) => (await navigate('seek', index)) === true,
    loadAround: (cursor: number, signal?: AbortSignal) => navigate('around', cursor, signal),
    jumpToMessage: (cursor: number, signal: AbortSignal) =>
      navigate('around', cursor, signal, true),
    historyPosition: query.data?.historyWindow.position ?? emptyHistoryPosition,
    historyTarget:
      landing && landing.id === id && landing.generation === query.data?.windowGen
        ? landing.target
        : null,
    setVisibleEnd: (cursor: number) => {
      visibleEnd.current = cursor;
    },
    loading: !!id && loading === id,
    olderError: failure?.id === id ? failure?.error : undefined,
  };
}

// A disjoint historical read changes only the loaded slice.
function pickWindow({
  timeline,
  history,
  historyWindow,
  loadedBounds,
  has_before,
  has_after,
}: TaskState) {
  return { timeline, history, historyWindow, loadedBounds, has_before, has_after };
}

// Joins directional samples with rank data indexed by the exact surviving emitted cursors.
function combineTail(gap: TaskSnapshot, tail: TaskSnapshot): TaskSnapshot {
  const ranks = new Map<number, number>();
  for (const page of [gap, tail]) {
    for (const [i, row] of page.timeline.entries())
      ranks.set(row.cursor, page.history_indices[i] ?? 0);
  }
  const timeline = mergeTaskFacts(gap.timeline, tail.timeline).toArray();
  return {
    ...tail,
    timeline,
    history_indices: timeline.map((row) => ranks.get(row.cursor) ?? 0),
    has_before: gap.has_before,
    count_before: gap.count_before,
    count_within: tail.count_before + tail.count_within - gap.count_before,
  };
}

// An attached read updates the overlapping tail, retaining older and racing facts.
function refreshTail(
  cached: TaskState,
  page: TaskSnapshot,
  seq: number,
  grantEpoch: number,
): TaskState {
  if (grantEpoch === cached.grantEpoch && page.cursor < cached.snapshotCursor) return cached;
  const first = page.timeline[0]?.cursor ?? 0;
  const prefix =
    page.has_before && first > 0
      ? cached.timeline.filter((row) => row.cursor < first)
      : cached.timeline.clear();
  const racing = cached.timeline.filter((row) => row.cursor > page.cursor);
  const state = overlayTask(cached, page, seq, grantEpoch);
  const observed = readHistoryWindow(page, page.timeline, seq);
  const merged = mergeTaskFacts(prefix.concat(racing), page.timeline);
  const positioned = prefix.size
    ? mergeHistoryWindow(cached.historyWindow, observed, merged, 'right')
    : observed;
  const historyWindow = racing.reduce(
    (window, row) => estimateHistoryAppend(window, row.cursor),
    positioned,
  );
  return replaceTimeline(
    { ...state, historyWindow, has_before: prefix.size ? cached.has_before : page.has_before },
    merged,
  );
}
