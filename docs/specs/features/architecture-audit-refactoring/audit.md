# Architectural Audit: Subfleet Go Backend and API Contracts

Revision: `2f15f618d279330c6a491177ca6daecdaeb6021b` (`master`, synced with `origin/master`, clean working tree).  
Scope: `cmd/`, `internal/`, and `api/` (110 Go packages, 405 internal dependency edges).  
Excluded: `web/` (frontend), `tests/` (end-to-end test suite), local code style, and non-architectural behavioral issues.

## Executive Summary

The backend architecture is structurally sound. **No CRITICAL, HIGH, or MEDIUM architectural violations were found.**

The audit confirmed **18 LOW-impact structural findings** (all executing on normal production paths without causing current outages, data loss, or security bypasses; they represent structural debt that increases coupling and maintenance risk when these areas change). Finding #17 was introduced in `HEAD`; the remaining 17 predate that commit.

### Verified Architectural Strengths

- **Dependency graph:** Zero Go import cycles across all 110 local packages. The six `internal/domain/*` packages contain only 3 internal edges, all within `domain`. No `internal/usecase/*` package directly imports `repository`, `infra`, `api`, `app`, `config`, `database/sql`, or the MCP SDK.
- **Consumer-owned interfaces:** All 55 interfaces in `usecase` and `repository` and all checked controller ports have production compile-time implementation assertions (`var _ ... = (*...)(nil)`).
- **External API contracts:** All 15 custom operations in [main.tsp](../../../../api/operator/main.tsp) match [openapi.yaml](../../../../api/operator/openapi.yaml) and generated servers/client; the 3 streaming endpoints are specified and tagged `streaming`. No undocumented REST endpoints exist.
- **Composition and visibility:** `cmd/subfleet` and `internal/app` wire dependencies explicitly without global service locators; `controller/mcp` separates internal error causes from agent-facing replies, while the Operator API retains full diagnostics.

---

## Confirmed Findings (Ranked by Structural Priority)

All 18 findings have LOW operational impact and OCCURS likelihood on normal code paths.

### Group A. Layer Boundaries and Dependency Direction

