import { type QueryClient, useQueryClient } from '@tanstack/react-query';
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
} from 'react';
import {
  fetchSessionDetail,
  fetchSessionEntryDetail,
  fetchTask,
  fetchTaskActivityDetail,
} from '../api/client';
import type {
  Activity,
  SessionDetailCache,
  SessionEntryDetail,
  TaskActivityDetail,
  TranscriptEntry,
  TranscriptFileLink,
} from '../api/types';
import { sessionEntryKey } from './sessionCache';
import { type HistoryRow, itemKey, replaceTimeline, type TaskState } from './taskHistory';
import { useAvailableFiles } from './useAvailableFiles';

// Cache family for managed logical tool payloads.
export const taskActivityDetailFamily = ['taskActivityDetail'] as const;
// Cache family for session transcript tool payloads.
export const sessionEntryDetailFamily = ['sessionEntryDetail'] as const;

// A revision and grant epoch distinguish projections of the same logical item.
export type ToolDetailVersion = {
  /** Incremented on a correction or required revalidation. */
  revision: number;
  /** Continuity epoch of the issued file grants. */
  grantEpoch: number;
};

// Retained summaries omit the nested commands and output held by the detail cache.
function nestedSummary(tools: TranscriptEntry['nested_tools']) {
  return tools?.map(({ id, name, state }) => ({ id, name, state }));
}

// Cache identity of a managed logical tool, independent of its endpoint cursor.
export function taskActivityDetailKey(id: string, row: Activity, version: ToolDetailVersion) {
  const logicalKey = row.chat?.tool_id ? itemKey(row) : String(row.cursor);
  return [
    ...taskActivityDetailFamily,
    id,
    logicalKey,
    row.kind,
    row.completed_at ?? '',
    Boolean(row.chat?.tool_failed),
    version.revision,
    version.grantEpoch,
    row.chat?.nested_tools?.map(({ id, state }) => [id, state]),
  ] as const;
}

// Cache identity of an exact session transcript slot.
export function sessionEntryDetailKey(
  id: string,
  entry: TranscriptEntry,
  version: ToolDetailVersion,
) {
  return [
    ...sessionEntryDetailFamily,
    id,
    entry.index,
    entry.slot ?? 0,
    entry.tool_state ?? '',
    entry.completed_at ?? '',
    version.revision,
    version.grantEpoch,
    entry.nested_tools?.map(({ id, state }) => [id, state]),
  ] as const;
}

// Retire old cache keys without re-fetching them; current revision hooks own the reads.
export function retireTaskDetails(
  client: QueryClient,
  id: string,
  versions: TaskState['toolRevisions'],
) {
  const filters = {
    queryKey: [...taskActivityDetailFamily, id],
    predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
      typeof queryKey[2] === 'string' &&
      Number(queryKey[6]) < (versions.get(queryKey[2])?.revision ?? 0),
  };
  void client.cancelQueries(filters);
  client.removeQueries({ ...filters, type: 'inactive' });
}

// Session tools are fenced by slot as well as by session and revision.
export function retireSessionDetails(
  client: QueryClient,
  id: string,
  versions: SessionDetailCache['toolRevisions'],
) {
  const filters = {
    queryKey: [...sessionEntryDetailFamily, id],
    predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
      Number(queryKey[6]) <
      (versions[sessionEntryKey({ cursor: Number(queryKey[2]), slot: Number(queryKey[3]) })]
        ?.revision ?? 0),
  };
  void client.cancelQueries(filters);
  client.removeQueries({ ...filters, type: 'inactive' });
}

// Seed an updated key with its ownership before the new observer mounts.
function seedToolDetail(
  client: QueryClient,
  queryKey: readonly unknown[],
  taskId: string,
  data: TaskActivityDetail | SessionEntryDetail,
) {
  client
    .getQueryCache()
    .build(client, { queryKey, meta: { taskId } })
    .setData(data, { manual: true });
}

