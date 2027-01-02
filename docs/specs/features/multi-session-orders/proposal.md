# RM68: Multi-session Orders, clean-context phase orchestration, and configurable checkpoints

> **Cancelled in favor of [RM75: Unified managed agent sessions](../managed-chat-coordination/proposal.md).** The proposal and [mockup](mockup.html) are retained for reference only. RM75 lets agents coordinate through explicit messages instead of having the daemon manage Orders, phase dependencies and merge queues.

## Overview

Subfleet currently binds its top-level unit of work to one conversation: one managed chat equals one context window, one checkout/worktree, and one intra-session workflow run. Complex engineering tasks routinely span multiple phases (such as problem analysis, technical design, implementation across one or more branches, safe integration, and independent verification) where keeping everything in a single chat causes context poisoning and behavioral drift. Today, the operator must manually open fresh chats at phase boundaries, relay approved specifications and constraints between sessions, manage parallel worktrees, and trigger branch integration by hand.

This feature introduces **Orders** as a durable, daemon-owned orchestration layer above individual managed chats and existing intra-session workflows. An Order composes clean-context managed orchestrator sessions across an acyclic DAG of macro-phases (either loaded from a reusable template or composed ad-hoc through an interactive planning phase and optionally saved as a template), passes curated structured handoffs instead of raw chat history, enforces operator-configured checkpoints and protective escalations, coordinates multiple independent Orders per project through a deterministic **Project Order Queue** and serialized **Local Merge Queue**, and provides glass-box observability into commits, diffs, artifacts, and independent assessment reports from Web Workbench.

[Exploratory UI prototype](mockup.html) (for concept and behavior alignment only; not a visual specification for implementation).

## Target Architecture

