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
