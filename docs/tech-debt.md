# Technical Debt

Format each entry as `## TD.NN: <short title>` with bullets `**Location:**` (relative link), `**Observation:**`, `**Impact:**`, and optional `**Note:**`. Remove resolved entries instead of marking them closed.

## TD.01: File references with line ranges (including Unicode dashes) are not consistently linkified and positioned in preview

- **Location:** [internal/pkg/fileref/reference.go](../internal/pkg/fileref/reference.go#L29-L30), [web/src/utils/fileTokens.ts](../web/src/utils/fileTokens.ts#L4-L21), [web/src/components/fileviewer/CodeViewer.tsx](../web/src/components/fileviewer/CodeViewer.tsx#L25-L41)
- **Observation:** Line-locator parsing in `suffixLine` and `fragmentLine` only accepts an ASCII hyphen (`-`) for line ranges, so references using Unicode dashes such as `internal/infra/driver/codex/session/controls.go:154–175` (en-dash) are not recognized as file links. References with line locators (for example, `/tmp/eval-rm12-20261219/cq/repo/internal/infra/driver/codex/session/controls.go:154`) also need consistent linkification across UI surfaces and reliable positioning to the start of the target line/range when opened in preview.
- **Impact:** Operators cannot click line-ranged file citations produced by agents to jump straight to the referenced lines in the file viewer and must navigate to the file and line manually.
- **Note:** `CodeViewer` already supports `lineStart`/`lineEnd` highlighting and scrolling once parsed locators reach it; verify end-to-end locator extraction, linkification, and scroll positioning for both single-line (`:154`) and ranged (`:154–175` / `:154-175`) references.

## TD.02: Display home-relative paths with `~/` in the web UI

- **Location:** [web/src/components/SessionsPane.tsx](../web/src/components/SessionsPane.tsx#L363-L364), [web/src/components/SessionHeader.tsx](../web/src/components/SessionHeader.tsx#L112-L114), [web/src/components/Chats.tsx](../web/src/components/Chats.tsx#L21), [web/src/components/Changes.tsx](../web/src/components/Changes.tsx#L153-L154)
- **Observation:** UI components render full absolute workspace and session paths (such as `/home/<user>/dev/nrw/agent-rules-improvement`) verbatim instead of abbreviating the user's home directory prefix to `~/` (for example, `~/dev/nrw/agent-rules-improvement`).
- **Impact:** Full absolute home paths consume limited horizontal space across lists, headers, and metadata chips, causing earlier truncation and harder visual scanning.
- **Note:** The browser does not know the daemon host's home directory on its own, so shortening paths consistently across UI surfaces (while keeping full paths available in tooltips/copy actions as needed) will require exposing the home directory prefix or a display helper from the daemon API.

## TD.03: Audit and systematize icons across UI surfaces

- **Location:** [web/src/components/SessionHeader.tsx](../web/src/components/SessionHeader.tsx#L39-L48), [web/src/components/](../web/src/components/), [internal/controller/watch/](../internal/controller/watch/)
- **Observation:** Icons are picked ad hoc per component without a shared semantic mapping. For example, `SessionHeader` uses `BranchesOutlined` (commonly associated with Git branches and VCS operations) on the active workflow tag rather than a workflow/process icon.
- **Impact:** Semantically mismatched or inconsistent pictograms across views make status badges and controls harder to scan and can mislead operators about what an indicator represents.
- **Note:** Inventory all `@ant-design/icons` usages in the web UI (as well as glyphs/symbols in the TUI), define a consistent icon-to-concept mapping, and replace mismatched icons.

## TD.04: Share the common execution lifecycle after RM12

- **Location:** [Managed execution](../internal/usecase/execution/chat_actor.go), [delegated execution](../internal/usecase/execution/runtime.go), [turn rules](../internal/domain/execution/turn.go)
- **Observation:** Managed and delegated conversations separately coordinate shared attempt progression, effect permission, worker completion, interruption and release.
- **Impact:** Fixes to a common transition can reach just one kind of conversation.
- **Note:** Separate post-RM12 refactoring (FND.18). Keep managed readiness, binding, queue and delegated identity distinct.

## TD.05: Separate Stop policy from its transaction

- **Location:** [Stop persistence](../internal/repository/execution/stop.go), [branch scope](../internal/domain/branch/scope.go), [Fleet](../internal/usecase/fleet/service.go)
- **Observation:** SQL and repository code still classify active or retained work, cleanup and completion in addition to persisting the reviewed scope and exclusion.
- **Impact:** Admission, interruption and restart cleanup can disagree when attempt semantics change.
- **Note:** Separate post-RM12 refactoring (FND.20). Preserve transactional scope revalidation and exclusion installation.

## TD.06: Use the committed managed version for live faults

- **Location:** [Managed actor](../internal/usecase/execution/chat_actor.go), [chat writer](../internal/repository/execution/chat.go), [task reader](../internal/usecase/webmonitor/tasks.go)
- **Observation:** The actor predicts the writer's final version and the reader overlays an entire matching chat state.
- **Impact:** A fault can mask independently updated controls or Stop state. Use the committed result and overlay only fault-owned facts (FND.28).

## TD.07: Consolidate task ancestry lookups

- **Location:** [Task query](../internal/repository/inspection/tasks.go), [task members](../internal/repository/inspection/task_activity.go), [activity attribution](../internal/repository/activity/write.go)
- **Observation:** Reads and writes resolve the same top-level owner through several relational paths.
- **Impact:** Lineage changes require coordinated updates. Check query cost on the activity write path before consolidating (FND.30).

## TD.08: Keep queue availability and claim decisions aligned

- **Location:** [Queue controls](../internal/domain/chat/controls.go), [automatic advance](../internal/usecase/execution/chat_events.go)
- **Observation:** Explicit resume availability and claim repeat conditions, and automatic advance rechecks the Stop state.
- **Impact:** A future condition may enable an action that the writer will not perform (FND.31).

## TD.09: Propagate managed Stop attribution

- **Location:** [Settlement](../internal/usecase/execution/stop.go), [chat response](../internal/controller/web/commands.go), [timeline](../internal/repository/inspection/task_activity.go)
- **Observation:** Current chat and historical activity separately infer user attribution from a stopped outcome.
- **Impact:** Adding a cancellation source would require coordinated reader changes to preserve the winning cause (FND.34).

## TD.10: Clarify the managed ACP retry barrier

- **Location:** [ACP retry](../internal/infra/driver/acp/submission/retry.go), [execution events](../internal/usecase/execution/chat_events.go)
- **Observation:** After input dispatch the managed adapter emits a retry barrier but ignores its answer and declines replay.
- **Impact:** The contract obscures the difference between refreshing evidence and granting permission. Preserve the prohibition on replay without positive evidence of non-execution (FND.37).

## TD.11: Share verified delegation membership

- **Location:** [MCP recording](../internal/usecase/mcp/call.go), [activity projection](../internal/repository/inspection/actions.go)
- **Observation:** Recording and projection separately list the delegation operations that produce verified actions.
- **Impact:** A new operation could be recorded but missing from history or counted twice (FND.38).

## TD.12: Consolidate repeated Pi identity and idle checks

- **Location:** [Pi launch](../internal/infra/driver/pi/launch/managed_bridge.go), [managed session](../internal/infra/driver/pi/submission/managed_session.go), [native state](../internal/infra/driver/pi/submission/get_state.go)
- **Observation:** Launch paths repeat ID resolution, and cold qualification repeats common checks on a single native state response.
- **Impact:** Native identity or readiness changes can produce inconsistent acceptance. Keep the extra saved-history and directory checks (FND.41).

## TD.13: Clarify ownership of instruction composition

- **Location:** [Execution guidance](../internal/usecase/execution/chat_actor.go), [Pi refresh](../internal/infra/driver/pi/launch/managed_bridge.go), [ACP delivery](../internal/infra/driver/acp/submission/managed.go)
- **Observation:** Opening and refreshing a handle combine frozen instructions and current guidance in different places.
- **Impact:** A change to composition may reach only some launches or later turns. Keep native delivery adapter-specific (FND.43).

## TD.14: Keep UI status and badge labels concise instead of grammatically verbose

- **Location:** [web/src/utils/format.ts](../web/src/utils/format.ts#L86-L136), [web/src/components/](../web/src/components/)
- **Observation:** Compact UI controls, badges, and status indicators tend to use longer grammatically inflected or multi-word English labels (for example `Errored` instead of `Error`, `Faulted` instead of `Fault`, or verbose status strings like `Waiting on subagents` / `Lifecycle Failure`) instead of short, scannable tokens.
- **Impact:** Extra characters waste limited horizontal space in narrow sidebars, headers, and pills, causing unnecessary wrapping or truncation.
- **Note:** The `Errored` / `Faulted` summary pills in the sessions pane header were removed in `7f15037`, but the guideline applies across all compact UI labels: audit remaining web UI (and TUI) badges, counters, and status labels and shorten them where concise nouns/tokens are clearer.

## TD.15: Expose context window usage across managed drivers, Operator API, and Web Workbench composer

- **Location:** [ACP updates](../internal/infra/driver/acp/updates/updates.go#L267), [Pi](../internal/infra/driver/pi/), [Codex](../internal/infra/driver/codex/), [managed chat](../internal/domain/chat/), [Operator API](../api/operator/main.tsp), [Composer](../web/src/components/Composer.tsx)
- **Observation:** ACP handles `KindUsageUpdate` as a step boundary. Context window usage is not propagated end to end from managed drivers through chat state and the Operator API to the Workbench.
- **Impact:** Operators cannot tell how much context remains before sending another message or attachment.
- **Note:** Expose usage and capacity as optional telemetry per driver. When available, show a compact 26x26px circular ring in the composer with the percentage inside and a hover card displaying exact token numbers (`<used>/<limit> (<pct>%)`) and a progress bar (without internal estimation notes). Omit the indicator when usage is unknown.
