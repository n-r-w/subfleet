import { describe, expect, it } from 'vitest';
import type { TranscriptEntry, WorkflowEvent } from '../api/types';
import { deriveActiveWorkflow } from './sessionCache';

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
