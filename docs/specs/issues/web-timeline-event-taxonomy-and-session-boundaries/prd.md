# Idea: Current-Agent Timeline Boundaries, Strict Domain Icons, and Unified Event Grammar

## Definitions

- **Current agent timeline**: The chronological event stream of the inspected agent — orchestrator events in Main Chat / External Session, or the selected subagent's events in Subagent Detail.
- **Domain icon vocabulary**: The fixed set of `16px` entity icons in `EntityIcon` separating Subfleet system/orchestration domains (`setup`, `workflow`, `subagent`, `wait`, `system`) from ordinary/external tools (`tool`) and reasoning (`thinking`).
- See also [problem.md](problem.md), [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md), and [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md).

## Context and Problem

See [problem.md](problem.md). Both Web Workbench timelines currently leak child subagent workflow events into the parent timeline with misleading indentation, overload icons across unrelated domains (`Setup` wearing the subagent icon), fail to distinguish `Start`, `Send`, `Stop`, and `Finished` delegation rows, let single-target `Wait` rows masquerade as subagent rows (and hide routine waits in external sessions), and render equivalent events differently in Main Chat versus Subagent Detail.

## Goal

Make both Web Workbench event streams strictly scoped to the currently inspected agent, strictly chronological, and immediately scannable through one unified domain icon vocabulary and explicit action grammar shared identically by Main Chat, External Session, and Subagent Detail.

## Affected Scenarios

- Monitoring a managed chat or external orchestrator session with parallel subagents of the same role (for example, two concurrent `coder` subagents plus a reviewer).
- Tracking when an orchestrator starts a subagent, sends a follow-up message, waits (including active waits and timeouts), stops a subagent, and observes its completion.
- Inspecting an individual subagent's transcript (including its own workflow transitions and any nested subagents it delegates) from the right-hand `Activity` panel.
- Reviewing session initialization (`Setup`), read-only Subfleet queries (`Workflows · ...`, `Subagents · ...`), ordinary/external tool calls, and backend diagnostics (`Diagnostic`, `Interrupted`).

## Scope and Non-Scope

### In Scope

- Enforcing a strict current-agent session boundary in Main Chat and External Session timelines (omitting child subagents' internal workflow events, fake `sf-subagent-step` indentation, and redundant role pills on workflow rows).
- Establishing strict domain icon separation in `EntityIcon`: dedicated `setup` (`⚙`) and `system` (`ⓘ`) icons, keeping `tool` (`🔧`) exclusively for ordinary/external tools, `workflow` (`⑂`) for workflow queries and transitions, `subagent` (`🤖`) for subagent operations, `wait` (`🕒`) for waits, and `thinking` (`🧠`) for reasoning.
- Explicit, uniform action-verb grammar (`Start ·`, `Send ·`, `Stop ·`, `Finished ·`, `Wait ·`) shared across Main Chat, External Session, and Subagent Detail.
- Explicit `Finished ·` subagent completion rows in the parent timeline (replacing silent folding of `turn_finished` into `Start`/`Send`) with exact completion timestamp, outcome/stopped status, and expandable summary/error details.
- Always-visible `Wait · <targets>` rows across both managed chats and external sessions without copying full single-target launch descriptions onto collapsed headers.
- Unifying workflow transition and system/diagnostic row presentation between Main Chat and Subagent Detail (dropping redundant `Stage changed`, square-bracket `[role]` formatting, and inconsistent pill/tag styling).
- Updating [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) upon implementation to reflect the superseding rules.

### Out of Scope

- Changing how right-panel `Activity` cards or `SessionHeader` display active workflow stages.
- Collapsible intermediate step grouping (`RM22`), compact expanded tool bodies (`RM23`), quiet-chrome header/floating-scroll migration (`RM21`), and subagent transcript backward pagination (`RM28`), while maintaining full compatibility with all four.
- Terminal monitor (`subfleet watch`, planned for removal in `RM27`).

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Strict current-agent session boundary):**
  - Main Chat and External Session timelines display only events belonging to the orchestrator itself: conversation (`Prompt`, `Answer`, `Thinking`), ordinary/external tools, `Setup`, the orchestrator's own workflow queries and transitions, the orchestrator's own subagent operations (`Start`, `Send`, `Stop`, `Wait`, `Subagents · ...`, and subagent `Finished` outcomes), and system/diagnostic notices.
  - Child subagents' internal workflow transitions are never mixed into the parent timeline; each subagent's live workflow stage stays visible on its right-panel `Activity` card and `SessionHeader`, and its full transition history lives in its own Subagent Detail transcript.
  - Remove `sf-subagent-step` indentation, left vertical bars on flat timeline rows, and grey role pills on workflow rows so every row aligns cleanly on one flush-left chronological axis.