// Publish the small retained-row projection, keeping the complete payload in its query.
export function useRetainedTaskTool(
  taskId: string,
  row: HistoryRow,
  version: ToolDetailVersion,
  ready: boolean,
) {
  const client = useQueryClient();
  const { revision, grantEpoch } = version;
  useEffect(() => {
    if (!ready) return;
    const versions = { revision, grantEpoch };
    const data = client.getQueryData<TaskActivityDetail>(
      taskActivityDetailKey(taskId, row, versions),
    );
    if (!data) return;
    const taskKey = ['task', taskId];
    const state = client.getQueryData<TaskState>(taskKey);
    const key = itemKey(row);
    const mark = state?.toolRevisions.get(key);
    if (!state || !mark?.stale || mark.revision !== revision || state.grantEpoch !== grantEpoch)
      return;
    const displayedAt = state.history.indices.get(key);
    if (displayedAt === undefined) return;
    const displayed = state.history.rows.get(displayedAt);
    if (
      !displayed ||
      displayed.cursor !== row.cursor ||
      displayed.kind !== row.kind ||
      displayed.completed_at !== row.completed_at ||
      displayed.chat?.tool_failed !== row.chat?.tool_failed
    )
      return;
    const index = state.timeline.findIndex(
      (fact) => fact.cursor === row.cursor && itemKey(fact) === key,
    );
    // Beyond the loaded cut only the folded display carries the latest marker.
    const detached = state.has_after && displayed.cursor > state.loadedBounds.lastCursor;
    const current = detached ? displayed : index < 0 ? undefined : state.timeline.get(index);
    if (!current?.chat || current.completed_at !== row.completed_at) return;
    const patched: Activity = {
      ...current,
      completed_at: data.completed_at,
      chat: {
        ...current.chat,
        tool_anchor_cursor:
          data.resolved_cursor < row.firstDisplayCursor ? data.resolved_cursor : undefined,
        tool_background: current.chat.tool_background || data.tool_background,
        nested_tools: nestedSummary(data.nested_tools),
        tool_failed: data.tool_failed,
        tool_preview: data.tool_preview ?? row.chat?.tool_preview,
        tool_subject: undefined,
        tool_args: undefined,
        tool_arg_links: undefined,
        text: undefined,
        tool_payload_deferred: true,
      },
    };
    // Settlement can change the cache key even though it came from this very read.
    seedToolDetail(client, taskActivityDetailKey(taskId, patched, versions), taskId, data);
    const refreshed = { ...state, toolRevisions: state.toolRevisions.set(key, { revision }) };
    if (detached) {
      const rows = state.history.rows.set(displayedAt, { ...displayed, ...patched });
      client.setQueryData(taskKey, { ...refreshed, history: { ...state.history, rows } });
      return;
    }
    client.setQueryData(
      taskKey,
      replaceTimeline(refreshed, state.timeline.set(index, patched), state.loadedBounds),
    );
  }, [client, grantEpoch, ready, revision, row, taskId]);
}

// Update one retained slot without extending the visible window or importing its payload.
export function useRetainedSessionTool(
  taskId: string,
  sessionId: string,
  entry: TranscriptEntry,
  version: ToolDetailVersion,
  ready: boolean,
) {
  const client = useQueryClient();
  const { revision, grantEpoch } = version;
  useEffect(() => {
    if (!ready) return;
    const versions = { revision, grantEpoch };
    const data = client.getQueryData<SessionEntryDetail>(
      sessionEntryDetailKey(sessionId, entry, versions),
    );
    if (!data) return;
    const sessionKey = ['sessionDetail', sessionId];
    const state = client.getQueryData<SessionDetailCache>(sessionKey);
    const slot = entry.slot ?? 0;
    const key = sessionEntryKey({ cursor: entry.index, slot });
    const mark = state?.toolRevisions[key];
    if (!state || !mark?.stale || mark.revision !== revision) return;
    const current = state.history.find(
      (row) => row.cursor === entry.index && row.slot === slot,
    )?.entry;
    if (
      !current ||
      current.completed_at !== entry.completed_at ||
      current.tool_state !== entry.tool_state
    )
      return;
    const patched = {
      ...current,
      completed_at: data.completed_at,
      tool_state: data.tool_state,
      tool_background: current.tool_background || data.tool_background,
      nested_tools: nestedSummary(data.nested_tools),
      tool_preview: data.tool_preview ?? entry.tool_preview,
      subject: undefined,
      detail: undefined,
      result: undefined,
      text: undefined,
      tool_args: undefined,
      tool_payload_deferred: true,
    };
    seedToolDetail(
      client,
      sessionEntryDetailKey(sessionId, { ...patched, index: entry.index, slot }, versions),
      taskId,
      data,
    );
    client.setQueryData(sessionKey, {
      ...state,
      toolRevisions: { ...state.toolRevisions, [key]: { revision } },
      history: state.history.map((row) =>
        row.cursor === entry.index && row.slot === slot ? { ...row, entry: patched } : row,
      ),
    });
  }, [client, entry, grantEpoch, ready, revision, sessionId, taskId]);
}

