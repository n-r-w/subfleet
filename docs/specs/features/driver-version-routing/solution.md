# Technical Solution: Isolating CLI Version and Terminal Profile Details in Drivers

## Problem Statement

Implementation details of specific backend CLI versions and specific terminal profiles currently leak into generic orchestration components that must not know about them:

- **Single-version protocol coupling in driver orchestration**: `internal/driver/pi`, `internal/driver/codex`, and `internal/driver/tmux` couple launch, argument handling, submission, observation, interruption, and recovery directly to one fixed CLI version instead of delegating execution through a version-routed boundary. Shared version probing in `internal/driver/common` records only a handler identifier string without dispatching executable operations. Supporting a behavioral change in a future CLI release would force version conditionals across driver orchestration and lifecycle paths.
- **Terminal profile leakage into generic tmux orchestration**: `internal/driver/tmux` embeds Antigravity-specific configuration defaults (binary name, data and agent directories), Antigravity's managed-agent Markdown frontmatter and default tool allowlist, and hardcoded Antigravity error labels instead of isolating them in `internal/driver/tmux/antigravity` and injecting them at application composition time.

Constraints:
- Launch, argument validation, submission, observation, interruption, and recovery operations must vary independently per CLI version route so a future release overrides only the changed operations while reusing the rest.
- Each backend starts with its existing single real production operation set; no synthetic second production algorithm is introduced.
- Operator API, MCP, and SQLite schema contracts stay unchanged; no backwards compatibility for internal persisted driver snapshot formats is required.

## Proposed Solution

Introduce a shared, immutable version-routing table in `internal/driver/common` that maps semantic version boundaries to typed executable operation sets, organize version-specific algorithms into per-operation subpackages under `pi`, `codex`, and `tmux/antigravity` so root driver packages own only generic orchestration and route composition, and isolate all Antigravity defaults, managed-agent definition formatting, and diagnostic labels out of `internal/driver/tmux` into `internal/driver/tmux/antigravity` wired at `internal/app`.

### Data Structures and Version-Routing Semantics

Each backend driver owns an immutable compatibility table parameterized by its operation-set type. A table defines an optional minimum supported CLI version, optional output prefixes stripped before parsing, and a collection of version routes. Each route binds a lower semantic version boundary, a stable handler identifier, a list of verified release versions, and the executable operation set for that range.

The version-routing boundary enforces external version parsing, route-table invariants, and binding checks in one place so inner runtime code always operates on an already-selected operation set:

- **Table invariants and normalization**: constructing a compatibility table validates that any configured minimum version and every route lower boundary are valid semantic versions, every route has a non-empty unique handler identifier, and no two routes share the same lower boundary, sorting routes once by semantic version precedence. A zero-value or empty table rejects probing and binding resolution with an explicit error and reports absence on default lookup.
- **Version selection during probing** (availability checks, launch preparation, cold resume preparation): parse the first non-empty line of `--version` output after stripping any matching prefix and optional leading `v` into a strict `major.minor.patch` semantic version (allowing optional prerelease and build metadata, compared via `golang.org/x/mod/semver`). If a minimum version is configured and the installed version precedes it, reject the executable without returning an operation set. Otherwise, select the route whose lower boundary is the greatest semantic version not above the installed version; if the installed version precedes every route boundary while still satisfying any configured minimum, select the route with the lowest boundary.
- **Verified-version warnings**: route selection depends exclusively on semantic version boundaries. The verified list is evidence, not a feature gate. For a version outside that list, log a best-effort warning with the installed version and selected handler. Do not include it in availability, Operator API, UI or agent output. Keep other diagnostics and probe failures visible.
- **Saved-binding resolution** (startup validation of persisted launches, process launch, retained-resource recovery): validate that the saved version is a well-formed semantic release satisfying any configured minimum, then look up the route matching the saved handler identifier. If the handler identifier is absent or unknown, return an error preserving the diagnostic wording `unsupported saved handler "<handler>" for CLI version "<version>"`. Resolving by saved handler identifier restores a surviving live resource with the exact operations that launched it, even if a later daemon release adds a higher-boundary route covering that same CLI version.
- **Default route lookup** (pre-probe operations executed before any CLI version is observed): return the operation set of the route with the highest lower boundary together with a presence flag, so callers handle empty tables explicitly without dereferencing a nil interface.