- [X] **FRQ.02 (Strict domain icon vocabulary):**
  - Ordinary and external tools (`read`, `bash`, foreign MCP tools) exclusively use the muted `tool` (`🔧`) icon and never share an icon with Subfleet setup, workflow, or subagent operations.
  - Subfleet session initialization (`init` / `Setup`) uses a dedicated `setup` (`⚙`) icon rather than the subagent icon.
  - Workflow queries (`Workflows · 5 available`, `Workflows · None active`, `coding · Inspected · ...`) and workflow transitions (`coding · scope → implement`, `coding · exited`) use the `workflow` (`⑂`) icon, with read-only queries styled subtly calmer than real state transitions.
  - Subagent operations (`Start`, `Send`, `Stop`, `Finished`, `Subagents · ...`) use the `subagent` (`🤖`) icon, with read-only queries styled subtly calmer than lifecycle actions.
  - Waits exclusively use the `wait` (`🕒`) icon; reasoning uses `thinking` (`🧠`); system lifecycle and backend failure observations (`Diagnostic`, `Interrupted`, `Session error`, `Suspended`) use a dedicated `system` (`ⓘ`) icon.
- [X] **FRQ.03 (Explicit delegation action verbs and uniform clickable targets):**
  - Delegation lifecycle rows render with an explicit muted verb prefix followed by the clickable subagent target link across both Main Chat and Subagent Detail:
    - `🤖 Start · <role>: <description>` (initial subagent launch)
    - `🤖 Send · <role>: <description>` (follow-up message to an existing subagent)
    - `🤖 Stop · <role>: <description>` (stop request)
    - `🤖 Finished · <role>: <description>` (subagent turn settlement)
  - Eliminate divergent formats (`Started · <role>`, `Start [<role>] · <description>`, and bare verb-less links) so every delegation action reads identically regardless of view or data source.
- [X] **FRQ.04 (Explicit subagent completion rows):**
  - Render subagent turn completions as explicit `🤖 Finished · <role>: <description>` rows in chronological order at completion time instead of silently folding `turn_finished` into the preceding `Start`/`Send` row.
  - Show baseline completion with the clean base icon, failure with the red corner cross on the icon, and non-baseline stops with a trailing `Stopped` (and attribution tooltip), with expandable result/error summary when present.
  - Keep active in-progress subagent status (`pending` pulsing blue dot) visible on `Activity` cards and active `Start`/`Send`/`Wait` calls while work is running.
- [X] **FRQ.05 (Always-visible, unmistakable `Wait` rows):**
  - Display `subagent_wait` rows in **both** managed chats and external sessions; never hide routine waits.
  - Format collapsed wait headers uniformly as `🕒 Wait · <roles>` (for example, `Wait · arch-assessor` or `Wait · coder ×2, behavior-assessor`), never repeating a single target's full launch description on the collapsed row while preserving full target descriptions in tooltips and expandable wait target chips.
  - Show the unified pulsing blue dot on `🕒` while actively waiting, trailing `Timed out` / `Canceled` / `Inactive` notes when applicable, and execution duration beside `HH:MM`.
- [X] **FRQ.06 (Main Chat and Subagent Detail symmetry):**
  - Both Main Chat and Subagent Detail share identical row rendering for workflow transitions (using `WorkflowLabel` without redundant `Stage changed` prefixes), delegation actions (`Start`/`Send`/`Stop`/`Finished`), waits (`Wait · <roles>`), read-only Subfleet calls, tools, thinking, and system/diagnostic events (`Diagnostic` carries real backend runtime/retry/stderr error messages).

### Non-Functional Requirements

- [ ] **NRQ.01 (Compatibility with existing guidelines and planned features):**
  - Preserves four-tier horizontal information display priority (`ISS.45`, Section 6 of [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md)), unified `HH:MM` and elapsed-duration formatting (`ISS.43`), and quiet-chrome header/scroll rules ([ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md)).
  - Aligns cleanly with planned features: `RM22` folds succeeded read-only Subfleet calls (`Setup`, `Workflows · ...`, `Subagents · ...`, `Inspected`) alongside tools/thinking while pinning `Start`, `Send`, `Stop`, `Wait`, `Finished`, and current-agent workflow transitions; `RM23` bounds expanded tool/Subfleet/wait bodies; `RM28` virtualizes and paginates the aligned Subagent Detail stream.
