# Delivery plan: local Subfleet runtime

Deliver the [target picture](target-picture.md) in runnable slices. Each row below is one local commit after its checks. Current status is shown in the unit table. No backward compatibility or TypeScript data migration. See the [glossary](../../../terms.md) for the domain vocabulary.

## Strategy, components and invariants

Use the [technical solution](technical-solution.md) and [decisions](decisions.md) for data ownership, turn acceptance and failure semantics. The [architecture](../../../arch.md) defines package responsibilities, migrations, transport contracts and shutdown order. There is no separate infrastructure-first milestone. A production entry point must exercise every new production component; test-only helpers remain reachable only from the test suite; do not introduce dummy drivers, always-successful handlers, or staging-only commands.

## Unit tree

```mermaid
---
config:
  layout: elk
  flowchart:
    wrappingWidth: 700
    htmlLabels: true
---
flowchart TD
  T["`00a Go patch`"] --> A["`01 Initialize`"]
  V["`00b Integration discovery`"] --> A
  A --> B["`02 Discover agents`"]
  B --> X["`02a API test suite`"]
  X --> C["`03 Run Pi turns`"]
  C --> D["`04 Continue and stop`"]
  D --> M["`04a MCP tool replies`"]
  M --> E["`05 Codex turns`"]
  E --> F["`06 Antigravity turns`"]
  F --> Y["`06a Organize test support`"]
  Y --> G["`07 Recover sessions`"]
  G --> H["`08 Inspect activity`"]
  H --> I["`09 Reload policy`"]
  I --> J["`10 Stdio bridge`"]
  J --> K["`11 Terminal monitor`"]
  K --> L["`12 Initial schema`"]
  L --> N["`13 Operator history contract`"]
  N --> S["`14 Short watch command`"]
```

The order is sequential because successive units change shared assembly, configuration, contract generation, test fixtures or persisted state. Development and review use the main project checkout so the owner can inspect uncommitted changes. UNT.01 was transferred unchanged to the main checkout after its initial behavior review; subsequent implementation and reviews run there. Isolate test processes and data, not the source tree. The first unit tests SDK session binding and SQLite support through the real MCP endpoint. Each behavioral slice has a caller-visible result; test-only reorganizations preserve the existing results. Simulated external processes are test fixtures, not production components.

## Plan units