Route tables are immutable after construction and safe for concurrent reads without locking. Each live handle or protocol loop receives its resolved operation set at construction before any background reader or protocol goroutine starts, eliminating post-spawn mutation races.

### Shared Mechanism in `internal/driver/common`

`internal/driver/common` replaces its single-handler compatibility type with the parameterized compatibility table in the same change:
- Availability probing resolves the executable, runs the bounded `--version` probe, applies route selection, and returns catalog availability.
- Executable probing runs the bounded `--version` probe on a resolved executable path and returns both availability metadata and the selected operation set.
- Saved-binding resolution validates the saved semantic version and minimum floor and returns the operation set registered for the saved handler identifier.

### Per-Driver Version Routing and Profile Isolation

#### Pi (`internal/driver/pi`)
The root `internal/driver/pi` package owns only generic Pi driver orchestration (`Service`, `ConfigDecoder`, `SavedSelections`, handle lifecycle wiring, and the version-routing table). Each version-specific protocol algorithm lives in a dedicated operation subpackage named by responsibility, with files named after the concrete algorithm so future CLI releases can add an alternative algorithm file without modifying generic orchestration:

- `internal/driver/pi/framing` (`lf_jsonl.go`): strictly stdlib-only LF-JSONL wire framing and raw RPC `Command`, `Envelope`, `Acknowledgment`, and `ResponseData` wire types.
- `internal/driver/pi/launch` (`rpc_stdio.go`): exported structured launch `Snapshot` type, flag constants and `ConsumesLiteral` helper (reused by root `pi` and `pi.SavedSelections`), `extra_args` validation, argv construction for fresh launch and cold resume, RPC stdio process startup, and native conversation identity commitment (depends on `internal/driver/common`, `internal/usecase/session`, and `github.com/google/uuid`).
- `internal/driver/pi/settlement` (`agent_settled.go`): pure per-turn observation and settlement over `framing.Envelope` records (reset, message decoding producing `[]state.Progress`, and settlement producing `{Settlement, Aborted, HasFailure}`; depends on `pi/framing`, `internal/driver/common`, `internal/domain/session`, and `internal/usecase/session`).
- `internal/driver/pi/submission` (`correlated_steer.go`): correlated prompt submission, prompt disposition/acknowledgment decoding (`session.RefusalError`, `session.QueuedInputError`, `session.HandledInputError`), prompt-correlated `extension_error` diagnostics, steering follow-ups, interruption (`abort` / `unconfirmedAbort` gating), resume confirmation, and RPC stream dispatch receiving the selected settlement callbacks from root `pi` without importing `pi/settlement` (depends on `pi/framing`, `internal/driver/common`, `internal/domain/session`, `internal/usecase/session`, and `github.com/google/uuid`).

`pi` imports these subpackages in a strict DAG to compose its unexported `operations` route table without import cycles or extra exported interfaces.