- [ ] **NRQ.02 (Verification and documentation sync):**
  - Implementation updates [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) Section 5 (superseding silent completion folding and external-session wait suppression), refreshes affected unit/component/E2E tests, and passes full project checks (`task fmt`, `task lint`, `task check`, Vitest) plus visual verification in dark and light themes.

## Justification of Requirements

- `FRQ.01` closes `PRM.01 / PRB.01` by removing leaked child subagent workflow events, fake indentation, and ambiguous role pills from Main Chat.
- `FRQ.02` closes `PRB.02` by separating `Setup` (`⚙`) and system notices (`ⓘ`) from `subagent` (`🤖`) and keeping `tool` (`🔧`) strictly for non-Subfleet tools.
- `FRQ.03` and `FRQ.04` close `PRB.03` by making `Start`, `Send`, `Stop`, and `Finished` immediately distinguishable and surfacing subagent completions chronologically.
- `FRQ.05` closes `PRB.04` by making waits always visible across all session kinds and preventing single-target waits from mimicking subagent rows.
- `FRQ.06` closes `PRM.03 / PRB.05` by establishing one shared event grammar across Main Chat and Subagent Detail.

## Critical Scenarios

- **SCN.01 (Parallel same-role subagents in Main Chat):** An orchestrator starts `coder` (Track B1), `coder` (Track B2), and `behavior-assessor`, waits on all three, checks `subagent_status`, observes completions, and stops Track B1. Main Chat displays strictly the orchestrator's events in chronological order: `🤖 Start · ...` for each launch, `🕒 Wait · coder ×2, behavior-assessor` (with pulsing dot while active), `🤖 Subagents · 3 sessions`, `🤖 Finished · ...` as each settles, and `🤖 Stop · ...` followed by `🤖 Finished · ... Stopped`. Zero `subagent-coding` workflow transitions leak into Main Chat; each coder's live stage remains visible on its `Activity` card and full stage history opens inside its Subagent Detail transcript.
- **SCN.02 (Launch vs. follow-up vs. completion):** An orchestrator starts `coder` (Track A) at `18:53`, sends a follow-up at `18:54`, waits through a `2m` timeout (`18:55`) and a `4m` wait (`18:57`), and receives completion at `19:01`. Each step is unmistakably labeled: `🤖 Start · coder: ...`, `🤖 Send · coder: ...`, `🕒 Wait · coder  Timed out  2m 18:55`, `🕒 Wait · coder  4m 18:57`, and `🤖 Finished · coder: ...  19:01`.
- **SCN.03 (Setup and read-only calls vs. ordinary tools):** At session start, the orchestrator calls `init`, `workflow_list`, `workflow_find`, `read`, and `bash` (failed). `Setup` renders with `⚙`, `Workflows · 5 available` and `Workflows · None active` render with muted `⑂`, and only `read` / `bash` render with `🔧` (with red corner cross on failed `bash`).
- **SCN.04 (External session wait visibility):** An external orchestrator session executes routine `subagent_wait` calls alongside timeouts. Both routine completed waits and timed-out/active waits remain visible as `🕒 Wait · <roles>` rows rather than being suppressed.
- **SCN.05 (Subagent Detail parity):** Opening Track A in Subagent Detail shows Track A's own `subagent-coding · prepare → implement` transitions (using `WorkflowLabel` with no `Stage changed`), nested `🤖 Start · investigator: ...`, `🕒 Wait · investigator`, `🤖 Finished · investigator: ...`, `🤖 Send · investigator: ...`, and backend retry `ⓘ Diagnostic` messages using the exact same visual grammar as Main Chat.

## Open Questions

None.

## References

- [Problem Statement](problem.md)
- [Interactive UI Mockup](mockup.html)
- [UI Date, Time, Duration, Icons, Status, and Entity Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md) (Section 5 rules superseded upon implementation of `ISS.46`)
- [UI Buttons, Header Navigation, and Stream Scroll Controls Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [Information Display Priority (`ISS.45`)](../web-information-display-priority/prd.md)
- [Collapsible Intermediate Steps (`RM22`)](../../features/web-workbench-collapsed-intermediate-steps/prd.md)
- [Compact Tool Call Expansion (`RM23`)](../../features/web-workbench-tool-call-expansion/prd.md)
- [Unified Controls, Headers, and Stream Navigation (`RM21`)](../../../roadmap.md#rm21planned-web-workbench-ui-consistency-audit-and-unified-controls-headers-and-stream-navigation)
- [Subagent Transcript Backward Pagination (`RM28`)](../../../roadmap.md#rm28planned-subagent-transcript-backward-pagination-and-virtualization)