// FileSource combines durable coordinates with an optional exact mounted detail cache key.
export type FileSource = (
  | {
      /** Session transcript ownership. */
      kind: 'session';
      /** Loaded endpoint fact. */
      cursor: number;
      /** Entry position within the fact. */
      slot: number;
      /** Exact cached projection when supplied by a mounted detail. */
      detailKey?: ReturnType<typeof sessionEntryDetailKey>;
    }
  | {
      /** Managed task ownership. */
      kind: 'task';
      /** Canonical prose fact or loaded tool endpoint fact. */
      cursor: number;
      /** Original managed item key. */
      item: string;
      /** Exact cached projection when supplied by a mounted detail. */
      detailKey?: ReturnType<typeof taskActivityDetailKey>;
    }
) & {
  /** Argument name as delivered on the wire, absent for prose. */
  argKey?: string;
};

// A file-viewer destination uses a grant token and may select a line range.
export interface FileTarget {
  /** Raw destination as written in the source, when known. */
  rawTarget?: string;
  /** Grant token for the destination file. */
  token: string;
  /** First selected line, when present. */
  lineStart?: number;
  /** Last selected line of a range, when present. */
  lineEnd?: number;
}
/** Link identity relative to the viewer's live grant. */
export type FileLinkTarget = FileTarget & {
  /** Reuses the displayed grant. */
  sameDocument?: boolean;
};

// A clicked file target keeps its source separately from the transient grant.
export interface FileRequest extends FileTarget {
  /** Original location and raw spelling required to resolve the target again. */
  sourceRef: FileSource & { rawTarget: string };
}

// Opens a file using the clicked target and its source reference.
export type OpenFile = (request: FileRequest) => void;

// A grant owner is scoped to one task or session, not to the selected viewport.
export type FileOrigin = {
  /** ID of the owning task or session. */
  id: string;
  /** Raw row identity in that owner's timeline. */
  source: FileSource;
};

// Links are indexed by original argument name, with undefined reserved for prose.
type Grants = Map<string | undefined, TranscriptFileLink[]>;

// Each renewal requests exact raw destinations within each original argument or prose group.
type LinkTargets = ReadonlyMap<string | undefined, ReadonlySet<string>>;

// Extract the native grant groups without inferring any additional file targets.
function taskGrants(row?: Activity): Grants {
  return new Map([
    [undefined, row?.outgoing?.file_links ?? row?.chat?.file_links ?? []],
    ...Object.entries(row?.chat?.tool_payload_deferred ? {} : (row?.chat?.tool_arg_links ?? {})),
  ]);
}

// Extract the native session grant groups from either transcript or detail.
function sessionGrants(entry?: {
  file_links?: TranscriptFileLink[];
  tool_args?: TranscriptEntry['tool_args'];
}): Grants {
  return new Map([
    [undefined, entry?.file_links ?? []],
    ...(entry?.tool_args?.map((arg): [string, TranscriptFileLink[]] => [
      arg.key,
      arg.file_links ?? [],
    ]) ?? []),
  ]);
}

// Logical task detail uses a flat argument-grant record.
function taskDetailGrants(detail?: TaskActivityDetail): Grants {
  return new Map(Object.entries(detail?.tool_arg_links ?? {}));
}

// Match the raw activity fact, not a row that merely overlaps its folded span.
function taskSourceMatches(row: Activity, source: Extract<FileSource, { kind: 'task' }>) {
  return row.cursor === source.cursor && itemKey(row) === source.item;
}

// Match both coordinates of an entry; separate slots may share a cursor.
function sessionSourceMatches(
  row: { cursor: number; slot: number },
  source: Extract<FileSource, { kind: 'session' }>,
) {
  return row.cursor === source.cursor && row.slot === source.slot;
}

// Resolve a source's currently cached tokens even if the drawer was opened outside the window.
export function cachedFileGrant(client: QueryClient, { id, source }: FileOrigin, raw: string) {
  const grants =
    source.kind === 'task'
      ? source.detailKey
        ? taskDetailGrants(client.getQueryData<TaskActivityDetail>(source.detailKey))
        : taskGrants(
            client
              .getQueryData<TaskState>(['task', id])
              ?.timeline.find((row) => taskSourceMatches(row, source)),
          )
      : source.detailKey
        ? sessionGrants(client.getQueryData<SessionEntryDetail>(source.detailKey))
        : inlineSessionGrants(
            client
              .getQueryData<SessionDetailCache>(['sessionDetail', id])
              ?.history.find((row) => sessionSourceMatches(row, source))?.entry,
          );
  return grants.get(source.argKey)?.find((link) => link.raw_target === raw);
}

