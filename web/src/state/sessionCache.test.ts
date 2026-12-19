import { describe, expect, it } from 'vitest';
import type { TranscriptEntry, WebSessionDetail, WorkflowEvent } from '../api/types';
import {
  createSessionDetailCache,
  deriveActiveWorkflow,
  mergeSessionDetailSnapshot,
} from './sessionCache';

function makeWorkflowEntry(index: number, workflow: WorkflowEvent): TranscriptEntry {
  return {
    index,
    kind: 'workflow',
    hidden: false,
    turn_number: 1,
    created_at: '2026-12-17T17:08:16Z',
    event_kind: 'workflow_event',
    status: workflow.kind === 'exit' ? 'success' : 'info',
    workflow,
  };
}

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
    history: [],
    session: { id: 's', status: 'running' } as WebSessionDetail,
    last_event_seq: 4,
    project_key: 'p',
    subagent_roles: { child: 'coder' },
    entries: [
      { ...base, file_links: old },
      { ...tool, result: 'new' },
      { ...base, index: 3, text: 'changed', file_links: old },
      { ...tool, index: 4 },
      { ...base, index: 5 },
    ],
  };
  const existing = createSessionDetailCache(snapshot);
  const updated = mergeSessionDetailSnapshot(existing, {
    ...snapshot,
    last_event_seq: 3,
    subagent_roles: {},
    session: { ...snapshot.session, status: 'idle' },
    entries: [
      { ...base, file_links: fresh },
      { ...tool, tool_args: [{ key: 'path', value: 'x', file_links: fresh }] },
      { ...base, index: 3, file_links: fresh },
      { ...tool, index: 4, tool_args: [{ key: 'path', value: 'y', file_links: fresh }] },
    ],
  });
  expect(updated).toEqual({
    ...existing,
    entriesByIndex: {
      ...existing.entriesByIndex,
      1: { ...base, file_links: fresh },
      2: { ...tool, result: 'new', tool_args: [{ key: 'path', value: 'x', file_links: fresh }] },
    },
  });
  expect(existing.entriesByIndex[1]?.file_links).toEqual(old);
});

describe('deriveActiveWorkflow', () => {
  // Verifies active workflow tracks initial assignment, transitions, replacements, exit, and subsequent activation.
  it('tracks workflow lifecycle transitions and clears state on exit', () => {
    // Arrange chronological workflow events: initial -> transition -> replace -> transition -> exit -> activate.
    const initial = makeWorkflowEntry(1, {
      run_id: 'wf-1',
      workflow_id: 'subagent-arch-assessment',
      revision: 1,
      kind: 'initial_workflow',
      to: { id: 'business_model', summary: 'Model domain entities' },
      created_at: '2026-12-17T17:08:16Z',
    });
    const moved = makeWorkflowEntry(2, {
      run_id: 'wf-1',
      workflow_id: 'subagent-arch-assessment',
      revision: 2,
      kind: 'transition',
      from: { id: 'business_model', summary: 'Model domain entities' },
      to: { id: 'final_report', summary: 'Write assessment report' },
      created_at: '2026-12-17T17:10:00Z',
    });
    const replaced = makeWorkflowEntry(3, {
      run_id: 'wf-1',
      workflow_id: 'subagent-arch-assessment',
      revision: 3,
      kind: 'replace',
      from: { id: 'final_report', summary: 'Write assessment report' },
      successor_id: 'wf-2',
      successor_workflow_id: 'coding',
      successor_stage: { id: 'plan', summary: 'Draft implementation plan' },
      created_at: '2026-12-17T17:12:00Z',
    });
    const exited = makeWorkflowEntry(4, {
      run_id: 'wf-2',
      workflow_id: 'coding',
      revision: 2,
      kind: 'exit',
      from: { id: 'plan', summary: 'Draft implementation plan' },
      reason: 'Completed',
      created_at: '2026-12-17T17:15:00Z',
    });
    const reactivated = makeWorkflowEntry(5, {
      run_id: 'wf-3',
      workflow_id: 'code-assessment',
      revision: 1,
      kind: 'activate',
      to: { id: 'review', summary: '' },
      created_at: '2026-12-17T17:16:00Z',
    });

    // Act & Assert each lifecycle step produces the expected active workflow and stage.
    expect(deriveActiveWorkflow([])).toBeUndefined();
    expect(deriveActiveWorkflow([initial])).toEqual({
      workflowId: 'subagent-arch-assessment',
      stageId: 'business_model',
      stageSummary: 'Model domain entities',
    });
    expect(deriveActiveWorkflow([initial, moved])).toEqual({
      workflowId: 'subagent-arch-assessment',
      stageId: 'final_report',
      stageSummary: 'Write assessment report',
    });
    expect(deriveActiveWorkflow([initial, moved, replaced])).toEqual({
      workflowId: 'coding',
      stageId: 'plan',
      stageSummary: 'Draft implementation plan',
    });
    expect(deriveActiveWorkflow([initial, moved, replaced, exited])).toBeUndefined();
    expect(deriveActiveWorkflow([initial, moved, replaced, exited, reactivated])).toEqual({
      workflowId: 'code-assessment',
      stageId: 'review',
      stageSummary: undefined,
    });
  });
});
