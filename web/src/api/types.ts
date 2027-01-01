import type { components, operations } from './schema.gen';

/** Checkout selector carried by the Inspector and its requests. */
export type WorkspaceTarget =
  | {
      /** A chat or its member session. */
      kind: 'task';
      /** Managed chat identity. */
      taskId: string;
      /** Optional member session. */
      sessionId?: string;
      /** Alternate selected by physical path. */ worktreePath?: string;
    }
  | {
      /** A registered project checkout. */
      kind: 'project';
      /** Immutable project identity. */
      projectKey: string;
      /** Linked checkout identity; omitted for main. */
      worktreeId?: string;
      /** Alternate selected by physical path. */ worktreePath?: string;
    };

/** Stable, delimited identity shared by workspace queries and local state. */
export function workspaceTargetKey(target: WorkspaceTarget): string {
  const enc = encodeURIComponent;
  const owner =
    target.kind === 'task' ? `task:${enc(target.taskId)}` : `project:${enc(target.projectKey)}`;
  if (target.kind === 'task' && target.sessionId)
    return `${owner}:session:${enc(target.sessionId)}`;
  if (target.kind === 'project' && target.worktreeId)
    return `${owner}:id:${enc(target.worktreeId)}`;
  return target.worktreePath ? `${owner}:path:${enc(target.worktreePath)}` : owner;
}

/** Revision-bound symbol lookup. */
export type CodeNavigationRequest = components['schemas']['WebCodeNavigationRequest'];
/** Ordered admitted symbol results. */
export type CodeNavigationResponse = components['schemas']['WebCodeNavigationResponse'];

/** Complete desired workspace coverage for one SSE connection. */
export type MonitorDemand = components['schemas']['WebMonitorDemand'];
/** One authorized workspace observation selector. */
export type MonitorInterest = components['schemas']['WebMonitorInterest'];
/** Coverage and dirty hint for one interest. */
export type MonitorItem = components['schemas']['WebMonitorItem'];
/** Committed scope removal independent of active watch coverage. */
export type MonitorRemoval = components['schemas']['WebMonitorRemovedItem'];
/** Cursor-free connection announcement. */
export type MonitorReady = components['schemas']['WebStreamMonitorReady'];
/** Cursor-free revision-scoped coverage update. */
export type MonitorUpdate = components['schemas']['WebStreamMonitorUpdate'];
/** Independent classification of an admitted visible path. */
export type FileDecoration = components['schemas']['WebFileDecoration'];
/** Batched classification and any limitations affecting the result. */
export type FileDecorations = components['schemas']['WebFileDecorations'];

/** Requested directory scope and optional initial PTY size. */
export type WebTerminalCreateRequest = components['schemas']['WebTerminalCreateRequest'];
/** Authoritative directory scope, sessions, and launch eligibility. */
export type WebTerminalListResponse = components['schemas']['WebTerminalListResponse'];
/** Metadata for one daemon-owned terminal tab. */
export type WebTerminalSession = components['schemas']['WebTerminalSession'];