// A deferred session summary can contain partial arguments, which are not the detail source.
function inlineSessionGrants(
  entry?: Pick<TranscriptEntry, 'tool_payload_deferred' | 'tool_args' | 'file_links'>,
): Grants {
  return sessionGrants(entry?.tool_payload_deferred ? { file_links: entry.file_links } : entry);
}

// Renew prose from the source fact's bounded history page, never from tool detail.
async function renewProse({ id, source }: FileOrigin, signal: AbortSignal) {
  const page = { before: source.cursor + 1, limit: 5 };
  if (source.kind === 'task') {
    const row = (await fetchTask(id, page, signal)).timeline.find((row) =>
      taskSourceMatches(row, source),
    );
    return row?.outgoing?.file_links ?? row?.chat?.file_links;
  }
  return (await fetchSessionDetail(id, page, signal)).history.find((row) =>
    sessionSourceMatches(row, source),
  )?.entry?.file_links;
}

// Renew tool-argument targets directly, including when a cold viewer has no cached projection.
async function renewArguments({ id, source }: FileOrigin, signal: AbortSignal): Promise<Grants> {
  return source.kind === 'task'
    ? taskDetailGrants(await fetchTaskActivityDetail(id, source.cursor, signal))
    : sessionGrants(await fetchSessionEntryDetail(id, source.cursor, source.slot, signal));
}

// Preserve unrelated grants and replace only selected raw targets that still exist.
function patchTargets(
  current: TranscriptFileLink[] | undefined,
  targets: ReadonlySet<string> | undefined,
  fresh: TranscriptFileLink[] | undefined,
) {
  if (!targets?.size) return current;
  return [
    ...(current?.filter((link) => !targets.has(link.raw_target)) ?? []),
    ...(fresh?.filter((link) => targets.has(link.raw_target)) ?? []),
  ];
}

// Patch managed grants without replacing the argument payload.
function patchTaskArgs(
  current: TaskActivityDetail['tool_arg_links'],
  selected: LinkTargets,
  fresh: Grants,
) {
  if (!selected.size) return current;
  const args = { ...current };
  for (const [key, targets] of selected) {
    if (key !== undefined && targets.size)
      args[key] = patchTargets(args[key], targets, fresh.get(key)) ?? [];
  }
  return Object.keys(args).length ? args : current;
}

// Patch session grants without replacing the argument payload or its order.
function patchSessionArgs(
  current: TranscriptEntry['tool_args'],
  selected: LinkTargets,
  fresh: Grants,
) {
  return selected.size
    ? current?.map((arg) => ({
        ...arg,
        file_links: patchTargets(arg.file_links, selected.get(arg.key), fresh.get(arg.key)),
      }))
    : current;
}