- **Structured launch snapshot**: `pi/launch`'s structured snapshot stores immutable role and backend launch settings (matching `codex` and `tmux`) instead of pre-rendered CLI flags. On cold resume after a Pi CLI upgrade, `PrepareResume` re-probes the executable to bind the new route and `Launch` builds argv from the saved structured snapshot using the newly selected route's argument builder. `pi.SavedSelections` reads these structured snapshot fields together with `ExtraArgs` (preserving positional `@file` and flag-shaped operand rules using `pi/launch`'s flag helpers), matching `codex.SavedSelections` and `antigravity`.
- **Production route**: the default constructor registers one real route with lower boundary `1.7.0`, handler identifier `agent-settled-rpc`, verified release `1.7.0`, wired to the `pi/launch`, `pi/framing`, `pi/submission`, and `pi/settlement` implementations.
- **Lifecycle dispatch**:
  - YAML configuration validation checks `extra_args` using the default (newest) route's validator without probing the CLI.
  - Launch preparation resolves and probes the executable, then validates launch settings and builds the structured snapshot using the selected route.
  - Resume preparation decodes the structured snapshot, re-probes the executable, validates arguments with the newly selected route, and updates the binding.
  - Saved-launch validation decodes the structured snapshot, resolves the saved binding without running the CLI, and validates arguments with the resolved route.
  - Launch resolves the operation set from the prepared binding and passes it into process and handle creation before starting the background protocol reader goroutine, so native identity commitment, resume confirmation, submission, interruption, and stream observation all execute through the resolved operation set.

#### Codex (`internal/driver/codex`)
The root `internal/driver/codex` package owns only generic Codex driver orchestration (`Service`, `ConfigDecoder`, `SavedSelections`, handle command loop wiring, and the version-routing table). Each version-specific app-server algorithm lives in a dedicated operation subpackage named by responsibility, with algorithm-named files:

- `internal/driver/codex/framing` (`lf_jsonrpc.go`): strictly stdlib-only LF JSON-RPC wire framing, `Envelope`, `RPCError`, request/notification method constants (`item/started`, `item/completed`, `turn/completed`, `error`), and `Notification` envelope decoding shared by `codex/submission` and `codex/settlement` without cross-imports.
- `internal/driver/codex/launch` (`app_server_stdio.go`): exported structured launch `Snapshot` / plan type, sandbox mode constants, `ConfigOperand` helper (reused by root `codex`, `codex/session`, and `codex/submission`), `extra_args` validation, `CODEX_HOME` environment preparation, argv construction, and `app-server` stdio subprocess launch (depends on `internal/driver/common`, `internal/domain/config`, and `internal/usecase/session`).
- `internal/driver/codex/requests` (`server_requests.go`): replies to interactive Codex server requests (depends only on the standard library).
- `internal/driver/codex/settlement` (`turn_settled.go`): concrete turn-observer state and JSON-RPC notification observation, progress decoding, and turn settlement (depends on `codex/framing`, `internal/driver/common`, `internal/domain/session`, and `internal/usecase/session`).
- `internal/driver/codex/session` (`app_server_session.go`): JSON-RPC request/response transport (receiving the routed `answerRequest` callback for server-request dispatch), `initialize`/`initialized` handshake, and `thread/start` or `thread/resume` acquisition (depends on `codex/framing`, `codex/launch`, `internal/driver/common`, and `internal/usecase/session`).
- `internal/driver/codex/submission` (`turn_submission.go`): turn submission (`turn/start`), steering (`turn/steer` with delivery matching and early-notification buffering/flushing), sandbox policy mapping, and turn interruption (`turn/interrupt`), consuming `codex/session` and an explicit concrete callback struct populated by root `codex` from `codex/settlement`'s turn-observer state (`StartTurn`, `ActiveTurnID`, `MarkPartitioned`, `MarkTerminalOnly`, `AdvanceSegment`, `ClearTurn`, `Observe`) so `codex/submission` and `codex/settlement` remain decoupled and independently replaceable without introducing extra sibling interfaces (depends on `codex/framing`, `codex/launch`, `codex/session`, `internal/driver/common`, `internal/domain/session`, `internal/usecase/session`, and `github.com/google/uuid`).

`codex` imports these subpackages in a strict DAG (`codex -> submission -> session -> launch`, plus `codex -> {framing, launch, requests, settlement}`) to compose its unexported `operations` route table without import cycles or extra exported interfaces.

- **Routed extra-argument validation**: launch-time `extra_args` validation moves out of `decodeLaunch` into the version-routed operation set, invoked during launch preparation, resume preparation, saved-launch validation, and launch. YAML configuration validation uses the default (newest) route's validator without probing the CLI.
- **Production route**: the default constructor registers one real route with minimum version `0.136.0`, lower boundary `0.136.0`, handler identifier `app-server-rpc`, verified release `0.172.0`, prefixes `codex-cli` and `codex`, wired to the `codex/launch`, `codex/framing`, `codex/session`, `codex/submission`, `codex/settlement`, and `codex/requests` implementations.
- **Lifecycle dispatch**: availability checks, launch preparation, resume preparation, and saved-launch validation use the table uniformly. Launch resolves the operation set from the prepared binding and passes it into handle and protocol loop construction before starting the stdout scanner and protocol goroutines, so every protocol stage (including first-prompt thread acquisition and buffered or live notification observation) executes through the resolved operation set.

#### Tmux and Antigravity (`internal/driver/tmux`, `internal/driver/tmux/antigravity`, and `internal/app`)
Clean Architecture boundaries separate generic terminal management (`internal/driver/tmux`) from profile-specific behavior (`internal/driver/tmux/antigravity`), with concrete registrations wired in `internal/app`:

- **Per-operation subpackages in `internal/driver/tmux/antigravity`**:
  - Root `internal/driver/tmux/antigravity` (`registration.go`, `compatibility.go`) owns Antigravity's profile defaults, display label, compatibility route table, and the unexported `tmux.Profile` assembly struct (`var _ tmux.Profile = profile{}`).
  - `antigravity/launch` (`interactive_args.go`): `extra_args` validation, argv builder, saved-selection extraction, and native agent-name extraction (depends on `internal/driver/common` and `internal/driver/tmux`).
  - `antigravity/agents` (`managed_definition.go`): `.md` file extension, YAML frontmatter rendering, and default tool allowlist (depends on `internal/driver/tmux` and `go.yaml.in/yaml/v3`).
  - `antigravity/control` (`terminal_commands.go`): prompt validation and interrupt key (`Escape`) (depends only on the standard library).
  - `antigravity/readiness` (`prompt_screen.go`, `experiment_refresh_log.go`): prompt-screen blocking/ready detection and startup log readiness checks (depends on `internal/driver/tmux`).
  - `antigravity/discovery` (`presence_lock.go`): native conversation identity discovery from presence locks (depends only on the standard library).
  - `antigravity/status` (`conversation_summaries.go`): SQLite conversation summary lookup and idle detection (depends on `modernc.org/sqlite`).
  - `antigravity/transcript` (`full_jsonl.go`): stdlib-only full JSONL transcript reader, file-identity/shrink checks, and raw record decoder.
  - `antigravity/observation` (`transcript_sqlite.go`, `checkpoint.go`, `recovery.go`): turn observation, checkpoint record/planner application (`applyRecord`/`applyPlanner`), and interrupted/active recovery implementing `tmux.Observer` with a compile-time interface assertion, exposing non-`New*` `Begin` and `Restore` entry points returning `(tmux.Observer, error)` directly (satisfying `ifaceguard.cfg` `constructors` while returning an untyped `nil` `tmux.Observer` on settled recovery; depends on `internal/driver/tmux`, `internal/driver/common`, `internal/domain/session`, `github.com/samber/mo`, `antigravity/status`, and `antigravity/transcript`).

- **Isolating Antigravity defaults, definitions, and labels from `driver/tmux`**:
  - `internal/driver/tmux` defines one concrete profile-registration record carrying a terminal profile's display label, default binary, default data and agents directories, and `common.Compatibility[Profile]`. `internal/driver/tmux/antigravity` exports one registration function supplying Antigravity's defaults, display label, and version-routed compatibility table, and `internal/app` wires the same profile registration map into both `tmux.ConfigDecoder` (`internal/app/config.go`) and `tmux.Service` (`internal/app/service.go`). `tmux.ConfigDecoder` resolves `extra_args` validation from the registered table's default route, eliminating duplicate per-profile maps and keeping default-route config validation consistent with runtime routing.
  - Antigravity's native managed-agent definition format (`.md` extension, YAML frontmatter with `mainAgent`/`subagent`/`tools`, and default tool allowlist) moves out of `internal/driver/tmux/definition.go` into `internal/driver/tmux/antigravity`, exposed through `tmux.Profile`. `tmux.Profile` provides the profile's definition file extension and a pure definition-rendering operation. `driver/tmux` retains profile-agnostic instruction reading, stem sanitization, content hashing, materialization, and pruning: `driver/tmux` invokes the profile renderer once with the authored role name to obtain deterministic bytes for hashing into `subfleet-<stem>-<8hex>`, and once with that generated name to render the final file content. The persisted managed-agent definition record stores the profile-supplied file extension alongside the generated name, directory, and content (validated on decode as a safe local suffix without path separators while preserving existing `name` and `content` fields) so profile-less path resolution during reload pruning and cold-launch materialization stays self-contained; retained native-name path construction uses the profile's default-route file extension.
  - Hardcoded `"Antigravity"` wording in `driver/tmux` pane-exit and acknowledgment-timeout errors is replaced by the registered profile display label (falling back to the persisted profile kind or `"terminal"` when formatting a dead-pane diagnostic for an unregistered or empty persisted profile), preserving existing operator-visible error messages while removing Antigravity names from `driver/tmux`.
- **Version-routed `tmux.Profile`**:
  - `tmux.Profile` drops version-compatibility metadata and represents purely executable terminal-CLI operations (argument building and validation, saved-selection extraction, native agent-name extraction, managed-definition file extension and rendering, interrupt key, startup readiness, conversation identity discovery, idle detection, observation start, observation restoration, and prompt validation).
  - `internal/driver/tmux/antigravity` implements `tmux.Profile` with an unexported composable function-field structure (verified by a compile-time `tmux.Profile` assertion and inaccessible as an unsafe zero value outside the package). Its production compatibility table registers one real route with lower boundary `1.5.20`, handler identifier `interactive-transcript-sqlite`, verified releases `1.5.20`, `1.5.21`, and `1.5.22`, and the existing Antigravity version prefixes.
  - `tmux.Service` and `tmux.ConfigDecoder` store the injected profile-registration map keyed by profile kind, using presence-checked map lookups and explicit presence checks on default-route lookups so unregistered profiles or empty tables return explicit errors without panicking.
- **Lifecycle dispatch**:
  - Availability checks probe the executable through the profile's compatibility table.
  - Launch preparation and resume preparation verify `tmux`, probe the terminal CLI to select the version-matched `Profile`, and validate arguments with that selected `Profile` before recording the binding.
  - Launch resolves the `Profile` from the prepared binding, builds argv with it, and passes it into handle creation before starting any watcher goroutine.
  - Saved-launch validation resolves the saved `Profile` via saved-binding resolution and validates saved arguments with it.
  - Retained-resource recovery verifies the owned pane, dead-pane status, inspection-only mode, and pending-input state before resolving the saved `Profile`. Inspection-only cleanup and resource release do not require a supported saved `Profile` (using the profile kind's display label for dead-pane exit diagnostics), so orphaned panes with obsolete or corrupted saved handlers are still verified and cleanly closed. For settled reattachment, active observation, and interrupted draining, `Recover` resolves the saved `Profile` via saved-binding resolution, returns the verified handle alongside any binding error so recovery can close the pane cleanly, and otherwise binds the resolved `Profile` to the recovered handle before restoring observation.
  - Pre-probe static operations (YAML `ConfigDecoder`, operator `SavedSelections`, managed-agent materialization, and pre-launch `retainNative`) consistently use the profile's default (newest-boundary) route.

### Design Alternatives and Trade-Offs

#### Tmux-to-profile routing boundary: direct compatibility table vs dedicated resolver interface
- **Option 1 (chosen)**: `internal/driver/tmux` owns a single profile-registration struct carrying `common.Compatibility[Profile]`, default settings, and display label, returned by `antigravity` and wired once by `internal/app` into both `tmux.ConfigDecoder` and `tmux.Service`.
  - Reason: `tmux` already imports `internal/driver/common` and owns executable lookup and CLI probing uniformly with `pi` and `codex`. Consolidating registration into one `tmux`-owned struct avoids a forwarding wrapper interface, keeps `internal/app` free from importing `internal/driver/common`, prevents drift between config-time and runtime profile registration, and keeps all three drivers on one shared routing mechanism.
  - Trade-off: terminal profiles wired through `tmux` use `--version`-based probing unless a profile-specific probe hook is later added.
- **Option 2 (rejected)**: define a `ProfileResolver` interface in `internal/driver/tmux` implemented by a forwarding adapter in `internal/driver/tmux/antigravity`.
  - Reason for rejection: the adapter would only forward calls to `common` helpers without adding behavior, introducing an extra pass-through layer for one terminal profile.

#### Saved-binding resolution: lookup by saved handler identifier vs re-running version selection
- **Option 1 (chosen)**: validate the saved semantic version against syntax and any minimum floor, then look up the route by saved handler identifier.
  - Reason: a surviving process or tmux pane after a daemon restart was launched by the handler recorded in storage. If a newer daemon release adds a higher-boundary route covering that CLI version while keeping the older route, lookup by saved handler identifier restores the surviving resource with the matching protocol rather than rejecting it. Unknown or removed handler identifiers still fail validation.
  - Trade-off: manually editing the local SQLite database to pair a valid version with a different still-supported handler identifier resolves to that handler rather than failing as a version/handler mismatch. This risk is negligible for a single-owner local daemon.
- **Option 2 (rejected)**: require the saved handler identifier to equal the route newly selected for the saved version.
  - Reason for rejection: introducing a new route for a previously unverified version would break recovery of surviving terminal sessions launched under the older route.

#### Lowest-route lower boundary when no minimum version is configured
- **Option 1 (chosen)**: each route records the release version from which it was written (`1.7.0` for Pi, `1.5.20` for Antigravity), while `Minimum` is the sole rejection floor; versions below the lowest route boundary that still satisfy `Minimum` route to the oldest route with a log-only warning if unverified.
  - Reason: route boundaries document release provenance and activate automatically if an older compatibility route is later inserted below them, without conflating route boundaries with hard rejection floors.
  - Trade-off: while only one route exists and `Minimum` is empty, the lowest boundary does not restrict routing on its own; documentation and table tests must state this distinction clearly.
- **Option 2 (rejected)**: remove fallback below the lowest boundary and declare `0.0.0` on unbounded first routes.
  - Reason for rejection: loses the release provenance of the initial route and diverges from the separation between route boundaries and minimum-version rejection.

#### Accepted Limitations
- **Static operator saved-selection inspection and retained agent-name extraction**: `operator.SavedLaunch` and `driver.AgentReference` do not carry `HandlerID`. Accordingly, `pi.SavedSelections` and `codex.SavedSelections` stay standalone package functions (with `pi.SavedSelections` reading Pi's structured snapshot fields plus `ExtraArgs`), while `tmux.Service.SavedSelections` and retained-launch `retainNative` use the profile's default route rather than expanding `usecase/operator` and `domain/driver` contracts before any flag-parsing divergence exists.
- **YAML configuration validation**: startup and reload configuration decoding validates `extra_args` without probing CLI executables (matching the architecture rule that config validation performs no executable probes), using each driver's default (newest) route validator. Version-specific argument rules are enforced during launch preparation, resume preparation, saved-launch validation, and launch.

### Verification Approach

- **Shared routing unit tests (`internal/driver/common`)**: verify exact boundary matches, gaps between boundaries, prerelease precedence, versions below the lowest boundary routing to the oldest route, minimum-version rejection, unverified warnings independent of routing, unsorted route inputs, prefix stripping, route-table invariant rejection (invalid SemVer, empty or duplicate handler identifiers, duplicate boundaries), empty-table `Select`/`ResolveBinding`/`Default` behavior, and saved-binding lookup preserving the exact unsupported-handler diagnostic text.
- **Per-driver two-route tests (`pi`, `codex`, `tmux` with `antigravity`)**: construct two-route tables sharing real production operations while overriding one operation with distinguishable behavior. Verify actual invocation of the selected operation, minimum-version rejection versus successful routing without an operator warning, cold resume across routes (including Pi re-rendering argv from its structured snapshot and Codex enforcing the new route's `extra_args` rules), saved-binding recovery after restart, clean pane inspection/release when a saved handler is unsupported, and error handling for unregistered profile kinds.
- **Tmux profile isolation tests**: verify `tmux.ConfigDecoder`, managed-agent materialization/pruning (including `decodeDefinition` extension validation, profile-agnostic path resolution with non-`.md` test extensions, and deterministic hash-derived naming via `tmux.Profile`), and pane/submission diagnostics use injected profile defaults, definition rendering, and display labels without hardcoded Antigravity values in `internal/driver/tmux`.
- **Existing suites and documentation**: update the Pi snapshot inspection assertion in `tests/cases/drivers/pi/idle_continue.jsonc` for the structured Pi launch snapshot, update `docs/arch.md` and `docs/roadmap.md`, and run `task fmt`, `task fix_dry_run`, `task lint` (including `ifaceguard`), and `task check`.

## Overengineering and Overspecification Considerations

- **Parameterized route table (`common.Compatibility[T]`)**: required to unify version parsing, route selection, minimum enforcement, unverified warnings, invariant validation, and saved-binding lookup across Pi, Codex, and Antigravity without duplicating SemVer routing logic in three packages.
- **Per-driver operation subpackages**: required so version-specific protocol algorithms (`launch`, `framing`, `session`, `submission`, `settlement`, `requests`, `agents`, `control`, `discovery`, `readiness`, `status`, `transcript`, `observation`) are isolated from generic driver orchestration, independently replaceable per version route, and organized by operation rather than by version number.
- **Structured `pi.launchSnapshot` and routed Codex `extra_args` validation**: required so cold resume across CLI version routes actually applies the newly selected route's argument rules consistently across all three backends.
- **Antigravity profile extraction from `internal/driver/tmux`**: required to eliminate hardcoded Antigravity defaults, definition formatting, interrupt keys, and error labels from the generic terminal driver.
- **Deliberately omitted**: no second production algorithm per backend, no version-numbered package directories, no pass-through `ProfileResolver` wrapper between `tmux` and `antigravity`, and no `HandlerID` additions to `usecase/operator` or `domain/driver` contracts.
- **Left to implementer**: exact internal type names, helper decomposition within each subpackage, internal constructors for test route injection, and concrete test fixtures for two-route scenarios.

## Open Questions

No open questions.

## References

- `docs/roadmap.md` - active roadmap specifying CLI version-routed driver operations for Pi, Codex, and Antigravity
- `docs/arch.md` - architecture overview, driver boundaries, and CLI version compatibility behavior
- `ifaceguard.cfg` - interface ownership, strict compile-time assertion, and concrete constructor rules
- `internal/driver/common/probe.go` - current version probing, SemVer validation, and binding validation
- `internal/driver/pi/` - Pi RPC driver, launch snapshot, and selection reader
- `internal/driver/codex/` - Codex app-server driver, launch snapshot, argument validation, and selection reader
- `internal/driver/tmux/` and `internal/driver/tmux/antigravity/` - generic terminal driver and Antigravity profile implementation
- `internal/app/config.go` and `internal/app/service.go` - composition root wiring for decoders, drivers, and terminal profiles
