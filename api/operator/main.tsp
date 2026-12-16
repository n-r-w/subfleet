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

/** A verified target for attaching to a currently held tmux pane. */
model AttachHint {
  socket_path: string;
  pane_id: string;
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
  response?: string;
  failure?: Failure;
  /** The live storage diagnostic when a failed write changed state without adding an event. */
  write_fault?: Failure;
  has_runtime: boolean;
  attach_hint?: AttachHint;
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
  /** Identifies an invocation and its result within a turn. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  tool_id?: string;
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
