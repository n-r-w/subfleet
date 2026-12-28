# Architecture: Live Workspace Monitoring

## Architectural Goals and Constraints

Meet [FRQ.01–13 and NRQ.01–04](prd.md) for the [developer review problem](problem.md). Time the start of reads, not their completion. Keep the existing daemon and browser, local Linux and macOS, CGO disabled. Do not keep a journal of saves, a second Git database or a polling loop.

## Key definitions and abbreviations

[Domain terms](problem.md#key-definitions-and-abbreviations). **Demand** is the set of views requiring current state on one connected page. **Coverage** describes what the OS can currently observe. An **invalidation** is a reason to read current state, not evidence that Git considers a file modified.

## System Context

Editors, agents and shell Git commands can change a checkout independently of Subfleet. A browser page can display different roots simultaneously. Several pages can observe the same physical checkout. [Center Stage integration](solution.md#integration-with-unified-center-stage) separates viewer visibility from the active Inspector panel and binds lazy context to a concrete patch. The registry of projects is not a request to observe all of them. The integration baseline is Project Workspace at local revision c78833cd, including the task/session and project/worktree variants of WorkspaceTarget, zero-chat navigation, checkout verification and the existing owner-specific purge on removal. Web Terminals sharing a physical cwd do not independently create demand. Existing browser admission, review and grant owners decide what each view can read.

## Solution Overview

A page declares its current interests over HTTP against an opt-in live web stream. The daemon resolves targets using existing ownership rules, shares OS coverage, and reports coalesced scope-specific signals on that stream. The page reads current state through bounded, authorized APIs. The first read after registration and after recovery closes gaps. Normal UI actions continue to use fresh server-side checks, never the displayed decoration as authority.

## Components

- **Workbench:** one demand owner per page aggregates visible consumers. It owns view state, selection, stale snapshots and the timing of query refresh, independently of native watcher lifetime.
- **Web controller:** validates generated Operator API requests and encodes cursor-free stream messages. Owns the consumer interfaces for subscription updates and current-state reads. No filesystem lookup in the transport.
- **Web monitor:** multiplexes the existing stream. It consumes a scoped invalidation feed without importing its implementation. Stream close releases interest. No filesystem event becomes a transcript event. The existing live publisher separates scoped Git writes from registry wakes for opted-in readers; confirmed owner removal reaches even dormant and standalone pages without waiting for a data read.
- **Live workspace use case:** owns effective demand, binding to an authorized target, shared resource accounting, event classification, batching, visibility grace, loss and recovery. No provider-specific data in its interfaces. It delegates target resolution, Git policy and file access to existing owners through consumer-owned ports.
- **Native adapters:** only physical notifications, lifecycle, path normalization, registration and loss detection. Linux uses explicit fsnotify directory registration; Darwin adapts only FSEvents interop through purego. No Git commands or UI policy here.
- **Existing read owners:** filebrowser, webfile, workbench review and workspace retain their authorization and current read semantics. Projectdir supplies the existing parsed, protected-path-filtered Git status for a compact decoration projection; workspace owns single-checkout row observations. Roster owns membership/counts, not newer branch, availability and status facts. Web monitor supplies scoped chat labels directly to the controller, and workbench refreshes a selected member without rediscovering sibling navigation. Files membership does not wait for ignore classification; the decoration read owns that step. Slow Git work is never on the event reader.

## Component diagram

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
  UI["`Workbench page`"] -->|Demand update| API["`Web controller`"]
  API -->|Replace interests| Live["`Live workspace`"]
  Live -->|Observe paths| Native["`Native adapters`"]
  Native -->|Signals and loss| Live
  Live -->|Invalidation feed| Monitor["`Web monitor`"]
  Monitor -->|Web SSE| UI
```

The diagram shows runtime observation, not Go imports. Authoritative reads remain separate: browser to web controller to existing read owners and their filesystem or Git adapters.

## Overengineering and Overspecification Considerations

- Complexity: a connection-scoped subscription update avoids reconnecting transcript streams on every expansion. Scope-specific identifiers avoid pushing contents or refetching unrelated worktrees. Native lifecycle ownership is justified by reproduced missed edits; see DEC.02. Bounded coverage avoids enumerating large ignored trees just to display a parent.
- Overall assessment: one owner per kind of state; no service, broker, persistence, CLI, user settings or alternate automatic scanning mode. Do not fork a general-purpose watcher or build an incremental search index.
- Specification boundary: [solution](solution.md) fixes contracts, recovery, load controls and mapping. Internal data structures and test fixture names remain implementation choices.

## Folder structure

Existing `web/src/state`, `web/src/components`, `api/operator`, `internal/controller/web`, `internal/usecase/webmonitor`, the existing read owners and `internal/app` are extended. New `internal/usecase/liveworkspace` is the use-case owner, `internal/infra/fswatch` the platform adapter. No top-level reusable module.

## Data Models

- Connection demand: ephemeral mapping of page-local keys to authorized view selectors, current revision and visibility. Owned by liveworkspace; invalid when the stream closes.
- Observation: shared coverage of physical paths with per-consumer interests, active or suspended state, readiness and failure reason. Owned by liveworkspace; native descriptors stay in the adapter. A shared Git common directory is not a checkout identity.
- View state: the page retains its last successful render for the same authorized target, independently of current refresh status. Status and aggregates are derived from Git, never persisted from watcher history.

## Programming Interfaces

The web controller consumes the demand writer and read capabilities. `webmonitor` consumes a feed factory; `liveworkspace` implements both writer and feed factory. `liveworkspace` consumes resolution and observation ports; existing use cases and infrastructure implement them. Shared transport model conversion stays at the controller boundary. Wire in `internal/app`. In particular, do not have `webmonitor` import `webfile`: the latter already imports `webmonitor`.

## Contracts

[Operator TypeSpec](../../../../api/operator/main.tsp) remains the external source of truth. Opt-in stream binding, a replace-demand request, scoped invalidations, bounded Files decorations and isolated worktree status reads are additive. [Detailed contract](solution.md#contracts). No change to MCP, durable history or task cursors.

## Key Behavior

Subscribe before baseline reconciliation. A read during a change leaves one pending refresh. Scope changes invalidate old callbacks and responses. Discover the true worktree and separate Git control paths. Ignore rules prune Git-only coverage, not Files access. On loss repair coverage before the final read. Manual refresh does not depend on monitor health.

## Configuration

No user-facing configuration. Bounded internal resource policies are independent of system limits; never modify host settings. Current release architecture and CGO-disabled targets stay intact.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

Cost follows the union of watched directories and active scopes. Linux initially enumerates covered directories; Darwin uses recursive streams only for recursive interests, and direct vnode observations for Host and other narrow interests. Only visible searches justify covering otherwise unobserved ignored subtrees. Hidden pages retain existing coverage briefly but cannot trigger automatic workspace reads, including from existing reconnect, outcome or fleet handlers. Prefer useful partial availability to repeated exhaustion.

### Security

Reuse existing browser authorization, origin checks, checkout validation, protected paths and token lifetime. A stream reference does not authorize file reads. Recheck access after replacement. Never use an arbitrary filesystem path from a client as a recursive root.

### Reliability and Observability

Record coverage state, resource pressure, collapse and recovery reasons in existing diagnostics. Visible warnings explain the actionable effect. A supported OS event is a hint, not a delivery guarantee; silent misses remain possible until focus, manual refresh or another relevant signal.

## Evolution, Compatibility, and Transition

Ship daemon and embedded UI together. Existing callers without monitoring continue to function. Preserve earlier file API defaults for non-Workbench callers. No persistent migration. Development references to the manual-only Project Files behaviour must be superseded when implemented.

## Architectural Decisions

- DEC.01: Scope by physical checkout, route by authorized consumer. Neither project nor chat alone distinguishes all cases.
- DEC.02: Use existing Linux bindings and adapt only Darwin interop. [Linux counterexamples](fswatch-assessment.md), [alternative probes](watcher-alternatives.md), and external macOS probe runs rule out assuming a turnkey watcher solves registration and routing. Do not copy ironpark's Tree, scanner, Git workers or Linux registration logic.
- DEC.03: Extend web SSE instead of opening another persistent connection per panel. Use a typed HTTP replacement for changing interests; avoid paths in stream URLs, unbounded query strings and cursor disruption.
- DEC.04: Keep notifications separate from data. No full changes payload just to colour a filename. Reuse existing Git parsing; do not make decorations depend on diff pagination or user-selected history.
- DEC.05: No periodic checks on healthy coverage. Recovery and explicit refresh are independent of this constraint. The cost is no maximum staleness guarantee after undetectable OS misses.

## Architecture Risks

- HIGH: silent stale paths after replacement. Require later-write tests, generation checks, per-root degraded state and post-registration reconciliation.
- HIGH: directory fan-out or constant Git work. Bound registration, batch hints, prioritize active views, and test that unrelated checkouts receive no Git reads.
- MEDIUM: foreign callbacks after cancellation or OS changes. Keep platform ownership isolated and test the adapted code on macOS, not just cross-compile.

## Trade-off/technical debt

Selective Darwin reuse avoids a separate build pipeline but makes Subfleet responsible for callback lifetime, compatibility and source attribution. Bounded search remains less than exhaustive on large trees.

## Assumptions

Local filesystems deliver ordinary events. Network mounts, cross-host writers and a silently malfunctioning platform API are not guaranteed. System-specific facts in the evidence files are measurements, not defaults.

## Open Questions

No unresolved architecture choices. Platform acceptance remains a future implementation check.

## Standards Deviations

None planned. No new framework, separate Go module or manual HTTP endpoint.

## References

[Problem](problem.md), [requirements](prd.md), [acceptance scenarios](scenarios.md), [technical solution](solution.md), [research](analysis.md).
