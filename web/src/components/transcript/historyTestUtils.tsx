import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render } from '@testing-library/react';
import { VirtuosoMockContext } from 'react-virtuoso';
import { vi } from 'vitest';
import type { Activity, TaskSnapshot } from '../../api/types';
import type { OpenFile } from '../../state/sourceFiles';
import { taskState } from '../../state/taskHistory';
import { detail } from '../../test/fixtures';
import { History, type HistoryPositions } from './History';

// Render the task timeline with the same reading-position store as the shell.
function Timeline({
  positions,
  expandedMembers,
  memoryRef,
  rows,
  sessions,
  visible,
  onFile,
}: {
  positions: HistoryPositions;
  expandedMembers: Set<string>;
  memoryRef?: string;
  rows?: Activity[];
  sessions?: TaskSnapshot['sessions'];
  visible?: boolean;
  onFile: OpenFile;
}) {
  const timeline: Activity[] =
    rows ??
    [
      { text: `**Short** ${'x'.repeat(160)} final phrase` },
      { text: '*First*\n`second`' },
      {
        tool: 'read',
        tool_failed: true,
        tool_args: {},
        text: 'line one\nline two',
        error: 'operator cause',
      },
      { tool: 'run', tool_args: { code: 'execute' }, text: 'done' },
    ].map((chat, cursor) => ({
      created_at: new Date(2026, 11, 21, 1, 21, 38).toISOString(),
      completed_at: cursor % 2 === 0 ? new Date(2026, 11, 21, 1, 21, 48).toISOString() : undefined,
      cursor,
      kind: 'tool' in chat ? 'tool_result' : 'thinking',
      chat: { attempt_id: 1, item_id: String(cursor), ...chat },
    }));
  const snapshot = taskState({
    ...detail,
    task: { ...detail.task, memory_ref: memoryRef },
    count_within: timeline.length,
    history_indices: timeline.map((_, i) => i),
    sessions: sessions ?? detail.sessions,
    timeline,
  } as TaskSnapshot);
  return (
    <History
      snapshot={snapshot}
      visible={visible}
      pendingMessage={{ text: 'Pending message', images: [] }}
      onFile={onFile}
      onSelect={vi.fn()}
      positions={positions}
      expandedMembers={expandedMembers}
      hasMore={false}
      loadingOlder={false}
      loadOlder={vi.fn()}
    />
  );
}

// Mount a measured task timeline and expose controls for updating its rows.
export function history(
  rows?: Activity[],
  sessions?: TaskSnapshot['sessions'],
  memoryRef?: string,
) {
  const positions: HistoryPositions = new Map();
  const expandedMembers = new Set<string>();
  const onFile = vi.fn();
  const client = new QueryClient();
  const timeline = (activity = rows, visible = true) => (
    <QueryClientProvider client={client}>
      <VirtuosoMockContext.Provider value={{ viewportHeight: 600, itemHeight: 50 }}>
        <Timeline
          positions={positions}
          expandedMembers={expandedMembers}
          rows={activity}
          memoryRef={memoryRef}
          sessions={sessions}
          visible={visible}
          onFile={onFile}
        />
      </VirtuosoMockContext.Provider>
    </QueryClientProvider>
  );
  const view = render(timeline());
  return {
    ...view,
    isFollowing: () => !positions.has(detail.task.id),
    onFile,
    close: () => view.rerender(null),
    update: (activity: Activity[], visible = true) => view.rerender(timeline(activity, visible)),
  };
}
