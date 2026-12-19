import type {
  SessionDetailCache,
  SessionDetailResponse,
  TranscriptEntry,
  WebSessionDetail,
  WebStreamTranscriptPatches,
} from '../api/types';

export function createSessionDetailCache(response: SessionDetailResponse): SessionDetailCache {
  const entriesByIndex: Record<number, TranscriptEntry> = {};
  const entryIndices: number[] = [];
  for (const entry of response.entries) {
    if (!(entry.index in entriesByIndex)) {
      entryIndices.push(entry.index);
    }
    entriesByIndex[entry.index] = entry;
  }
  entryIndices.sort((a, b) => a - b);

  return {
    cursor: response.cursor,
    // Resolve response-local positions before sorting or hiding transcript entries.
    history: (response.history ?? []).map(({ entry_index, ...row }) => ({
      ...row,
      entryKey: entry_index === undefined ? undefined : response.entries[entry_index]?.index,
    })),
    project_key: response.project_key,
    session: response.session,
    last_event_seq: response.last_event_seq,
    entriesByIndex,
    entryIndices,
    subagent_roles: { ...response.subagent_roles },
  };
}

export function mergeSessionDetailSnapshot(
  existing: SessionDetailCache | undefined,
  incoming: SessionDetailResponse,
): SessionDetailCache {
  if (
    existing &&
    existing.session.id === incoming.session.id &&
    (incoming.last_event_seq < existing.last_event_seq || incoming.cursor < existing.cursor)
  ) {
    // A live patch overtook the snapshot. Refresh grants, never the older entry contents.
    let entries: SessionDetailCache['entriesByIndex'] | undefined;
    for (const entry of incoming.entries) {
      const current = existing.entriesByIndex[entry.index];
      if (!current || current.kind !== entry.kind || current.text !== entry.text) continue;
      const args = current.tool_args;
      if (
        args?.length !== entry.tool_args?.length ||
        args?.some((arg, i) => {
          const candidate = entry.tool_args?.[i];
          return arg.key !== candidate?.key || arg.value !== candidate.value;
        })
      )
        continue;
      if (
        !current.file_links &&
        !entry.file_links &&
        !args?.some((arg, i) => arg.file_links || entry.tool_args?.[i]?.file_links)
      )
        continue;
      entries ??= { ...existing.entriesByIndex };
      entries[entry.index] = {
        ...current,
        file_links: entry.file_links,
        tool_args: args?.map((arg, i) => ({
          ...arg,
          file_links: entry.tool_args?.[i]?.file_links,
        })),
      };
    }
    return entries ? { ...existing, entriesByIndex: entries } : existing;
  }
  return createSessionDetailCache(incoming);
}

// Updates only session metadata; never advances last_event_seq so in-flight patches are not dropped.
export function applySessionUpdated(
  current: SessionDetailCache,
  updatedSession: WebSessionDetail,
): SessionDetailCache {
  if (current.session.id !== updatedSession.id) {
    return current;
  }
  return {
    ...current,
    session: updatedSession,
  };
}

export function applyTranscriptPatches(
  current: SessionDetailCache,
  frame: WebStreamTranscriptPatches,
): SessionDetailCache {
  if (frame.seq <= current.last_event_seq) {
    return current;
  }

  const nextEntries: Record<number, TranscriptEntry> = { ...current.entriesByIndex };
  let indicesChanged = false;
  const nextIndices = [...current.entryIndices];

  for (const patch of frame.patches) {
    const idx = patch.entry.index;
    if (!(idx in nextEntries)) {
      nextIndices.push(idx);
      indicesChanged = true;
    }
    nextEntries[idx] = patch.entry;
  }

  if (indicesChanged) {
    nextIndices.sort((a, b) => a - b);
  }

  const nextRoles = frame.subagent_roles
    ? { ...current.subagent_roles, ...frame.subagent_roles }
    : current.subagent_roles;

  return {
    ...current,
    last_event_seq: frame.seq,
    entriesByIndex: nextEntries,
    entryIndices: indicesChanged ? nextIndices : current.entryIndices,
    subagent_roles: nextRoles,
  };
}

export interface ActiveWorkflowState {
  workflowId: string;
  stageId: string;
  stageSummary?: string;
}

export function deriveActiveWorkflow(
  entries: readonly TranscriptEntry[],
): ActiveWorkflowState | undefined {
  let active: ActiveWorkflowState | undefined;
  for (const entry of entries) {
    if (entry.kind !== 'workflow' || !entry.workflow) {
      continue;
    }
    const wf = entry.workflow;
    switch (wf.kind) {
      case 'initial_workflow':
      case 'activate':
      case 'transition':
        if (wf.workflow_id && wf.to?.id) {
          active = {
            workflowId: wf.workflow_id,
            stageId: wf.to.id,
            stageSummary: wf.to.summary || undefined,
          };
        }
        break;
      case 'replace':
        if (wf.successor_workflow_id && wf.successor_stage?.id) {
          active = {
            workflowId: wf.successor_workflow_id,
            stageId: wf.successor_stage.id,
            stageSummary: wf.successor_stage.summary || undefined,
          };
        } else {
          active = undefined;
        }
        break;
      case 'exit':
        active = undefined;
        break;
    }
  }
  return active;
}

export function visibleTranscriptEntries(cache: SessionDetailCache | undefined): TranscriptEntry[] {
  if (!cache) {
    return [];
  }
  const visible: TranscriptEntry[] = [];
  for (const idx of cache.entryIndices) {
    const entry = cache.entriesByIndex[idx];
    if (entry && !entry.hidden) {
      visible.push(entry);
    }
  }
  return visible;
}