| Unit / status | Behavior and ownership | Verification and risk | Performer |
|---|---|---|---|
| UNT.00a / done (`6116ec8`) | Build and check with a Go 1.27 patch containing the standard-library fix for GO-2026-6859; retain the module-selected toolchain and avoid a global install. | Verify the actual toolchain and full lint on the first runnable slice. A VCS commit must contain only the toolchain patch, not the pending runtime dependencies. | Delivery owner |
| UNT.00b / done (`3b0452e`) | Let each test mode discover the packages allowed by its build tags, including integration-only test packages. Keep production coverage instrumentation, generated-file exclusions, race detection and the 80% threshold. | Reproduce the omitted package, then run `task check` on the first runnable slice and verify `tests/runtime` ran and contributed coverage. No new tests merely for the percentage. | Delivery owner |
| UNT.01 / done (`343816d`) | Initialize an orchestrator over `serve` and direct MCP HTTP. Introduce startup configuration, loopback admission, bound caller/depth, SDK handler, session identity allocation, SQLite initialization using embedded Goose migrations and lifecycle wiring needed for this operation. | Run the built binary, initialize two orchestrators, restart on the same isolated state and verify distinct persisted owners and token verifiers. Reject an invalid connection before initialization. High: leaking credentials or issuing an identity before commit. | SubAgentDeveloperComplex |
| UNT.02 / done (`31a3518`) | Discover permitted available agents over MCP; expose the same catalog and actual service health to the operator. Config resolves named instances and their typed driver settings for all three backends; backend-specific availability and version selection live with their adapters. Start the generated Operator contract with its real health/catalog routes. | Run discovery and health with controlled executable probes. Check valid and invalid tokens, depth, caller policies, two instances of one type, failures and incompatible versions. Medium: inconsistent catalog views. | SubAgentDeveloperComplex |
| UNT.02a / done (`47f01a4`) | Replace the mixed `tests/runtime` package with the single `tests/` itestkit suite for whole-service MCP/Operator scenarios. Migrate accepted initialization and discovery coverage; place standalone component checks beside their owners. Keep database setup and assertions about the persisted effects of an API call in the same whole-service case when they help prove its outcome. In the same working-tree migration, port both paused Pi tests to `tests/cases/drivers/pi/` and preserve their assertions about committed rows, event order and external process effects. Verify the replacements before deleting the legacy helpers they use and the final `tests/runtime` files. Keep the uncommitted Pi cases and Pi-specific support with UNT.03 for commit; the UNT.02a commit must work with the accepted initialization and discovery code alone. Do not retain duplicate hand-written E2E tests. | Compare the existing scenarios to their replacements, run `task itest` and the full gate, and verify that failures in observable behavior are still detected. Medium: losing a check during a change of harness. | SubAgentDeveloperComplex |
| UNT.03 / done (`8c27c7d`) | Submit the first Pi prompt and observe its outcome through `start`, `status` and `wait`. Add session actor/worker, normalized driver events, detached stdio, durable turns and history, live write-fault state and wakeups in their architectural owners. Add session diagnostics through the rotating logger. | Run the migrated Pi itestkit cases and commit them with the implementation. Preserve coverage of both paused Pi tests, including private fixture cleanup and single-submission evidence. Observe acceptance before completion, distinct owner-local IDs, progress, timeout without cancellation, backend exit and storage failure. High: misattributed turns or irreversible input after a failed commit. | SubAgentDeveloperComplex |
| UNT.04 / done (`05fe0cc`) | Control an existing Pi conversation with `send` or `stop`. Use the session actor's serialized commands, handle generations, idle release and persisted launch settings; drain owned work on graceful shutdown. | Exercise warm follow-up, steering, explicit stop, idle release and cold continuation through MCP. Assert the old handle cannot settle a new turn and shutdown releases only owned processes. High: duplicate submission or leaked native processes. | SubAgentDeveloperComplex |
| UNT.04a / done (`ddcbcbe`) | Apply the [MCP tool contract](../../../mcp-contract.md) to all seven implemented tools before adding another driver. Change presentation, not submission, ownership or persistence semantics. | Check advertised descriptions and inputs, exact success and error replies in both MCP representations, and actionable validation and uncertain-send errors. Keep independent evidence that original causes and process effects remain observable for the operator. High: leaking diagnostics or misrepresenting delivery. | SubAgentDeveloperComplex |
| UNT.05 / done (`dd66107`) | Delegate through a configured Codex backend using the existing session operations. The driver owns app-server negotiation, acquisition or resume, turn IDs, progress, interruption and process close. | Run SCN.01/02 with a controlled app-server process, including early notifications, active steering, resume ID mismatch and full refusal text. High: attributing one turn's completion to another. | SubAgentDeveloperComplex |
| UNT.06 / done (`e2dd37b`) | Delegate through Antigravity in a test-owned tmux session. The tmux driver owns the socket, pane, runtime logs and managed definitions. The profile handles readiness, identity, acknowledgment and observation. Save submission intent before terminal input. | Exercise SCN.01/02 with controlled terminal and native-state fixtures. Include acceptance, ambiguous input, interrupt, process exit, targeted release and immutable managed definition on relaunch. High: unintended input or release of the wrong resource. | SubAgentDeveloperComplex |
| UNT.06a / done (`9d239ac`) | Reorganize whole-service test support without changing behavior. Keep the single suite and necessary Go test entry points in `tests/`. Put daemon, state and SQLite support under `tests/internal/harness/`, transport support under `tests/internal/mcp/` and `tests/internal/operator/`, and controlled peers under `tests/internal/fixtures/{catalog,pi,codex,antigravity}/`. Keep the existing embedded data, JSONC cases and their assertions. | Compare the discovered case names and pass/skip sets before and after the move in both in-process and built-daemon modes. Preserve the component diagnostics checks, subprocess entry points, private resource cleanup and `task itest` invocation. Verify the full gate without new skips or production dependencies on test code. Medium: losing test discovery or launching the wrong test subprocess after splitting Go packages. | SubAgentDeveloperRegular |
| UNT.07 / done (`c787a85`) | Restore after abrupt exit, adopt a safely identified active tmux turn or reattach an already settled conversation with no pending input, release uncertain input without typing, and expose explicit failure when observation is impossible. Restore owner identity, saved results, cold sessions and retained resources before accepting new work. | Interrupt and restart an isolated Go daemon with each recoverability class in SCN.04. For a settled retained conversation, assert the recorded result is unchanged, no launch or input occurs on restart, and a later explicit follow-up uses the same pane. Inspect externally visible outcomes, preserved history through the session repository until the Operator view is added, and recorded native input count. High: replay or loss of committed work. | SubAgentDeveloperComplex |
| UNT.08 / done (`f08be01`) | Inspect project-scoped or unscoped sessions and recorded/live history via Operator HTTP. Generate the list and streaming client contracts, with a dedicated stream handler. The operator owns policy/view composition; SQLite owns filtered, paginated reads. | Run real HTTP clients for JSON, bounded JSONL and live SSE. Verify filtering before the window and limit, overlay agreement, replay/live order and cancellation of slow readers. Medium: displaying stale or unrelated work. | SubAgentDeveloperComplex |
| UNT.09 / done (`9641a88`) | Reload a valid configuration and change discovery, visibility and log level without stopping running work. Validate and materialize before publication; retained and in-flight references protect managed files. Return applied-with-warning on postpublication cleanup error. Complete admission and drain ordering for reload during shutdown. | Run SCN.03 through the reload endpoint, MCP and an open stream. Force validation, materialization and cleanup failures independently and observe the actual active policy. High: incorrect policy or deletion of a referenced file. | SubAgentDeveloperComplex |
| UNT.10 / done (`4b3dacc`) | Delegate through `subfleet mcp` over stdio with the same daemon, caller rules and seven tools. The bridge translates framing, not tool semantics. | Drive the executable on stdio; verify initialized headers/version, HTTP JSON and SSE replies, cancellation while waiting, transport errors, and close. Repeat the ownership and bound-caller negative cases on this transport. Medium: a blocked wait can prevent cancellation. | SubAgentDeveloperComplex |
| UNT.11 / done (`e4ab417`) | Inspect activity in `subfleet watch` for the working project's Git worktrees with the [donor's screen and controls](decisions.md#watch-screen-and-controls). Show how to configure one daemon with useful agent roles, delegate a task over MCP and follow it in the monitor. Maintain the project roadmap and isolate the verification runs. | Compare the donor and Go monitors on the same isolated session and event scenarios in wide and narrow terminals. Verify pane layout, selection, status colors, Markdown/code, folded and expanded tool calls, keyboard and mouse controls. Deliver an event while reading older history, verify the passage stays in view, then return to the bottom and verify live following. Check policy changes and clean exit. Exercise SCN.05 and distinguish actual platform/backend runs from simulations. Medium: exposing another project's history or hanging on exit. | SubAgentDeveloperComplex |
| UNT.12 / done (`b078ebc`) | Consolidate the unreleased SQLite schema increments into the single initial migration for fresh installations. Keep the final schema and the forward-only Goose migration mechanism unchanged. | Create a fresh database and repeat initialization, normal turn persistence and restart; reject an unknown newer schema. Compare the resulting schema and behavior with the pre-consolidation fresh database. No migration for transient development databases. Medium: dropping a constraint, index or persisted field. | SubAgentDeveloperRegular |
| UNT.13 / done (`0087019`) | Publish the facts in each Operator history event through a typed payload that `watch` consumes directly. The repository reads stored facts and retains observable field presence; the HTTP publisher defines public fields and omission. Preserve existing wire data, diagnostic details, framing, history order and visibility without changing the database schema, MCP tools or terminal display. | Compare JSONL and SSE records with the same published schema and the existing wire data, including absent, empty and false values. Verify prompts, correlated tool calls/results and outcomes through the monitor. Check the publisher independently of SQLite and inspect adjacent Operator reads for the same ownership problem. High: a lost diagnostic or correlation key can silently change the displayed history. | SubAgentDeveloperComplex |
| UNT.14 / done (`5d9c6d6`) | Open the existing project monitor with `sfw`. Prefer the executable beside the launcher, then use `subfleet` on `PATH`. Forward all watch arguments without changing the working directory. Ship the executable launcher alongside the built binary. | Invoke the shipped launcher from another project, with both or only one lookup candidate, paths and arguments with spaces, and a real binary. Check executable permissions, exit status, build output and user instructions. The standard unit checks apply. | SubAgentDeveloperSimple |

## Tests, assessments and exit criteria

For each behavioral unit the developer writes the failing test before the implementation, then runs tests covering the changed behavior. Verification uses real internal components and the public entry point and, where indicated above, the built process. Whole-service behavior observable via MCP or the Operator HTTP API is tested using itestkit. The suite in `tests/` embeds JSONC cases grouped by behavior under `tests/cases/`. See the [architecture](../../../arch.md) for the separation between suite entry points and test support packages. A case describes its requests and expected responses; shared Go handlers perform transport or fixture operations and do not implement scenario-specific assertions. Component tests live beside their owning code, with integration tags when they use real I/O or combine components. An API case may seed its isolated database and query it after the call to verify what was committed or rolled back. It can assert both the public response and the resulting rows; using SQL is not a reason to split the case. Checks of the repository itself, independent of an API scenario, belong beside the repository. Full tests do not depend on paid model responses or an existing daemon. Application runs use unique resources as specified in the [target picture](target-picture.md). No shared daemon or default tmux socket is used for testing.

Every row requires independent code-quality review by a SubAgentAnalyst. For rows with high consequences (01, 03-07 including 04a, 09, 13), a SubAgentAnalyst first reviews behavior against the approved documents. Apply the same behavior review to any other row if an unresolved implementation decision affects behavior or tests miss a defect. The delivery owner decides findings and verifies accepted corrections. The assessments are read-only and use the exact unit diff, [technical solution](technical-solution.md) and [decisions](decisions.md). After corrections, a SubAgentExtractor runs project checks: `task fmt`, `task fix_dry_run` with proposals reviewed, `task lint`, `task check`, and `task build`. Record total combined coverage and elapsed check time. Baseline `task check` failed in 0.05 s on the empty repository; compare growth against each passing predecessor as well, and justify material changes. No temporary production code remains at unit exit.

After the final unit, a SubAgentAnalyst reviews all changed documentation. **Verify implementation** checks the complete result against the approved scenarios. **User accepts result** is one final review, not a series of user approvals. **Report completion** records observed results, limitations, and deviations. Only native runs count as native evidence; inability to isolate a backend or lack of a platform is reported rather than inferred from a fixture or cross-build.

### First passing gate

UNT.00a, UNT.00b and UNT.01 passed formatting, fix dry-run (no proposals), lint including vulnerability scanning, race tests, and build on Go 1.27.4. The combined unit and integration run included `tests/runtime` and measured 83.0% coverage in 3.018 seconds. The empty baseline failed before running a test, so this is the first passing timing for later comparisons. The isolated Linux binary run established durable token issuance across abrupt daemon restart, not native backend or macOS acceptance.

### Discovery gate

UNT.02 passed the complete gate. Combined coverage reached 87.2%. `task check` took 3.73 seconds on the first run and 3.21 seconds on a warm repeat, 6.4% above the preceding 3.018-second baseline on the repeat. The runtime integration package took 1.204 and 1.197 seconds respectively, compared with 1.180 seconds for UNT.01, despite now exercising discovery over HTTP/MCP, controlled external version probes, and their cancellation. There was no repeatable increase above 10% on the warm full check or in that integration package. This result verifies discovery against controlled CLI outputs, not native turn execution.

### API suite migration gate

All seven MCP and catalog JSONC cases passed on the standalone migration commit, without Pi turn support. `task lint`, `task build`, `task test`, `task itest` and `task check` passed. Combined coverage was 87.1%; the first check took 4.02 seconds and the warm repeat took 3.27 seconds, 1.9% above the preceding warm run. The four test-owned Pi fixture cases passed separately in the in-progress UNT.03 checkout and are not part of this commit.

### First Pi turn gate

All 16 public API cases passed under the race detector, including nine with a controlled Pi process. Eight Pi cases also passed against the built Go daemon. The input-intent rollback case needs a test-only SQLite function and ran in-process; it confirmed that the spawned peer received no prompt. No native Pi, model or macOS run is claimed.

Formatting, fix dry-run (no proposals), lint, vet, unit tests, integration tests and build passed. Combined coverage reached 86.4% (80% required). `task check` took 4.51 seconds, then 3.94 seconds warm, up 0.67 seconds (20.5%) from UNT.02a. The additional test time is accepted for the nine Pi cases, which exercise real subprocesses and SQLite commits and rollbacks rather than replacing those boundaries with mocks. The unit and integration phases measured separately took 1.42 and 2.27 seconds; the public API test package took 1.72 seconds.

### Pi continuation and stop gate

All 37 public cases passed in-process. The isolated built Linux daemon passed 36; the input-intent rollback case uses a test-only SQLite function and ran in-process. These checks used controlled Pi peers and synthetic transcripts, not native Pi, providers or macOS. Formatting, fix dry-run (no proposals), lint, vet, unit and integration race tests and build passed. Combined coverage reached 85.9% (80% required).

The first `task check` took 9.61 seconds and the warm run took 6.62 seconds, 2.68 seconds (68%) above UNT.03. The public API package grew from 1.72 to 4.413 seconds as its suite expanded from 16 to 37 cases. The additional time is accepted for checks of actual idle release, owned process exit, cold continuation, and timed failure boundaries through MCP and SQLite.

### Agent-facing MCP contract gate

All 38 public JSONC cases passed in-process. The isolated built Linux daemon passed 37; the input-intent rollback case requires the in-process SQLite hook. A separate component test confirmed that the live diagnostic retains the original SQLite rollback cause and last committed sequence. Formatting, fix dry-run (no proposals), lint, vet, race tests and build passed. Combined coverage reached 86.5% (80% required).

The first `task check` took 8.89 seconds and the warm run took 7.38 seconds, up 0.76 seconds (11.5%) from UNT.04. Under the warm race/coverage run the integration test package took 5.139 seconds versus 4.413 seconds for the predecessor; the new live SQLite check took 0.11 seconds in the separate integration suite. The additional validation and diagnostic checks are retained to verify both sides of the MCP presentation boundary. These are controlled-peer results, not native backend or macOS runs.

### Codex delegation gate

All 67 public cases passed in-process, including 29 Codex cases. The isolated built Linux daemon passed 66; the Pi input-intent rollback case needs the in-process SQLite hook. Both live SQLite diagnostic subcases passed. Formatting, fix dry-run (no proposals), lint, vet, unit and integration race tests and build passed. The first combined check measured 86.5% coverage and the warm run 86.6% (80% required).

The first `task check` took 10.80 seconds; the warm run took 9.26 seconds, up 1.88 seconds (25.5%) from UNT.04a. The integration test package measured 6.245 seconds versus 5.139 seconds at UNT.04a. The added cost is accepted for the 29 controlled app-server scenarios verifying actual pipe traffic, durable turn attribution, refusal, interruption and release. Neither native backends nor macOS were exercised.

### Antigravity terminal delegation gate

All 95 public cases passed in-process. The isolated built Linux daemon passed 94; the Pi input-intent case requires the in-process SQLite hook. All 28 Antigravity cases passed in both modes with a controlled peer on private tmux servers. Named subprocess entry points and the live SQLite component checks were counted separately. No native CLI, model or macOS run is claimed. Formatting, fix dry-run (no proposals), lint, vet, race tests and build passed; combined coverage was 84.2% (80% required).

The first `task check` took 18.51 seconds, the warm repeat 15.80 seconds, up 6.54 seconds (70.6%) from UNT.05. The integration package took 13.571 seconds versus 6.245 seconds previously. The additional workload is accepted for the private tmux, native-state fixture and real SQLite checks needed to verify input ownership, settlement and cleanup. The emitted case names and final pass/skip outcomes in each mode form the baseline for UNT.06a.

### Test support reorganization gate

The public case names and final outcomes matched the pre-move inventories exactly in both modes: 95 passed in-process; 94 passed and the same Pi SQLite-hook case skipped against the built Linux daemon. All 28 private-tmux Antigravity fixtures ran in both modes. The separate diagnostic and fixture entry points also matched. The JSONC cases, fixture assets, `task itest` invocation and production code were unchanged.

Formatting, fix dry-run (no proposals), lint, vet, race tests and build passed. Combined coverage remained 84.2%. The warm check took 16.65 seconds versus 15.80 seconds before the move (+5.38%); the integration package took 14.372 seconds versus 13.571 seconds (+5.90%). Both increases are below 10%.

### Crash recovery gate

Follow-up completed after UNT.08 (`7a11f3f`). With the pane and native evidence intact, a saved handler/version mismatch produced an Operator diagnosis and verified release before MCP reconnected. The old answer survived; a follow-up was refused without a new launch or input. Bypassing only the handler comparison in a temporary build made the case fail at the pre-send history check. All project checks passed: 119 public scenarios, 99 passes/20 expected skips in-process and 117 passes/2 expected skips on the isolated Linux race-built daemon. All 21 recovery cases passed in built mode (19 abrupt restart). Warm combined check: 16.82 seconds at 81.7%, versus 16.30 seconds at 81.7% in UNT.08.

Formatting, fix dry-run (no proposals), lint, vet, unit and integration race tests and the build passed. The first combined check took 17.93 seconds at 80.9% coverage; the warm run took 16.19 seconds at 81.0% (80% required), compared with 16.65 seconds for UNT.06a. These in-process checks do not exercise daemon death.

Of 115 public scenarios, the uncached in-process suite passed 97 and skipped the 18 requiring an external daemon. The separate complete run against an isolated race-built Linux daemon passed 114, including all 20 recovery cases, and skipped only the in-process Pi SQLite-hook case. The four guarded peer entry points are not public cases. The restart tests used real process signals, private tmux and SQLite with controlled peers. The reservation-only case used a seeded equivalent after SIGKILL, not a crash at the exact creation instruction. Native backend and macOS execution were not verified.

### Operator inspection gate

All project checks passed. The first combined check took 19.61 seconds at 81.6% coverage; the warm run took 16.30 seconds at 81.7%, versus 16.19 seconds for UNT.07. The public suite had 118 JSONC scenarios: 99 passed in-process (18 abrupt-restart skips and one case-insensitive filesystem skip); 116 passed on the isolated Linux race-built daemon (one SQLite-hook skip and the same filesystem skip). All 20 recovery cases passed on the built daemon. In each mode six additional direct test results passed and four guarded subprocess entry points skipped. Real HTTP component tests checked incremental generated-client reads, truncation, disconnect and slow readers. The recorded [platform and stream limits](decisions.md#project-identity-for-execution-and-inspection) apply.

### Configuration reload gate

All project checks passed. The warm combined check took 18.366 seconds at 82.3% coverage, versus 16.82 seconds at 81.7% before reload. The root integration package took 15.923 seconds versus 14.507 seconds in the same check. Interleaved measurements put the additional package time for the 11 reload scenarios at roughly 1.2 to 1.6 seconds. All 11 passed in both modes. Of 130 public scenarios, 110 passed in-process and 128 passed on a private race-built Linux daemon; all 21 recovery cases passed on that daemon. The expected skips were unchanged: abrupt restarts require a separate process, the Pi SQLite hook requires in-process execution, and the Linux test volume does not support alternate case spellings.

### Public scenario readability

The separate test documentation change (`ae1a99e`) marks the setup, actions and assertions in all 130 public JSONC cases and makes the convention explicit for new cases in `AGENTS.md`. Every original fixture line and parsed value matched the pre-change tree. All project checks passed with the same public pass/skip counts as UNT.09 in both daemon modes. The warm combined check took 19.37 seconds at 82.3% coverage; its root integration package took 16.906 seconds.

### Stdio bridge gate

All project checks passed. The warm combined check took 19.33 seconds at 82.3% coverage versus 19.37 seconds at 82.3% before the bridge. The root integration package took 16.964 seconds versus 16.906 seconds. Of 134 public scenarios, 114 passed with an in-process daemon and 132 passed with the separate race-built Linux daemon; all four stdio cases passed in both modes through actual bridge processes. All 11 reload cases passed in both modes and all 21 recovery cases passed with the separate daemon. The expected skips match the pre-bridge suite. The controlled HTTP tests supplement the public cases for cancellation delivery and protocol framing; no native provider or macOS run is claimed.

### Project monitor gate

All project checks passed. Of 135 public scenarios, 115 passed using the in-process daemon and 133 passed with the separate Linux race daemon; the expected skips were unchanged. The monitor case passed in both modes. The first combined check took 20.85 seconds and the warm check took 19.33 seconds (root integration package: 16.708 seconds), versus 19.33 and 16.964 seconds before the monitor. Combined coverage was 82.2% versus 82.3%. The original 79.5% failure excluded counters from the separately built client processes; the final check instruments those processes without changing the coverage denominator or threshold.

The Go and pinned donor monitors passed the paired Linux PTY comparison at 138, 76 and 40 columns, including navigation, stable scrolling on live events, resuming follow, and restoration on quit, INT, TERM and HUP with the PTY open. This comparison used matched controlled HTTP data, not the donor daemon or native backend processes. The public case separately verified a real Go daemon, project-scoped recorded and live answers, and denial after reload. macOS was cross-built only; a real linked checkout and graphical clipboard interaction were not exercised.

### Consolidated SQLite schema gate

The single initial migration preserves the seven ordered SQL statements and the fresh application schema. Goose records the sentinel and application version 1 once. On reopen, credentials and version history stayed intact; a forced history-write error rolled back all application DDL and a retry succeeded. A newer database was refused without changing its logical schema or data. No conversion of previous development databases was implemented.

### Final runtime evidence

All project checks passed. The two Linux runs each included the same 135 public scenarios:

| Daemon mode | Passed | Skipped | Skip reasons |
| --- | ---: | ---: | --- |
| In-process | 115 | 20 | 19 abrupt-restart cases require a separate daemon; the test filesystem does not resolve alternate case spellings. |
| Supplied Linux race binary | 133 | 2 | The same alternate-case filesystem case; the Pi input-intent rollback case needs the in-process SQLite hook. |

At schema consolidation, all seven repository integration tests and the paired terminal comparison passed. The combined check took 21.84 seconds on the first run and 19.39 seconds warm (root integration package: 16.697 seconds), at 82.2% coverage. After the typed history change, the combined check took 24.86 seconds at 82.2% and 20.11 seconds warm at 82.3% (root package: 17.529 seconds). The last pre-change acceptance run took 19.613 seconds warm, with 16.987 seconds in the root package. The 135 public outcomes and skips in each mode remained the same.

The completed units describe the implementation. The gate exercised real Go processes on Linux, SQLite, controlled CLI protocol peers, and private tmux and PTYs. The donor comparison ran only the pinned watch client against controlled HTTP. No native Pi, Codex or Antigravity CLI turn, provider or model execution, donor daemon, linked Git worktree, physical-loss recovery, graphical clipboard, or user service-manager run was verified. macOS arm64 evidence is a cross-build only, not a runtime test.

For UNT.13, the published record schema, neutral repository facts, HTTP projection and generated watch consumer were checked separately. Eleven seeded before/after records matched as JSON values in JSONL and SSE, including empty, omitted and false members, original diagnostics and separate pane text; object member order changed. The real-daemon watch case verified the recorded prompt and answer independently and attributed two out-of-order results to the correct tools. Both daemon modes and the final paired Linux PTY comparison passed.

### Short monitor command

The build places `sfw` beside `subfleet`; the tracked launcher has Git mode `100755`. The process regression checked sibling precedence, PATH fallback, exact arguments, working directory and exit status. From another directory, `sfw --help` and `subfleet watch --help` produced identical output from the built binary. Both public matrices retained all 135 cases and their expected outcomes. The launcher regression ran separately. The warm combined check passed at 82.3% in 20.52 seconds (root integration package: 17.855 seconds), versus 20.11 and 17.529 seconds before the launcher.

## Dependencies and scope limits

Use the project stack and the local toolchain. Generated contracts, mocks and their sources are kept together. Project dependencies are within scope; global installs, remote refs and data migration from other installations are not. No additional service, compatibility layer, retries that resend prompts, or test-only production API. Batch sizes, local helper layout and exact terminal shades are left to the implementer.

## Open questions

None that block the plan. The verification limits are recorded in [Final runtime evidence](#final-runtime-evidence).
