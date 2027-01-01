import "@typespec/http";
import "@typespec/openapi";

using TypeSpec.Http;
using TypeSpec.OpenAPI;

@service(#{ title: "Subfleet Operator API" })
namespace Subfleet.Operator;

/** Executable and version prerequisites for a configured backend. */
model Availability {
  available: boolean;
  installed_version?: string;
  handler_id?: string;
  reason?: string;
  warning?: string;
}

/** A reachable daemon and the availability of each configured backend. */
model Health {
  ok: boolean;
  backends: Record<Availability>;
}

/** A configured subagent with its backend's current availability. */
model Agent {
  name: string;
  description: string;
  backend: string;
  driver: string;
  `model`?: string;
  tags: string[];
  ...Availability;
}

/** All configured subagents, including unavailable roles and those hidden by grants. */
model Agents {
  agents: Agent[];
}

/** The original failure and its delivery classification. */
model Failure {
  code: string;
  message: string;
  uncertain: boolean;
  may_have_effects?: boolean;
}

/** The latest session state and result, including unsaved write faults while the daemon is running. */
model Session {
  /** Global identifier used by Operator routes. */
  id: string;
  orchestrator_id: string;
  /** The session ID visible to its MCP orchestrator. */
  local_session_id: string;
  /** Immediate launcher: orchestrator for an external client, otherwise the parent role. */
  initiator: string;
  /** Subfleet role selected for the session. */
  agent: string;
  backend: string;
  /** Named backend agent explicitly selected for the original launch, when known. */
  backend_agent?: string;
  /** Explicit model selector for the original launch, when known. */
  `model`?: string;
  /** Explicit reasoning or thinking level for the original launch, when known. */
  thinking?: string;
  driver: string;
  description: string;
  cwd: string;
  physical_cwd: string;
  status: "starting" | "running" | "idle" | "suspended" | "error";
  outcome?: "completed" | "failed" | "stopped";
  stopped_by?: string;
  response?: string;
  failure?: Failure;
  /** The live storage diagnostic when a failed write changed state without adding an event. */
  write_fault?: Failure;
  has_runtime: boolean;
  backend_session_id?: string;
  handler_id?: string;
  installed_version?: string;
  prompt_number: int64;
  last_event_seq: int64;
  created_at: utcDateTime;
  updated_at: utcDateTime;
  last_turn_at?: utcDateTime;
}

/** Sessions visible under the requested workspace and initiator filters. */
model Sessions {
  /** Requested initiator, absent for an unfiltered listing. */
  agent?: string;
  sessions: Session[];
}

/** The transition or observation recorded in history. */
enum HistoryEventKind {
  session_created,
  backend_session_bound,
  input_sent,
  turn_accepted,
  output,
  turn_finished,
  steering_failed,
  input_queued,
  turn_steered,
  observation_lost,
  process_exit,
  session_suspended,
  submission_failed,
  launch_bound,
  runtime_bound,
  runtime_released,
  checkpoint_saved,
  interrupt_intent,
  runtime_cleanup_blocked,
  runtime_release_failed,
  workflow,
}

/** The content of an output event. */
enum HistoryOutputKind {
  text,
  thinking,
  tool_call,
  tool_result,
  diagnostic,
}

/** The recorded outcome of a turn. */
@extension("x-enum-varnames", #["HistoryCompleted", "HistoryFailed", "HistoryStopped"])
enum HistoryOutcome {
  completed,
  failed,
  stopped,
}

/** Child observation on a script progress event, before timeline folding. */
model NestedToolObservation {
  id: string;
  name: string;
  command?: string;
  done: boolean;
  failed: boolean;
  output?: string;
  raw?: string;
}

/** Facts recorded for this event. Members depend on the event kind and are absent when not recorded. An event with no facts has an empty object. */
model HistoryPayload {
  // Omit nil pointers, not present empty JSON strings.
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  backend_session_id?: string;
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  prompt?: string;
  kind?: HistoryOutputKind;
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  text?: string;
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  tool?: string;
  /** Canonical MCP server, when known. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  tool_server?: string;
  /** Normalized tool payload, when different from the raw text. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  tool_output?: string;
  /** Identifies an invocation and its result within a turn. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  tool_id?: string;
  nested_tools?: NestedToolObservation[];
  /** A background confirmation updates the existing invocation for the same prompt and tool ID. */
  tool_background?: boolean;
  /** The recorded command, path, or other concise subject of the tool call. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  subject?: string;
  /** The tool arguments supplied by the backend, if recorded. */
  @extension("x-go-type-skip-optional-pointer", true)
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  args?: Record<unknown>;
  /** The recorded error flag; false is distinct from an absent flag. */
  is_error?: boolean;
  outcome?: HistoryOutcome;
  stopped_by?: string;
  /** The recorded final answer; an explicit empty answer is distinct from an absent answer. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  response?: string;
  failure?: Failure;
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  detail?: string;
  /** Recorded terminal content, separate from the failure diagnostic. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  pane_screen?: string;
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  handler_id?: string;
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  installed_version?: string;
  workflow?: WorkflowEvent;
}

/** A committed event, encoded as one JSONL record or the data of one SSE message. */
model HistoryEvent {
  session_id: string;
  seq: int64;
  prompt_number: int64;
  kind: HistoryEventKind;
  created_at: utcDateTime;
  payload: HistoryPayload;
}

/** An error with its original diagnostic. */
model ErrorDetail {
  error: string;
}

@get
@route("/health")
@operationId("GetHealth")
op health(): Health | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/agents")
@operationId("GetAgents")
op agents(): Agents
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/sessions")
@operationId("GetSessions")
@doc("With a directory or Git repository filter, select all visible starting or running sessions and up to 20 visible inactive sessions from the last 24 hours, then apply any live write-fault state. Without either filter, return all visible sessions.")
op sessions(
  @doc("Match the recorded initiator exactly, including case. Use orchestrator for first-level delegations.")
  @query agent?: string,
  @query project?: string,
  @doc("Match sessions recorded for this absolute Git common directory.")
  @query git_common_dir?: string,
): Sessions
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** One lifecycle mutation recorded for a workflow run. */
enum WorkflowEventKind {
  initial_workflow,
  activate,
  transition,
  replace,
  exit,
}

/** A stage identifier paired with its human-readable summary (description or goal). */
model WorkflowStage {
  id: string;
  summary: string;
}

/** Structured facts for one workflow lifecycle change. */
model WorkflowEvent {
  run_id: string;
  workflow_id: string;
  revision: int64;
  kind: WorkflowEventKind;
  from?: WorkflowStage;
  to?: WorkflowStage;
  ground?: string;
  basis?: string;
  reason?: string;
  successor_id?: string;
  successor_workflow_id?: string;
  successor_stage?: WorkflowStage;
  created_at: utcDateTime;
}

/** Saved progress, independent of the current catalog and session activity. */
model WorkflowRun {
  run_id: string;
  workflow_id: string;
  /** Current stage, or the last stage reached before closure. */
  stage_id: string;
  /** Human-readable description or goal of the current stage, when recorded. */
  stage_summary?: string;
  /** Optional short task description recorded when the run started. */
  description?: string;
  status: "active" | "exited" | "replaced" | "failed";
  revision: int64;
  /** Immediate launcher, or orchestrator for standalone work. */
  initiator: string;
  /** Orchestrator session identifier, present only for a standalone run. */
  orchestrator_id?: string;
  /** Executing subagent, present only for a delegated run. */
  agent?: string;
  /** Global journal identifier for delegated work. */
  session_id?: string;
  /** Run started in place of this replaced run. */
  successor_id?: string;
  cwd: string;
  physical_cwd: string;
  git_common_dir?: string;
  created_at: utcDateTime;
  /** Last change, including closure. */
  updated_at: utcDateTime;
  /** Chronological lifecycle history recorded for this run. */
  events: WorkflowEvent[];
}

/** All matching active runs followed by runs closed in the last 24 hours. */
model WorkflowRuns {
  runs: WorkflowRun[];
}

@get
@route("/api/v1/workflow-runs")
@operationId("GetWorkflowRuns")
@doc("Intersect the recorded workspace and exact initiator filters. Within active and closed groups, order by latest change first, then ascending run ID.")
op workflowRuns(
  @doc("Match the exact, case-sensitive initiator. Use orchestrator for standalone and first-level runs.")
  @query agent?: string,
  @query project?: string,
  @query git_common_dir?: string,
): WorkflowRuns
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** A workflow operation that failed, with its known ownership and original diagnostic. */
model WorkflowError {
  occurred_at: utcDateTime;
  operation: string;
  message: string;
  /** Recorded initiator, absent if ownership could not be established. */
  initiator?: string;
  physical_cwd?: string;
  session_id?: string;
  run_id?: string;
}

/** The most recent matching failures, newest first. */
model WorkflowErrors {
  errors: WorkflowError[];
}

@get
@route("/api/v1/workflow-errors")
@operationId("GetWorkflowErrors")
@doc("Filter the last 20 workflow failures since startup. Only unfiltered queries include failures without known ownership.")
op workflowErrors(
  @doc("Match the recorded initiator exactly, including case, even after role removal.")
  @query agent?: string,
  @query project?: string,
  @query git_common_dir?: string,
): WorkflowErrors
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** Publication result with an optional cleanup warning. */
model ReloadResult {
  applied: true;
  warning?: string;
}

/** This candidate was published. A cleanup warning does not undo publication, and a later reload may already have superseded it. */
model ReloadPublished {
  @statusCode status: 200;
  @body result: ReloadResult;
}

/** The candidate was rejected before publication. The error gives the cause, and the active configuration is unchanged by this request. */
model ReloadRejected {
  @statusCode status: 400;
  @body detail: ErrorDetail;
}

/** Reload admission has closed. A request dispatched to this route after closure receives this response. */
model ReloadUnavailable {
  @statusCode status: 503;
  @body detail: ErrorDetail;
}

@post
@route("/api/v1/reload")
@operationId("PostReload")
@tag("reload")
@doc("Reload the daemon's configuration file. Once admitted, the reload runs independently of the connection.")
op reload(): ReloadPublished | ReloadRejected | ReloadUnavailable;

@get
@route("/api/v1/sessions/{id}/events")
@operationId("GetSessionEvents")
@tag("streaming")
@doc("""
Omit Accept or request application/x-ndjson for a finite snapshot bounded at admission. Its raw body contains zero or more newline-delimited HistoryEvent JSON records.

Request text/event-stream for replay followed by live events. Its raw body contains SSE frames separated by blank lines: an id field and a data field containing a HistoryEvent JSON record, or an idle keepalive comment.

Entries are in ascending sequence order. Resume exclusively after after_seq or the last SSE id; when both are supplied, Last-Event-ID takes precedence for SSE. A cursor only selects position. Agent and workspace filters match the recorded session and do not change on reload. Use the raw streaming client rather than reading a live response to EOF.
""")
op events(
  @path id: string,
  @doc("Match the recorded initiator exactly, including case. A mismatch returns 404, even with a valid cursor.")
  @query agent?: string,
  @query project?: string,
  @doc("Match sessions recorded for this absolute Git common directory.")
  @query git_common_dir?: string,
  @query @minValue(0) after_seq?: int64,
  @header("Last-Event-ID") lastEventId?: string,
): {
  @header contentType: "application/x-ndjson" | "text/event-stream";
  @body framed: bytes;
} | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 406; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** Caller session binding and optional workspace directory sent by a client SessionStart hook. */
model HookSessionStartRequest {
  session_id?: string;
  cwd?: string;
}

/** One launchable subagent role advertised to a client hook. */
model HookSubagent {
  name: string;
  description: string;
}

/** One permitted workflow definition advertised to a client hook. */
model HookWorkflow {
  id: string;
  description: string;
}

/** Startup credentials and permitted catalogs returned to a client SessionStart hook. */
model HookSessionStartResponse {
  orchestrator_instructions?: string;
  orchestrator_token?: string;
  subagents?: HookSubagent[];
  workflows?: HookWorkflow[];
}

/** Caller identity and saved orchestrator token sent after transcript compaction. */
model HookRestoreRequest {
  session_id?: string;
  orchestrator_token?: string;
}

/** One transition ground in a restored workflow stage. */
model HookWorkflowGround {
  id: string;
  when: string;
}

/** One eligible transition from the current stage of a restored workflow run. */
model HookWorkflowEdge {
  to: string;
  type: string;
  grounds: HookWorkflowGround[];
}

/** Current stage details of a restored active workflow run (workflow_inspect level). */
model HookWorkflowStage {
  id: string;
  goal?: string;
  prompt?: string;
  final: boolean;
  transitions: HookWorkflowEdge[];
}

/** Full workflow_inspect view of an active run restored after compaction. */
model HookWorkflowRun {
  run_id: string;
  workflow_id: string;
  revision: int64;
  status: string;
  shared_prompt?: string;
  guidance?: string;
  stage: HookWorkflowStage;
}

/** Compact status of one active or suspended child session owned by the orchestrator. */
model HookSubagentStatus {
  session_id: string;
  agent: string;
  status: string;
  description?: string;
}

/** Live orchestrator state and permitted catalogs returned to a client hook after compaction. */
model HookRestoreResponse {
  orchestrator_instructions?: string;
  orchestrator_token?: string;
  workflows?: HookWorkflow[];
  subagents?: HookSubagent[];
  workflow_run?: HookWorkflowRun;
  sessions?: HookSubagentStatus[];
}

@post
@route("/api/v1/hooks/session-start")
@operationId("PostHookSessionStart")
@tag("hooks")
@doc("Initialize startup credentials and permitted catalogs for a client SessionStart hook.")
op hookSessionStart(@body body: HookSessionStartRequest): HookSessionStartResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@post
@route("/api/v1/hooks/restore")
@operationId("PostHookRestore")
@tag("hooks")
@doc("Resolve live workflow and subagent state for a client hook after context compaction.")
op hookRestore(@body body: HookRestoreRequest): HookRestoreResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** Session lifecycle status exposed by the Web Monitoring API. */
@extension("x-enum-varnames", #["WebSessionStatusStarting", "WebSessionStatusRunning", "WebSessionStatusIdle", "WebSessionStatusSuspended", "WebSessionStatusError"])
enum WebSessionStatus {
  starting,
  running,
  idle,
  suspended,
  error,
}

/** Terminal turn outcome exposed by the Web Monitoring API. */
@extension("x-enum-varnames", #["WebSessionOutcomeCompleted", "WebSessionOutcomeFailed", "WebSessionOutcomeStopped"])
enum WebSessionOutcome {
  completed,
  failed,
  stopped,
}

/** Semantic category of a projected transcript entry. */
@extension("x-enum-varnames", #[
  "TranscriptEntryPrompt",
  "TranscriptEntryAnswer",
  "TranscriptEntryThinking",
  "TranscriptEntryTool",
  "TranscriptEntrySubagent",
  "TranscriptEntryWorkflow",
  "TranscriptEntryDiagnostic",
  "TranscriptEntrySessionStarted",
  "TranscriptEntrySessionSuspended",
  "TranscriptEntryTurnFailed",
  "TranscriptEntryTurnFinishedOther",
  "TranscriptEntryInterruptDiagnostic",
  "TranscriptEntryLifecycleFailure",
  "TranscriptEntryUnknownEvent",
])
enum TranscriptEntryKind {
  prompt,
  answer,
  thinking,
  tool,
  subagent,
  workflow,
  diagnostic,
  session_started,
  session_suspended,
  turn_failed,
  turn_finished_other,
  interrupt_diagnostic,
  lifecycle_failure,
  unknown_event,
}

/** Semantic severity or actor role of a projected transcript entry. */
@extension("x-enum-varnames", #[
  "TranscriptStatusNeutral",
  "TranscriptStatusInfo",
  "TranscriptStatusAssistant",
  "TranscriptStatusSuccess",
  "TranscriptStatusWarning",
  "TranscriptStatusFailure",
])
enum TranscriptEntryStatus {
  neutral,
  info,
  assistant,
  success,
  warning,
  failure,
}

/** Execution lifecycle state of a projected generic tool entry. */
@extension("x-enum-varnames", #["TranscriptToolPending", "TranscriptToolSucceeded", "TranscriptToolFailed"])
enum TranscriptToolState {
  pending,
  succeeded,
  failed,
}

/** A child invocation within a script, ordered by start time. */
model NestedTool {
  id: string;
  name: string;
  /** Available in expanded tool details. */
  command?: string;
  state: TranscriptToolState;
  /** Available in expanded tool details. */
  output?: string;
}

/** Subfleet init or subagent_* MCP tool operation name. */
@extension("x-enum-varnames", #[
  "TranscriptSubagentOpInit",
  "TranscriptSubagentOpList",
  "TranscriptSubagentOpStart",
  "TranscriptSubagentOpSend",
  "TranscriptSubagentOpWait",
  "TranscriptSubagentOpStatus",
  "TranscriptSubagentOpStop",
])
enum TranscriptSubagentOp {
  `init`: "init",
  subagent_list,
  subagent_start,
  subagent_send,
  subagent_wait,
  subagent_status,
  subagent_stop,
}

/** Execution lifecycle state of a structured subagent MCP tool call. */
@extension("x-enum-varnames", #["TranscriptSubagentPending", "TranscriptSubagentSucceeded", "TranscriptSubagentFailed"])
enum TranscriptSubagentCallState {
  pending,
  succeeded,
  failed,
}

/** Prompt settlement annotation attached when a turn is stopped. */
@extension("x-enum-varnames", #["TranscriptSettlementInterrupted", "TranscriptSettlementCanceledBeforeStart"])
enum TranscriptSettlement {
  interrupted: "interrupted",
  canceled_before_start: "canceled before start",
}

/** Incremental transcript patch operation. */
@extension("x-enum-varnames", #["TranscriptPatchAppend", "TranscriptPatchUpdate"])
enum TranscriptPatchOp {
  append,
  update,
}

@extension("x-enum-varnames", #["WebTaskKindExternal", "WebTaskKindManaged"])
enum WebTaskKind {
  external,
  managed,
}

@extension("x-enum-varnames", #["WebProjectSortLatestChat", "WebProjectSortName"])
enum WebProjectSort {
  latest_chat,
  name,
}

/** Explicit checkout ownership in the project registry. */
enum WebWorktreeOwnership { managed, external }

/** Compact registration and chat counts for a project. */
model WebProject {
  key: string;
  name: string;
  root_path: string;
  is_git: boolean;
  explicit: boolean;
  has_setup_script: boolean;
  memory_excluded: boolean;
  ready_worktrees_count: int32;
  active_chats_count: int32;
  archived_chats_count: int32;
}

model WebProjectInspection extends WebProject {
  registered: boolean;
}

model WebProjectDetail extends WebProject {
  setup_script?: string;
  group_ids: string[];
}

model WebBranchOccupancy {
  kind: "main_checkout" | "registered_worktree" | "external_worktree";
  path: string;
  worktree_id?: string;
  prunable: boolean;
}

model WebGitRef {
  ref: string;
  name: string;
  oid: string;
  remote?: string;
  upstream?: string;
  behind_count?: int32;
  has_local: boolean;
}

model WebProjectGitRefs {
  remote_branches: WebGitRef[];
  local_branches: WebGitRef[];
  default_ref?: string;
  @doc("Short name of the protected default branch, if known.")
  default_branch?: string;
  has_remote: boolean;
  main_checkout_branch?: string;
  occupancy: Record<WebBranchOccupancy>;
}

model WebWorktreeGitStatus {
  modified_count: int32;
  untracked_count: int32;
  dirty_submodules: boolean;
  ignored_present: boolean;
  unpushed_count?: int32;
  detached_unreferenced_commits: boolean;
  locked: boolean;
  head_oid?: string;
  merged: boolean;
  can_delete_branch: boolean;
}

model WebWorktree {
  id?: string;
  project_key: string;
  branch?: string;
  path: string;
  ownership?: WebWorktreeOwnership;
  base_ref?: string;
  missing_on_disk: boolean;
  cleanup_diagnostic?: string;
  chat_count: int32;
  active_chat_count: int32;
  running_count: int32;
  status?: WebWorktreeGitStatus;
}

model WebWorktreeChoice {
  id: string;
  project_key: string;
  branch?: string;
  path: string;
  ownership: WebWorktreeOwnership;
}

model WebProjectWorktrees {
  unregistered_worktrees?: WebUnregisteredWorktree[];
  unregistered_error?: string;
  main_checkout: WebWorktree;
  worktrees: WebWorktree[];
}

model WebCreateWorktree {
  operation_id: string;
  project_key?: string;
  project_path?: string;
  base_ref: string;
  branch_name?: string;
  checkout_directly?: boolean;
  run_setup_script?: boolean;
  fetch_before_create?: boolean;
}

model WebCreateProject {
  display_name?: string;
  operation_id: string;
  parent_path: string;
  folder_name: string;
  initialize_git?: boolean;
  repository_url?: string;
  group_ids?: string[];
}

/** Shared operation resource for project and worktree creation. */
model WebWorktreeProvisionOperation {
  operation_id: string;
  phase: "fetching" | "creating" | "setup" | "ready" | "failed" | "canceled";
  status: "running" | "succeeded" | "failed" | "canceled";
  worktree?: WebWorktree;
  project?: WebProject;
  error?: string;
  error_code?: string;
  has_output: boolean;
  output_bytes: int64;
  output_preview?: string;
}

model WebUnregisteredWorktree {
  project_key: string;
  path: string;
  branch?: string;
  detached: boolean;
  importable: boolean;
  active_chat_count: int32;
  running_count: int32;
  status?: WebWorktreeGitStatus;
}

model WebWorktreeForgetResult {
  worktree_id: string;
  forgotten: boolean;
}

model WebWorktreeRemoveResult {
  worktree_id: string;
  removed: boolean;
  branch_deleted: boolean;
  branch_delete_error?: string;
  affected_task_ids: string[];
}

model WebWorkspaceError {
  code: string;
  error: string;
  managed_worktrees_count?: int32;
  running_chats?: int32;
  active_subagents?: int32;
  modified_count?: int32;
  untracked_count?: int32;
  dirty_submodules?: boolean;
  ignored_present?: boolean;
  nested_checkout_path?: string;
  occupancy?: WebBranchOccupancy;
  existing_project?: WebProject;
}

model WebGitFetchError {
  code: "git_fetch_failed";
  error: string;
  cached_refs: WebProjectGitRefs;
}

model WebProjectPath { path: string; }
model WebAddProject extends WebProjectPath {
  display_name?: string;
  group_ids?: string[];
}
model WebProjectSetupScript {
  @extension("x-go-type", "mo.Option[string]")
  @extension("x-go-type-import", #{ path: "github.com/samber/mo", name: "mo" })
  setup_script: string;
}
model WebGitFetch { remote?: string; }
model WebGitFetchByPath extends WebProjectPath { remote?: string; }

alias WebWorkspaceBadRequest = { @statusCode status: 400; @body detail: WebWorkspaceError; };
alias WebWorkspaceForbidden = { @statusCode status: 403; @body detail: WebWorkspaceError; };
alias WebWorkspaceNotFound = { @statusCode status: 404; @body detail: WebWorkspaceError; };
alias WebWorkspaceConflict = { @statusCode status: 409; @body detail: WebWorkspaceError; };
alias WebWorkspaceUnprocessable = { @statusCode status: 422; @body detail: WebWorkspaceError; };
alias WebWorkspaceInternal = { @statusCode status: 500; @body detail: WebWorkspaceError; };
alias WebWorkspaceFetchFailure = { @statusCode status: 502; @body detail: WebGitFetchError; };
alias WebWorkspaceUnavailable = { @statusCode status: 503; @body detail: WebWorkspaceError; };

@get
@route("/api/v1/web/projects")
@operationId("GetProjects")
@tag("web")
op getProjects(): WebProject[]
  | WebWorkspaceInternal;

@post
@route("/api/v1/web/projects/create")
@operationId("CreateProject")
@tag("web")
op createProject(@body input: WebCreateProject): { @statusCode status: 202; @body operation: WebWorktreeProvisionOperation; }
  | WebWorkspaceBadRequest
  | WebWorkspaceConflict
  | WebWorkspaceInternal
  | WebWorkspaceUnavailable;

@post
@route("/api/v1/web/projects/inspect")
@operationId("InspectProjectPath")
@tag("web")
op inspectProjectPath(@body input: WebProjectPath): WebProjectInspection
  | WebWorkspaceBadRequest
  | WebWorkspaceForbidden
  | WebWorkspaceUnprocessable
  | WebWorkspaceInternal;

@post
@route("/api/v1/web/projects")
@operationId("AddProject")
@tag("web")
op addProject(@body input: WebAddProject): { @statusCode status: 201; @body project: WebProject; }
  | WebWorkspaceBadRequest
  | WebWorkspaceForbidden
  | WebWorkspaceConflict
  | WebWorkspaceUnprocessable
  | WebWorkspaceInternal;

@get
@route("/api/v1/web/projects/{projectKey}")
@operationId("GetProject")
@tag("web")
op getProject(@path projectKey: string): WebProjectDetail
  | WebWorkspaceNotFound
  | WebWorkspaceInternal;

@put
@route("/api/v1/web/projects/{projectKey}/setup-script")
@operationId("UpdateProjectSetupScript")
@tag("web")
op updateProjectSetupScript(@path projectKey: string, @body input: WebProjectSetupScript): WebProjectDetail
  | WebWorkspaceBadRequest
  | WebWorkspaceNotFound
  | WebWorkspaceConflict
  | WebWorkspaceUnprocessable
  | WebWorkspaceInternal;

@get
@route("/api/v1/web/projects/{projectKey}/git-refs")
@operationId("GetProjectGitRefs")
@tag("web")
op getProjectGitRefs(@path projectKey: string): WebProjectGitRefs
  | WebWorkspaceNotFound
  | WebWorkspaceUnprocessable
  | WebWorkspaceInternal;

@post
@route("/api/v1/web/projects/{projectKey}/git-fetch")
@operationId("FetchProjectGitRefs")
@tag("web")
op fetchProjectGitRefs(@path projectKey: string, @body input: WebGitFetch): WebProjectGitRefs
  | WebWorkspaceBadRequest
  | WebWorkspaceNotFound
  | WebWorkspaceUnprocessable
  | WebWorkspaceFetchFailure
  | WebWorkspaceInternal;

@post
@route("/api/v1/web/git/refs")
@operationId("InspectGitRefsByPath")
@tag("web")
op inspectGitRefsByPath(@body input: WebProjectPath): WebProjectGitRefs
  | WebWorkspaceBadRequest
  | WebWorkspaceForbidden
  | WebWorkspaceUnprocessable
  | WebWorkspaceInternal;

@post
@route("/api/v1/web/git/fetch")
@operationId("FetchGitRefsByPath")
@tag("web")
op fetchGitRefsByPath(@body input: WebGitFetchByPath): WebProjectGitRefs
  | WebWorkspaceBadRequest
  | WebWorkspaceForbidden
  | WebWorkspaceUnprocessable
  | WebWorkspaceFetchFailure
  | WebWorkspaceInternal;

@get
@route("/api/v1/web/worktrees")
@operationId("ListAllWorktrees")
@tag("web")
op listAllWorktrees(): WebWorktreeChoice[]
  | WebWorkspaceInternal;

@get
@route("/api/v1/web/projects/{projectKey}/worktrees")
@operationId("GetProjectWorktrees")
@tag("web")
op getProjectWorktrees(
  @path projectKey: string,
  @query include_status?: boolean,
  @query include_unregistered?: boolean = false,
): WebProjectWorktrees
  | WebWorkspaceNotFound
  | WebWorkspaceConflict
  | WebWorkspaceInternal;

@get
@route("/api/v1/web/projects/{projectKey}/checkout-status")
@operationId("GetCheckoutStatus")
@tag("web")
@doc("Read one checkout's current availability and Git status, without rebuilding the checkout roster.")
op getCheckoutStatus(
  @path projectKey: string,
  @query worktree_path?: string,
  @query worktree_id?: string,
  @query automatic?: boolean = false,
): WebWorktree
  | WebWorkspaceBadRequest
  | WebWorkspaceForbidden
  | WebWorkspaceNotFound
  | WebWorkspaceConflict
  | WebWorkspaceUnprocessable
  | WebWorkspaceInternal;

@post
@route("/api/v1/web/worktrees")
@operationId("CreateWorktree")
@tag("web")
op createWorktree(@body input: WebCreateWorktree): { @statusCode status: 202; @body operation: WebWorktreeProvisionOperation; }
  | WebWorkspaceBadRequest
  | WebWorkspaceForbidden
  | WebWorkspaceNotFound
  | WebWorkspaceConflict
  | WebWorkspaceUnprocessable
  | WebWorkspaceUnavailable
  | WebWorkspaceInternal;

@get
@route("/api/v1/web/worktree-operations/{operationId}")
@operationId("GetWorktreeOperation")
@tag("web")
op getWorktreeOperation(@path operationId: string): WebWorktreeProvisionOperation
  | WebWorkspaceNotFound
  | WebWorkspaceInternal;

@get
@route("/api/v1/web/worktree-operations/{operationId}/output")
@operationId("GetWorktreeOperationOutput")
@tag("web")
@tag("streaming")
op getWorktreeOperationOutput(@path operationId: string): {
  @header contentType: "text/plain; charset=utf-8";
  @header("Cache-Control") cacheControl: "no-store";
  @body content: bytes;
}
  | WebWorkspaceNotFound
  | WebWorkspaceInternal;

@delete
@route("/api/v1/web/worktree-operations/{operationId}")
@operationId("CancelWorktreeOperation")
@tag("web")
op cancelWorktreeOperation(@path operationId: string): WebWorktreeProvisionOperation
  | WebWorkspaceNotFound
  | WebWorkspaceInternal;

@post
@route("/api/v1/web/projects/{projectKey}/worktrees/import")
@operationId("ImportExternalWorktree")
@tag("web")
op importExternalWorktree(@path projectKey: string, @body input: WebProjectPath): { @statusCode status: 201; @body worktree: WebWorktree; }
  | WebWorkspaceBadRequest
  | WebWorkspaceForbidden
  | WebWorkspaceNotFound
  | WebWorkspaceConflict
  | WebWorkspaceUnprocessable
  | WebWorkspaceInternal;

@post
@route("/api/v1/web/projects/{projectKey}/worktrees/{worktreeId}/forget")
@operationId("ForgetExternalWorktree")
@tag("web")
op forgetExternalWorktree(@path projectKey: string, @path worktreeId: string): WebWorktreeForgetResult
  | WebWorkspaceNotFound
  | WebWorkspaceConflict
  | WebWorkspaceInternal;

@delete
@route("/api/v1/web/projects/{projectKey}/worktrees/{worktreeId}")
@operationId("RemoveManagedWorktree")
@tag("web")
op removeManagedWorktree(
  @path projectKey: string,
  @path worktreeId: string,
  @query force_discard_uncommitted?: boolean,
  @query delete_branch_name?: string,
  @query expected_branch_oid?: string,
): WebWorktreeRemoveResult
  | WebWorkspaceBadRequest
  | WebWorkspaceForbidden
  | WebWorkspaceNotFound
  | WebWorkspaceConflict
  | WebWorkspaceUnavailable
  | WebWorkspaceInternal;

model WebTaskProject {
  key: string;
  name: string;
  path?: string;
  is_git: boolean;
  registered: boolean;
  memory_excluded: boolean;
}

@extension("x-enum-varnames", #["WebMemoryScopeCurrent", "WebMemoryScopeProject", "WebMemoryScopeGroups", "WebMemoryScopeAll"])
enum WebMemorySearchScope { current, project, groups, all }
@extension("x-enum-varnames", #["WebMemoryUser", "WebMemoryAssistant", "WebMemoryThinking", "WebMemoryToolCall", "WebMemoryToolOutput", "WebMemoryOutcome"])
enum WebMemoryBlockKind { user, assistant, thinking, tool_call, tool_output, outcome }
@extension("x-enum-varnames", #["WebMemoryFilterConversation", "WebMemoryFilterThinking", "WebMemoryFilterToolCall", "WebMemoryFilterToolOutput"])
enum WebMemoryBlockFilter { conversation, thinking, tool_call, tool_output }
@extension("x-enum-varnames", #["WebMemoryPeriodAll", "WebMemoryPeriodDay", "WebMemoryPeriodWeek", "WebMemoryPeriodMonth"])
union WebMemoryPeriod { "all", "1d", "7d", "30d" }
@extension("x-enum-varnames", #["WebMemorySearchFullText", "WebMemorySearchHybrid", "WebMemorySearchFallback", "WebMemorySearchExact"])
enum WebMemorySearchMode { full_text, hybrid, full_text_fallback, exact }
@extension("x-enum-varnames", #["WebMemoryInteractiveDisabled", "WebMemoryInteractiveFullText", "WebMemoryInteractiveHybrid", "WebMemoryInteractiveFallback"])
enum WebMemoryInteractiveMode { disabled, full_text, hybrid, full_text_fallback }
@extension("x-enum-varnames", #["WebMemoryProviderDisabled", "WebMemoryProviderHealthy", "WebMemoryProviderUnavailable"])
enum WebMemoryProviderHealth { disabled, healthy, unavailable }

/** A half-open UTF-16 range inside a search snippet. */
model WebMemoryMatchRange {
  start: integer;
  end: integer;
}

/** A search result's exact timeline position and display text. */
model WebConversationFindMatch {
  anchor_cursor: int64;
  anchor_slot: integer;
  turn_ordinal: int64;
  block_kind: WebMemoryBlockKind;
  created_at: utcDateTime;
  snippet: string;
  match_ranges: WebMemoryMatchRange[];
}

model WebMemorySearchHit extends WebConversationFindMatch {
  /** Conversation reference accepted by the memory tools. */
  memory_ref: string;
  id: string;
  task_id: string;
  session_id?: string;
  title: string;
  project_key: string;
  project_name: string;
  role?: string;
  archived: boolean;
  semantic_only: boolean;
}

model WebMemorySearchResponse {
  mode: WebMemorySearchMode;
  degraded_reason?: string;
  excluded_projects_omitted: boolean;
  hits: WebMemorySearchHit[];
}

model WebConversationFindResponse {
  total_entries: integer;
  has_more: boolean;
  matches: WebConversationFindMatch[];
}

model WebMemoryProviderStatus {
  status: WebMemoryProviderHealth;
  `model`?: string;
  error?: string;
}

model WebMemoryIndexStatus {
  chunks_total: integer;
  embeddings_pending: integer;
  rebuilding: boolean;
  rebuild_done?: integer;
  rebuild_total?: integer;
  rebuild_eta_seconds?: int64;
  embeddings_eta_seconds?: int64;
  storage_error?: string;
}

model WebMemoryProjectStatus {
  excluded: boolean;
  indexing_queued: boolean;
  chunks_count: integer;
  chats_count: integer;
  archived_chats_count: integer;
}

/** With summary=true, only enabled is returned. */
model WebMemoryStatusResponse {
  enabled: boolean;
  interactive_mode?: WebMemoryInteractiveMode;
  embeddings?: WebMemoryProviderStatus;
  reranker?: WebMemoryProviderStatus;
  index?: WebMemoryIndexStatus;
  project?: WebMemoryProjectStatus;
}

model WebProjectMemoryUpdate {
  @extension("x-go-type", "mo.Option[bool]")
  @extension("x-go-type-import", #{ path: "github.com/samber/mo", name: "mo" })
  excluded: boolean;
}

model WebProjectMemoryReceipt {
  project_key: string;
  excluded: boolean;
  indexing_queued: boolean;
}

@get
@route("/api/v1/web/memory/search")
@operationId("SearchMemoryHistory")
@tag("web")
op searchMemoryHistory(
  @query q: string,
  @query scope: WebMemorySearchScope,
  @query task_id?: string,
  @query session_id?: string,
  @query project_key?: string,
  /** Match projects in any listed group ID or include unassigned projects with the token ungrouped. */
  @query(#{explode: true}) group?: string[],
  @query include_archived?: boolean,
  @query include_subagents?: boolean,
  @query(#{explode: true}) block_kind?: WebMemoryBlockFilter[],
  @query period?: WebMemoryPeriod,
  @query exact?: boolean,
  @query @minValue(1) @maxValue(50) limit?: integer,
): WebMemorySearchResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** A readable block in the requested stream row. */
model WebBlockReference {
  block_kind: WebMemoryBlockKind;
  memory_ref: string;
}

@get
@route("/api/v1/web/memory/references")
@operationId("GetBlockReferences")
@tag("web")
op getBlockReferences(
  @query memory_ref: string,
  @query @minValue(1) anchor_cursor: int64,
  @query @minValue(0) anchor_slot: int32,
): WebBlockReference[]
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/memory/find")
@operationId("FindInConversation")
@tag("web")
op findInConversation(
  @query task_id?: string,
  @query session_id?: string,
  @query q: string,
  @query @minValue(1) @maxValue(200) limit?: integer,
  @query @minValue(0) offset?: integer,
): WebConversationFindResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/memory/status")
@operationId("GetMemoryStatus")
@tag("web")
op getMemoryStatus(@query summary?: boolean, @query project_key?: string): WebMemoryStatusResponse
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@post
@route("/api/v1/web/memory/rebuild")
@operationId("RebuildMemoryIndex")
@tag("web")
op rebuildMemoryIndex(): { @statusCode status: 202; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@put
@route("/api/v1/web/projects/{projectKey}/memory")
@operationId("UpdateProjectMemory")
@tag("web")
op updateProjectMemory(@path projectKey: string, @body input: WebProjectMemoryUpdate): WebProjectMemoryReceipt
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

model WebTaskWorkflow {
  run_id: string;
  workflow_id: string;
  revision: int64;
  stage_id: string;
  stage_summary?: string;
  status: "active" | "exited" | "replaced" | "failed";
  description?: string;
  session_id?: string;
  cwd: string;
  physical_cwd: string;
  reason?: string;
}

/** Pending direct work for a managed Pi task. */
model WebTaskBackground {
  /** Pending direct subagents. */
  @minValue(0)
  subagents: int32;
  /** Pending background commands. */
  @minValue(0)
  commands: int32;
}

/** External means observation only, never a claim about the external client's availability or completion. */
model WebTask {
  /** Conversation reference when the managed chat is included in session memory. */
  memory_ref?: string;
  archived: boolean;
  archived_at?: utcDateTime;
  /** Actual waiting for managed Pi tasks, not merely pending background work. For other tasks, an outstanding wait by the current turn. Independent of active_count. */
  waiting: boolean;
  /** Pending direct work, when available for a managed Pi task. */
  background?: WebTaskBackground;
  id: string;
  kind: WebTaskKind;
  title: string;
  configuration?: string;
  initiator?: string;
  origin: "registered" | "observed" | "unknown";
  cwd?: string;
  physical_cwd?: string;
  project: WebTaskProject;
  status: "external" | "created" | "working" | "failed" | "finished";
  /** Recorded managed chat outcome, independent of lifecycle status. */
  outcome?: WebSessionOutcome;
  active_count: integer;
  /** When the chat or standalone workflow run was created. */
  created_at: utcDateTime;
  latest_activity_at: utcDateTime;
  workflow?: WebTaskWorkflow;
  worktree?: WebTaskWorktree;
  work_stage?: WebTaskWorkStage;
}

model WebTaskWorktree {
  id?: string;
  path: string;
  branch?: string;
  is_linked: boolean;
  ownership?: WebWorktreeOwnership;
  chat_count: integer;
  removed: boolean;
  branch_exists?: boolean;
  branch_occupied?: boolean;
}

model WebTaskGroup {
  /** Canonical project key. */
  key: string;
  count: integer;
  /** Matching tasks in Waiting before pagination. */
  waiting_count: integer;
  /** Matching tasks in On hold before pagination. */
  on_hold_count: integer;
  /** Ordered IDs of matching tasks after this page. Present only for a non-archived group whose first card is on this page and whose last card is on a later page. */
  remaining_task_ids?: string[];
}

model WebTaskCard {
  /** Canonical project key, assigned before pagination. */
  group_key: string;
  task: WebTask;
}

/** Linked worktree summary for an active agent entry. */
model WebActiveAgentWorktree {
  branch?: string;
  removed: boolean;
}

/** Active workflow summary for an active agent entry. */
model WebActiveAgentWorkflow {
  workflow_id: string;
  stage_id: string;
}

/** Task with at least one running managed chat or active subagent across the daemon. */
model WebActiveAgent {
  id: string;
  kind: WebTaskKind;
  title: string;
  configuration?: string;
  project_key: string;
  project_name: string;
  worktree?: WebActiveAgentWorktree;
  workflow?: WebActiveAgentWorkflow;
  running_chat: boolean;
  active_subagents: integer;
}

/** Daemon-wide active agent summary independent of list filters, archive view, and pagination. */
model WebFleetActivity {
  running_chats: integer;
  active_subagents: integer;
  items: WebActiveAgent[];
}

model WebTasksResponse {
  /** Opaque continuity cut to pass when opening a live stream. */
  fleet_cut: string;
  archived_count: int32;
  archive_matches?: int32;
  /** Deterministic digest over archived task IDs in the active scope (all or active group filter) before search and pagination. */
  archive_scope_fingerprint?: string;
  home_path?: string;
  /** OS username of the daemon, when known. */
  host_user?: string;
  /** Unfiltered daemon-wide active agent summary. */
  activity: WebFleetActivity;
  tasks: WebTaskCard[];
  /** Project groups and their matching chat counts before pagination, in traversal order. */
  groups: WebTaskGroup[];
  /** Unfiltered project choices in the same project sort order. */
  projects: WebTaskProject[];
  total: integer;
  matching: integer;
  has_more: boolean;
}

model WebTaskLifecycleResult {
  task_ids: string[];
  archived: boolean;
}

/** Exact roots permanently deleted by the completed request. */
model WebTaskDeleteResult {
  deleted_ids: string[];
  project_deleted?: boolean;
}

model WebActiveWorkConflict {
  error: string;
  running_chats: integer;
  active_subagents: integer;
  external_active_sessions: integer;
}

model WebProjectSummary {
  project: WebTaskProject;
  registered: boolean;
  managed_worktrees_count: int32;
  external_worktrees_count: int32;
  active_count: integer;
  archived_count: integer;
  running_chats: integer;
  active_subagents: integer;
  external_active_sessions: integer;
}

model WebArchiveRequest {
  stop_active?: boolean;
}

model WebProjectRestoreRequest {
  /** When set, restore only these archived tasks in the project. Omit to restore all. */
  task_ids?: string[];
}

model WebLifecycleNotFound {
  @statusCode status: 404;
  @body detail: WebCommandError;
}

model WebLifecycleFailure {
  @statusCode status: 500;
  @body detail: WebCommandError;
}

model WebArchiveConflict {
  @statusCode status: 409;
  @body detail: WebActiveWorkConflict;
}

model WebRestoreConflict {
  @statusCode status: 409;
  @body detail: WebCommandError;
}

@post
@route("/api/v1/web/tasks/{id}/archive")
@operationId("ArchiveTask")
@tag("web")
op archiveTask(@path id: string, @body input: WebArchiveRequest):
  WebTaskLifecycleResult | WebLifecycleNotFound | WebArchiveConflict | WebLifecycleFailure;

@post
@route("/api/v1/web/tasks/{id}/restore")
@operationId("RestoreTask")
@tag("web")
op restoreTask(@path id: string):
  WebTaskLifecycleResult | WebLifecycleNotFound | WebRestoreConflict | WebLifecycleFailure;

@get
@route("/api/v1/web/projects/{projectKey}/summary")
@operationId("GetProjectSummary")
@tag("web")
op getProjectSummary(@path projectKey: string): WebProjectSummary | WebLifecycleNotFound | WebLifecycleFailure;

@post
@route("/api/v1/web/projects/{projectKey}/archive")
@operationId("ArchiveProject")
@tag("web")
op archiveProject(@path projectKey: string, @body input: WebArchiveRequest):
  WebTaskLifecycleResult | WebLifecycleNotFound | WebArchiveConflict | WebLifecycleFailure;

@post
@route("/api/v1/web/projects/{projectKey}/restore")
@operationId("RestoreProject")
@tag("web")
op restoreProject(@path projectKey: string, @body input: WebProjectRestoreRequest):
  WebTaskLifecycleResult | WebLifecycleNotFound | WebRestoreConflict | WebLifecycleFailure;

@delete
@route("/api/v1/web/tasks/{id}")
@operationId("DeleteTask")
@tag("web")
op deleteTask(@path id: string, @query stop_active?: boolean):
  WebTaskDeleteResult | WebLifecycleNotFound | WebArchiveConflict | WebLifecycleFailure;

@delete
@route("/api/v1/web/projects/{projectKey}")
@operationId("DeleteProject")
@tag("web")
op deleteProject(
  @path projectKey: string,
  @doc("For scope=all, reject deletion if the project contains any task history.")
  @query require_empty?: boolean,
  @doc("Delete all project tasks by default, or select only archived tasks.")
  @query scope?: "all" | "archived",
  @query stop_active?: boolean,
): WebTaskDeleteResult | WebLifecycleNotFound | WebLifecycleFailure
  | { @statusCode status: 409; @body detail: WebActiveWorkConflict | WebWorkspaceError; }
  | { @statusCode status: 400; @body detail: WebCommandError; };

@delete
@route("/api/v1/web/archive")
@operationId("EmptyArchive")
@tag("web")
op emptyArchive(
  /** Scope archive deletion to projects matching any listed group ID or ungrouped. */
  @query(#{explode: true}) group?: string[],
  /** Snapshot fingerprint verified before deletion (required with group filter, optional for global Archive). */
  @query scope_fingerprint?: string,
): WebTaskDeleteResult
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | WebRestoreConflict
  | WebLifecycleFailure;

/** Checkout freshness and unread attention on the task activity sequence. */
model WebTaskOutcome {
  id: string;
  project_key: string;
  group_ids?: string[];
  @doc("Latest subtree settlement or workflow exit; zero if none.")
  cursor: int64;
  @doc("Latest event requiring operator attention; zero if none.")
  attention_cursor: int64;
  @doc("Latest failure requiring operator attention; omitted if none.")
  failure_cursor?: int64;
  @doc("Latest terminal alert for tab and sound notifications: stopped managed root completion or failure (excluding manual stop), or external root workflow exit or delegated failure; omitted if none.")
  alert_cursor?: int64;
}

model WebTaskOutcomesResponse {
  /** Opaque continuity cut to pass when opening a live stream. */
  outcomes_cut: string;
  outcomes: WebTaskOutcome[];
}

model WebDirectoryEntry {
  name: string;
  path: string;
  is_git: boolean;
  already_added?: boolean;
}

model WebDirectoryListing {
  path: string;
  parent_path?: string;
  is_root: boolean;
  home_path: string;
  entries: WebDirectoryEntry[];
}

/** Selectable workflow with its identifier and human-readable description. */
model WebWorkflowOption {
  id: string;
  description: string;
}

/** Probe-free workflow list for choosing or replacing a chat workflow. */
model WebWorkflowOptions {
  revision: string;
  workflows: WebWorkflowOption[];
}

/** Launch metadata and cached model inventory for one managed orchestrator configuration. */
model WebLaunchOrchestrator {
  name: string;
  models: WebModelChoice[];
  default_selection?: WebSelection;
  configured_selection?: WebSelection;
  can_refresh_models: boolean;
  catalog_updated_at?: utcDateTime;
}

/** Revision-fenced request to refresh one orchestrator's cached model catalog. */
model WebRefreshOrchestratorRequest {
  revision: string;
}

/** Reason a definitely-unsent prompt was returned to the paused queue before dispatch. */
model WebHoldNotice {
  kind: "selection" | "image_limit";
  reason: string;
  selection?: WebSelection;
  item_id: int64;
}

model WebLaunchOptions {
  configurations: string[];
  revision: string;
  directories: string[];
  workflows: string[];
  orchestrators?: WebLaunchOrchestrator[];
  workflow_options?: WebWorkflowOption[];
}

model WebWorkspace {
  cwd: string;
  worktree_id?: string;
  configuration: string;
  revision: string;
}

model WebResolution extends WebWorkspace {
  physical_cwd: string;
  workflows: string[];
  workflow_options?: WebWorkflowOption[];
}

model WebIntent {
  operation_id: string;
}

model WebCreateTask extends WebWorkspace {
  operation_id: string;
  physical_cwd: string;
  workflow?: string;
  `model`?: string;
  thinking?: string;
}

model WebTitle extends WebIntent {
  title: string;
}

/** Selection of a prompt-bound entry in one session snapshot. */
model WebPromptBinding {
  token: string;
  kind: "prompt_bound";
  epoch: int64;
  capability_revision: int64;
}

model WebQueuedMessage extends WebIntent {
  binding?: WebPromptBinding;
  text: string;
}

model WebMessage extends WebQueuedMessage {
  /** Supplying a target requests Steer, never a new turn. */
  steer_attempt?: int64;
  /** Advertised command name including the slash. Mutually exclusive with steer_attempt. */
  command?: string;
  /** Required with capability_revision for commands and Steer. */
  epoch?: int64;
  capability_revision?: int64;
}

model WebEditMessage extends WebQueuedMessage {
  edit_owner: string;
  /** Final order: an existing part ID of this item or "" for the next uploaded file. [] removes all. */
  image_ids: string[];
  revision: int64;
}

model WebPauseQueue extends WebIntent {
  edit_owner: string;
  item_id: int64;
  /** Revision of the pending item, not the queue. */
  revision: int64;
}

model WebResumeQueue extends WebIntent {
  revision: int64;
}

/** Request native context compaction against the observed capability snapshot. */
model WebCompact extends WebIntent {
  epoch: int64;
  capability_revision: int64;
}

model WebSettings extends WebIntent {
  epoch: int64;
  capability_revision: int64;
  revision: int64;
  `model`: string;
  thinking: string;
}

model WebWorkflowChoice extends WebIntent {
  workflow: string;
  catalog_revision: string;
  /** Both fields are required to confirm replacement. */
  run_id?: string;
  revision?: int64;
}

model WebImage {
  id: string;
  media_type: string;
  size: int64;
  width: int32;
  height: int32;
}

/** Present when images are supported for this operation. Omitted fields mean the tool publishes no such limit. */
model WebImageLimits {
  max_per_message?: int32;
  max_per_request?: int32;
}

model WebPendingMessage {
  operation_id: string;
  accepted_at?: utcDateTime;
  binding?: WebPromptBinding;
  images: WebImage[];
  id: int64;
  revision: int64;
  text: string;
}

model WebModelChoice {
  `model`: string;
  thinking: string[];
  images: boolean;
  model_only?: boolean;
}

model WebSelection {
  `model`: string;
  thinking: string;
}

model WebNativeCommand {
  description: string;
  kind: "standalone" | "prompt_bound";
  name: string;
  source: string;
}

model WebSteeringItem {
  operation_id: string;
  attempt_id: int64;
  admission_cursor: int64;
  accepted_at?: utcDateTime;
  edit_revision: int64;
  edit_owner?: string;
  text: string;
  images: WebImage[];
  binding?: WebPromptBinding;
  sending: boolean;
  can_edit: boolean;
  can_withdraw: boolean;
  exception?: WebOutgoingException;
}

model WebSteeringPage {
  items: WebSteeringItem[];
  steering_total: int64;
  steering_revision: int64;
  has_more: boolean;
}

model WebControls {
  edit_item_id?: int64;
  steering: WebSteeringItem[];
  steering_total: int64;
  has_more_steering: boolean;
  steering_revision: int64;
  /** Available for ordinary input on the desired (otherwise effective) model. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  images?: WebImageLimits;
  /** Steering uses the active model, independent of pending settings. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  steer_images?: WebImageLimits;
  queue: WebPendingMessage[];
  queue_revision: int64;
  paused: boolean;
  editing?: boolean;
  overflow?: string;
  can_resume: boolean;
  can_queue: boolean;
  can_steer: boolean;
  steer: boolean;
  /** Whether the native session supports manual compaction. */
  compact: boolean;
  /** Whether a new compaction can be admitted now. */
  can_compact: boolean;
  /** True while compaction occupies the ready handle. */
  compacting?: boolean;
  can_select_workflow: boolean;
  capability_revision: int64;
  models: WebModelChoice[];
  commands: WebNativeCommand[];
  effective?: WebSelection;
  desired?: WebSelection;
  pending: boolean;
  settings_revision: int64;
  active_operation?: string;
  can_refresh_models?: boolean;
  can_edit_settings?: boolean;
  provisional?: boolean;
  configured_selection?: WebSelection;
  hold?: WebHoldNotice;
}

/** Admission is not evidence that an assistant accepted input. */
model WebReceipt extends WebIntent {
  admission_cursor?: int64;
  placement_cursor?: int64;
  accepted_at?: utcDateTime;
  binding?: WebPromptBinding;
  edit_revision?: int64;
  queue_revision?: int64;
  members?: WebStopMember[];
  images?: WebImage[];
  task_id: string;
  kind: string;
  epoch: int64;
  attempt_id?: int64;
  disposition: string;
  /** Native delivery of an ordinary Send or resumed item, independent of its final result. */
  delivery?: string;
  error?: string;
  item_id?: int64;
  revision?: int64;
  run_id?: string;
  text?: string;
}

model WebStopMember {
  id: string;
  name: string;
  attempt_id: int64;
  disposition: string;
  stopped_by?: string;
  error?: string;
  retained: boolean;
}

model WebStopScope {
  name: string;
  available: boolean;
  descendants: int32;
  scope_token: string;
  stopping: boolean;
  operations: string[];
}

model WebStop extends WebIntent {
  task_id: string;
  session_id?: string;
  scope_token: string;
}

@get
@route("/api/v1/web/tasks/{id}/stop-scope")
@operationId("GetStopScope")
@tag("web")
op getStopScope(@path id: string, @query session_id?: string): WebStopScope
  | { @statusCode status: 404; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/stops")
@operationId("StopWork")
@tag("web")
op stopWork(@body input: WebStop): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebStopConflict; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

model WebStopConflict extends WebCommandError {
  scope?: WebStopScope;
}

/** Most recent context footprint, not cumulative billing usage. used_tokens is omitted after compaction until the backend reports a fresh count. */
model WebContextUsage {
  used_tokens?: int64;
  limit_tokens: int64;
}

/** Cumulative backend-reported session spend and its currency or unit. */
model WebSessionCost {
  amount: float64;
  currency: string;
}

/** Cumulative backend-reported token usage and cost. Absent fields are unreported rather than zero. */
model WebSessionUsage {
  total_tokens?: int64;
  input_tokens?: int64;
  output_tokens?: int64;
  cached_input_tokens?: int64;
  cost?: WebSessionCost;
}

model WebChat {
  context_usage?: WebContextUsage;
  /** Cumulative backend-reported token usage and cost when available. */
  usage?: WebSessionUsage;
  /** Ephemeral startup progress detail while status is starting. */
  startup_status?: string;
  stopped_by?: string;
  stopping?: boolean;
  controls?: WebControls;
  status: string;
  epoch: int64;
  revision: int64;
  attempt_id?: int64;
  delivery?: string;
  outcome?: WebSessionOutcome;
  error?: string;
  can_send: boolean;
  can_open: boolean;
  launch_failed?: boolean;
}

/** Stable item coordinates within a managed attempt. A full update replaces prior deltas. */
model WebChatItem {
  file_links?: TranscriptFileLink[];
  tool_arg_links?: Record<TranscriptFileLink[]>;
  /** Single-line collapsed preview, bounded by the server. */
  tool_preview?: string;
  /** Whether opening this tool requires its logical detail. */
  tool_payload_deferred?: boolean;
  /** First fact of a keyed tool when its invocation is outside the page. */
  tool_anchor_cursor?: int64;
  tool_id?: string;
  tool_subject?: string;
  @extension("x-go-type-skip-optional-pointer", true)
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  tool_args?: Record<unknown>;
  tool_failed?: boolean;
  /** This observation marks a tool invocation as running in the background. */
  tool_background?: boolean;
  nested_tools?: NestedTool[];
  images?: WebImage[];
  attempt_id: int64;
  /** Stable identity of the original direct or queued instruction. */
  message_id?: int64;
  item_id: string;
  /** Native item in this attempt whose answer was interrupted, not the terminal row's identity. */
  interrupted_answer_id?: string;
  text?: string;
  delivery?: string;
  delta?: boolean;
  call_id?: string;
  tool?: string;
  tool_server?: string;
  target_id?: string;
  error?: string;
}

model WebCommandError {
  error: string;
  field?: string;
  recovery: string;
  current?: WebChat;
}

@get
@route("/api/v1/web/directories")
@operationId("ListDirectories")
@tag("web")
op listDirectories(
  @doc("Absolute host directory. Omit or leave blank for the daemon user's home directory.")
  @query path?: string,
  @query show_hidden?: boolean = false,
  @query check_projects?: boolean,
): WebDirectoryListing
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@get
@route("/api/v1/web/launch-options")
@operationId("GetLaunchOptions")
@tag("web")
op getLaunchOptions(): WebLaunchOptions
  | { @statusCode status: 500; @body detail: WebCommandError; };

@get
@route("/api/v1/web/workflow-options")
@operationId("GetWorkflowOptions")
@tag("web")
op getWorkflowOptions(): WebWorkflowOptions
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/orchestrators/{configuration}/models/refresh")
@operationId("RefreshOrchestratorModels")
@tag("web")
op refreshOrchestratorModels(
  @path configuration: string,
  @body input: WebRefreshOrchestratorRequest,
): WebLaunchOrchestrator
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 404; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError; }
  | { @statusCode status: 502; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/workspace-resolution")
@operationId("ResolveWorkspace")
@tag("web")
op resolveWorkspace(@body input: WebWorkspace): WebResolution
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks")
@operationId("CreateTask")
@tag("web")
op createTask(@body input: WebCreateTask): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@patch
@route("/api/v1/web/tasks/{id}")
@operationId("RenameTask")
@tag("web")
op renameTask(@path id: string, @body input: WebTitle): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/open")
@operationId("OpenTask")
@tag("web")
op openTask(@path id: string, @body input: WebIntent): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

/** Send JSON metadata first, then one images field per image in display order. */
model WebUpload<T> {
  metadata: HttpPart<T>;
  images?: HttpPart<bytes>[];
}

@get
@route("/api/v1/web/tasks/{id}/images/{part}")
@operationId("GetMessageImage")
@tag("web")
op getMessageImage(@path id: string, @path part: string):
  {
    @statusCode status: 200;
    @header contentType: string;
    @header("X-Content-Type-Options") contentTypeOptions: string;
    @header("Content-Security-Policy") contentSecurityPolicy: string;
    @body image: bytes;
  }
  | { @statusCode status: 404; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/messages")
@operationId("SendMessage")
@tag("web")
op sendMessage(@path id: string, @multipartBody input: WebUpload<WebMessage>): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/queue")
@operationId("QueueMessage")
@tag("web")
op queueMessage(@path id: string, @multipartBody input: WebUpload<WebQueuedMessage>): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@patch
@route("/api/v1/web/tasks/{id}/queue/{item}")
@operationId("EditQueuedMessage")
@tag("web")
op editQueuedMessage(@path id: string, @path item: int64, @multipartBody input: WebUpload<WebEditMessage>): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@delete
@route("/api/v1/web/tasks/{id}/queue/{item}")
@operationId("WithdrawMessage")
@tag("web")
op withdrawMessage(@path id: string, @path item: int64, @query operation_id: string, @query revision: int64): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/queue/pause")
@operationId("PauseQueue")
@tag("web")
op pauseQueue(@path id: string, @body input: WebPauseQueue): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/queue/cancel-edit")
@operationId("CancelEdit")
@tag("web")
op cancelEdit(@path id: string, @body input: WebPauseQueue): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/queue/resume")
@operationId("ResumeQueue")
@tag("web")
op resumeQueue(@path id: string, @body input: WebResumeQueue): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/compact")
@operationId("CompactTask")
@tag("web")
op compactTask(@path id: string, @body input: WebCompact): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@patch
@route("/api/v1/web/tasks/{id}/settings")
@operationId("ChangeSettings")
@tag("web")
op changeSettings(@path id: string, @body input: WebSettings): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/models/refresh")
@operationId("RefreshTaskModels")
@tag("web")
op refreshTaskModels(@path id: string): WebChat
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 404; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError; }
  | { @statusCode status: 502; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/workflow")
@operationId("SelectWorkflow")
@tag("web")
op selectWorkflow(@path id: string, @body input: WebWorkflowChoice): { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@get
@route("/api/v1/web/operations/{operationId}")
@operationId("GetOperation")
@tag("web")
op getOperation(@path operationId: string): WebReceipt
  | { @statusCode status: 404; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

/** One requested target. Only returned results have an outcome. */
model WebActionTarget {
  local_id: string;
  session_id?: string;
  attempt?: int64;
  outcome?: WebSessionOutcome;
  stopped_by?: string;
  diagnostic?: string;
  /** True when the wait found no running task or unread result. */
  inactive?: boolean;
  /** Historical answer of a completed wait target, available in session history only. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  response?: string;
}

/** Verified invocation. Replace by id on later stream phases; order by invoked. */
model WebAction {
  id: string;
  owner: string;
  tool: "subagent_start" | "subagent_send" | "subagent_stop" | "subagent_wait";
  caller_session_id?: string;
  caller_attempt?: int64;
  caller_prompt?: int64;
  invoked: int64;
  invoked_at: utcDateTime;
  effect?: int64;
  returned?: int64;
  /** When the action returned, if its return is visible at this cursor. */
  returned_at?: utcDateTime;
  target_id?: string;
  target_attempt?: int64;
  target_prompt?: int64;
  target_seq?: int64;
  target_cursor?: int64;
  targets: WebActionTarget[];
  timeout_seconds: float64;
  timed_out?: boolean;
  /** True when the caller canceled the call without a failure. */
  canceled?: boolean;
  diagnostic?: string;
}

/** Terminal execution facts for an immediate child of the timeline owner. */
model WebChildSettlement {
  session_id: string;
  agent: string;
  description: string;
  prompt_number: int64;
  outcome: WebSessionOutcome;
  stopped_by?: string;
  /** Final text response when present, including an explicit empty response. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  response?: string;
  /** Original error or diagnostic when present. */
  error?: string;
}

union WebOutgoingOrigin {
  ordinary: "ordinary",
  steer: "steer",
}

model WebOutgoingException {
  status: "not_delivered" | "canceled" | "uncertain";
  diagnostic: string;
}

model WebOutgoing {
  origin: WebOutgoingOrigin;
  operation_id: string;
  attempt_id: int64;
  item_id: string;
  message_id?: int64;
  @doc("Queue revision committed when this attempt claimed the message. Omitted for direct sends, corrections, and legacy placements without a recorded claim revision.")
  queue_revision?: int64;
  text: string;
  images: WebImage[];
  file_links: TranscriptFileLink[];
  accepted_at?: utcDateTime;
  pending_delivery?: boolean;
  exception?: WebOutgoingException;
}

model WebOutgoingChange {
  origin: WebOutgoingOrigin;
  attempt_id: int64;
  operation_id?: string;
  target_cursor?: int64;
  queue_revision?: int64;
  returned?: boolean;
  exception?: WebOutgoingException;
}

model WebTaskActivity {
  outgoing?: WebOutgoing;
  outgoing_change?: WebOutgoingChange;
  /** Whether this live root-text fact can advance unread attention. Omitted from history. */
  attention_eligible?: boolean;
  action?: WebAction;
  child_settlement?: WebChildSettlement;
  seq?: int64;
  stopped_by?: string;
  chat?: WebChatItem;
  cursor: int64;
  /** Last source fact of a folded multi-delta history item. */
  end_cursor?: int64;
  /** When the activity occurred, or when the call began for a paired tool result. */
  created_at: utcDateTime;
  /** When a tool result arrived, if its call start is known. */
  completed_at?: utcDateTime;
  kind: string;
  session_id?: string;
  prompt_number?: int64;
  outcome?: WebSessionOutcome;
  workflow?: WorkflowEvent;
  workflow_call?: WorkflowCall;
  subagent?: TranscriptSubagentCall;
  /** Server-side visibility decision; hidden items retain their cursor for pagination. */
  hidden?: boolean;
}

/** Source cursor positions for a committed history window, independent of visible item counts. */
model HistoryWindowPosition {
  /** Eligible source cursors before the window. */
  @minValue(0) count_before: int64;
  /** Eligible source cursors covered by the window, including hidden facts. */
  @minValue(0) count_within: int64;
  /** Eligible source cursors after the window. */
  @minValue(0) count_after: int64;
  /** Zero-based source rank for each returned activity, in activity order. */
  history_indices: int64[];
}

model WebTaskResponse {
  /** Attempt proven safely returned at the requested before boundary. */
  returned_attempt_id?: int64;
  ...HistoryWindowPosition;
  /** Metadata digest to pass with the committed cursor when opening a task stream. */
  metadata_digest: string;
  /** First fact of the folded item containing the requested around_cursor. */
  resolved_anchor_cursor?: int64;
  chat?: WebChat;
  task: WebTask;
  /** Committed high-water mark, independent of the requested timeline page. */
  cursor: int64;
  sessions: WebSessionSummary[];
  workflows: WebTaskWorkflow[];
  /** Chronological slice of complete logical items, newest page by default. */
  timeline: WebTaskActivity[];
  has_before: boolean;
  has_after: boolean;
}

@get
@route("/api/v1/web/tasks")
@operationId("GetTasks")
@tag("web")
op getTasks(
  @query archived?: boolean,
  /** Order of project groups. Defaults to latest_chat. */
  @query project_sort?: WebProjectSort,
  @query project?: string,
  /** Match projects in any listed group ID or include unassigned projects with the token ungrouped. */
  @query(#{explode: true}) group?: string[],
  @query q?: string,
  /** Select which project and chat fields active text search inspects. Defaults to all. */
  @query search_mode?: WebTaskSearchMode,
  /** Within-project order in the active view. Defaults to created. */
  @query task_sort?: WebTaskSort,
  /** Put parked work last when sorting active tasks by creation. Defaults to false. */
  @query parked_last?: boolean,
  /** Match any listed work-stage ID or include unstaged tasks with the token none. */
  @query(#{explode: true}) stage?: string[],
  @query @minValue(1) @maxValue(200) limit?: integer,
  @query @minValue(0) offset?: integer,
): WebTasksResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** Canonical work-stage board columns. */
@extension("x-enum-varnames", #["WebWorkStageCategoryResearch", "WebWorkStageCategoryActive", "WebWorkStageCategoryWaiting", "WebWorkStageCategoryOnHold"])
enum WebWorkStageCategory {
  research,
  active,
  waiting,
  on_hold,
}

/** Within-project task order. */
@extension("x-enum-varnames", #["WebTaskSortCreated", "WebTaskSortStage"])
enum WebTaskSort {
  created,
  stage,
}

/** Catalog metadata attached to a task. */
model WebTaskWorkStage {
  id: string;
  name: string;
  category: WebWorkStageCategory;
  sort_order: integer;
}

/** Catalog metadata and usage across visible task roots. */
model WebWorkStage extends WebTaskWorkStage {
  active_task_count: integer;
  archived_task_count: integer;
}

/** Catalog ordered by category and position. */
model WebWorkStagesResponse {
  stages: WebWorkStage[];
}

/** A new stage, appended to its category. */
model WebCreateWorkStage {
  name: string;
  category: WebWorkStageCategory;
}

/** Changes to a stage; at least one field is required. */
model WebUpdateWorkStage {
  name?: string;
  category?: WebWorkStageCategory;
}

/** A complete ordered permutation of a category's current stage IDs. */
model WebReorderWorkStages {
  category: WebWorkStageCategory;
  stage_ids: string[];
}

/** Stage removed and the number of visible task assignments cleared. */
model WebWorkStageDeleteResult {
  deleted_id: string;
  cleared_count: integer;
}

/** Assignment of a stage; omit stage_id or send an empty string to clear it. */
model WebSetTaskWorkStage {
  stage_id?: string;
}

/** The resulting task assignment. */
model WebTaskWorkStageResult {
  task_id: string;
  work_stage?: WebTaskWorkStage;
}

/** Counts before hiding or slicing any board cells. */
model WebBoardCategoryCounts {
  research: integer;
  active: integer;
  waiting: integer;
  on_hold: integer;
  unstaged: integer;
}

/** Bounded slice of a project's tasks in one category. */
model WebBoardCell {
  tasks: WebTask[];
  total: integer;
  has_more: boolean;
}

/** A project and its category cells. */
model WebBoardLane {
  project: WebTaskProject;
  counts: WebBoardCategoryCounts;
  unstaged?: WebBoardCell;
  research: WebBoardCell;
  active: WebBoardCell;
  waiting: WebBoardCell;
  on_hold: WebBoardCell;
}

/** Bounded overview of matching active tasks grouped by project and category. */
model WebBoardResponse {
  home_path?: string;
  counts: WebBoardCategoryCounts;
  projects: WebTaskProject[];
  lanes: WebBoardLane[];
  total_lanes: integer;
  has_more_lanes: boolean;
}

/** Orientation used to display subscription quota. */
enum WebQuotaDisplayMode { remaining, used }

/** A measurement for one quota window. */
model WebQuotaWindow {
  /** Stable window identifier within its group (for example, 5h or weekly). */
  key: string;
  /** Short human-readable window label shown in strips and rows. */
  label: string;
  /** Window duration in seconds when reported by the provider. */
  duration_seconds?: int64;
  /** Remaining capacity percentage from 0 to 100. */
  @minValue(0) @maxValue(100) remaining_percent: int32;
  /** RFC3339 timestamp when this window resets, when known. */
  reset_at?: string;
}

/** A group of windows sharing a provider quota bucket. */
model WebQuotaGroup {
  /** Display name for the quota bucket or model family. */
  name: string;
  /** Optional provider description for the bucket. */
  description?: string;
  /** Normalized windows belonging to this group. */
  windows: WebQuotaWindow[];
}

/** Optional subscription credits without an implied currency. */
model WebQuotaCredits {
  /** Whether the subscription reports unlimited credits. */
  unlimited: boolean;
  /** Formatted remaining credit balance as reported by the provider. */
  balance?: string;
}

/** A subscription summary with optional detail. */
model WebQuotaSubscription {
  /** Stable subscription identifier derived from provider and effective CLI state. */
  id: string;
  /** Full subscription display name shown in detail views and Settings. */
  name: string;
  /** Compact subscription label used in the TopBar strip. */
  short_name: string;
  /** Whether this subscription is enabled for display and automatic probing. */
  enabled: boolean;
  /** Subscription plan label when reported by the provider. */
  plan?: string;
  /** RFC3339 timestamp of the last successful measurement for this subscription. */
  updated_at?: string;
  /** Whether the latest probe failed and cached data (if any) is stale. */
  has_error: boolean;
  /** At most two representative windows projected for the TopBar strip. */
  summary_windows: WebQuotaWindow[];
  /** Present only when detail is requested and credits were reported. */
  credits?: WebQuotaCredits;
  /** Present only when detail is requested and a probe failed. */
  error?: string;
  /** Present only when detail is requested. */
  groups?: WebQuotaGroup[];
}

/** Cached quota and display preferences for the Workbench. */
model WebQuotaResponse {
  /** Active display orientation shared across Workbench views. */
  display_mode: WebQuotaDisplayMode;
  /** Oldest last-success RFC3339 timestamp across enabled subscriptions with data. */
  updated_at?: string;
  /** Whether at least one enabled subscription currently has a probe in flight. */
  refreshing: boolean;
  /** Complete persisted disabled subscription ID list, including IDs absent from current config. */
  disabled_subscriptions: string[];
  /** Discovered subscriptions in stable display order. */
  subscriptions: WebQuotaSubscription[];
}

@get
@route("/api/v1/web/quota")
@operationId("GetWebQuota")
@tag("web")
op getWebQuota(@query detail?: boolean = false):
  WebQuotaResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@post
@route("/api/v1/web/quota/refresh")
@operationId("RefreshWebQuota")
@tag("web")
op refreshWebQuota():
  { @statusCode status: 202; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

enum WebSettingSource { `default`, global, project }
enum WebSettingValueKind { string, bool, string_list }

/** A typed preference. Exactly the value arm matching kind must be supplied. */
model WebSettingValue {
  kind: WebSettingValueKind;
  string_value?: string;
  bool_value?: boolean;
  string_list_value?: string[];
}

/** A preference as resolved for the requested scope. */
model WebResolvedSettingField {
  key: string;
  kind: WebSettingValueKind;
  value: WebSettingValue;
  source: WebSettingSource;
  explicit: boolean;
  inherited_value: WebSettingValue;
  default_value: WebSettingValue;
  allow_project_override: boolean;
  allow_empty: boolean;
}

/** Shared preferences. In chat.suggestion, enabled, backend, model, thinking and interval_seconds are global; only prompt allows a project override. */
model WebResolvedSettingsNamespace {
  `namespace`: string;
  scope: "global" | "project";
  project_key?: string;
  fields: WebResolvedSettingField[];
}

model WebSettingsListResponse {
  namespaces: WebResolvedSettingsNamespace[];
}

/** Sets or resets individual fields atomically. */
model WebSettingsPatchRequest {
  values?: Record<WebSettingValue>;
  reset?: string[];
}

model WebSettingFieldError {
  field: string;
  message: string;
}

model WebSettingsValidationError {
  error: string;
  code: "validation_failed";
  field_errors: WebSettingFieldError[];
}

model WebSettingsError {
  error: string;
  code: "unknown_namespace" | "project_not_found" | "project_deleting";
}

alias WebSettingsInvalid = { @statusCode status: 400; @body detail: WebSettingsValidationError; };
alias WebSettingsNotFound = { @statusCode status: 404; @body detail: WebSettingsError; };
alias WebSettingsConflict = { @statusCode status: 409; @body detail: WebSettingsError; };

@get
@route("/api/v1/web/settings")
@operationId("GetWebSettings")
@tag("web")
op getWebSettings(@query `namespace`?: string): WebSettingsListResponse | WebSettingsNotFound;

@patch
@route("/api/v1/web/settings/{namespace}")
@operationId("PatchWebSettings")
@tag("web")
op patchWebSettings(@path `namespace`: string, @body patch: WebSettingsPatchRequest):
  WebResolvedSettingsNamespace | WebSettingsInvalid | WebSettingsNotFound;

@delete
@route("/api/v1/web/settings/{namespace}")
@operationId("DeleteWebSettings")
@tag("web")
op deleteWebSettings(@path `namespace`: string): WebResolvedSettingsNamespace | WebSettingsNotFound;

@get
@route("/api/v1/web/projects/{projectKey}/settings")
@operationId("GetWebProjectSettings")
@tag("web")
op getWebProjectSettings(@path projectKey: string, @query `namespace`?: string):
  WebSettingsListResponse | WebSettingsNotFound;

@patch
@route("/api/v1/web/projects/{projectKey}/settings/{namespace}")
@operationId("PatchWebProjectSettings")
@tag("web")
op patchWebProjectSettings(@path projectKey: string, @path `namespace`: string, @body patch: WebSettingsPatchRequest):
  WebResolvedSettingsNamespace | WebSettingsInvalid | WebSettingsNotFound | WebSettingsConflict;

@delete
@route("/api/v1/web/projects/{projectKey}/settings/{namespace}")
@operationId("DeleteWebProjectSettings")
@tag("web")
op deleteWebProjectSettings(@path projectKey: string, @path `namespace`: string):
  WebResolvedSettingsNamespace | WebSettingsNotFound | WebSettingsConflict;

@get
@route("/api/v1/web/work-stages")
@operationId("GetWorkStages")
@tag("web")
op getWorkStages(): WebWorkStagesResponse
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@post
@route("/api/v1/web/work-stages")
@operationId("CreateWorkStage")
@tag("web")
op createWorkStage(@body stage: WebCreateWorkStage): { @statusCode status: 201; @body stage: WebWorkStage; }
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@patch
@route("/api/v1/web/work-stages/{id}")
@operationId("UpdateWorkStage")
@tag("web")
op updateWorkStage(@path id: string, @body stage: WebUpdateWorkStage): WebWorkStage
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@put
@route("/api/v1/web/work-stages/order")
@operationId("ReorderWorkStages")
@tag("web")
op reorderWorkStages(@body order: WebReorderWorkStages): WebWorkStagesResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@delete
@route("/api/v1/web/work-stages/{id}")
@operationId("DeleteWorkStage")
@tag("web")
op deleteWorkStage(@path id: string): WebWorkStageDeleteResult
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@put
@route("/api/v1/web/tasks/{id}/work-stage")
@operationId("SetTaskWorkStage")
@tag("web")
op setTaskWorkStage(@path id: string, @body stage: WebSetTaskWorkStage): WebTaskWorkStageResult
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/board")
@operationId("GetBoard")
@tag("web")
op getBoard(
  @query q?: string,
  @query project?: string,
  /** Match projects in any listed group ID or include unassigned projects with the token ungrouped. */
  @query(#{explode: true}) group?: string[],
  @query project_sort?: WebProjectSort,
  /** Include the unstaged cell and unstaged-only lanes. Defaults to true. */
  @query include_unstaged?: boolean,
  /** Defaults to 20 across all projects or 100 when focused on a project. */
  @query @minValue(1) @maxValue(200) cell_limit?: integer,
  /** Defaults to 30. */
  @query @minValue(1) @maxValue(200) lane_limit?: integer,
  @query @minValue(0) lane_offset?: integer,
): WebBoardResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/tasks/outcomes")
@operationId("GetTaskOutcomes")
@tag("web")
@doc("Unfiltered marks for non-archived tasks with a recorded settlement, workflow exit, or qualifying reply.")
op getTaskOutcomes(): WebTaskOutcomesResponse
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/tasks/{id}")
@operationId("GetTask")
@tag("web")
op getTask(
  @path id: string,
  @query @minValue(1) before?: int64,
  @query @minValue(0) after?: int64,
  /** Zero-based source rank, clamped to the last rank; exclusive with before and after. */
  @query @minValue(0) seek?: int64,
  /** Center on a committed cursor; exclusive with before, after, and seek. */
  @query @minValue(1) around_cursor?: int64,
  @query @minValue(1) @maxValue(200) limit?: integer,
): WebTaskResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/tasks/{id}/steering")
@operationId("GetSteering")
@tag("web")
op getSteering(
  @path id: string,
  @query @minValue(0) after_cursor?: int64,
  @query @minValue(1) @maxValue(50) limit?: integer,
): WebSteeringPage
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

model WebSteeringGuard extends WebIntent {
  edit_owner: string;
  expected_revision: int64;
}

model WebSteeringEdit extends WebQueuedMessage {
  edit_owner: string;
  expected_revision: int64;
  /** Final order: an existing part ID of this item or "" for the next uploaded file. */
  image_ids: string[];
}

alias WebSteeringMutation = { @statusCode status: 202; @body receipt: WebReceipt; }
  | { @statusCode status: 400; @body detail: WebCommandError; }
  | { @statusCode status: 409; @body detail: WebCommandError; }
  | { @statusCode status: 500; @body detail: WebCommandError; };

@post
@route("/api/v1/web/tasks/{id}/steering/{operationId}/edit")
@operationId("HoldSteering")
@tag("web")
op holdSteering(@path id: string, @path operationId: string, @body input: WebSteeringGuard): WebSteeringMutation;

@patch
@route("/api/v1/web/tasks/{id}/steering/{operationId}")
@operationId("SaveSteering")
@tag("web")
op saveSteering(@path id: string, @path operationId: string, @multipartBody input: WebUpload<WebSteeringEdit>): WebSteeringMutation;

@post
@route("/api/v1/web/tasks/{id}/steering/{operationId}/cancel-edit")
@operationId("CancelSteeringEdit")
@tag("web")
op cancelSteeringEdit(@path id: string, @path operationId: string, @body input: WebSteeringGuard): WebSteeringMutation;

@delete
@route("/api/v1/web/tasks/{id}/steering/{operationId}")
@operationId("WithdrawSteering")
@tag("web")
op withdrawSteering(@path id: string, @path operationId: string, @query operation_id: string, @query expected_revision: int64): WebSteeringMutation;

/** Complete display payload of a managed tool. */
model WebTaskActivityDetail {
  resolved_cursor: int64;
  kind: string;
  completed_at?: utcDateTime;
  tool_subject?: string;
  /** Canonical history preview, bounded to 200 Unicode code points. */
  tool_preview?: string;
  @extension("x-go-type-skip-optional-pointer", true)
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  tool_args?: Record<unknown>;
  tool_arg_links?: Record<TranscriptFileLink[]>;
  text?: string;
  error?: string;
  tool_failed?: boolean;
  tool_background?: boolean;
  nested_tools?: NestedTool[];
}

@get
@route("/api/v1/web/tasks/{id}/activity/{cursor}")
@operationId("GetTaskActivityDetail")
@tag("web")
op getTaskActivityDetail(
  @path id: string,
  @path @minValue(1) cursor: int64,
): WebTaskActivityDetail
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** File or directory suggestion for the chat composer. */
model WebMentionItem {
  /** Absolute host path used to build the inserted reference. */
  abs_path: string;
  /** Directory prefix to use for navigating to children, when available. */
  nav_path?: string;
  /** Name shown in the suggestion list. */
  name: string;
  /** Optional parent path for context. */
  parent?: string;
  /** Distinguishes files from navigable directories. */
  kind: WebFileEntryKind;
}

/** Bounded composer suggestions anchored to the verified working directory. */
model WebMentions {
  /** Base for relative file references. */
  base_path: string;
  /** Matching file and directory suggestions. */
  items: WebMentionItem[];
  /** Whether suggestions may be incomplete because the scan budget or result cap was reached. */
  truncated: boolean;
}

model WebReviewProblem {
  code: "unknown_task" | "unknown_session" | "unknown_project" | "unknown_worktree" |
    "unknown_directory" | "missing_directory" |
    "git_unavailable" | "not_repository" | "stale" | "protected" | "read_error";
  error: string;
}

model WebReviewWorkspace {
  session_ids?: string[];
  worktree_path?: string;
  physical_cwd: string;
  root?: string;
  branch?: string;
  is_main?: boolean;
  problem?: WebReviewProblem;
}

model WebTaskCheckouts {
  root_branch?: string;
  root_path?: string;
  initial_git_error?: string;
  workspaces: WebReviewWorkspace[];
}

model WebReviewError extends WebReviewProblem {
  initial_git_error?: string;
}

model WebLineCounts {
  added: integer;
  removed: integer;
}

model WebChangeLayer {
  status: string;
  lines?: WebLineCounts;
}

model WebChange {
  path: string;
  original?: string;
  index: WebChangeLayer;
  worktree: WebChangeLayer;
  preview: "text" | "binary" | "oversized" | "conflict" | "submodule" | "inaccessible";
  diagnostic?: string;
}

model WebChanges {
  /** OS username of the daemon, when known. */
  host_user?: string;
  root: string;
  branch?: string;
  unborn: boolean;
  /** Some changes were excluded by host policy. Empty files need not mean clean. */
  restricted: boolean;
  files: WebChange[];
  initial_git_error?: string;
  project_key?: string;
  git_state?: WebGitCheckoutState;
  committed?: WebCommittedChanges;
  recent_commits?: WebGitCommitSummary[];
  selected_commit?: WebGitCommitDetail;
}

/** Concrete comparison layer represented by one bounded diff section. */
@extension("x-enum-varnames", #[
  "WebDiffSectionLayerStaged",
  "WebDiffSectionLayerUnstaged",
  "WebDiffSectionLayerCommitted",
  "WebDiffSectionLayerCommit",
])
enum WebDiffSectionLayer {
  staged,
  unstaged,
  committed,
  commit,
}

/** Authoritative rendering representation for one bounded diff section. */
@extension("x-enum-varnames", #[
  "WebDiffSectionKindText",
  "WebDiffSectionKindMetadata",
  "WebDiffSectionKindUnavailable",
])
enum WebDiffSectionKind {
  text,
  metadata,
  unavailable,
}

/** One bounded layer-exact comparison section returned directly inside WebDiff. */
model WebDiffSection {
  section: WebDiffSectionLayer;
  kind: WebDiffSectionKind;
  editable: boolean;
  old_name?: string;
  new_name?: string;
  /** Bounded UTF-8 before text when kind is text and the before side exists (empty string preserved). */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  old_content?: string;
  /** Bounded UTF-8 after text when kind is text and the after side exists (empty string preserved). */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  new_content?: string;
  /** Lowercase hex SHA-256 of the exact working-tree bytes when editable is true. */
  content_hash?: string;
  /** Companion metadata summary (for example, mode or rename change alongside text changes). */
  metadata_note?: string;
  /** Bounded Git patch fallback when kind is metadata. */
  plain_patch?: string;
  /** Diagnostic explanation when kind is unavailable. */
  diagnostic?: string;
}

model WebDiff {
  file: WebChange;
  sections: WebDiffSection[];
  committed_layer?: WebChangeLayer;
}

/** Request body for conditional atomic working-tree file save from DiffView. */
model WebDiffFileSaveRequest {
  worktree_path?: string;
  /** Expected checkout root from Changes, verified against the live checkout. */
  root: string;
  /** Checkout-relative slash path of an existing regular file to replace. */
  path: string;
  /** Optional task session selector when saving inside a delegated checkout. */
  session_id?: string;
  /** Optional registered worktree selector when saving inside a project checkout. */
  worktree_id?: string;
  /** Complete UTF-8 file contents to write atomically. */
  content: string;
  /** Lowercase hex SHA-256 expected on disk before replacing the file. */
  expected_hash: string;
}

/** Verification metadata returned after an atomic working-tree diff save. */
model WebDiffFileSaveResponse {
  /** Lowercase hex SHA-256 of the exact bytes written to disk. */
  content_hash: string;
  /** Exact byte length written to disk. */
  @minValue(0)
  size: int64;
}

alias WebDiffFileSaveFailure =
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebReviewError | WebFileErrorDetail; }
  | { @statusCode status: 404; @body detail: WebReviewError | WebFileErrorDetail; }
  | { @statusCode status: 409; @body detail: WebFileConflictError | WebReviewError; }
  | { @statusCode status: 413; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 422; @body detail: WebReviewError | WebFileErrorDetail; }
  | { @statusCode status: 500; @body detail: WebReviewError | WebFileErrorDetail; }
  | { @statusCode status: 503; @body detail: WebReviewError; };

alias WebReviewFailure =
  { @statusCode status: 403; @body detail: WebReviewError; }
  | { @statusCode status: 404; @body detail: WebReviewError; }
  | { @statusCode status: 409; @body detail: WebReviewError; }
  | { @statusCode status: 422; @body detail: WebReviewError; }
  | { @statusCode status: 500; @body detail: WebReviewError; }
  | { @statusCode status: 503; @body detail: WebReviewError; };

/** Next user prompt for the latest settled managed turn. */
model WebPromptSuggestionResponse {
  /** Editable text, empty when unavailable. */
  suggestion: string;
  /** Whether generation is still in progress. */
  pending: boolean;
  /** Settled turn identifier, empty when no turn applies. */
  turnId: string;
}

/** Request or poll a suggestion without waiting for generation. */
@post
@route("/api/v1/web/tasks/{id}/prompt-suggestion")
@operationId("requestPromptSuggestion")
@tag("web")
op requestPromptSuggestion(@path id: string): WebPromptSuggestionResponse;

@get
@route("/api/v1/web/tasks/{id}/mentions")
@operationId("GetMentions")
@tag("web")
op getMentions(@path id: string, @query session_id?: string, @query q?: string): WebMentions | WebReviewFailure;

@get
@route("/api/v1/web/tasks/{id}/checkouts")
@operationId("GetTaskCheckouts")
@tag("web")
op getTaskCheckouts(@path id: string): WebTaskCheckouts | WebReviewFailure;

@get
@route("/api/v1/web/tasks/{id}/changes")
@operationId("GetChanges")
@tag("web")
op getChanges(
  @path id: string,
  @query session_id?: string,
  @query worktree_path?: string,
  @query base?: string,
  @query commit?: string,
  /** Apply the background Git read budget. */
  @query automatic?: boolean = false,
): WebChanges | WebReviewFailure | { @statusCode status: 400; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/projects/{projectKey}/changes")
@operationId("GetProjectChanges")
@tag("web")
op getProjectChanges(
  @path projectKey: string,
  @query worktree_id?: string,
  @query worktree_path?: string,
  @query base?: string,
  @query commit?: string,
  /** Apply the background Git read budget. */
  @query automatic?: boolean = false,
): WebChanges | WebReviewFailure | { @statusCode status: 400; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/tasks/{id}/diff")
@operationId("GetDiff")
@tag("web")
op getDiff(
  @path id: string,
  /** Expected root from Changes, not authority to select a checkout. */
  @query root: string,
  @query path: string,
  @query session_id?: string,
  @query worktree_path?: string,
  @query layer?: WebGitDiffLayer,
  @query base?: string,
  @query commit?: string,
  /** Apply the background Git read budget. */
  @query automatic?: boolean = false,
): WebDiff | WebReviewFailure | { @statusCode status: 400; @body detail: ErrorDetail; };

@put
@route("/api/v1/web/tasks/{id}/diff/file")
@operationId("SaveTaskDiffFile")
@tag("web")
@doc("Conditionally and atomically save UTF-8 text to an existing working-tree file in a verified task checkout.")
op saveTaskDiffFile(
  @path id: string,
  @body input: WebDiffFileSaveRequest,
): WebDiffFileSaveResponse | WebDiffFileSaveFailure;

@get
@route("/api/v1/web/projects/{projectKey}/diff")
@operationId("GetProjectDiff")
@tag("web")
op getProjectDiff(
  @path projectKey: string,
  /** Expected root from Changes, not authority to select a checkout. */
  @query root: string,
  @query path: string,
  @query worktree_id?: string,
  @query worktree_path?: string,
  @query layer?: WebGitDiffLayer,
  @query base?: string,
  @query commit?: string,
  /** Apply the background Git read budget. */
  @query automatic?: boolean = false,
): WebDiff | WebReviewFailure | { @statusCode status: 400; @body detail: ErrorDetail; };

@put
@route("/api/v1/web/projects/{projectKey}/diff/file")
@operationId("SaveProjectDiffFile")
@tag("web")
@doc("Conditionally and atomically save UTF-8 text to an existing working-tree file in a verified project checkout.")
op saveProjectDiffFile(
  @path projectKey: string,
  @body input: WebDiffFileSaveRequest,
): WebDiffFileSaveResponse | WebDiffFileSaveFailure;

union WebGitDiffLayer {
  local: "local",
  staged: "staged",
  unstaged: "unstaged",
  committed: "committed",
  commit: "commit",
}

model WebGitCheckoutState {
  head_oid: string;
  branch?: string;
  detached: boolean;
  unborn: boolean;
  index_hash: string;
  upstream?: string;
  upstream_remote?: string;
  upstream_branch?: string;
  upstream_oid?: string;
  upstream_gone: boolean;
  upstream_unknown: boolean;
  remote?: string;
  remotes: string[];
  ahead: int32;
  behind: int32;
  has_conflicts: boolean;
  conflict_files: string[];
  base_ref?: string;
  default_base_ref?: string;
  compare_refs: string[];
  local_branches: string[];
  history_error?: string;
}

model WebCommittedFile {
  path: string;
  old_path?: string;
  status: string;
  added?: integer;
  removed?: integer;
  preview: WebChange.preview;
  diagnostic?: string;
}

model WebCommittedChanges {
  base_ref: string;
  commit_count: int32;
  files: WebCommittedFile[];
}

model WebGitCommitSummary {
  oid: string;
  short_oid: string;
  subject: string;
  author: string;
  committed_at_ms: int64;
}

model WebGitCommitDetail extends WebGitCommitSummary {
  files: WebCommittedFile[];
}

union WebGitErrorCode {
  stale_index: "stale_index",
  branch_changed: "branch_changed",
  nothing_staged: "nothing_staged",
  unresolved_conflicts: "unresolved_conflicts",
  lease_rejected: "lease_rejected",
  diverged: "diverged",
  checkout_conflict: "checkout_conflict",
  invalid_path: "invalid_path",
  invalid_ref: "invalid_ref",
  not_untracked: "not_untracked",
  nothing_to_discard: "nothing_to_discard",
  no_remote: "no_remote",
  detached_head: "detached_head",
  unborn_branch: "unborn_branch",
  no_writing_backend: "no_writing_backend",
  review_not_ready: "review_not_ready",
  duplicate_review: "duplicate_review",
  same_branch: "same_branch",
  unknown_task: "unknown_task",
  unknown_session: "unknown_session",
  unknown_project: "unknown_project",
  unknown_worktree: "unknown_worktree",
  unknown_directory: "unknown_directory",
  missing_directory: "missing_directory",
  not_repository: "not_repository",
  git_unavailable: "git_unavailable",
  protected: "protected",
  stale: "stale",
  command_failed: "command_failed",
}

model WebGitError {
  error: string;
  code: WebGitErrorCode;
}

alias WebGitFailure =
  { @statusCode status: 400; @body detail: WebGitError; } |
  { @statusCode status: 403; @body detail: WebGitError; } |
  { @statusCode status: 404; @body detail: WebGitError; } |
  { @statusCode status: 409; @body detail: WebGitError; } |
  { @statusCode status: 422; @body detail: WebGitError; } |
  { @statusCode status: 500; @body detail: WebGitError; } |
  { @statusCode status: 502; @body detail: WebGitError; } |
  { @statusCode status: 503; @body detail: WebGitError; };

model WebGitCheckoutTarget {
  worktree_path?: string;
  session_id?: string;
  root: string;
}

/** Project Git commands use the checkout selector and the observed root as a precondition. */
model WebProjectGitCheckoutTarget {
  worktree_path?: string;
  worktree_id?: string;
  root: string;
}

alias WebGitPathSelectionFields = {
  paths?: string[];
  all?: boolean;
};

model WebGitPathSelection extends WebGitCheckoutTarget {
  ...WebGitPathSelectionFields;
}

model WebProjectGitPathSelection extends WebProjectGitCheckoutTarget {
  ...WebGitPathSelectionFields;
}

model WebGitActionResult {}

alias WebGitActionSuccess = { @statusCode status: 200; @body result: WebGitActionResult; };

union WebGitPushErrorKind {
  transport: "transport",
  non_fast_forward: "non_fast_forward",
  rejected: "rejected",
  `unknown`: "unknown",
}

union WebGitReviewProvider {
  github: "github",
  gitlab: "gitlab",
  unsupported: "unsupported",
  none: "none",
}

union WebGitReviewCLIStatus {
  ready: "ready",
  missing: "missing",
  unauthenticated: "unauthenticated",
  unsupported_host: "unsupported_host",
  no_remote: "no_remote",
  error: "error",
}

union WebGitReviewLookupStatus {
  found: "found",
  not_found: "not_found",
  unavailable: "unavailable",
  error: "error",
}

union WebGitHostedReviewState {
  open: "open",
  merged: "merged",
}

model WebGitHostedReview {
  number: int32;
  title: string;
  url: string;
  draft: boolean;
  state: WebGitHostedReviewState;
}

model WebGitReviewStatus {
  provider: WebGitReviewProvider;
  host?: string;
  repo?: string;
  remote?: string;
  cli_name?: string;
  cli_status: WebGitReviewCLIStatus;
  cli_reason?: string;
  source_branch: string;
  target_branch: string;
  source_tip_oid?: string;
  target_tip_oid?: string;
  source_published: boolean;
  source_ahead: int32;
  source_behind: int32;
  same_branch: boolean;
  commit_count: int32;
  lookup_status: WebGitReviewLookupStatus;
  lookup_error?: string;
  existing?: WebGitHostedReview;
  source_branches: string[];
  target_branches: string[];
}

model WebWritingBackend {
  name: string;
  available: boolean;
  diagnostic?: string;
}

model WebWritingBackendsResponse {
  backends: WebWritingBackend[];
}

alias WebGitReviewPairFields = {
  remote?: string;
  source_branch: string;
  target_branch: string;
};

model WebGitReviewPair extends WebGitCheckoutTarget {
  ...WebGitReviewPairFields;
}

model WebProjectGitReviewPair extends WebProjectGitCheckoutTarget {
  ...WebGitReviewPairFields;
}

@post
@route("/api/v1/web/tasks/{id}/git/stage")
@operationId("GitStage")
@tag("web")
op gitStage(@path id: string, @body body: WebGitPathSelection): WebGitActionSuccess | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/stage")
@operationId("ProjectGitStage")
@tag("web")
op projectGitStage(@path projectKey: string, @body body: WebProjectGitPathSelection): WebGitActionSuccess | WebGitFailure;

@post
@route("/api/v1/web/tasks/{id}/git/unstage")
@operationId("GitUnstage")
@tag("web")
op gitUnstage(@path id: string, @body body: WebGitPathSelection): WebGitActionSuccess | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/unstage")
@operationId("ProjectGitUnstage")
@tag("web")
op projectGitUnstage(@path projectKey: string, @body body: WebProjectGitPathSelection): WebGitActionSuccess | WebGitFailure;

@post
@route("/api/v1/web/tasks/{id}/git/discard")
@operationId("GitDiscard")
@tag("web")
op gitDiscard(@path id: string, @body body: WebGitPathSelection): WebGitActionSuccess | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/discard")
@operationId("ProjectGitDiscard")
@tag("web")
op projectGitDiscard(@path projectKey: string, @body body: WebProjectGitPathSelection): WebGitActionSuccess | WebGitFailure;

alias WebGitDeleteUntrackedFields = {
  paths: string[];
};

model WebGitDeleteUntrackedRequest extends WebGitCheckoutTarget {
  ...WebGitDeleteUntrackedFields;
}

model WebProjectGitDeleteUntrackedRequest extends WebProjectGitCheckoutTarget {
  ...WebGitDeleteUntrackedFields;
}

model WebGitDeleteUntrackedResult {
  deleted_paths: string[];
}

@post
@route("/api/v1/web/tasks/{id}/git/delete-untracked")
@operationId("GitDeleteUntracked")
@tag("web")
op gitDeleteUntracked(@path id: string, @body body: WebGitDeleteUntrackedRequest): WebGitDeleteUntrackedResult | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/delete-untracked")
@operationId("ProjectGitDeleteUntracked")
@tag("web")
op projectGitDeleteUntracked(@path projectKey: string, @body body: WebProjectGitDeleteUntrackedRequest): WebGitDeleteUntrackedResult | WebGitFailure;

alias WebGitCommitFields = {
  message: string;
  expected_branch?: string;
  expected_index_hash: string;
  push?: boolean;
  remote?: string;
  destination_branch?: string;
  set_upstream?: boolean;
};

model WebGitCommitRequest extends WebGitCheckoutTarget {
  ...WebGitCommitFields;
}

model WebProjectGitCommitRequest extends WebProjectGitCheckoutTarget {
  ...WebGitCommitFields;
}

model WebGitCommitResult {
  committed: boolean;
  commit_oid: string;
  short_oid: string;
  push_succeeded?: boolean;
  push_error?: string;
  push_error_kind?: WebGitPushErrorKind;
}

@post
@route("/api/v1/web/tasks/{id}/git/commit")
@operationId("GitCommit")
@tag("web")
op gitCommit(@path id: string, @body body: WebGitCommitRequest): WebGitCommitResult | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/commit")
@operationId("ProjectGitCommit")
@tag("web")
op projectGitCommit(@path projectKey: string, @body body: WebProjectGitCommitRequest): WebGitCommitResult | WebGitFailure;

alias WebGitPushFields = {
  remote: string;
  destination_branch: string;
  set_upstream?: boolean;
  force_with_lease?: boolean;
  expected_upstream_oid?: string;
};

model WebGitPushRequest extends WebGitCheckoutTarget {
  ...WebGitPushFields;
}

model WebProjectGitPushRequest extends WebProjectGitCheckoutTarget {
  ...WebGitPushFields;
}

model WebGitPushResult {
  remote: string;
  destination_branch: string;
  set_upstream: boolean;
  error_kind?: WebGitPushErrorKind;
}

@post
@route("/api/v1/web/tasks/{id}/git/push")
@operationId("GitPush")
@tag("web")
op gitPush(@path id: string, @body body: WebGitPushRequest): WebGitPushResult | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/push")
@operationId("ProjectGitPush")
@tag("web")
op projectGitPush(@path projectKey: string, @body body: WebProjectGitPushRequest): WebGitPushResult | WebGitFailure;

alias WebGitFetchFields = {
  remote?: string;
};

model WebGitFetchRequest extends WebGitCheckoutTarget {
  ...WebGitFetchFields;
}

model WebProjectGitFetchRequest extends WebProjectGitCheckoutTarget {
  ...WebGitFetchFields;
}

model WebGitFetchResult {
  remote: string;
}

@post
@route("/api/v1/web/tasks/{id}/git/fetch")
@operationId("GitFetch")
@tag("web")
op gitFetch(@path id: string, @body body: WebGitFetchRequest): WebGitFetchResult | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/fetch")
@operationId("ProjectGitFetch")
@tag("web")
op projectGitFetch(@path projectKey: string, @body body: WebProjectGitFetchRequest): WebGitFetchResult | WebGitFailure;

model WebGitPullResult {
  previous_head_oid: string;
  head_oid: string;
}

@post
@route("/api/v1/web/tasks/{id}/git/pull")
@operationId("GitPull")
@tag("web")
op gitPull(@path id: string, @body body: WebGitCheckoutTarget): WebGitPullResult | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/pull")
@operationId("ProjectGitPull")
@tag("web")
op projectGitPull(@path projectKey: string, @body body: WebProjectGitCheckoutTarget): WebGitPullResult | WebGitFailure;

alias WebGitCheckoutFields = {
  branch: string;
  create?: boolean;
};

model WebGitCheckoutRequest extends WebGitCheckoutTarget {
  ...WebGitCheckoutFields;
}

model WebProjectGitCheckoutRequest extends WebProjectGitCheckoutTarget {
  ...WebGitCheckoutFields;
}

model WebGitCheckoutResult {
  branch: string;
  created: boolean;
}

@post
@route("/api/v1/web/tasks/{id}/git/checkout")
@operationId("GitCheckout")
@tag("web")
op gitCheckout(@path id: string, @body body: WebGitCheckoutRequest): WebGitCheckoutResult | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/checkout")
@operationId("ProjectGitCheckout")
@tag("web")
op projectGitCheckout(@path projectKey: string, @body body: WebProjectGitCheckoutRequest): WebGitCheckoutResult | WebGitFailure;

alias WebGitCreateReviewFields = {
  title: string;
  description: string;
  draft: boolean;
};

model WebGitCreateReviewRequest extends WebGitReviewPair {
  ...WebGitCreateReviewFields;
}

model WebProjectGitCreateReviewRequest extends WebProjectGitReviewPair {
  ...WebGitCreateReviewFields;
}

model WebGitCreateReviewResult {
  review: WebGitHostedReview;
}

@post
@route("/api/v1/web/tasks/{id}/git/review")
@operationId("GitCreateReview")
@tag("web")
op gitCreateReview(@path id: string, @body body: WebGitCreateReviewRequest): WebGitCreateReviewResult | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/review")
@operationId("ProjectGitCreateReview")
@tag("web")
op projectGitCreateReview(@path projectKey: string, @body body: WebProjectGitCreateReviewRequest): WebGitCreateReviewResult | WebGitFailure;

alias WebGitDraftCommitFields = {
  expected_index_hash: string;
};

model WebGitDraftCommitRequest extends WebGitCheckoutTarget {
  ...WebGitDraftCommitFields;
}

model WebProjectGitDraftCommitRequest extends WebProjectGitCheckoutTarget {
  ...WebGitDraftCommitFields;
}

model WebGitDraftCommitResult {
  message: string;
  index_hash: string;
  truncated: boolean;
}

@post
@route("/api/v1/web/tasks/{id}/git/draft-commit")
@operationId("GitDraftCommit")
@tag("web")
op gitDraftCommit(@path id: string, @body body: WebGitDraftCommitRequest): WebGitDraftCommitResult | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/draft-commit")
@operationId("ProjectGitDraftCommit")
@tag("web")
op projectGitDraftCommit(@path projectKey: string, @body body: WebProjectGitDraftCommitRequest): WebGitDraftCommitResult | WebGitFailure;

model WebGitDraftReviewResult {
  title: string;
  description: string;
  truncated: boolean;
}

@post
@route("/api/v1/web/tasks/{id}/git/draft-review")
@operationId("GitDraftReview")
@tag("web")
op gitDraftReview(@path id: string, @body body: WebGitReviewPair): WebGitDraftReviewResult | WebGitFailure;

@post
@route("/api/v1/web/projects/{projectKey}/git/draft-review")
@operationId("ProjectGitDraftReview")
@tag("web")
op projectGitDraftReview(@path projectKey: string, @body body: WebProjectGitReviewPair): WebGitDraftReviewResult | WebGitFailure;

@get
@route("/api/v1/web/tasks/{id}/git/review")
@operationId("GitReviewStatus")
@tag("web")
op gitReviewStatus(
  @path id: string,
  @query root: string,
  @query session_id?: string,
  @query worktree_path?: string,
  @query remote?: string,
  @query source?: string,
  @query target?: string,
): WebGitReviewStatus | WebGitFailure;

@get
@route("/api/v1/web/projects/{projectKey}/git/review")
@operationId("ProjectGitReviewStatus")
@tag("web")
op projectGitReviewStatus(
  @path projectKey: string,
  @query root: string,
  @query worktree_id?: string,
  @query worktree_path?: string,
  @query remote?: string,
  @query source?: string,
  @query target?: string,
): WebGitReviewStatus | WebGitFailure;

@get
@route("/api/v1/web/git/writing-backends")
@operationId("GitWritingBackends")
@tag("web")
op gitWritingBackends(): WebWritingBackendsResponse | WebGitFailure;

/** Session summary row displayed in the selected project's session list. */
model WebSessionSummary {
  /** Conversation reference when the subagent is included in session memory. */
  memory_ref?: string;
  /** Highest cursor affecting this session's transcript. */
  transcript_cursor: int64;
  waiting: boolean;
  stopped_by?: string;
  id: string;
  local_id: string;
  orchestrator_id: string;
  root_orchestrator_id: string;
  parent_session_id?: string;
  agent: string;
  initiator: string;
  cwd: string;
  physical_cwd: string;
  status: WebSessionStatus;
  outcome?: WebSessionOutcome;
  description: string;
  has_write_fault: boolean;
  write_fault?: Failure;
  failure?: Failure;
  /** Latest known context window footprint when reported by the backend. */
  context_usage?: WebContextUsage;
  /** Cumulative backend-reported token usage and cost when available. */
  usage?: WebSessionUsage;
  created_at: utcDateTime;
  updated_at: utcDateTime;
  last_turn_at?: utcDateTime;
  last_activity_at?: utcDateTime;
  latest_activity_at: utcDateTime;
}

/** Full metadata for a selected session, including live storage fault overlay. */
model WebSessionDetail {
  ...WebSessionSummary;
  backend: string;
  driver: string;
  `model`?: string;
  thinking?: string;
  last_event_seq: int64;
  has_runtime: boolean;
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  response?: string;
  turn_started_at?: utcDateTime;
}

/** One daemon-authorized file reference from a transcript entry, tool argument or Markdown preview. */
model TranscriptFileLink {
  /** Target spelling used to match a link, image or path in the original text. */
  raw_target: string;
  /** Opaque bounded-lifetime grant token issued by the daemon. */
  token: string;
  /** Optional 1-based start line parsed from the reference locator (#L10, #L10-L20, :10). */
  @minValue(1)
  line_start?: integer;
  /** Optional 1-based end line parsed from the reference locator. */
  @minValue(1)
  line_end?: integer;
}

/** One formatted structured tool argument. */
model TranscriptToolArgument {
  file_links?: TranscriptFileLink[];
  key: string;
  value: string;
}

/** One subagent role entry returned by subagent_list or init. */
model TranscriptSubagentListItem {
  name: string;
  description: string;
}

/** One workflow entry returned by init. */
model TranscriptSubagentWorkflowItem {
  id: string;
  description: string;
}

/** One settled session entry returned by subagent_wait. */
model TranscriptSubagentWaitResult {
  id: string;
  outcome: string;
  stopped_by?: string;
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  response?: string;
}

/** One session status row returned by subagent_status. */
model TranscriptSubagentStatusSession {
  id: string;
  subagent: string;
  description: string;
  status: string;
  outcome?: string;
}

/** Structured arguments and parsed results for one subagent_* or init MCP tool call. */
model TranscriptSubagentCall {
  `op`: TranscriptSubagentOp;
  state: TranscriptSubagentCallState;
  target_role?: string;
  target_session_id?: string;
  session_ids?: string[];
  cwd?: string;
  description?: string;
  prompt?: string;
  message?: string;
  timeout_seconds?: float64;
  raw_result?: string;
  error_text?: string;
  list_parsed: boolean;
  started_id?: string;
  wait_parsed: boolean;
  wait_timeout: boolean;
  status_parsed: boolean;
  stop_outcome?: string;
  wait_results?: TranscriptSubagentWaitResult[];
  /** Caller-local IDs found to have no running task or unread result. */
  wait_inactive_session_ids?: string[];
  sessions?: TranscriptSubagentStatusSession[];
  init_subagents?: TranscriptSubagentListItem[];
  list_items?: TranscriptSubagentListItem[];
  available_workflows?: TranscriptSubagentWorkflowItem[];
}

enum WorkflowCallOp {
  workflow_inspect,
  workflow_find,
  workflow_list,
}

enum WorkflowCallState {
  pending,
  succeeded,
  failed,
}

/** A candidate returned by a read-only workflow search. */
model WorkflowCallRun {
  run_id: string;
  workflow_id: string;
  stage_id: string;
  cwd: string;
  description?: string;
  updated_at?: utcDateTime;
}

/** An available workflow definition. */
model WorkflowCallDefinition {
  id: string;
  description?: string;
}

/** Projection of a read-only Subfleet workflow invocation, not a lifecycle event. */
model WorkflowCall {
  `op`: WorkflowCallOp;
  state: WorkflowCallState;
  run_id?: string;
  workflow_id?: string;
  stage_id?: string;
  stage_summary?: string;
  revision?: int64;
  run_status?: string;
  reason?: string;
  successor_id?: string;
  cwd?: string;
  // Omit absent pointers without omitting an explicitly empty result list.
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  runs?: WorkflowCallRun[];
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  workflows?: WorkflowCallDefinition[];
  error_text?: string;
  raw_result?: string;
}

/** One projected semantic transcript entry, independent of its position in a stream or page. */
model SessionTranscriptEntry {
  file_links?: TranscriptFileLink[];
  kind: TranscriptEntryKind;
  hidden: boolean;
  turn_number: int64;
  created_at: utcDateTime;
  /** When a tool result arrived, if its call start is known. */
  completed_at?: utcDateTime;
  status: TranscriptEntryStatus;
  settlement?: TranscriptSettlement;
  event_kind?: string;
  outcome?: string;
  tool_name?: string;
  tool_server?: string;
  tool_state?: TranscriptToolState;
  /** The tool invocation moved to the background. */
  tool_background?: boolean;
  nested_tools?: NestedTool[];
  /** Single-line collapsed preview, bounded by the server. */
  tool_preview?: string;
  /** Whether opening this tool requires its logical detail. */
  tool_payload_deferred?: boolean;
  text?: string;
  detail?: string;
  subject?: string;
  result?: string;
  tool_args?: TranscriptToolArgument[];
  workflow?: WorkflowEvent;
  workflow_call?: WorkflowCall;
  subagent?: TranscriptSubagentCall;
}

/** One projected entry keyed by its index within a standalone session stream. */
model TranscriptEntry {
  ...SessionTranscriptEntry;
  @minValue(0)
  index: integer;
}

/** Ordered event, action or settlement. Several entries may share a cursor. */
model WebSessionActivity {
  cursor: int64;
  /** Session event sequence; zero for an action without a transcript event. */
  seq: int64;
  prompt_number: int64;
  created_at: utcDateTime;
  kind: string;
  /** Stable ordinal for projected items sharing this cursor. */
  @minValue(0)
  slot: integer;
  entry?: SessionTranscriptEntry;
  action?: WebAction;
  child_settlement?: WebChildSettlement;
  outcome?: WebSessionOutcome;
  stopped_by?: string;
}

/** Transcript at last_event_seq and ordered history at the enclosing task cursor. */
model SessionDetailResponse {
  ...HistoryWindowPosition;
  home_path?: string;
  /** OS username of the daemon, when known. */
  host_user?: string;
  cursor: int64;
  history: WebSessionActivity[];
  project_key: string;
  session: WebSessionDetail;
  last_event_seq: int64;
  has_before: boolean;
  has_after: boolean;
  /** Starting prompt number of the active unsettled run. */
  active_turn?: int64;
  subagent_roles: Record<string>;
}

/** One atomic append or in-place update inside a transcript_patches SSE frame. */
model TranscriptPatch {
  `op`: TranscriptPatchOp;
  entry: TranscriptEntry;
}

/** Cursor-free opening frame on every stream except monitor-only streams. */
model WebStreamSynced {
  /** Identity of the daemon process serving this stream. */
  boot_id: string;
  /** Whether the supplied task digest matched; omitted without a task target. */
  task_synced?: boolean;
}

/** Cursor-free fleet invalidation indicating that fleet snapshots should be refreshed. */
model WebStreamFleetChanged {}

/** A background chat advanced unread attention without changing fleet metadata. */
model WebStreamOutcomesChanged {}

/** Cursor-free SSE invalidation for committed workspace changes. */
model WebStreamWorkspaceChanged {
  rev: int64;
}

/** Cursor-free SSE invalidation for subscription quota changes. */
model WebStreamQuotaChanged {
  /** Monotonic in-memory quota revision incremented on cached state or preference changes. */
  quota_rev: int64;
}

/** SSE payload for tasks_deleted events, carrying committed deletions to all connected tabs. */
model WebStreamTasksDeleted {
  task_ids: string[];
}

/** SSE payload for session_missing events when the watched session does not exist. */
model WebStreamSessionMissing {
  session_id: string;
}

/** SSE payload for transcript updates, including independently committed delegation actions. */
model WebStreamTranscriptPatches {
  seq: int64;
  patches: TranscriptPatch[];
  subagent_roles?: Record<string>;
  /** Verified delegation actions to insert or replace by call ID. */
  actions?: WebAction[];
}

@get
@route("/api/v1/sessions/{id}")
@operationId("GetSessionDetail")
@tag("web")
@doc("Return session metadata and a projected chronological transcript page.")
op getSessionDetail(
  @path id: string,
  @query @minValue(1) before?: int64,
  @query @minValue(0) after?: int64,
  /** Zero-based source rank, clamped to the last rank; exclusive with before and after. */
  @query @minValue(0) seek?: int64,
  /** Center on a committed cursor; exclusive with before, after, and seek. */
  @query @minValue(1) around_cursor?: int64,
  @query @minValue(1) @maxValue(200) limit?: integer,
): SessionDetailResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** Complete display payload of a tool entry in session history. */
model WebSessionEntryDetail {
  tool_state?: TranscriptToolState;
  completed_at?: utcDateTime;
  subject?: string;
  /** Canonical history preview, bounded to 200 Unicode code points. */
  tool_preview?: string;
  tool_args?: TranscriptToolArgument[];
  result?: string;
  detail?: string;
  tool_background?: boolean;
  nested_tools?: NestedTool[];
}

@get
@route("/api/v1/sessions/{id}/entries/{cursor}")
@operationId("GetSessionEntryDetail")
@tag("web")
op getSessionEntryDetail(
  @path id: string,
  @path @minValue(1) cursor: int64,
  @query @minValue(0) slot: integer,
): WebSessionEntryDetail
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/stream")
@operationId("GetWebStream")
@tag("web")
@tag("streaming")
@doc("Cursor-free stream_synced (WebStreamSynced) confirms continuity except in monitor-only mode. Cursor-free fleet_changed (WebStreamFleetChanged), outcomes_changed (WebStreamOutcomesChanged), workspace_changed (WebStreamWorkspaceChanged), quota_changed (WebStreamQuotaChanged), and tasks_deleted (WebStreamTasksDeleted) report changes; session patches or task_activity (WebTaskActivity with cursor ID) deliver history, with cursor-free task_changed and task_reset invalidating selected state.")
op getWebStream(
  @query task?: string,
  @query session?: string,
  @query @minValue(0) after_seq?: int64,
  /** Metadata digest from the task snapshot; valid only with a task target. */
  @query task_digest?: string,
  /** Continuity cut from the fleet snapshot. */
  @query fleet_cut?: string,
  /** Continuity cut from the outcomes snapshot. */
  @query outcomes_cut?: string,
  @header("Last-Event-ID") lastEventId?: string,
  /** Enable cursor-free live workspace monitoring. */
  @query monitor?: boolean = false,
  /** Subscribe only to workspace monitoring, without task, session, replay, or continuity parameters. */
  @query monitor_only?: boolean = false,
): {
  @header contentType: "text/event-stream";
  @body framed: bytes;
} | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 406; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** A page's reason for observing an authorized workspace target. */
enum WebMonitorInterestKind { listing, search, file, git, row, worktrees, checkout }

/** An owner-specific interest; grant tokens are supplied only in this request body. */
model WebMonitorInterest {
  @minLength(1) @maxLength(256) key: string;
  kind: WebMonitorInterestKind;
  worktree_path?: string;
  project_key?: string;
  worktree_id?: string;
  task_id?: string;
  session_id?: string;
  scope?: WebOpenFileScope;
  path?: string;
  token?: string;
}

/** A complete replacement of one open stream's requested workspace coverage. */
model WebMonitorDemand {
  @minLength(1) connection_id: string;
  @minValue(1) @maxValue(9007199254740991) revision: int64;
  visible: boolean;
  @maxItems(512) interests: WebMonitorInterest[];
}

/** The latest accepted revision, not an acknowledgment of coverage. */
model WebMonitorAccepted { revision: int64; }

/** Cursor-free monitor_ready payload. */
model WebStreamMonitorReady { connection_id: string; }

/** Current coverage for a monitor interest. */
enum WebMonitorState { starting, ready, partial, unavailable }

/** Coverage and reconciliation hint for one accepted key. */
model WebMonitorItem {
  key: string;
  state: WebMonitorState;
  dirty: boolean;
  reason?: string;
  message?: string;
}

/** Cursor-free monitor_update payload. */
model WebStreamMonitorUpdate {
  revision: int64;
  items: WebMonitorItem[];
}

/** Identity of a committed owner removal. */
enum WebMonitorRemovedKind { project, checkout, task, member }

/** A committed removal, not a report of a missing path. */
model WebMonitorRemovedItem {
  kind: WebMonitorRemovedKind;
  project_key?: string;
  worktree_id?: string;
  task_id?: string;
  session_id?: string;
}

/** Cursor-free monitor_removed payload. */
model WebStreamMonitorRemoved { items: WebMonitorRemovedItem[]; }

@put
@route("/api/v1/web/monitor/demand")
@operationId("ReplaceMonitorDemand")
@tag("web")
@doc("Replace monitoring interests for an open stream. The JSON body may not exceed 256 KiB.")
op replaceMonitorDemand(@body demand: WebMonitorDemand):
  { @statusCode status: 202; @body accepted: WebMonitorAccepted; }
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 413; @body detail: ErrorDetail; };

/** Kind of file browser or composer entry. */
@extension("x-enum-varnames", #["WebFileEntryFile", "WebFileEntryDir"])
enum WebFileEntryKind {
  file,
  dir,
}

/** Path boundary used when opening a file in the browser. */
@extension("x-enum-varnames", #["WebOpenFileScopeProject", "WebOpenFileScopeHost"])
enum WebOpenFileScope {
  project,
  host,
}

/** File or directory returned by a browser listing or search. */
model WebFileBrowserEntry {
  /** Entry name without parent directories. */
  name: string;
  /** Navigation path in the requested scope. */
  path: string;
  /** Absolute host path used to build file references. */
  abs_path: string;
  /** Distinguishes files from directories. */
  kind: WebFileEntryKind;
  /** Whether Git ignores this project entry. */
  ignored?: boolean;
  /** File size in bytes, when available. */
  @minValue(0) size?: int64;
}

/** Bounded listing of immediate children within the verified selected directory. */
model WebProjectTreeResponse {
  /** Absolute path of the verified selected directory. */
  root_path: string;
  /** Directory path relative to the verified root, empty at the root. */
  path: string;
  /** Children matching the requested filters. */
  entries: WebFileBrowserEntry[];
  /** Whether the listing limit omitted entries. */
  truncated: boolean;
}

/** Bounded search results within the verified selected directory. */
model WebProjectSearchResponse {
  /** Absolute path of the verified selected directory. */
  root_path: string;
  /** Matching files and directories. */
  entries: WebFileBrowserEntry[];
  /** Whether search results may be incomplete because the scan budget or result cap was reached. */
  truncated: boolean;
}

/** Bounded listing of one directory on the daemon host. */
model WebHostEntriesResponse {
  /** Absolute path of the displayed directory. */
  path: string;
  /** Path for navigating to the parent, omitted at the root. */
  parent_path?: string;
  /** Whether the directory is the filesystem root. */
  is_root: boolean;
  /** Daemon user's home directory. */
  home_path: string;
  /** Children matching the requested filters. */
  entries: WebFileBrowserEntry[];
  /** Whether the listing limit omitted entries. */
  truncated: boolean;
}

/** Request to open a file from the Workbench file browser. */
model WebOpenFileRequest {
  /** Task member for project scope only. */
  session_id?: string;
  /** Live checkout for project scope only, exclusive with recorded selectors. */
  worktree_path?: string;
  /** Task to which the file grant is attributed, when opening from a chat. */
  task_id?: string;
  /** Registered project to which the file grant is attributed, when opening from Project View. */
  project_key?: string;
  /** Linked checkout selection, allowed only for a project-relative open from Project View. */
  worktree_id?: string;
  /** Boundary within which the file is opened. */
  scope: WebOpenFileScope;
  /** Project-relative path, or absolute or home-relative host path. */
  path: string;
}

/** Machine-readable failure code for file browser listings and search. */
@extension(
  "x-enum-varnames",
  #[
    "WebFileBrowserErrorUnknownTask",
    "WebFileBrowserErrorUnknownProject",
    "WebFileBrowserErrorUnknownWorktree",
    "WebFileBrowserErrorNotFound",
    "WebFileBrowserErrorNoWorkingDirectory",
    "WebFileBrowserErrorMissingDirectory",
    "WebFileBrowserErrorStaleCheckout",
    "WebFileBrowserErrorProtectedPath",
    "WebFileBrowserErrorPermissionDenied",
    "WebFileBrowserErrorNotDirectory",
    "WebFileBrowserErrorInternalError",
    "WebFileBrowserErrorUnknownSession"
  ]
)
enum WebFileBrowserErrorCode {
  unknown_task,
  unknown_project,
  unknown_worktree,
  not_found,
  no_working_directory,
  missing_directory,
  stale_checkout,
  protected_path,
  permission_denied,
  not_directory,
  internal_error,
  unknown_session,
}

/** Structured error for a file browser listing or search. */
model WebFileBrowserError {
  /** Stable category of the failure. */
  code: WebFileBrowserErrorCode;
  /** Diagnostic text for the operator. */
  error: string;
}

/** Failures shared by project and host listing operations. */
alias WebFileListingFailure =
  { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileBrowserError; }
  | { @statusCode status: 404; @body detail: WebFileBrowserError; }
  | { @statusCode status: 422; @body detail: WebFileBrowserError; }
  | { @statusCode status: 500; @body detail: WebFileBrowserError; };

/** Listing failures including a stale project checkout. */
alias WebProjectFileListingFailure = WebFileListingFailure
  | { @statusCode status: 409; @body detail: WebFileBrowserError; };

@get
@route("/api/v1/web/tasks/{id}/files/tree")
@operationId("GetTaskFileTree")
@tag("web")
@doc("List immediate children of a directory inside the task's verified working directory.")
op getTaskFileTree(
  @path id: string,
  @query session_id?: string,
  @query worktree_path?: string,
  /** Slash-relative directory path; omit for the root. */
  @query path?: string,
  /** Include entries ignored by Git. */
  @query include_ignored?: boolean = false,
  /** When including ignored entries, omit Git ignore classification. */
  @query membership_only?: boolean = false,
): WebProjectTreeResponse | WebProjectFileListingFailure;

@get
@route("/api/v1/web/projects/{projectKey}/files/tree")
@operationId("GetProjectFileTree")
@tag("web")
@doc("List immediate children of a directory inside the selected project checkout.")
op getProjectFileTree(
  @path projectKey: string,
  @query worktree_path?: string,
  @query worktree_id?: string,
  /** Slash-relative directory path; omit for the root. */
  @query path?: string,
  /** Include entries ignored by Git. */
  @query include_ignored?: boolean = false,
  /** When including ignored entries, omit Git ignore classification. */
  @query membership_only?: boolean = false,
): WebProjectTreeResponse | WebProjectFileListingFailure;

@get
@route("/api/v1/web/tasks/{id}/files/search")
@operationId("SearchTaskFiles")
@tag("web")
@doc("Search files and directories inside the task's verified working directory.")
op searchTaskFiles(
  @path id: string,
  @query session_id?: string,
  @query worktree_path?: string,
  /** Name or path query. */
  @query q?: string,
  /** Include entries ignored by Git. */
  @query include_ignored?: boolean = false,
  /** When including ignored entries, omit Git ignore classification. */
  @query membership_only?: boolean = false,
): WebProjectSearchResponse | WebProjectFileListingFailure;

@get
@route("/api/v1/web/projects/{projectKey}/files/search")
@operationId("SearchProjectFiles")
@tag("web")
@doc("Search files and directories inside the selected project checkout.")
op searchProjectFiles(
  @path projectKey: string,
  @query worktree_path?: string,
  @query worktree_id?: string,
  /** Name or path query. */
  @query q?: string,
  /** Include entries ignored by Git. */
  @query include_ignored?: boolean = false,
  /** When including ignored entries, omit Git ignore classification. */
  @query membership_only?: boolean = false,
): WebProjectSearchResponse | WebProjectFileListingFailure;

/** File marker displayed for the strongest status at a visible file. */
enum WebFileDecorationStatus { untracked: "U", added: "A", modified: "M", renamed: "R", conflict: "!" }

/** Strongest changed descendant in a visible folder. */
enum WebFolderDecorationStatus { conflict, modified, added }

/** Git markers for one admitted visible path. */
model WebFileDecoration {
  status?: WebFileDecorationStatus;
  folder_status?: WebFolderDecorationStatus;
  ignored?: boolean;
}

/** A bounded batch of visible project-relative files or directories. */
model WebFileDecorationRequest { @maxItems(512) paths: string[]; }

/** Decorations keyed by admitted input path; no entries for a non-Git folder. */
model WebFileDecorations {
  entries: Record<WebFileDecoration>;
  restricted?: boolean;
  error?: string;
}

@post
@route("/api/v1/web/tasks/{id}/file-decorations")
@operationId("GetTaskFileDecorations")
@tag("web")
op getTaskFileDecorations(
  @path id: string,
  @query session_id?: string,
  @query worktree_path?: string,
  @query automatic?: boolean = false,
  @body input: WebFileDecorationRequest,
): WebFileDecorations | WebProjectFileListingFailure;

@post
@route("/api/v1/web/projects/{projectKey}/file-decorations")
@operationId("GetProjectFileDecorations")
@tag("web")
op getProjectFileDecorations(
  @path projectKey: string,
  @query worktree_path?: string,
  @query worktree_id?: string,
  @query automatic?: boolean = false,
  @body input: WebFileDecorationRequest,
): WebFileDecorations | WebProjectFileListingFailure;

@get
@route("/api/v1/web/tasks/{id}/checkout-observation")
@operationId("GetCheckoutObservation")
@tag("web")
@doc("Read the selected task or member's checkout availability and branch.")
op getCheckoutObservation(
  @path id: string,
  @query session_id?: string,
  @query automatic?: boolean = false,
): WebTaskWorktree | WebReviewFailure;

@get
@route("/api/v1/web/fs/entries")
@operationId("ListHostEntries")
@tag("web")
@doc("List entries in a single directory on the daemon host.")
op listHostEntries(
  /** Absolute or home-relative directory path; omit for daemon home. */
  @query path?: string,
  /** Include entries whose names start with a dot. */
  @query show_hidden?: boolean = false,
  /** Return only directories and apply the completion limit. */
  @query dirs_only?: boolean = false,
  /** Filter entry names and apply the completion limit when supplied, even if empty. */
  @query prefix?: string,
): WebHostEntriesResponse | WebFileListingFailure;

/** Rendering category selected by the daemon for a granted file. */
@extension(
  "x-enum-varnames",
  #[
    "WebFilePreviewMarkdown",
    "WebFilePreviewHTML",
    "WebFilePreviewText",
    "WebFilePreviewImage",
    "WebFilePreviewPDF",
    "WebFilePreviewOversized",
    "WebFilePreviewBinary"
  ]
)
enum WebFilePreviewKind {
  markdown,
  html,
  text,
  image,
  pdf,
  oversized,
  binary,
}

/** Machine-readable error code for Web Monitor file viewer failures. */
@extension(
  "x-enum-varnames",
  #[
    "WebFileErrorGrantInvalid",
    "WebFileErrorFileNotFound",
    "WebFileErrorPermissionDenied",
    "WebFileErrorProtectedPath",
    "WebFileErrorNonRegularFile",
    "WebFileErrorPayloadTooLarge",
    "WebFileErrorInternalError",
    "WebFileErrorUnknownTask",
    "WebFileErrorUnknownProject",
    "WebFileErrorUnknownWorktree",
    "WebFileErrorNoWorkingDirectory",
    "WebFileErrorMissingDirectory",
    "WebFileErrorStaleCheckout",
    "WebFileErrorUnknownSession"
  ]
)
enum WebFileErrorCode {
  grant_invalid,
  file_not_found,
  permission_denied,
  protected_path,
  non_regular_file,
  payload_too_large,
  internal_error,
  unknown_task,
  unknown_project,
  unknown_worktree,
  no_working_directory,
  missing_directory,
  stale_checkout,
  unknown_session,
}

@extension("x-enum-varnames", #["WebFileOriginTask", "WebFileOriginSession", "WebFileOriginProject"])
enum WebFileOriginKind {
  task,
  session,
  project,
}

/** The task, delegated session, or registered project associated with a file grant and its nested links. */
model WebFileOrigin {
  kind: WebFileOriginKind;
  id: string;
}

/** Request body for conditional atomic file save via an active FileViewer grant. */
model WebFileSaveRequest {
  /** Complete UTF-8 file contents to write atomically. */
  content: string;
  /** Lowercase hex SHA-256 expected on disk before replacing the file. */
  expected_hash: string;
}

/** Conflict error returned when the file on disk changed before save. */
model WebFileConflictError {
  code: "conflict";
  error: string;
  /** Lowercase hex SHA-256 currently observed on disk. */
  current_hash: string;
}

/** Structured error payload returned by Web Monitor file endpoints. */
model WebFileErrorDetail {
  code: WebFileErrorCode;
  error: string;
  /** Resolved/referenced host path when the grant is valid and failure occurred on the host file. Omitted on grant_invalid. */
  path?: string;
  /** Return destination for a valid grant. Omitted on grant_invalid. */
  origin?: WebFileOrigin;
}

/** Metadata and optional inline text for a transcript-linked or browser-opened file grant. */
model WebFileResponse {
  /** The grant allows inspection only. */
  read_only?: boolean;
  home_path?: string;
  /** OS username of the daemon, when known. */
  host_user?: string;
  token: string;
  origin: WebFileOrigin;
  name: string;
  path: string;
  @minValue(0)
  size: int64;
  media_type: string;
  preview_kind: WebFilePreviewKind;
  /** Optional language hint for offline syntax highlighting of text and raw HTML. */
  language?: string;
  /** UTF-8 file contents when preview_kind is markdown, html, or text (empty string preserved for 0-byte files). */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  text?: string;
  /** Lowercase hex SHA-256 of the exact inline UTF-8 text bytes; always populated whenever text is present (including 0-byte empty text) and omitted for non-source previews. */
  content_hash?: string;
  /** Direct file and image grants for this Markdown preview, resolved beside the opened file. */
  file_links?: TranscriptFileLink[];
  /** Preview byte cap reported when preview_kind is oversized. */
  @minValue(1)
  preview_limit_bytes?: int64;
}

/** Select a grant or checkout file and exactly one clean hash or logical draft. */
model WebCodeNavigationRequest {
  /** Live checkout, exclusive with token and recorded selectors. */
  worktree_path?: string;
  token?: string;
  task_id?: string;
  project_key?: string;
  session_id?: string;
  worktree_id?: string;
  root?: string;
  path?: string;
  /** Zero-based logical line. */
  @extension("x-go-type", "*int")
  @minValue(0)
  line: int32;
  /** Zero-based UTF-16 column. */
  @extension("x-go-type", "*int")
  @minValue(0)
  character: int32;
  expected_hash?: string;
  content?: string;
}

/** Admitted target with a half-open UTF-16 range. */
model WebCodeNavigationLocation {
  token: string;
  path: string;
  display_path: string;
  line: int64;
  character: int64;
  end_line: int64;
  end_character: int64;
  same_file: boolean;
  read_only: boolean;
  preview?: string;
  /** UTF-16 column of the first preview character. */
  preview_start?: int64;
  /** Up to two preceding source lines in document order. */
  before?: string[];
  /** Up to two following source lines in document order. */
  after?: string[];
}

/** Empty matches and unavailable analysis are distinct outcomes. */
model WebCodeNavigationResponse {
  status: "ok" | "unavailable";
  locations: WebCodeNavigationLocation[];
  truncated?: boolean;
}

/** Shared source, checkout and analysis failures for symbol lookups. */
alias WebCodeNavigationFailure =
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileErrorDetail | WebReviewError; }
  | { @statusCode status: 404; @body detail: WebFileErrorDetail | WebReviewError; }
  | { @statusCode status: 409; @body detail: WebFileConflictError | WebFileErrorDetail | WebReviewError; }
  | { @statusCode status: 413; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileErrorDetail | WebReviewError; }
  | { @statusCode status: 500; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 503; @body detail: WebReviewError; };

@post
@route("/api/v1/web/code/definition")
@operationId("FindWebCodeDefinition")
@tag("web")
@doc("Find symbol definition in the active source revision.")
op findWebCodeDefinition(@body input: WebCodeNavigationRequest): WebCodeNavigationResponse | WebCodeNavigationFailure;

@post
@route("/api/v1/web/code/references")
@operationId("FindWebCodeReferences")
@tag("web")
@doc("Find symbol references in the active source revision.")
op findWebCodeReferences(@body input: WebCodeNavigationRequest): WebCodeNavigationResponse | WebCodeNavigationFailure;

model WebFileAvailability {
  /** Granted tokens that currently resolve to regular files on disk. */
  available: string[];
  /** Requested tokens whose grant is unknown, expired, or evicted and may be renewed. */
  expired: string[];
}

@get
@route("/api/v1/web/file-availability")
@operationId("GetWebFileAvailability")
@tag("web")
@doc("Classify requested file grant tokens into available regular files and unknown or expired grants.")
op getWebFileAvailability(
  @query(#{explode: true}) token: string[],
): WebFileAvailability | { @statusCode status: 400; @body detail: ErrorDetail; };

@post
@route("/api/v1/web/files/open")
@operationId("OpenWebFile")
@tag("web")
@doc("Open a file from the Workbench browser and return its grant, metadata, and bounded preview source.")
op openWebFile(@body input: WebOpenFileRequest): WebFileResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 404; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 409; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 500; @body detail: WebFileErrorDetail; };

@get
@route("/api/v1/web/files/{token}")
@operationId("GetWebFile")
@tag("web")
@doc("Inspect metadata and bounded text, Markdown, or HTML source for a transcript-linked or browser-opened file grant.")
op getWebFile(
  @path token: string,
): WebFileResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 404; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 500; @body detail: WebFileErrorDetail; };

@put
@route("/api/v1/web/files/{token}")
@operationId("SaveWebFile")
@tag("web")
@doc("Conditionally and atomically save UTF-8 text to an existing authorized file grant.")
op saveWebFile(
  @path token: string,
  @body input: WebFileSaveRequest,
): WebFileResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 404; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 409; @body detail: WebFileConflictError | WebFileErrorDetail; }
  | { @statusCode status: 413; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 500; @body detail: WebFileErrorDetail; };

@get
@route("/api/v1/web/files/{token}/content")
@operationId("GetWebFileContent")
@tag("web")
@tag("streaming")
@doc("Stream raw bytes for an image, separate-tab PDF, or attachment download using a file grant.")
op getWebFileContent(
  @path token: string,
  @query download?: boolean,
): {
  @header contentType: string;
  @body content: bytes;
} | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 404; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 500; @body detail: WebFileErrorDetail; };

@get
@route("/api/v1/web/files/{token}/preview")
@operationId("GetWebFilePreview")
@tag("web")
@tag("streaming")
@doc("Serve a complete bounded UTF-8 HTML document in an opaque-origin sandbox for an authorized file grant.")
op getWebFilePreview(
  @path token: string,
): {
  @header contentType: "text/html; charset=utf-8";
  @body content: bytes;
} | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 404; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 413; @body detail: ErrorDetail; }
  | { @statusCode status: 415; @body detail: ErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 500; @body detail: WebFileErrorDetail; };

/** Blame eligibility status for a granted source file. */
@extension(
  "x-enum-varnames",
  #[
    "WebFileBlameAvailable",
    "WebFileBlameNotInRepository",
    "WebFileBlameUntracked",
    "WebFileBlameNoCommits",
    "WebFileBlameGitUnavailable"
  ]
)
enum WebFileBlameStatus {
  available,
  not_in_repository,
  untracked,
  no_commits,
  git_unavailable,
}

/** Lightweight Git blame eligibility status for a granted source file. */
model WebFileBlameStatusResponse {
  status: WebFileBlameStatus;
  /** Always populated with the resolved full HEAD commit OID when status is available; omitted otherwise. */
  head_oid?: string;
}

/** Machine-readable error code for Web Monitor file blame failures. */
@extension(
  "x-enum-varnames",
  #[
    "WebFileBlameErrorGrantInvalid",
    "WebFileBlameErrorFileNotFound",
    "WebFileBlameErrorPermissionDenied",
    "WebFileBlameErrorNonRegularFile",
    "WebFileBlameErrorUnsupportedFile",
    "WebFileBlameErrorIncompatibleContent",
    "WebFileBlameErrorNotInRepository",
    "WebFileBlameErrorUntracked",
    "WebFileBlameErrorNoCommits",
    "WebFileBlameErrorGitUnavailable",
    "WebFileBlameErrorTimeout",
    "WebFileBlameErrorCommandFailed",
    "WebFileBlameErrorInternalError"
  ]
)
enum WebFileBlameErrorCode {
  grant_invalid,
  file_not_found,
  permission_denied,
  non_regular_file,
  unsupported_file,
  incompatible_content,
  not_in_repository,
  untracked,
  no_commits,
  git_unavailable,
  timeout,
  command_failed,
  internal_error,
}

/** Structured error payload returned by Web Monitor file blame endpoints. */
model WebFileBlameErrorDetail {
  code: WebFileBlameErrorCode;
  error: string;
  /** Resolved/referenced host path when the grant is valid and failure occurred on the host file. Omitted on grant_invalid. */
  path?: string;
  /** Return destination for a valid grant. Omitted on grant_invalid. */
  origin?: WebFileOrigin;
}

/** Deduplicated commit metadata referenced by blame blocks. */
model WebFileBlameCommit {
  oid: string;
  short_oid: string;
  author: string;
  authored_at: string;
  subject: string;
  previous_path?: string;
}

/** Contiguous run-length-encoded line attribution range. */
model WebFileBlameBlock {
  @minValue(1)
  start_line: int32;
  @minValue(1)
  end_line: int32;
  commit_oid?: string;
}

/** Complete line attribution response for a granted source file. */
model WebFileBlameResponse {
  content_hash: string;
  @minValue(0)
  line_count: int32;
  commits: WebFileBlameCommit[];
  blocks: WebFileBlameBlock[];
}

@get
@route("/api/v1/web/files/{token}/blame/status")
@operationId("GetWebFileBlameStatus")
@tag("web")
@doc("Check Git blame eligibility and current HEAD commit OID for a granted source file.")
op getWebFileBlameStatus(
  @path token: string,
): WebFileBlameStatusResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileBlameErrorDetail; }
  | { @statusCode status: 404; @body detail: WebFileBlameErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileBlameErrorDetail; }
  | { @statusCode status: 504; @body detail: WebFileBlameErrorDetail; }
  | { @statusCode status: 500; @body detail: WebFileBlameErrorDetail; };

@get
@route("/api/v1/web/files/{token}/blame")
@operationId("GetWebFileBlame")
@tag("web")
@doc("Compute Git blame line attribution for a granted source file.")
op getWebFileBlame(
  @path token: string,
): WebFileBlameResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileBlameErrorDetail; }
  | { @statusCode status: 404; @body detail: WebFileBlameErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileBlameErrorDetail; }
  | { @statusCode status: 503; @body detail: WebFileBlameErrorDetail; }
  | { @statusCode status: 504; @body detail: WebFileBlameErrorDetail; }
  | { @statusCode status: 500; @body detail: WebFileBlameErrorDetail; };

/** Lifecycle of a daemon-owned terminal. */
enum WebTerminalStatus {
  running,
  exited,
}

/** Metadata for one terminal tab. */
model WebTerminalSession {
  id: string;
  cwd: string;
  title: string;
  shell: string;
  status: WebTerminalStatus;
  exit_code?: int32;
  created_at: utcDateTime;
}

/** Reasons a terminal request cannot be completed. */
enum WebTerminalErrorCode {
  unknown_task,
  unknown_session,
  unknown_project,
  unknown_worktree,
  unknown_terminal,
  no_working_directory,
  missing_directory,
  protected_path,
  stale_checkout,
  limit_reached,
  invalid_input,
  launch_unavailable,
}

/** Machine-readable category and diagnostic text. */
model WebTerminalError {
  code: WebTerminalErrorCode;
  error: string;
}

/** Recorded scope and sessions, even when launches are unavailable. */
model WebTerminalListResponse {
  cwd?: string;
  sessions: WebTerminalSession[];
  launch_error?: WebTerminalError;
}

/** Optional member scope and initial PTY dimensions. */
model WebTerminalCreateRequest {
  worktree_path?: string;
  session_id?: string;
  cols?: int32;
  rows?: int32;
}

@get
@route("/api/v1/web/tasks/{id}/terminals")
@operationId("ListWebTerminals")
@tag("web")
op listWebTerminals(@path id: string, @query session_id?: string, @query worktree_path?: string): WebTerminalListResponse
  | { @statusCode status: 403; @body detail: WebTerminalError; }
  | { @statusCode status: 409; @body detail: WebTerminalError; }
  | { @statusCode status: 422; @body detail: WebTerminalError; }
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: WebTerminalError; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@post
@route("/api/v1/web/tasks/{id}/terminals")
@operationId("CreateWebTerminal")
@tag("web")
op createWebTerminal(@path id: string, @body request: WebTerminalCreateRequest):
    { @statusCode status: 201; @body session: WebTerminalSession; }
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebTerminalError; }
  | { @statusCode status: 404; @body detail: WebTerminalError; }
  | { @statusCode status: 409; @body detail: WebTerminalError; }
  | { @statusCode status: 422; @body detail: WebTerminalError; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

/** Optional registered linked checkout and initial PTY dimensions. */
model WebProjectTerminalCreateRequest {
  worktree_path?: string;
  worktree_id?: string;
  cols?: int32;
  rows?: int32;
}

@get
@route("/api/v1/web/projects/{projectKey}/terminals")
@operationId("ListWebProjectTerminals")
@tag("web")
op listWebProjectTerminals(@path projectKey: string, @query worktree_id?: string, @query worktree_path?: string): WebTerminalListResponse
  | { @statusCode status: 403; @body detail: WebTerminalError; }
  | { @statusCode status: 409; @body detail: WebTerminalError; }
  | { @statusCode status: 422; @body detail: WebTerminalError; }
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: WebTerminalError; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@post
@route("/api/v1/web/projects/{projectKey}/terminals")
@operationId("CreateWebProjectTerminal")
@tag("web")
op createWebProjectTerminal(@path projectKey: string, @body request: WebProjectTerminalCreateRequest):
    { @statusCode status: 201; @body session: WebTerminalSession; }
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebTerminalError; }
  | { @statusCode status: 404; @body detail: WebTerminalError; }
  | { @statusCode status: 409; @body detail: WebTerminalError; }
  | { @statusCode status: 422; @body detail: WebTerminalError; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@delete
@route("/api/v1/web/terminals/{id}")
@operationId("CloseWebTerminal")
@tag("web")
op closeWebTerminal(@path id: string):
    { @statusCode status: 204; }
  | { @statusCode status: 404; @body detail: WebTerminalError; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/web/terminals/{id}/ws")
@operationId("GetWebTerminalSocket")
@tag("web")
@tag("streaming")
@doc("""
Upgrade to a WebSocket with binary terminal I/O and JSON resize, exit, and error messages.
The server sends {"type":"replay_end"} after any replay bytes (including when there are none) and before live output or exit.
""")
op getWebTerminalSocket(@path id: string, @query cols?: int32, @query rows?: int32):
    { @statusCode status: 101; }
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | TerminalSocketTextError<400 | 403 | 426>;

/** Plain-text rejection written before a WebSocket upgrade. */
model TerminalSocketTextError<Status extends int32> {
  @statusCode status: Status;
  @header contentType: "text/plain";
  @body detail: string;
}

/** Active sidebar text search mode. */
@extension("x-enum-varnames", #["WebTaskSearchModeAll", "WebTaskSearchModeProjects", "WebTaskSearchModeChats"])
enum WebTaskSearchMode {
  all,
  projects,
  chats,
}

/** Project group catalog entry and its assigned projects. */
model WebProjectGroup {
  id: string;
  name: string;
  project_count: integer;
  project_names?: string[];
}

/** Durable project groups catalog and workspace ungrouped totals. */
model WebProjectGroupsResponse {
  groups: WebProjectGroup[];
  ungrouped_count: integer;
  total_project_count: integer;
}

/** Request payload creating a project group. */
model WebCreateProjectGroup {
  name: string;
}

/** Request payload renaming a project group. */
model WebUpdateProjectGroup {
  name: string;
}

/** Project group deletion result reporting cleared membership links. */
model WebProjectGroupDeleteResult {
  deleted_id: string;
  cleared_count: integer;
}

/** Atomic update for a project's display name, group memberships, or both. */
model WebUpdateProjectGeneral {
  display_name?: string;
  group_ids?: string[];
}

@get
@route("/api/v1/web/project-groups")
@operationId("GetProjectGroups")
@tag("web")
op getProjectGroups(): WebProjectGroupsResponse
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@post
@route("/api/v1/web/project-groups")
@operationId("CreateProjectGroup")
@tag("web")
op createProjectGroup(@body group: WebCreateProjectGroup): { @statusCode status: 201; @body group: WebProjectGroup; }
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@patch
@route("/api/v1/web/project-groups/{id}")
@operationId("UpdateProjectGroup")
@tag("web")
op updateProjectGroup(@path id: string, @body group: WebUpdateProjectGroup): WebProjectGroup
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 409; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@delete
@route("/api/v1/web/project-groups/{id}")
@operationId("DeleteProjectGroup")
@tag("web")
op deleteProjectGroup(@path id: string): WebProjectGroupDeleteResult
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@patch
@route("/api/v1/web/projects/{projectKey}/general")
@operationId("UpdateProjectGeneral")
@tag("web")
op updateProjectGeneral(@path projectKey: string, @body input: WebUpdateProjectGeneral): WebProjectDetail
  | WebWorkspaceBadRequest
  | WebWorkspaceNotFound
  | WebWorkspaceConflict
  | WebWorkspaceUnprocessable
  | WebWorkspaceInternal;

/** Most recent failed automatic chat title generation attempt. */
model WebChatTitleFailure {
  backend?: string;
  error: string;
  occurred_at_ms: int64;
}

/** Single-source prompt template framing used to preview chat title instructions. */
model WebChatTitlePromptTemplate {
  before_instructions: string;
  after_instructions: string;
  empty_instructions_prompt: string;
  project_placeholder: string;
}

/** Eligible chat title backends, prompt framing, and most recent generation failure. */
model WebChatTitleStatusResponse {
  backends: WebWritingBackend[];
  prompt_template: WebChatTitlePromptTemplate;
  last_failure?: WebChatTitleFailure;
}

@get
@route("/api/v1/web/chat-titles/status")
@operationId("GetChatTitleStatus")
@tag("web")
op getChatTitleStatus(): WebChatTitleStatusResponse;