#### 1. Two-phase `workflow` and `session` construction hides a reverse dependency
- **Location:** [internal/app/service.go](../../../../internal/app/service.go#L128-L136), [internal/usecase/workflow/service.go](../../../../internal/usecase/workflow/service.go#L17-L71), [internal/usecase/session/interfaces.go](../../../../internal/usecase/session/interfaces.go#L39-L50).
- **Violated boundary:** A mutable post-construction callback (`ObserveSessionEvents`, initialized `nil` under a mutex) works around a would-be `usecase/workflow -> usecase/session -> usecase/workflow` cycle.
- **Consequence:** `workflow.Service` is partially wired after `New(...)` until `internal/app` registers `sessions.RecordWorkflowEvent`; delegated workflow journaling relies on implicit wiring order.
- **Minimal fix:** Return the committed `workflow.Event` alongside `workflow.Run` on `usecase/mcp.Workflows` mutation ports and let the existing `usecase/mcp` orchestrator call `Sessions.RecordWorkflowEvent` for delegated callers.

#### 2. Workflow assignment delivery policy is encoded in session repository SQL
- **Location:** [internal/repository/session/turns.go](../../../../internal/repository/session/turns.go#L29-L34), [internal/repository/session/turns.go](../../../../internal/repository/session/turns.go#L185-L225), [internal/usecase/session/transitions.go](../../../../internal/usecase/session/transitions.go#L139-L152).
- **Violated boundary:** Business disposition rules for `pending_run_id` and `deferred_run_id` are derived inside the SQL `advanceSession` `UPDATE` from `WithContext`, acceptance, and terminal flags instead of being decided in `usecase/session`.
- **Consequence:** Understanding when subsequent prompts receive full workflow instructions requires inspecting SQL `CASE` expressions; delivery policy is split between the session actor and storage.
- **Minimal fix:** Derive an explicit `AssignmentDisposition` enum per `TurnUpdate` in `usecase/session` and execute that explicit disposition atomically in SQL.

#### 3. Composition root (`internal/app`) duplicates HTTP `Host`/`Origin` admission policy
- **Location:** [internal/app/web_admission.go](../../../../internal/app/web_admission.go#L26-L82), [internal/app/service.go](../../../../internal/app/service.go#L168-L172), [internal/controller/http/service.go](../../../../internal/controller/http/service.go#L95-L115).
- **Violated boundary:** Transport-level HTTP `Host`/`Origin` admission for the dedicated web listener is implemented in `internal/app`, duplicating request-checking logic in `controller/http` with different authority sets.
- **Consequence:** Two separate implementations of a local security boundary must be updated in lockstep.
- **Minimal fix:** Move dedicated web listener protection into `internal/controller/http`, sharing the `Host`/`Origin` check with explicit listener-specific authority predicates, while keeping listener selection in `internal/app`.

#### 4. `usecase/watch` owns HTTP rejection semantics (`403`/`404`)
- **Location:** [internal/usecase/watch/interfaces.go](../../../../internal/usecase/watch/interfaces.go#L57-L73), [internal/infra/operatorclient/client.go](../../../../internal/infra/operatorclient/client.go#L187-L203).
- **Violated boundary:** `watch.RejectionError` takes an HTTP status code, formats `"HTTP %d: %s"`, and classifies `403`/`404` inside `usecase/watch`.
- **Consequence:** Application logic is coupled to HTTP status codes instead of classifying transport rejections in the HTTP client adapter.
- **Minimal fix:** Classify `403`/`404` in `infra/operatorclient` into a `usecase/watch`-owned semantic error while preserving the exact `"HTTP %d: %s"` diagnostic text.

#### 5. `controller/setup` orchestrates instruction-file I/O and client settings selection
- **Location:** [cmd/subfleet/setup.go](../../../../cmd/subfleet/setup.go#L71-L117), [internal/controller/setup/service.go](../../../../internal/controller/setup/service.go#L36-L94), [internal/usecase/setup/service.go](../../../../internal/usecase/setup/service.go#L45-L85).
- **Violated boundary:** `controller/setup` invokes an I/O callback (`ResolveBody`), branches on `uninstall`, and normalizes the client name to pick client settings before `usecase/setup` normalizes the same name again to pick the installer.
- **Consequence:** Setup preparation and client normalization are split across CLI, controller, and use case.
- **Minimal fix:** Resolve the instructions body during CLI preparation (preserving separate config-load vs instruction-read error contexts and the Pi uninstall bypass), pass plain data with no I/O callback, and select client settings alongside installer lookup in `usecase/setup`.

#### 6. JSON tokenizer type (`jsontext.Value`) crosses the domain history contract inside `any`
- **Location:** [internal/utils/jsonopts/numbers.go](../../../../internal/utils/jsonopts/numbers.go#L10-L22), [internal/domain/session/history.go](../../../../internal/domain/session/history.go#L27-L36), [internal/usecase/transcript/subagent_args.go](../../../../internal/usecase/transcript/subagent_args.go#L89-L108).
- **Violated boundary:** `repository/session` and `operatorclient` decode numeric tool arguments into `jsontext.Value` inside `HistoryFacts.ToolArgs` (`map[string]any`), forcing `usecase/transcript` to type-switch on `jsontext.Value`.
- **Consequence:** Serializer-specific types leak through normalized domain data into use-case projection code.
- **Minimal fix:** Replace with a neutral exact-number representation at boundary codecs when revising the history contract (deferred to Tier 3).

---

### Group B. Provider, Profile, and Driver Isolation

#### 7. Tmux-specific `AttachHint` lives in `domain/session` and propagates unused into `webmonitor` and `watch`
- **Location:** [internal/domain/session/history.go](../../../../internal/domain/session/history.go#L11-L15), [internal/usecase/webmonitor/interfaces.go](../../../../internal/usecase/webmonitor/interfaces.go#L97-L102), [internal/usecase/webmonitor/service.go](../../../../internal/usecase/webmonitor/service.go#L66), [internal/controller/watch/viewdata/session.go](../../../../internal/controller/watch/viewdata/session.go#L30-L34), [internal/controller/watch/model.go](../../../../internal/controller/watch/model.go#L247).
- **Violated boundary:** `AttachHint` encodes tmux socket/pane fields in `domain/session`; `webmonitor` requires and discards hints on all three calls; `watch` maps `AttachHint` across `operatorclient -> usecase/watch -> controller/watch/viewdata` without rendering or using it.
- **Consequence:** Unnecessary map cloning under lock on web refreshes, bloated watch contracts, and tmux coupling in shared domain types.
- **Minimal fix:** Part 1 (immediate): narrow `webmonitor` to a faults-only snapshot (`InspectLiveFaults`) and remove unused `AttachHint` from `watch` projections while keeping Operator API intact. Part 2 (deferred to Tier 3): abstract the Operator API attach target when a second interactive driver is added.

#### 8. Antigravity tool wrapper normalization is duplicated in shared `usecase/transcript`
- **Location:** [internal/infra/driver/acp/antigravity/tools.go](../../../../internal/infra/driver/acp/antigravity/tools.go#L13-L85), [internal/usecase/transcript/subagent.go](../../../../internal/usecase/transcript/subagent.go#L10-L83), [internal/usecase/transcript/workflow.go](../../../../internal/usecase/transcript/workflow.go#L20-L66).
- **Violated boundary:** Native Antigravity wrappers (`ServerName`/`ToolName`/`Arguments`, `MCP Tool `, `Run `, `execute`) are interpreted both in the Antigravity profile and in the shared transcript projector.
- **Consequence:** Profile wrapper changes require coordinated edits across driver and projection layers.
- **Minimal fix:** Verify remaining raw producers and saved-history compatibility, normalize at the driver boundary, and remove redundant fallback logic from `usecase/transcript` (deferred to Tier 3).

#### 9. Shared `internal/config` owns driver profile rules and `domain/config` owns TCP socket mechanics
- **Location:** [internal/config/catalog.go](../../../../internal/config/catalog.go#L88-L129), [internal/domain/driver/driver.go](../../../../internal/domain/driver/driver.go#L7-L26), [internal/domain/config/web.go](../../../../internal/domain/config/web.go#L36-L105).
- **Violated boundary:** `resolveDriverAndProfile` encodes per-driver profile rules centrally; `domain/config/web.go` derives `tcp`/`tcp4`/`tcp6` listener mechanics and mixes startup fields into the live reload snapshot.
- **Consequence:** Adding a driver requires editing shared config code; `usecase/daemon` must manually restore startup fields on reload.
- **Minimal fix:** Move profile validation/defaults into registered driver decoders and listener socket derivation into outer config/app layers when adding new drivers or changing reload semantics (deferred to Tier 3).

#### 10. Antigravity ACP checks version bindings without routing executable operations
- **Location:** [internal/infra/driver/acp/antigravity/profile.go](../../../../internal/infra/driver/acp/antigravity/profile.go#L29-L55), [internal/infra/driver/acp/launch.go](../../../../internal/infra/driver/acp/launch.go#L51-L149), [internal/infra/driver/acp/antigravity/session.go](../../../../internal/infra/driver/acp/antigravity/session.go#L43-L49).
- **Violated boundary:** Compatibility table uses `Compatibility[struct{}]` and launch arguments are built directly in the root profile package rather than per-operation subpackages.
- **Consequence:** Adding a second incompatible Antigravity ACP CLI version will require refactoring `PrepareSession` to pass binding evidence and dispatch operations.
- **Minimal fix:** Extract a launch operation subpackage when a second distinct CLI version algorithm is needed (deferred to Tier 3).

#### 11. Mandatory no-op `Profile.IgnoreUpdate` on ACP base profile interface
- **Location:** [internal/infra/driver/acp/interfaces.go](../../../../internal/infra/driver/acp/interfaces.go#L95-L115), [internal/infra/driver/acp/generic/profile.go](../../../../internal/infra/driver/acp/generic/profile.go#L221-L224), [internal/infra/driver/acp/antigravity/profile.go](../../../../internal/infra/driver/acp/antigravity/profile.go#L223-L226).
- **Violated boundary:** A speculative filter method is required on the base ACP `Profile` interface even though both registered profiles unconditionally return `false`.
- **Consequence:** Dead callback plumbing on every active ACP update and mandatory no-ops for every profile.
- **Minimal fix:** Delete `IgnoreUpdate`, its callback wiring in `protocol.go`/`updates.go`, and both no-op implementations.

---

### Group C. Single Source of Rules, Contracts, and Cohesion

#### 12. Web SSE manually duplicates TypeSpec/OpenAPI wire structs
- **Location:** [internal/controller/web/stream.go](../../../../internal/controller/web/stream.go#L39-L56), [api/operator/main.tsp](../../../../api/operator/main.tsp#L640-L645), [api/operator/webapi/server.codegen.yaml](../../../../api/operator/webapi/server.codegen.yaml#L3-L9).
- **Violated boundary:** `webapi` prunes SSE payload models during generation, so `controller/web/stream.go` hand-declares four JSON structs (including untyped `Op string`).
- **Consequence:** Changes to SSE schemas in `main.tsp` do not fail compilation in `controller/web`, risking silent wire drift.
- **Minimal fix:** Retain TypeSpec-generated SSE payload models in `api/operator/webapi` (keeping the `[web, reload]` route filter) and encode directly with those generated types.

#### 13. Codex delegated pre-tool deny policy is split between `usecase/setup/codex` and `controller/hook/codex`
- **Location:** [internal/usecase/setup/codex/rules.go](../../../../internal/usecase/setup/codex/rules.go#L75-L138), [internal/controller/hook/codex/hook.go](../../../../internal/controller/hook/codex/hook.go#L159-L177).
- **Violated boundary:** The blocked async user-messaging tool list and delegated-session restriction are defined independently during hook installation and inside the Codex hook controller.
- **Consequence:** Updating the blocked tool set requires synchronized edits across two layers.
- **Minimal fix:** Centralize the Codex blocked tool list (matcher derivation + membership check) in a single pure stdlib-only leaf package consumed by both Codex modules.

#### 14. Subfleet hook ownership predicate (`commandHasSubcommand`) is triplicated
- **Location:** [internal/infra/setup/codex/hooks.go](../../../../internal/infra/setup/codex/hooks.go#L324-L384), [internal/infra/setup/claude/hooks.go](../../../../internal/infra/setup/claude/hooks.go#L284-L347), [internal/usecase/setup/codex/rules.go](../../../../internal/usecase/setup/codex/rules.go#L560-L581).
- **Violated boundary:** Three identical copies of `commandHasSubcommand` independently decide whether a hook command belongs to Subfleet across JSON file editing and Codex trust reconciliation.
- **Consequence:** Ownership matching changes must be synchronized in three files across two layers.
- **Minimal fix:** Introduce a setup-owned `HookSubcommand` value type with `Matches(command string) bool` in `internal/usecase/setup` and consume it across all three sites.

#### 15. `usecase/watch` maintains a redundant intermediate `HistoryEvent` model
- **Location:** [internal/usecase/watch/types.go](../../../../internal/usecase/watch/types.go#L138-L212), [internal/infra/operatorclient/mapping.go](../../../../internal/infra/operatorclient/mapping.go#L154-L190), [internal/usecase/watch/history.go](../../../../internal/usecase/watch/history.go#L80-L149).
- **Violated boundary:** `operatorclient` maps generated wire events to `watch.HistoryEvent`, which `usecase/watch` immediately reconstructs into `domain/session.HistoryEvent` for the shared `transcript.Projector`.
- **Consequence:** Redundant layer-to-layer model copies and mappings with identical event semantics.
- **Minimal fix:** Map directly to `domain/session.HistoryEvent` in `operatorclient`, use it in `watch.Batch`, and delete the duplicate history model in `usecase/watch`.

#### 16. Committed-view and live write-fault reconciliation is duplicated between `operator` and `webmonitor`
- **Location:** [internal/usecase/operator/service.go](../../../../internal/usecase/operator/service.go#L53-L85), [internal/usecase/webmonitor/service.go](../../../../internal/usecase/webmonitor/service.go#L256-L268).
- **Violated boundary:** Both monitoring use cases repeat the exact same `LastSeq`-matched live write-fault overlay rule on `domain/session.View`.
- **Consequence:** Two sites must stay aligned for monitoring fault display semantics.
- **Minimal fix:** Extract the shared monitoring read projection into a dedicated pure projection package (`internal/pkg/projection/session`) called only by `usecase/operator` and `usecase/webmonitor` (keeping it out of `domain/session` because `usecase/status` and `usecase/orchestrator` apply different live-fault rules).

#### 17. Pure `fileref` helper implicitly reads process environment (`os.UserHomeDir`)
- **Location:** [internal/utils/fileref/reference.go](../../../../internal/utils/fileref/reference.go#L149-L165), [internal/usecase/webmonitor/file_links.go](../../../../internal/usecase/webmonitor/file_links.go#L18-L19), [internal/usecase/webfile/service.go](../../../../internal/usecase/webfile/service.go#L72-L80).
- **Violated boundary:** Introduced in `HEAD`, `resolvePath` reads `os.UserHomeDir()` directly inside a pure shared helper.
- **Consequence:** Hidden ambient environment dependency inside file-grant resolution for `~/` paths.
- **Minimal fix:** Resolve the home directory once in `internal/app` and pass it explicitly alongside `cwd`.

#### 18. Redundant caller-controlled `FallbackToSessionStart` flag on `controller/hook` -> `usecase/clienthook`
- **Location:** [internal/controller/hook/interfaces.go](../../../../internal/controller/hook/interfaces.go#L39-L49), [internal/usecase/clienthook/service.go](../../../../internal/usecase/clienthook/service.go#L84-L160).
- **Violated boundary:** All direct-restore adapters (`claude`, `codex`, `pi`) unconditionally set `FallbackToSessionStart: true`, while `antigravity` takes the checkpoint-gated branch before the flag is read.
- **Consequence:** Controllers must encode a restore policy invariant owned by `usecase/clienthook`.
- **Minimal fix:** Remove `FallbackToSessionStart` from `hook.RestoreInput` and make the fallback intrinsic to `restoreDirect`.

---

## Prioritization Summary

- **Tier 1 (in scope for immediate refactoring):** #3, #12, #13, #14, #17, #11, #18.
- **Tier 2 (in scope for immediate refactoring, grouped with Tier 1):** #7 (part 1), #4, #15, #16, #2, #1, #5.
- **Tier 3 (deferred until product triggers occur):** #6, #7 (part 2), #8, #9, #10.

## Documented Limitation (Accepted Trade-Off)

- **Non-atomic workflow-to-session mirror window:** In [internal/repository/workflow/write.go](../../../../internal/repository/workflow/write.go#L147-L185), [internal/usecase/workflow/change.go](../../../../internal/usecase/workflow/change.go#L36-L41), and [internal/usecase/session/control.go](../../../../internal/usecase/session/control.go#L264-L272), a crash or journal write failure immediately after committing a workflow run can leave the session transcript copy missing while the authoritative workflow record is persisted. This matches [docs/specs/features/workflows/prd.md](../../../../docs/specs/features/workflows/prd.md#L55).

## Scope and Unchecked Limits

- **Verified:** Static dependency graph via `go list`, inspection of all 110 packages in `cmd/`, `internal/`, and `api/`, targeted unit test runs for `api/...` and `internal/controller/...`, and primary-source verification of all 18 findings.
- **Unchecked:** `web/`, `tests/`, full `task check` / integration / race runs, `oapi-codegen` / TypeSpec regeneration, live daemon or CLI provider execution, browser/TUI runtime interaction, alternative build tags or operating systems, and benchmarks.
- **Incidental non-architectural defects:** None confirmed.