// Renew only nonempty groups and apply them to the same cached projection, if still present.
async function renew(
  client: QueryClient,
  origin: FileOrigin,
  selected: LinkTargets,
  signal: AbortSignal,
) {
  const { id, source } = origin;
  const proseTargets = selected.get(undefined);
  const argTargets = new Map(
    [...selected].filter(([key, targets]) => key !== undefined && targets.size > 0),
  );
  const key = source.detailKey ?? [source.kind === 'task' ? 'task' : 'sessionDetail', id];
  const query = client.getQueryCache().find({ queryKey: key });
  // Use the source row or detail object as the fence, not unrelated updates to the enclosing page.
  const snapshot = () =>
    source.detailKey
      ? query?.state.data
      : source.kind === 'task'
        ? client
            .getQueryData<TaskState>(key)
            ?.timeline.find((row) => taskSourceMatches(row, source))
        : client
            .getQueryData<SessionDetailCache>(key)
            ?.history.find((row) => sessionSourceMatches(row, source))?.entry;
  const before = snapshot();
  const [prose, args] = await Promise.all([
    proseTargets?.size ? renewProse(origin, signal) : undefined,
    argTargets.size ? renewArguments(origin, signal) : undefined,
  ]);
  signal.throwIfAborted();
  const fresh = new Map(args);
  if (prose) fresh.set(undefined, prose);
  // Never seed data after a cold read or patch a revision removed or replaced while fetching.
  if (!before || query !== client.getQueryCache().find({ queryKey: key }) || snapshot() !== before)
    return fresh;

  if (source.kind === 'task') {
    if (source.detailKey) {
      client.setQueryData<TaskActivityDetail>(
        source.detailKey,
        (detail) =>
          detail && {
            ...detail,
            tool_arg_links: patchTaskArgs(detail.tool_arg_links, argTargets, fresh),
          },
      );
    } else {
      client.setQueryData<TaskState>(key, (state) => {
        const match = state?.timeline.findEntry((row) => taskSourceMatches(row, source));
        if (!state || !match) return state;
        const [index, row] = match;
        if (row.outgoing)
          return replaceTimeline(
            state,
            state.timeline.set(index, {
              ...row,
              outgoing: {
                ...row.outgoing,
                file_links:
                  patchTargets(row.outgoing.file_links, proseTargets, fresh.get(undefined)) ?? [],
              },
            }),
            state.loadedBounds,
          );
        const chat = row.chat;
        if (!chat) return state;
        return replaceTimeline(
          state,
          state.timeline.set(index, {
            ...row,
            chat: {
              ...chat,
              file_links: patchTargets(chat.file_links, proseTargets, fresh.get(undefined)),
              tool_arg_links: chat.tool_payload_deferred
                ? chat.tool_arg_links
                : patchTaskArgs(chat.tool_arg_links, argTargets, fresh),
            },
          }),
          state.loadedBounds,
        );
      });
    }
  } else if (source.detailKey) {
    client.setQueryData<SessionEntryDetail>(
      source.detailKey,
      (entry) =>
        entry && {
          ...entry,
          tool_args: patchSessionArgs(entry.tool_args, argTargets, fresh),
        },
    );
  } else {
    client.setQueryData<SessionDetailCache>(
      key,
      (state) =>
        state && {
          ...state,
          history: state.history.map((row) =>
            !sessionSourceMatches(row, source) || !row.entry
              ? row
              : {
                  ...row,
                  entry: {
                    ...row.entry,
                    file_links: patchTargets(
                      row.entry.file_links,
                      proseTargets,
                      fresh.get(undefined),
                    ),
                    tool_args: row.entry.tool_payload_deferred
                      ? row.entry.tool_args
                      : patchSessionArgs(row.entry.tool_args, argTargets, fresh),
                  },
                },
          ),
        },
    );
  }
  return fresh;
}

// Resolve a cold or expired reference by its exact origin, row, argument and raw target.
export async function renewFileGrant(
  client: QueryClient,
  origin: FileOrigin,
  raw: string,
  signal: AbortSignal,
) {
  const group = origin.source.argKey;
  const selected: LinkTargets = new Map([[group, new Set([raw])]]);
  const fresh = await renew(client, origin, selected, signal);
  return fresh.get(group)?.find((link) => link.raw_target === raw);
}

// Encode the scope without collisions between task/session IDs or argument names.
function renewalKey(argument: string | undefined, token: string) {
  return JSON.stringify([argument, token]);
}

// Workbench transcripts can paint before their subscription proves grant continuity.
export const TranscriptGrantContinuity = createContext(true);

// A source awaiting continuity displays prose without grant links.
const unconfirmedGrants: ReadonlySet<string> = new Set();

// A mounted source can renew distinct grants independently within one continuity epoch.
function useRowGrants(origin: FileOrigin, grants: Grants | undefined) {
  const client = useQueryClient();
  const guard = useRef<{ signal: AbortSignal; attempted: Set<string> } | undefined>(undefined);
  const { id, source } = origin;
  const sourceKey = JSON.stringify([
    source.kind,
    id,
    source.cursor,
    source.kind === 'task' ? source.item : source.slot,
    source.detailKey,
  ]);
  const links = useMemo(() => grants && [...grants.values()].flat(), [grants]);
  const refresh = useCallback(
    async (signal: AbortSignal, expired: ReadonlySet<string>) => {
      if (!grants) return;
      if (guard.current?.signal !== signal) guard.current = { signal, attempted: new Set() };
      const { attempted } = guard.current;
      const selected = new Map<string | undefined, Set<string>>();
      const keys = new Set<string>();
      for (const [argument, links] of grants) {
        const targets = new Set<string>();
        for (const link of links) {
          const key = renewalKey(argument, link.token);
          if (!expired.has(link.token) || attempted.has(key)) continue;
          targets.add(link.raw_target);
          keys.add(key);
        }
        if (targets.size) selected.set(argument, targets);
      }
      if (!selected.size) return;
      for (const key of keys) attempted.add(key);
      const fresh = await renew(client, origin, selected, signal);
      // A replacement may itself be expired by the next probe. Do not start a renewal chain.
      for (const [argument, targets] of selected) {
        for (const link of fresh.get(argument) ?? []) {
          if (targets.has(link.raw_target)) attempted.add(renewalKey(argument, link.token));
        }
      }
    },
    [client, origin, grants],
  );
  const continuous = useContext(TranscriptGrantContinuity);
  const available = useAvailableFiles(links, continuous ? refresh : undefined, sourceKey);
  useLayoutEffect(() => {
    // A checked replacement can expire independently; only unverified replacements suppress loops.
    for (const [argument, links] of grants ?? []) {
      for (const { token } of links) {
        if (available.has(token)) guard.current?.attempted.delete(renewalKey(argument, token));
      }
    }
  }, [available, grants]);
  return continuous ? available : unconfirmedGrants;
}