/** Ranked history results and retrieval mode. */
export type WebMemorySearchResponse = components['schemas']['WebMemorySearchResponse'];
/** Search result with conversation provenance. */
export type WebMemorySearchHit = components['schemas']['WebMemorySearchHit'];
/** A page of matching conversation entries. */
export type WebConversationFindResponse = components['schemas']['WebConversationFindResponse'];
/** A matching entry and its exact anchor. */
export type WebConversationFindMatch = components['schemas']['WebConversationFindMatch'];
/** Availability and operator diagnostics. */
export type WebMemoryStatusResponse = components['schemas']['WebMemoryStatusResponse'];
/** Committed project memory policy and enqueue status. */
export type WebProjectMemoryReceipt = components['schemas']['WebProjectMemoryReceipt'];
/** Configuration and health for one retrieval provider. */
export type WebMemoryProviderStatus = components['schemas']['WebMemoryProviderStatus'];
/** Search content block kind. */
export type WebMemoryBlockKind = components['schemas']['WebMemoryBlockKind'];
/** Selectable search content category filter. */
export type WebMemoryBlockFilter = components['schemas']['WebMemoryBlockFilter'];
/** A half-open UTF-16 range in a snippet. */
export type WebMemoryMatchRange = components['schemas']['WebMemoryMatchRange'];
/** Requested project inclusion policy. */
export type WebProjectMemoryUpdate = components['schemas']['WebProjectMemoryUpdate'];
/** Query parameters for operator history search. */
export type MemorySearchQuery = operations['SearchMemoryHistory']['parameters']['query'];
/** Query parameters for full-history conversation find. */
export type ConversationFindQuery = operations['FindInConversation']['parameters']['query'];
/** Query parameters for memory status. */
export type MemoryStatusQuery = operations['GetMemoryStatus']['parameters']['query'];
/** The rebuild endpoint acknowledges admission with an empty body. */
export type WebMemoryRebuildResponse = undefined;

/** Ordering of project sections in the task list. */
export type ProjectSort = components['schemas']['WebProjectSort'];
/** Active sidebar text search mode. */
export type TaskSearchMode = components['schemas']['WebTaskSearchMode'];
/** Query parameters for project-grouped chat navigation. */
export type TaskFilters = NonNullable<operations['GetTasks']['parameters']['query']>;
/** Query parameters for scoped archive emptying. */
export type EmptyArchiveFilters = NonNullable<operations['EmptyArchive']['parameters']['query']>;

/** Durable project group catalog entry with assigned project metadata. */
export type ProjectGroup = components['schemas']['WebProjectGroup'];
/** Durable project groups catalog and workspace ungrouped totals. */
export type ProjectGroupsResponse = components['schemas']['WebProjectGroupsResponse'];
/** Request payload creating a project group. */
export type CreateProjectGroupRequest = components['schemas']['WebCreateProjectGroup'];
/** Request payload renaming a project group. */
export type UpdateProjectGroupRequest = components['schemas']['WebUpdateProjectGroup'];
/** Result reporting cleared membership links when deleting a project group. */
export type ProjectGroupDeleteResult = components['schemas']['WebProjectGroupDeleteResult'];
/** Atomic update payload for a project's display name and group memberships. */
export type UpdateProjectGeneralRequest = components['schemas']['WebUpdateProjectGeneral'];