The target model separates deterministic process durability from LLM engineering judgment across three layers:

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    Operator["`**Operator (Customer)**
    goals, graph approval,
    checkpoints, acceptance`"] <--> L0["`**Level 0: Order Control Plane**
    Acyclic DAG, Project & Merge Queue,
    snapshots, Decision Log, worktrees, Waiting`"]

    Templates["`**YAML Templates (orders_dir)**
    reusable process definitions`"] <-->|load / Save as template| L0

    L0 <-->|order_propose_graph| L1Plan["`**Level 1: Order Planner Lead**
    short-lived ad-hoc / mid-Order
    DAG planning (seals on approve)`"]
    L0 <-->|Order Protocol| L1Design["`**Level 1: Intake / Design Lead**
    fresh managed orchestrator`"]
    L0 <-->|Order Protocol| L1Build["`**Level 1: Delivery Lead (1..3)**
    fresh orchestrators in worktrees`"]
    L0 <-->|Order Protocol| L1Merge["`**Level 1: Integration / Audit Lead**
    fresh merge & review orchestrator`"]

    L1Plan --> L2P["`**Level 2: Discovery**
    extractors & analysts`"]
    L1Design --> L2A["`**Level 2: Specialists**
    research & analysis subagents`"]
    L1Build --> L2B["`**Level 2: Builders & Assessors**
    coders + independent evaluators`"]
    L1Merge --> L2C["`**Level 2: Merge Checks**
    verification & review subagents`"]
```

The DAG below illustrates how one Order combines ad-hoc planning, conditional `XOR` routing, parallel `AND` branches, mid-Order wave planning, and branch integration on the same graph model:

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    Plan0["`**Order Planner (Phase 0)**
    propose initial DAG`"] --> CP0{"`**Graph Approval**
    operator reviews DAG`"}
    CP0 -->|direct fix| QuickFix["`**Single Build**
    1 worktree`"]
    CP0 -->|multi-feature| DesignA["`**Design Feature A**
    fresh Lead`"]
    CP0 -->|multi-feature| DesignB["`**Design Feature B**
    fresh Lead`"]

    DesignA --> PlanWaves["`**Plan Execution (Mid-Order)**
    append Build & Merge waves`"]
    DesignB --> PlanWaves
    PlanWaves --> CP1{"`**Wave Approval**
    approve tracks & target`"}

    CP1 --> TrackA["`**Build Track A**
    worktree A`"]
    CP1 --> TrackB["`**Build Track B**
    worktree B`"]
    TrackA --> Merge["`**Integration Lead**
    merge into target branch`"]
    TrackB --> Merge

    QuickFix --> Accept["`**Acceptance Checkpoint**
    Dossier, artifacts, approve`"]
    Merge --> Accept
```

### Level 0: Order Control Plane (Deterministic Daemon Layer)

A durable `Order` entity in `subfleet.db` owns all cross-session state outside any model context window:

- **Mutable Order Graph (Acyclic DAG) and Ad-Hoc Process Planning:** stores every Order from day one as an acyclic directed graph of phase nodes, revisions (`rev`), directed edges (`depends_on` join barriers and deterministic `outcome`-based conditional `XOR` routes), and status (`pending`, `active`, `waiting`, `blocked`, `completed`, `skipped`, `superseded`). Every Order runs the same validated DAG model regardless of how its graph originates: either instantiated from a reusable YAML template in `orders_dir`, or authored interactively for a one-off task by a short-lived **Order Planner** phase (`order_propose_graph`), upfront as Phase 0 or mid-Order (for example, planning parallel and sequential implementation waves after several feature designs finish). Any approved ad-hoc DAG can be promoted into `orders_dir` via a deterministic **`Save as template`** action so operators can design reusable processes conversationally instead of hand-writing YAML. Keeping the graph acyclic without arbitrary `goto` loops or an expression scripting DSL preserves determinism: in-phase corrections use `Request rework`, and backward revisions use `Reopen phase` (`rev N+1`). The same DAG model supports entry at any ready phase, early exit, conditional routing (for example, bypassing full design for a localized fix), and static, multi-wave, nested, or dynamically planned `AND` fork-join topologies (including read-only parallel research/audit branches as well as code-writing tracks). One Order covers a single feature or tightly coupled change sharing design, `Decision Log`, and acceptance, while independent or staggered features in the same project run as separate Orders coordinated by the Project Order Queue and Local Merge Queue.
- **Project Order Queue and Local Merge Queue:** deterministic project-level scheduling owned directly by Level 0 (without introducing a fourth portfolio-manager agent layer). Each project maintains an ordered queue of Orders with `queued` status, optional inter-Order dependencies (`after: <Order>`), and a configurable active-execution concurrency limit (`max_concurrent_orders`, allowing interactive planning/design ahead while bounding heavy code execution). When a slot opens and dependencies have merged, the daemon automatically starts the next queued Order in a fresh clean worktree branched from the latest target tip. When multiple parallel Orders in one project converge on the same local target branch (such as `master`), a serialized **Local Merge Queue** processes them one at a time: if the target branch advanced since an Order's baseline, the daemon automatically spawns a fresh `Integration Lead` to merge/rebase the Order onto the latest local tip, re-verify the combined tree, and pause for Acceptance (or escalate on conflict) instead of requiring manual merging.
- **Artifact Registry, Immutable Snapshots, and Decision Log:** separates deterministic artifact tracking from prose authoring across three layers. Writable roles produce drafts and observable verification artifacts (such as specifications, before/after screenshots, HTML previews, and command or test logs) in permitted scratch paths (such as the OS temporary directory or workspace), while read-only roles return report text to their owning Phase Lead; on registration and seal, the daemon imports immutable typed snapshot copies (`kind`, media type, hash) into daemon-owned `state_dir/orders/<id>/revisions/<rev>/...` (or pins the Git commit/blob for tracked repository paths such as `docs/specs/...`), keeping mixed-driver sandboxes compatible and preventing later revisions or tracks from overwriting sealed history. Declarative YAML Order templates optionally declare phase `inputs` and expected `outputs` slots; internal document sections and writing style remain governed by the phase's prompt/template conventions and review rather than rigid Markdown parsing in Go. Alongside artifacts, a compact structured `Decision Log` records `topic`, `decision`, `rationale`, `rejected_alternatives`, `confirmed_by`, and `status: proposed | approved | superseded`, where Phase Leads record proposals and only explicit operator approval (or an explicitly delegated policy) ratifies them to `approved`.
- **Assessment Ledger:** stores structured summaries and immutable imported report links for verification runs and independent evaluations (behavior, UI/UX, architecture, code quality, simplification, plus out-of-scope findings and accepted limitations). Each record is linked to its originating child session/turn and reviewed candidate (commit and artifact snapshots), keeping original evaluator output distinct from the Phase Lead's summary and preventing a positive completion signal from clearing an unresolved blocker.
- **Git, Worktree Topology, and Write Boundaries:** runs Orders in a dedicated clean Git checkout/worktree and pins the Order `baseline` commit at start (before any Order commit) so diffs and audits always measure from the true starting point; manages the Order integration branch, optional isolated worktrees for parallel tracks (bounded, such as up to 3 concurrent tracks using sibling Git branch names), explicit configurable local merge targets on `Integration` nodes (defaulting to the Order integration branch, or an explicitly declared local branch such as `master`/`main` or a batch branch when approved in the DAG and guarded by checkpoint plus stale-tip verification, never implying remote `push` or PR creation), commit slices (`base..head`) per phase, and candidate reconciliation for direct local operator edits. Enforces write boundaries (`protected_files` and optional per-phase `writes` allowlists) at handoff/seal boundaries against net Git changes (commits, index, working tree, and untracked paths): violations are never rolled back automatically; instead, suspect changes are preserved intact and routed to a protective `Waiting` escalation with the exact diff for operator disposition.
- **Checkpoints, Gates, Escalations, and Watchdogs:** enforces phase checkpoint pins (seeded from templates or Order Planner proposals and live-toggleable by the operator) that no agent can bypass, records deterministic gate checks as structured evidence rows (`item`, `ok`, `note`) rather than opaque pass/fail flags, distinguishes ordinary interactive waits (`awaiting_input`, when a Phase Lead finishes a turn asking the operator a question) from runtime anomalies (backend crash, timeout, unexplained exit, dirty working tree at handoff, write-boundary breach), and routes actionable stops to a single `Waiting` queue.

### Level 1: Clean-Context Phase Leads (Rotatable Managed Orchestrators)

Instead of one long-lived chat accumulating history across an entire feature, the Control Plane spawns a fresh managed orchestrator session per macro-phase (for example, ad-hoc or mid-Order process planning, intake, interactive design, implementation per track, branch integration, or independent audit). A Planning Lead (`Order Planner`) is simply a short-lived Phase Lead that proposes or extends the Order DAG and seals immediately once approved, rather than staying alive as a conversational middleman. Each Phase Lead retains full orchestrator reasoning, existing intra-session `workflows`, and subagent delegation without inheriting prior drafts or dead-ends.

- **Role-scoped context projection:** when launching a Phase Lead, the Control Plane assembles only the minimal structured inputs required by that phase (relevant approved artifacts matching declared `inputs`, active non-superseded `Decision Log` entries, expected `outputs` slots, explicit in-scope/out-of-scope boundaries, and Git `baseline`/commit facts) and persists the exact compiled startup prompt (`system` and projected `user` input) for inspection in Web Workbench.
- **Session memory separation:** existing pull-only `memory_*` tools remain available according to role permissions for auxiliary historical lookup, rather than serving as the primary inter-phase handoff channel.

### Level 2: Specialists and Independent Evaluators

Existing subagent roles (fact extractors, investigators, analysts, tiered developers, and orthogonal independent evaluators) continue operating under their owning Phase Lead. Their structured outcomes are recorded into the Order's `Assessment Ledger` rather than remaining buried inside chat transcripts.

## Key Behavioral Invariants

- **Caller-scoped Order Protocol (MCP):** only Level 1 Phase Lead sessions receive a compact MCP toolset (`order_register_artifact`, `order_record_decision`, `order_record_assessment`, `order_propose_graph`, and `order_signal` for structured phase completion intent or immediate escalation). Standalone chats, external CLI sessions, and Level 2 subagents do not see these tools. All actual phase transitions, checkpoints, and downstream launches remain strictly owned by the daemon. Tool handlers enforce immediate in-turn schema and domain validation:
  - *Completion intent, declared outcomes, and quiescence:* `order_signal(phase_ready, outcome)` records completion intent and validates `outcome` against the phase's declared allowed outcomes when conditional outgoing edges exist (marking unselected `XOR` branches `skipped`); the daemon waits for the current Lead turn and active child subagents to settle before running final handoff checks, sealing the candidate, or launching the next phase.
  - *Expected output slots, explicit skips, and downstream inputs:* when a phase template declares expected `outputs`, `order_signal(phase_ready)` requires every slot to either be registered as an existing non-empty artifact or appear in `skipped_outputs` with an explicit rationale (which surfaces visibly on the checkpoint card); agents may also register additional ad-hoc artifacts (such as mockups or reports) at any time. Before any automatic transition into a downstream phase, the daemon also verifies that all mandatory `inputs` declared by that consumer phase are present; if a skipped output leaves a required downstream input unsatisfied, automatic progression pauses in `Waiting` for operator resolution.
  - *Logical verdict consistency and provenance:* `order_record_assessment` and `order_signal` reject self-contradictory payloads in-turn (for example, `approved: true` with non-empty blocking findings or unmet requirements, `approved: false` with no blocking reasons, or missing/empty report files), bind assessments to their originating child session and candidate, and prevent a positive phase signal from overriding an unresolved blocker.
  - *Graph authoring and approval (`order_propose_graph`):* a Planning Lead constructs or extends the Order DAG strictly from the daemon's finite catalog of phase types and configured profiles/workflows. The MCP handler validates acyclicity, valid phase types, existing profiles/workflows, valid Git branch topology and explicit local merge targets, and `inputs`/`outputs` wiring in-turn; every newly proposed or mutated DAG requires an explicit operator approval checkpoint with a visual graph preview before the planning phase seals and any downstream phase launches.
  - *Decision ratification and artifact snapshotting:* `order_record_decision` creates `proposed` entries (ratified to `approved` only on explicit operator approval or explicitly delegated policy). `order_register_artifact` verifies path safety and non-empty presence; sealing imports immutable snapshots (or pins Git blobs/commits for tracked files) so later edits cannot alter sealed history.
- **Rule of Active Ownership (transparency without split-brain):**
  - *Universal read access:* the operator can inspect any past or active phase, Level 2 subagent transcript, worktree, diff, commit history, or assessment report at any time.
  - *Sealed past phases and `Reopen phase`:* completed phases become read-only. Revising an earlier phase requires an explicit `Reopen phase` action, which first stops active downstream work safely without deleting worktrees or commits, marks the reopened revision and affected downstream phases, artifacts, decisions, and assessments as `superseded` (retained as read-only history), preserves the previous branch tip under a retained ref, and launches `rev N+1` on a fresh branch from the predecessor phase's sealed commit without destructive `git reset`.
  - *Single chain of command on Level 2:* delegated subagents remain read-only in the UI (with `Stop` and local worktree/editor access). Live dialogue and `Steer` route strictly through active Level 1 Leads so a Lead never loses authority over its plan and evaluations.
  - *Authoritative local edits and reviewed candidates:* checkpoints evaluate a concrete **candidate** (checkout/branch, expected `HEAD`, clean working tree, and immutable artifact snapshots). Operators can edit artifacts and code directly in Web Workbench's built-in file/diff editor (`RM64`) or in an external editor/terminal; resuming verifies a clean tree against the reviewed candidate, records an explicit operator-confirmed override delta, and marks prior assessments on the old commit stale so they are re-verified or explicitly waived by the operator before sealing.
  - *Deterministic Order controls:* Order-level structural actions (toggling checkpoint pins, approving, requesting rework, pausing, reopening) execute through direct UI controls without an extra conversational middleman layer above Phase Leads.

## Planned Scope

### Backend and MCP (`internal/`, `api/operator/`)

- Additive domain, use-case, and SQLite repository packages (`internal/domain/order`, `internal/usecase/order`, `internal/repository/order`, Goose migrations) wired cleanly above existing `usecase/workbench`, `usecase/execution`, `usecase/workspace`, `usecase/gitops`, `usecase/fleet`, and `usecase/live`.
- Declarative YAML Order templates (`orders_dir` in daemon configuration) binding macro-phases to existing managed orchestrator profiles, optional intra-session `workflows`, default checkpoint pins, and authority defaults, plus deterministic **`Save as template`** serialization of approved ad-hoc Order DAGs into `orders_dir`, while preserving existing standalone `workflows` and external CLI sessions untouched.
- Caller-scoped MCP `Order Protocol` tools in `controller/mcp` and `usecase/mcp` with immediate in-turn schema validation.
- Operator/Web REST routes in `api/operator/main.tsp` and live `Order`/`Waiting` updates over the existing `/api/v1/web/stream` SSE channel.
- Existing session actors, CLI drivers, managed orchestrator tool filtering (`RM66`), worktree provisioning, Git operations, verbatim session memory (`RM49`, `RM57`), and session usage telemetry (`RM47`) are reused without replacing their core invariants.

### Web Workbench (`web/`)

- **Left `TopBar` attention signal:** add a compact `Waiting` status button with a corner count badge in the left status zone of `TopBar` (beside `Connection` and `Global activity`, per [UI controls guidelines](../../../guidelines/ui-controls-and-navigation.md)), opening a unified popover of pending checkpoints and escalations across projects and integrating with Web Workbench's existing terminal tab/sound notifications (`RM45`).
- **Project sidebar and Project Queue integration:** display active, waiting, merging, and queued Orders alongside standalone chats inside project groups with a distinct entity icon, current-phase or queue indicator, and waiting/escalation cue; keep standard 1-click chat creation intact via a unified `Chat | Order` launch dialog (defaulting to `Chat`, with direct `New order` in the project menu). Expose the project's **Orders Queue** and serialized **Local Merge Queue** in Project View (`RM55`) with priority reordering, `after` dependency visibility, concurrency cap controls, and early interactive design start.
- **Order screen and Checkpoint Dossier:** render an interactive phase strip (with live-toggleable checkpoint pins and active/skipped conditional paths, expanding to compact wave/DAG rendering for multi-stage fork-join Orders in Phase 2), a concise Checkpoint / Acceptance Dossier (proposed-DAG preview and `Save as template` action on planning checkpoints; commit range `base..head` against pinned `baseline` linked to existing split/unified Diff, in-browser file/diff editing (`RM64`), Blame, Files, Terminal, and Open in Editor; active `Decision Log`; `Artifact Registry` with primary-artifact buttons, inline previews for media/HTML/log verification artifacts, and any explicitly skipped expected slots; evidence-first gate checks; `Assessment Ledger` with out-of-scope findings; compiled phase startup prompt inspection; and four actions: `Approve`, `Request rework`, `Edit locally`, `Reopen phase`, guarded by Web Workbench's unsaved-buffer dirty checks), and direct phase chat for active Leads (or sealed read-only view with `Reopen phase` for completed phases).
- **Responsive and theme coverage:** design and verify across desktop (`>= 920px`), narrow (`< 920px`), and mobile (`390px`/`320px`) viewports in both dark and light themes.

## Delivery Phases

### Phase 1 (MVP): Single-Active-Phase Orders (Linear and Conditional DAG Paths in One Worktree)

Delivers clean-context handoffs (including conditional `XOR` paths such as `Intake -> Direct Fix -> Accept` vs. `Intake -> Design -> Delivery -> Accept`) and checkpoint governance over the durable DAG schema without parallel merge orchestration:

- `Order` persistence over the acyclic DAG schema (`nodes`, `edges`, `depends_on`, `outcome`-based `XOR` routing, `rev` revisions, and forward-compatible project-queue fields: `target_branch`, `queued` status, `depends_on_order_id`, and queue order) on a dedicated clean Git checkout/worktree, pinned `baseline` commit, daemon-imported immutable artifact snapshots including media/HTML/log verification artifacts (`state_dir/orders/<id>/revisions/<rev>/...`), linear/conditional `Reopen phase`, Context Projector with saved compiled startup prompts, non-destructive Git write-boundary checks (`protected_files` and per-phase `writes`), evidence-first gate checks, and runtime watchdogs distinguishing `awaiting_input` from anomalies.
- Core MCP `Order Protocol` (`order_register_artifact`, `order_record_decision`, `order_record_assessment`, `order_propose_graph`, `order_signal`) with in-turn schema validation, `outcome` validation, `proposed -> approved` decision ratification, expected-slot/`skipped_outputs` + downstream `inputs` checks, verdict-consistency and provenance validation, and quiescence before sealing.
- Template- and planner-seeded checkpoint pins with live toggling on the graph preview and phase strip, Checkpoint Dossier with inline verification-artifact previews and visual graph-approval previews, left-`TopBar` `Waiting` inbox integrated with `RM45` terminal alerts, and all four operator actions including `Edit locally` candidate reconciliation and stale-assessment handling.
- Declarative YAML Order templates (`orders_dir`) supporting linear and conditional `XOR` DAG paths, plus an interactive **`Order Planner`** entry phase (`order_propose_graph`) for one-off single-active-phase DAGs and deterministic **`Save as template`** promotion into `orders_dir`.

### Phase 2: Parallel Fork-Join Execution and Automated Integration

Builds directly on Phase 1's Order DAG schema without rewriting persistence:

- Concurrent `AND` fork-join execution over the Order DAG: supports static YAML fan-outs, multi-wave and nested `fork -> fork -> join` topologies, and upfront or mid-Order multi-feature/wave planning via `Order Planner` and `order_propose_graph` (for example, planning parallel and sequential `Build` / `Integration` waves after multiple feature design phases complete).
- Distinguishes read-only parallel branches (for example, concurrent research or audits that share one pinned commit and join their artifact/assessment snapshots without extra worktrees or Git merge) from bounded code-writing parallel branches (up to 3 concurrent `Delivery` Leads in isolated worktrees branched from one frozen common fork commit using sibling branch names, with shared-resource declarations).
- Automated spawn of a fresh `Integration` Phase Lead at code-branch join barriers once all required parallel tracks settle, designed to be target-branch-agnostic (capable of converging both internal tracks and a completed Order branch onto a moved local target tip): runs dual-side baseline verification, branch convergence onto the declared local target branch (defaulting to the Order's local integration branch, or an explicitly approved local branch such as `master`/`main` or an intermediate batch branch guarded by checkpoint and stale-tip checks, never implying remote `push` or PR creation), conflict/semantic analysis, and escalation on unresolved logic mismatches.
- Pre-merge and post-merge checkpoints over the integrated commit slice, plus multi-track `Reopen phase` invalidation, compact wave/DAG rendering in Web Workbench, and track worktree inspection reusing the `Changes` header checkout switcher (`RM67`).

### Phase 3: Project Delivery Pipeline (Order Queue & Local Merge Queue), Checkpoints, and Usage Rollups

- **Project Order Queue:** per-project ordered execution queue (`queued` status, priority reordering, optional `after: <Order>` dependencies, and configurable `max_concurrent_orders` cap) automatically starting the next eligible Order from the latest target tip once a slot and its dependencies clear, with optional early interactive design while heavy code execution waits.
- **Serialized Local Merge Queue:** per-target-branch merge queue (for example, local `master`) that reuses Phase 2's `Integration Lead` whenever the target branch advances while parallel Orders were running, automatically integrating, re-verifying the combined tree, and routing to Acceptance or conflict escalation without manual merging.
- Surfacing intermediate step-by-step commit checkpoints inside a `Delivery` phase onto the Order timeline and `Waiting` inbox.
- Order-level token/cost rollups built on `RM47` session usage tracking with per-phase and per-role breakdowns (for example, design vs. implementation vs. verification/assessors, reporting partial/unknown pricing accurately without synthetic estimates) plus optional soft thresholds before launching a new phase.
- Optional repository-local Order template overrides alongside global configuration.

## Sequencing and Coordination Notes

- **Frontend (`RM17`):** [RM17](../web-frontend-refactoring/proposal.md) decomposes `MonitorShell.tsx` and `state/useWorkbench.ts`. Introducing the Order screen, Project Queue view, and `Waiting` inbox after or in clean isolation from `MonitorShell.tsx` avoids adding complexity to the current shell monolith.
- **Backend execution (`RM26`, implemented):** [RM26](../post-rm12-execution-refactoring/proposal.md) already consolidated managed execution lifecycle, Stop policy, and attribution; `usecase/order` builds directly above those consolidated consumer-owned interfaces.
- **ACP background work (`RM38`):** [RM38](../acp-v2-agent-initiated-work/proposal.md) adds ACP v2 foreground/background work tracking. Until `RM38` lands, ACP v1 profiles retain their documented background-command visibility limits; once `RM38` exists, Order quiescence checks before sealing gain exact ACP background visibility.
- **Daemon configuration UI (`RM33`):** [RM33](../web-workbench-configuration/problem.md) edits `config.yaml` and `workflows_dir` from Web Workbench via live reload. Keeping `orders_dir` on the same file-backed YAML and `POST /api/v1/reload` model allows `RM33` to cover Order templates cleanly.
- **Unified checkout control (`RM70`):** [RM70](../web-workbench-unified-checkout-control/problem.md) unifies live worktree visibility across `Changes`, `Files`, `Terminal`, and `Project settings` with local-first diff baselines; Order track worktrees and Project Queue views should reuse that unified checkout surface once implemented.

## Open Questions

Full specifications (`problem.md`, `terms.md`, `prd.md`, `architecture.md`, `delivery-plan.md`, `phases/<phase>/{ticket,solution}.md`, and a target UI mockup, following [documentation guidelines](../../../guidelines/documentation.md)) have not yet been authored. Key questions to resolve during formal specification:

- **QST.02 (MEDIUM):** What is the exact minimal YAML schema for `orders_dir` templates (generic phase types, declared `outcomes` and conditional `when` edges, static `depends_on` join barriers, `inputs` and expected `outputs` slots, `writes`/`protected_files` boundaries, default pins, and role/workflow bindings), and how should live `config reload` handle in-flight Orders when a template changes (pinning the immutable expanded template snapshot per Order while resolving live profile permissions/grants)?
- **QST.03 (MEDIUM):** Should `Order Protocol` expose five focused MCP tools or consolidate recording operations (`order_record` + `order_propose_graph` + `order_signal`) to minimize tool-schema overhead for Phase Leads?
- **QST.04 (MEDIUM):** What retention and cleanup policy applies to superseded worktrees and retained refs after `Reopen phase`, during live `Waiting` states (preventing accidental deletion or auto-archive), and upon Order archival?
- **QST.05 (LOW):** How should Order-level usage rollups and optional pre-phase soft thresholds interact with `RM47` telemetry when a configured backend does not report exact token costs?
- **QST.06 (LOW):** When promoting an approved ad-hoc Order DAG via `Save as template`, how should task-specific node titles, branch names, and explicit merge targets be parameterized into reusable template placeholders before writing to `orders_dir`?
- **QST.07 (MEDIUM):** For the Project Order Queue and Local Merge Queue, should interactive planning/design phases bypass `max_concurrent_orders` by default (bounding only code-writing execution), and when a queued merge cleanly integrates onto a moved target branch with all checks passing, should it always pause for renewed human Acceptance or allow an explicit auto-advance opt-in?
