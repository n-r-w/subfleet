import { type QueryClient, useQueryClient } from '@tanstack/react-query';
import { createContext, useCallback, useContext, useLayoutEffect, useMemo, useRef } from 'react';
import { fetchSessionDetail, fetchTask } from '../api/client';
import type {
  Activity,
  SessionDetailCache,
  TranscriptEntry,
  TranscriptFileLink,
} from '../api/types';
import { itemKey, replaceTimeline, type TaskState } from './taskHistory';
import { useAvailableFiles } from './useAvailableFiles';

// FileSource is the durable reference used to request the same grant after expiry.
export type FileSource = (
  | { kind: 'session'; cursor: number; slot: number }
  | { kind: 'task'; cursor: number; item: string }
) & { argKey?: string };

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
    [undefined, row?.chat?.file_links ?? []],
    ...Object.entries(row?.chat?.tool_arg_links ?? {}),
  ]);
}

// Extract the paginated transcript entry's native grant groups.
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

// Resolve a source's currently cached tokens even if the drawer was opened outside the window.
export function cachedFileGrant(client: QueryClient, { id, source }: FileOrigin, raw: string) {
  const grants =
    source.kind === 'task'
      ? taskGrants(
          client
            .getQueryData<TaskState>(['task', id])
            ?.timeline.find((row) => row.cursor === source.cursor && itemKey(row) === source.item),
        )
      : sessionGrants(
          client
            .getQueryData<SessionDetailCache>(['sessionDetail', id])
            ?.history.find((row) => row.cursor === source.cursor && row.slot === source.slot)
            ?.entry,
        );
  return grants.get(source.argKey)?.find((link) => link.raw_target === raw);
}

// Renew one row through a bounded page read and patch only requested raw targets in that row.
async function renew(
  client: QueryClient,
  { id, source }: FileOrigin,
  selected: LinkTargets,
  signal: AbortSignal,
) {
  const page = { before: source.cursor + 1, limit: 5 };
  if (source.kind === 'task') {
    const matches = (row: Activity) => row.cursor === source.cursor && itemKey(row) === source.item;
    const fresh = taskGrants((await fetchTask(id, page, signal)).timeline.find(matches));
    signal.throwIfAborted();
    client.setQueryData<TaskState>(['task', id], (state) => {
      const match = state?.timeline.findEntry(matches);
      if (!state || !match?.[1].chat) return state;
      const [index, row] = match;
      const chat = match[1].chat;
      const args = { ...chat.tool_arg_links };
      for (const [key, targets] of selected) {
        if (key !== undefined && targets.size)
          args[key] = patchTargets(args[key], targets, fresh.get(key)) ?? [];
      }
      return replaceTimeline(
        state,
        state.timeline.set(index, {
          ...row,
          chat: {
            ...chat,
            file_links: patchTargets(
              row.chat?.file_links,
              selected.get(undefined),
              fresh.get(undefined),
            ),
            tool_arg_links: Object.keys(args).length ? args : chat.tool_arg_links,
          },
        }),
        state.loadedBounds,
      );
    });
    return fresh;
  }
  const matches = (row: { cursor: number; slot: number }) =>
    row.cursor === source.cursor && row.slot === source.slot;
  const fresh = sessionGrants(
    (await fetchSessionDetail(id, page, signal)).history.find(matches)?.entry,
  );
  signal.throwIfAborted();
  client.setQueryData<SessionDetailCache>(['sessionDetail', id], (state) => {
    if (!state) return state;
    return {
      ...state,
      history: state.history.map((row) =>
        !matches(row) || !row.entry
          ? row
          : {
              ...row,
              entry: {
                ...row.entry,
                file_links: patchTargets(
                  row.entry.file_links,
                  selected.get(undefined),
                  fresh.get(undefined),
                ),
                tool_args: row.entry.tool_args?.map((arg) => ({
                  ...arg,
                  file_links: patchTargets(
                    arg.file_links,
                    selected.get(arg.key),
                    fresh.get(arg.key),
                  ),
                })),
              },
            },
      ),
    };
  });
  return fresh;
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

// Select available grants without extracting grants for a closed task disclosure.
export function useTaskFiles(id: string, row: Activity, enabled = true) {
  const grants = useMemo(() => (enabled ? taskGrants(row) : undefined), [enabled, row]);
  const { cursor } = row;
  const item = itemKey(row);
  const origin = useMemo<FileOrigin>(
    () => ({ id, source: { kind: 'task', cursor, item } }),
    [id, cursor, item],
  );
  return useRowGrants(origin, grants);
}

// Select available prose and tool-argument grants from a mounted transcript row.
export function useSessionFiles(id: string, entry: TranscriptEntry) {
  const grants = useMemo(() => sessionGrants(entry), [entry]);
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