/** Work-stage and board contracts generated from the Operator API. */
export type WorkStageCategory = components['schemas']['WebWorkStageCategory'];
/** Assignment shown on a task. */
export type TaskWorkStage = components['schemas']['WebTaskWorkStage'];
/** Catalog entry including usage counts. */
export type WorkStage = components['schemas']['WebWorkStage'];
/** Within-project ordering for active tasks. */
export type TaskSort = components['schemas']['WebTaskSort'];
/** Catalog list or reorder response. */
export type WorkStagesResponse = components['schemas']['WebWorkStagesResponse'];
/** New catalog entry. */
export type CreateWorkStageRequest = components['schemas']['WebCreateWorkStage'];
/** Partial catalog entry update. */
export type UpdateWorkStageRequest = components['schemas']['WebUpdateWorkStage'];
/** Complete ordering for one category. */
export type ReorderWorkStagesRequest = components['schemas']['WebReorderWorkStages'];
/** Catalog removal and cleared assignment count. */
export type WorkStageDeleteResult = components['schemas']['WebWorkStageDeleteResult'];
/** Updated task assignment. */
export type TaskWorkStageResult = components['schemas']['WebTaskWorkStageResult'];
/** Filters and bounds for the board projection. */
export type BoardFilters = NonNullable<operations['GetBoard']['parameters']['query']>;
/** Bounded project-by-stage board projection. */
export type BoardResponse = components['schemas']['WebBoardResponse'];
/** One project row in the board. */
export type BoardLane = components['schemas']['WebBoardLane'];
/** One category slice inside a project row. */
export type BoardCell = components['schemas']['WebBoardCell'];
/** Matching totals before slicing or hiding unstaged work. */
export type DirectoryListing = components['schemas']['WebDirectoryListing'];
/** Permitted workflow option with its configured human-readable description. */
export type WorkflowOption = components['schemas']['WebWorkflowOption'];
/** Probe-free workflow catalog returned for choosing or replacing a chat workflow. */
export type WorkflowOptions = components['schemas']['WebWorkflowOptions'];
/** Cached model inventory and default selection for one managed orchestrator. */
export type LaunchOrchestrator = components['schemas']['WebLaunchOrchestrator'];
/** Selectable model with supported thinking tiers and capability flags. */
export type ModelChoice = components['schemas']['WebModelChoice'];
/** Selected model and optional thinking tier. */
export type Selection = components['schemas']['WebSelection'];
/** Pre-write hold notice pausing automatic dispatch of a queued prompt. */
export type HoldNotice = components['schemas']['WebHoldNotice'];
/** Request payload refreshing an orchestrator's cached model catalog against one catalog revision. */
export type RefreshOrchestratorRequest = components['schemas']['WebRefreshOrchestratorRequest'];
export type LaunchOptions = components['schemas']['WebLaunchOptions'];
export type Workspace = components['schemas']['WebWorkspace'];
export type Resolution = components['schemas']['WebResolution'];
export type Receipt = components['schemas']['WebReceipt'];
export type Action = components['schemas']['WebAction'];
export type Changes = components['schemas']['WebChanges'];
/** Layer-exact bounded diff response returned directly by GET .../diff. */
export type Diff = components['schemas']['WebDiff'];
/** One bounded comparison section inside a WebDiff response. */
export type WebDiffSection = components['schemas']['WebDiffSection'];
/** Rendering category for a diff section. */
export type WebDiffSectionKind = components['schemas']['WebDiffSectionKind'];
/** Concrete comparison layer represented by a diff section. */
export type WebDiffSectionLayer = components['schemas']['WebDiffSectionLayer'];
/** Request body for conditional atomic save of a working-tree file from DiffView. */
export type WebDiffFileSaveRequest = components['schemas']['WebDiffFileSaveRequest'];
/** Verification metadata returned after saving a working-tree diff file. */
export type WebDiffFileSaveResponse = components['schemas']['WebDiffFileSaveResponse'];
/** Request body for conditional atomic save of an authorized file grant. */
export type WebFileSaveRequest = components['schemas']['WebFileSaveRequest'];
/** Conflict response returned when the file on disk changed before save. */
export type WebFileConflictError = components['schemas']['WebFileConflictError'];
export type ReviewError = components['schemas']['WebReviewError'];
/** File or directory suggested by composer completion. */
export type MentionItem = components['schemas']['WebMentionItem'];
/** Bounded composer suggestions and their reference base. */
export type Mentions = components['schemas']['WebMentions'];
export type Activity = components['schemas']['WebTaskActivity'];
/** Full logical payload of a managed tool. */
export type TaskActivityDetail = components['schemas']['WebTaskActivityDetail'];
/** Full tool payload for one session transcript slot. */
export type SessionEntryDetail = components['schemas']['WebSessionEntryDetail'];
export type Chat = components['schemas']['WebChat'];
export type Controls = NonNullable<Chat['controls']>;
/** Authoritative pending correction in its admission order. */
export type SteeringItem = components['schemas']['WebSteeringItem'];
/** Continuation from one pinned Steering revision. */
export type SteeringPage = components['schemas']['WebSteeringPage'];
export type PendingMessage = components['schemas']['WebPendingMessage'];
export type ImagePart = components['schemas']['WebImage'];
export type ImageLimits = components['schemas']['WebImageLimits'];
type Body<T extends keyof components['schemas']> = Omit<components['schemas'][T], 'operation_id'>;
export type StopScope = components['schemas']['WebStopScope'];
export type PauseQueueBody = components['schemas']['WebPauseQueue'];
// Journaled requests, replayed with their original operation IDs.
export type Intent =
  | { kind: 'hold_steer'; task: string; item: SteeringItem; beforeHold: number; owner?: string }
  | { kind: 'save_steer'; task: string; target: string; body: Body<'WebSteeringEdit'> }
  | { kind: 'cancel_steer'; task: string; target: string; body: Body<'WebSteeringGuard'> }
  | { kind: 'withdraw_steer'; task: string; target: string; revision: number }
  | { kind: 'cancel_edit'; task: string; body: Body<'WebPauseQueue'> }
  | { kind: 'pause'; task: string; item: PendingMessage; beforePause: number; owner?: string }
  | {
      kind: 'stop';
      task: string;
      body: Omit<Body<'WebStop'>, 'task_id'>;
      generation: string;
    }
  | { kind: 'create'; body: Omit<components['schemas']['WebCreateTask'], 'operation_id'> }
  | { kind: 'rename'; task: string; body: Omit<components['schemas']['WebTitle'], 'operation_id'> }
  | { kind: 'send' | 'steer' | 'command'; task: string; body: Body<'WebMessage'> }
  | { kind: 'queue'; task: string; body: Body<'WebQueuedMessage'> }
  | { kind: 'edit'; task: string; item: number; body: Body<'WebEditMessage'> }
  | { kind: 'withdraw'; task: string; item: number; body: { revision: number } }
  | { kind: 'resume'; task: string; body: Body<'WebResumeQueue'> }
  | { kind: 'settings'; task: string; body: Body<'WebSettings'> }
  | { kind: 'workflow'; task: string; body: Body<'WebWorkflowChoice'> }
  | {
      kind: 'compact';
      task: string;
      body: Body<'WebCompact'>;
      /**
       * Client-only journal metadata: true associates the submitted slash draft for clearing on
       * admission; false or omitted preserves any composer draft.
       */
      fromDraft?: boolean;
    }
  | { kind: 'open'; task: string; body?: never };