// Use the original first fact for prose, but the loaded endpoint fact for tool arguments.
export function taskInlineFileSource(
  row: Activity & Partial<Pick<HistoryRow, 'firstDisplayCursor'>>,
) {
  const tool = row.kind === 'tool_call' || row.kind === 'tool_result';
  return {
    kind: 'task' as const,
    cursor: tool ? row.cursor : (row.firstDisplayCursor ?? row.cursor),
    item: itemKey(row),
  };
}

// Select available grants without extracting grants for a closed task disclosure.
export function useTaskFiles(id: string, row: Activity, enabled = true) {
  const grants = useMemo(() => (enabled ? taskGrants(row) : undefined), [enabled, row]);
  const { cursor, item } = taskInlineFileSource(row);
  const origin = useMemo<FileOrigin>(
    () => ({ id, source: { kind: 'task', cursor, item } }),
    [id, cursor, item],
  );
  return useRowGrants(origin, grants);
}

// Select and renew managed tool argument grants at the exact detail cache identity.
export function useTaskToolDetailFiles(
  id: string,
  row: Activity,
  detailKey: ReturnType<typeof taskActivityDetailKey>,
  detail?: TaskActivityDetail,
) {
  const { cursor } = row;
  const item = itemKey(row);
  const source = useMemo(
    () => ({ kind: 'task' as const, cursor, item, detailKey }),
    [cursor, item, detailKey],
  );
  const origin = useMemo(() => ({ id, source }), [id, source]);
  const grants = useMemo(() => detail && taskDetailGrants(detail), [detail]);
  const available = useRowGrants(origin, grants);
  const links = useMemo(
    () =>
      detail?.tool_arg_links &&
      Object.fromEntries(
        Object.entries(detail.tool_arg_links).map(([name, links]) => [
          name,
          links.filter((link) => available.has(link.token)),
        ]),
      ),
    [available, detail],
  );
  return { source, links };
}

// Select and renew nested session argument grants at the exact detail cache identity.
export function useSessionToolDetailFiles(
  id: string,
  detailKey: ReturnType<typeof sessionEntryDetailKey>,
  detail?: SessionEntryDetail,
) {
  const source = useMemo(
    () => ({ kind: 'session' as const, cursor: detailKey[2], slot: detailKey[3], detailKey }),
    [detailKey],
  );
  const origin = useMemo(() => ({ id, source }), [id, source]);
  const grants = useMemo(() => detail && sessionGrants(detail), [detail]);
  const available = useRowGrants(origin, grants);
  const args = useMemo(
    () =>
      detail?.tool_args?.map((arg) => ({
        ...arg,
        file_links: arg.file_links?.filter((link) => available.has(link.token)),
      })),
    [available, detail],
  );
  return { source, args };
}

// Select available prose and tool-argument grants from a mounted transcript row.
export function useSessionFiles(id: string, entry: TranscriptEntry) {
  const grants = useMemo(() => inlineSessionGrants(entry), [entry]);
  const { index: cursor, slot = 0 } = entry;
  const origin = useMemo<FileOrigin>(
    () => ({ id, source: { kind: 'session', cursor, slot } }),
    [id, cursor, slot],
  );
  const available = useRowGrants(origin, grants);
  return useMemo(
    () => ({
      ...entry,
      file_links: entry.file_links?.filter((link) => available.has(link.token)),
      tool_args: entry.tool_args?.map((arg) => ({
        ...arg,
        file_links: arg.file_links?.filter((link) => available.has(link.token)),
      })),
    }),
    [available, entry],
  );
}
