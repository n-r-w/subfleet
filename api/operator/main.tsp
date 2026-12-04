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

/** One configured agent and its backend's current availability. */
model Agent extends Availability {
  name: string;
  description: string;
  backend: string;
  driver: string;
  `model`?: string;
  tags: string[];
}

/** The catalog, optionally filtered by an operator-selected caller. */
model Agents {
  caller?: string;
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
  caller: string;
  agent: string;
  backend: string;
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

/** Sessions visible under the requested project and caller filters. */
model Sessions {
  caller?: string;
  sessions: Session[];
}

/** A committed event, encoded as one JSONL record or the data of one SSE message. */
model HistoryEvent {
  session_id: string;
  seq: int64;
  prompt_number: int64;
  kind: string;
  created_at: utcDateTime;
  @extension("x-go-type", "jsontext.Value")
  @extension("x-go-type-import", #{ path: "encoding/json/jsontext" })
  payload: Record<unknown>;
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
op agents(@query caller?: string): Agents
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };

@get
@route("/api/v1/sessions")
@operationId("GetSessions")
@doc("With project roots, use committed status to select all visible starting or running sessions and up to 20 visible inactive sessions from the last 24 hours, then apply any live write-fault state. Without project roots, return all visible sessions.")
op sessions(@query caller?: string, @query(#{ explode: true }) project?: string[]): Sessions
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: ErrorDetail; }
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

Entries are in ascending sequence order. Resume exclusively after after_seq or the last SSE id; when both are supplied, Last-Event-ID takes precedence for SSE. A cursor only selects position. Every new request selects its caller under the current policy; a live reader rechecks its already bound caller on reload. Use the raw streaming client rather than reading a live response to EOF.
""")
op events(
  @path id: string,
  @query caller?: string,
  @query(#{ explode: true }) project?: string[],
  @query @minValue(0) after_seq?: int64,
  @header("Last-Event-ID") lastEventId?: string,
): {
  @header contentType: "application/x-ndjson" | "text/event-stream";
  @body framed: bytes;
} | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: ErrorDetail; }
  | { @statusCode status: 404; @body detail: ErrorDetail; }
  | { @statusCode status: 406; @body detail: ErrorDetail; }
  | { @statusCode status: 500; @body detail: ErrorDetail; };