// Message intents use multipart transport and capture content from an editor.
export function isMessageIntent(
  intent: Intent,
): intent is Extract<
  Intent,
  { kind: 'send' | 'steer' | 'command' | 'queue' | 'edit' | 'save_steer' }
> {
  const { kind } = intent;
  return (
    kind === 'send' ||
    kind === 'steer' ||
    kind === 'command' ||
    kind === 'queue' ||
    kind === 'edit' ||
    kind === 'save_steer'
  );
}

/** Project contract from the Operator API. */
export type Project = components['schemas']['WebProject'];
/** Project Detail contract from the Operator API. */
export type ProjectDetail = components['schemas']['WebProjectDetail'];
/** Project Inspection contract from the Operator API. */
export type ProjectInspection = components['schemas']['WebProjectInspection'];
/** Project Git Refs contract from the Operator API. */
export type ProjectGitRefs = components['schemas']['WebProjectGitRefs'];
/** Project Worktrees contract from the Operator API. */
export type ProjectWorktrees = components['schemas']['WebProjectWorktrees'];
/** Workspace Error contract from the Operator API. */
export type WorkspaceError = components['schemas']['WebWorkspaceError'];
/** Git Fetch Error contract from the Operator API. */
export type GitFetchError = components['schemas']['WebGitFetchError'];
/** Worktree contract from the Operator API. */
export type Worktree = components['schemas']['WebWorktree'];
/** Worktree Git Status contract from the Operator API. */
export type WorktreeGitStatus = components['schemas']['WebWorktreeGitStatus'];
/** Worktree Operation contract from the Operator API. */
export type WorktreeOperation = components['schemas']['WebWorktreeProvisionOperation'];
/** Directory preparation and project registration request. */
export type CreateProjectRequest = components['schemas']['WebCreateProject'];
/** Create Worktree Request contract from the Operator API. */
export type CreateWorktreeRequest = components['schemas']['WebCreateWorktree'];
/** Lightweight chat checkout roster. */
export type TaskCheckouts = components['schemas']['WebTaskCheckouts'];
/** Worktree Forget Result contract from the Operator API. */
export type WorktreeForgetResult = components['schemas']['WebWorktreeForgetResult'];
/** Worktree Remove Result contract from the Operator API. */
export type WorktreeRemoveResult = components['schemas']['WebWorktreeRemoveResult'];
/** Consent options for guarded managed checkout removal. */
export type WorktreeRemoveOptions = NonNullable<
  operations['RemoveManagedWorktree']['parameters']['query']
