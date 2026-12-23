import { expect, it } from 'vitest';
import type { TranscriptEntry, WebSessionDetail } from '../api/types';
import { transcriptHistory } from '../test/transcript';
import { createSessionDetailCache, mergeSessionDetailSnapshot } from './sessionCache';

it('refreshes only unchanged references from a snapshot overtaken by SSE', () => {
  const base: TranscriptEntry = {
    index: 1,
    kind: 'answer',
    text: '[x](x)',
    created_at: 'now',
    hidden: false,
    turn_number: 1,
    status: 'info',
  };
  const old = [{ raw_target: 'x', token: 'old' }];
  const fresh = [{ raw_target: 'x', token: 'fresh' }];
  const tool: TranscriptEntry = {
    ...base,
    index: 2,
    kind: 'tool',
    tool_args: [{ key: 'path', value: 'x', file_links: old }],
  };
  const snapshot = {
    cursor: 4,
    has_before: false,
    has_after: false,
    session: { id: 's', status: 'running' } as WebSessionDetail,
    last_event_seq: 4,
    project_key: 'p',
    subagent_roles: { child: 'coder' },
    history: transcriptHistory([
      { ...base, file_links: old },
      { ...tool, result: 'new' },
      { ...base, index: 3, text: 'changed', file_links: old },
      { ...tool, index: 4 },
      { ...base, index: 5 },
    ]),
  };
  const existing = createSessionDetailCache(snapshot);
  const updated = mergeSessionDetailSnapshot(existing, {
    ...snapshot,
    last_event_seq: 3,
    subagent_roles: {},
    session: { ...snapshot.session, status: 'idle' },
    history: transcriptHistory([
      { ...base, file_links: fresh },
      { ...tool, tool_args: [{ key: 'path', value: 'x', file_links: fresh }] },
      { ...base, index: 3, file_links: fresh },
      { ...tool, index: 4, tool_args: [{ key: 'path', value: 'y', file_links: fresh }] },
    ]),
  });
  expect(updated).toEqual({
    ...existing,
    history: [
      ...transcriptHistory([
        { ...base, file_links: fresh },
        { ...tool, result: 'new', tool_args: [{ key: 'path', value: 'x', file_links: fresh }] },
      ]),
      ...existing.history.slice(2),
    ],
  });
  expect(existing.history[0]?.entry?.file_links).toEqual(old);
});
