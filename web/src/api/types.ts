import type { components } from './schema.gen';

export type ErrorDetail = components['schemas']['ErrorDetail'];
export type Failure = components['schemas']['Failure'];
export type ProjectKind = components['schemas']['ProjectKind'];
export type ProjectSummary = components['schemas']['ProjectSummary'];
export type ProjectsResponse = components['schemas']['ProjectsResponse'];
export type ProjectSessionsSummary = components['schemas']['ProjectSessionsSummary'];
export type ProjectSessionsResponse = components['schemas']['ProjectSessionsResponse'];
export type ReloadResult = components['schemas']['ReloadResult'];
export type SessionDetailResponse = components['schemas']['SessionDetailResponse'];
export type TranscriptEntry = components['schemas']['TranscriptEntry'];
export type TranscriptEntryKind = components['schemas']['TranscriptEntryKind'];
export type TranscriptEntryStatus = components['schemas']['TranscriptEntryStatus'];
export type TranscriptPatch = components['schemas']['TranscriptPatch'];
export type TranscriptPatchOp = components['schemas']['TranscriptPatchOp'];
export type TranscriptSettlement = components['schemas']['TranscriptSettlement'];
export type TranscriptSubagentCall = components['schemas']['TranscriptSubagentCall'];
export type TranscriptSubagentCallState = components['schemas']['TranscriptSubagentCallState'];
export type TranscriptSubagentListItem = components['schemas']['TranscriptSubagentListItem'];
export type TranscriptSubagentOp = components['schemas']['TranscriptSubagentOp'];
export type TranscriptSubagentStatusSession =
  components['schemas']['TranscriptSubagentStatusSession'];
export type TranscriptSubagentWaitResult = components['schemas']['TranscriptSubagentWaitResult'];
export type TranscriptSubagentWorkflowItem =
  components['schemas']['TranscriptSubagentWorkflowItem'];
export type TranscriptToolArgument = components['schemas']['TranscriptToolArgument'];
export type TranscriptToolState = components['schemas']['TranscriptToolState'];
export type TranscriptFileLink = components['schemas']['TranscriptFileLink'];
export type WebFileResponse = components['schemas']['WebFileResponse'];
export type WebFilePreviewKind = components['schemas']['WebFilePreviewKind'];
export type WebFileErrorDetail = components['schemas']['WebFileErrorDetail'];
export type WebFileErrorCode = components['schemas']['WebFileErrorCode'];
export type WebMode = components['schemas']['WebMode'];
export type WebSessionDetail = components['schemas']['WebSessionDetail'];
export type WebSessionOutcome = components['schemas']['WebSessionOutcome'];
export type WebSessionStatus = components['schemas']['WebSessionStatus'];
export type WebSessionSummary = components['schemas']['WebSessionSummary'];
export type WebStreamFleetChanged = components['schemas']['WebStreamFleetChanged'];
export type WebStreamSessionMissing = components['schemas']['WebStreamSessionMissing'];
export type WebStreamTranscriptPatches = components['schemas']['WebStreamTranscriptPatches'];
export type WorkflowEvent = components['schemas']['WorkflowEvent'];
export type WorkflowEventKind = components['schemas']['WorkflowEventKind'];
export type WorkflowStage = components['schemas']['WorkflowStage'];

export interface ProjectSessionsParams {
  status?: WebSessionStatus;
  role?: string;
  q?: string;
  limit?: number;
  offset?: number;
}

export interface SessionDetailCache {
  project_key: string;
  session: WebSessionDetail;
  last_event_seq: number;
  entriesByIndex: Record<number, TranscriptEntry>;
  entryIndices: number[];
  subagent_roles: Record<string, string>;
}