>;

export type TaskCard = components['schemas']['WebTask'];
/** Daemon-wide active agent summary returned alongside each task page. */
export type FleetActivity = components['schemas']['WebFleetActivity'];
/** Active task summary listed in the global TopBar activity popover. */
export type ActiveAgent = components['schemas']['WebActiveAgent'];
export type TaskPage = components['schemas']['WebTasksResponse'];
// Authoritative task window, including its whole-history coordinates.
export type TaskSnapshot = components['schemas']['WebTaskResponse'];
// Rank columns shared by the two snapshot endpoints, not part of their cached metadata.
export type HistoryPageRanks = Pick<
  TaskSnapshot,
  'count_before' | 'count_within' | 'count_after' | 'history_indices'
>;
export type TaskOutcomes = components['schemas']['WebTaskOutcomesResponse'];
/** Cursor-free confirmation of the daemon and the optional watched task cut. */
export type StreamSynced = components['schemas']['WebStreamSynced'];

// Generated lifecycle request, response, and event contracts.
export type ActiveWorkConflict = components['schemas']['WebActiveWorkConflict'];
export type ArchiveRequest = components['schemas']['WebArchiveRequest'];
export type ProjectRestoreRequest = components['schemas']['WebProjectRestoreRequest'];
export type ProjectSummary = components['schemas']['WebProjectSummary'];
export type ProjectDeleteScope = NonNullable<
  NonNullable<operations['DeleteProject']['parameters']['query']>['scope']
>;
export type TaskLifecycleResult = components['schemas']['WebTaskLifecycleResult'];
export type TaskDeleteResult = components['schemas']['WebTaskDeleteResult'];
export type TasksDeleted = components['schemas']['WebStreamTasksDeleted'];

export type ErrorDetail = components['schemas']['ErrorDetail'];
export type Failure = components['schemas']['Failure'];
export type ReloadResult = components['schemas']['ReloadResult'];
export type SessionDetailResponse = components['schemas']['SessionDetailResponse'];
// Wire entry before the view adds its history coordinates.
export type SessionTranscriptEntry = components['schemas']['SessionTranscriptEntry'];
// View entries use the REST row cursor as their source coordinate, not the standalone SSE index.
export type TranscriptEntry = SessionTranscriptEntry & { index: number; slot?: number };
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
/** A file or directory row returned by a browser listing. */
export type FileBrowserEntry = components['schemas']['WebFileBrowserEntry'];
/** Bounded children of one project directory. */
export type ProjectTreeResponse = components['schemas']['WebProjectTreeResponse'];
/** Bounded matches for a project search. */
export type ProjectSearchResponse = components['schemas']['WebProjectSearchResponse'];
/** Bounded host directory listing and navigation metadata. */
export type HostEntriesResponse = components['schemas']['WebHostEntriesResponse'];
/** Explicit request to open a project or host file. */
export type OpenFileRequest = components['schemas']['WebOpenFileRequest'];
/** Machine-readable category of a listing or search failure. */
export type FileBrowserErrorCode = components['schemas']['WebFileBrowserErrorCode'];
/** Classification of requested file grant tokens into available files and expired grants. */
export type WebFileAvailability = components['schemas']['WebFileAvailability'];
/** Availability reported by the lightweight Git probe. */
export type WebFileBlameStatus = components['schemas']['WebFileBlameStatus'];
/** Git eligibility and the resolved HEAD, when available. */
export type WebFileBlameStatusResponse = components['schemas']['WebFileBlameStatusResponse'];
/** Attribution for an exact snapshot of a granted file. */
export type WebFileBlameResponse = components['schemas']['WebFileBlameResponse'];
/** Metadata shared by all blocks attributed to one commit. */
export type WebFileBlameCommit = components['schemas']['WebFileBlameCommit'];
/** Stable diagnostic category for a blame request. */
export type WebFileBlameErrorCode = components['schemas']['WebFileBlameErrorCode'];
/** Diagnostic envelope returned by the blame routes. */
export type WebFileBlameErrorDetail = components['schemas']['WebFileBlameErrorDetail'];

