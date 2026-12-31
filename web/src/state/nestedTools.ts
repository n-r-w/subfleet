import type { SessionTranscriptEntry } from '../api/types';

// A script may return before its nested calls settle.
export function hasPendingNested(tools: SessionTranscriptEntry['nested_tools']) {
  return tools?.some((tool) => tool.state === 'pending') ?? false;
}

// Completion settles the entry itself, not work started by its script.
export function hasPendingEntryWork(entry: SessionTranscriptEntry) {
  return (
    hasPendingNested(entry.nested_tools) ||
    (!entry.completed_at &&
      (entry.tool_state === 'pending' ||
        entry.subagent?.state === 'pending' ||
        entry.workflow_call?.state === 'pending'))
  );
}