/** Inspected file and its grant. */
export type WebFileResponse = components['schemas']['WebFileResponse'];
export type WebFilePreviewKind = components['schemas']['WebFilePreviewKind'];
/** Structured diagnostic for an open or inspection failure. */
export type WebFileErrorDetail = components['schemas']['WebFileErrorDetail'];
/** Machine-readable category of an open or inspection failure. */
export type WebFileErrorCode = components['schemas']['WebFileErrorCode'];
/** Latest reported context window footprint for a chat or subagent session. */
export type WebContextUsage = components['schemas']['WebContextUsage'];
/** Cumulative backend-reported session spend and currency. */
export type WebSessionCost = components['schemas']['WebSessionCost'];
/** Cumulative backend-reported token usage and cost for a chat or subagent session. */
export type WebSessionUsage = components['schemas']['WebSessionUsage'];
export type WebSessionDetail = components['schemas']['WebSessionDetail'];
export type WebSessionOutcome = components['schemas']['WebSessionOutcome'];
export type WebSessionStatus = components['schemas']['WebSessionStatus'];
export type WebSessionSummary = components['schemas']['WebSessionSummary'];
export type WebStreamFleetChanged = components['schemas']['WebStreamFleetChanged'];
export type WebStreamSessionMissing = components['schemas']['WebStreamSessionMissing'];
export type WebStreamTranscriptPatches = components['schemas']['WebStreamTranscriptPatches'];
/** Orientation used to display subscription quota. */
export type QuotaDisplayMode = components['schemas']['WebQuotaDisplayMode'];
/** Optional subscription credits without an implied currency. */
export type WebQuotaCredits = components['schemas']['WebQuotaCredits'];
/** A measurement for one quota window. */
export type WebQuotaWindow = components['schemas']['WebQuotaWindow'];
/** A subscription summary with optional detail. */
export type WebQuotaSubscription = components['schemas']['WebQuotaSubscription'];
/** Cached quota and display preferences for the Workbench. */
export type WebQuotaResponse = components['schemas']['WebQuotaResponse'];
// Generated workflow read projections and lifecycle events.
export type WorkflowCall = components['schemas']['WorkflowCall'];
export type WorkflowEvent = components['schemas']['WorkflowEvent'];
export type WorkflowEventKind = components['schemas']['WorkflowEventKind'];
export type WorkflowStage = components['schemas']['WorkflowStage'];

// SessionDetailCache retains one paginated history window and its reconciliation cut.
export type SessionDetailCache = Omit<SessionDetailResponse, keyof HistoryPageRanks> & {
  /** Identity of the loaded window. */
  windowGen: number;
  /** Advances only when a follower accepts a disjoint tail. */
  placementResetGen: number;
  /** Logical detail revisions and outstanding validation by exact cursor and slot. */
  toolRevisions: Readonly<Record<string, { revision: number; stale?: boolean }>>;
  /** Highest transcript cursor processed by window reconciliation. */
  reconciledCursor: number;
  /** Rows older than this cursor may still need viewport revalidation. */
  dirtyBeforeCursor?: number;
  /** Client read order for equal durable cuts. */
  metadataSeq: number;
  /** Dirty ranges already refreshed for the current reconciliation cut. */
  validatedRanges: readonly { first: number; last: number }[];
};
