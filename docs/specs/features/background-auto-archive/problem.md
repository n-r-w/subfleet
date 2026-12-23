# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `operator`, `orchestrator`, `subagent`, `session`, `workflow`), see [docs/terms.md](../../../terms.md). For Web Workbench and archiving terms (`managed chat`, `external session`, `active workspace list`, `Archive`, `archived item`), see [docs/specs/features/web-workbench/terms.md](../web-workbench/terms.md) and [docs/specs/features/web-workbench-chat-archive-delete/terms.md](../web-workbench-chat-archive-delete/terms.md).

- **Standalone workflow run**: A top-level workflow run that has no owning orchestrator or session and appears directly in the active workspace list.
- **Inactivity period**: Elapsed time since the later of an item's last committed activity or its most recent manual restore from the Archive.
- **Background auto-archiving**: Periodic, daemon-driven archiving of idle top-level items whose inactivity period exceeds a configured threshold, moving them silently into the reversible Archive without interrupting active work.

## Context

Subfleet already supports reversible archiving and permanent deletion of managed chats, external sessions, standalone workflow runs, and project groups (`RM15`). Archived items leave the active workspace list, remain readable and searchable in the Archive, sync live across open Web Workbench views, and automatically return to the active workspace list when an archived external session receives new MCP or hook activity.

Currently, however, archiving happens only when an operator manually triggers an archive action on an individual item or project group.

## Observed Problem

- PRM.01: Inactive managed chats, external sessions, and standalone workflow runs accumulate indefinitely in the active workspace list unless archived or deleted manually, cluttering the primary navigation space and obscuring ongoing work.
  - PRB.01: Completed and forgotten chats and external sessions pile up across active projects. Scenario: An operator uses Subfleet daily across multiple repositories, creating managed chats in Web Workbench and running external coding-agent CLIs that delegate tasks through Subfleet. Step where it breaks: Because nothing moves stale items out of the active workspace list automatically, finished investigations, one-off questions, and old external CLI sessions remain mixed with current work indefinitely, forcing repetitive manual cleanup per item or project. Examples: Managed chats and external sessions untouched for weeks or months stay in active project groups alongside today's tasks.
  - PRB.02: Abandoned standalone workflow runs remain in the active workspace list indefinitely. Scenario: Standalone workflow runs without an orchestrator are started and later finished or abandoned without being archived manually. Step where it breaks: Because standalone workflow runs share the same active workspace list and have no automated inactivity archiving, old runs persist alongside active chats and add to sidebar clutter.

## Affected Audience

- Subfleet operators using Web Workbench and monitoring views over weeks or months across multiple repositories and external coding-agent clients.

## Evidence

- [docs/specs/features/web-workbench-chat-archive-delete/prd.md](../web-workbench-chat-archive-delete/prd.md) defines manual per-item and per-project archiving, restoration, and external-activity auto-unarchiving, with no automated archiving of inactive items.
- [docs/examples/config.full.yaml](../../../examples/config.full.yaml) exposes runtime settings under `server` (such as `idle_ttl_seconds` for releasing idle runtime handles), but provides no inactivity archiving threshold.
- Manual restoration currently clears archived status without recording a separate restore timestamp, meaning naive age-based auto-archiving would immediately re-archive an old item that an operator just restored to inspect or resume later.

## Impact

- **HIGH (Navigation clarity and daily ergonomics):** Over weeks of continuous use, the active workspace list fills up with stale managed chats, external sessions, and standalone workflow runs, making active tasks harder to scan and locate.
- **MEDIUM (Maintenance overhead):** Keeping the active workspace list tidy requires recurring manual archiving across individual items and projects.

## Current State

- Managed chats, external sessions, and standalone workflow runs remain in the active workspace list indefinitely until an operator manually archives or deletes them.
- Archiving an item is reversible, releases any retained idle runtime handles, updates open Web Workbench tabs live, and automatically unarchives external sessions if new MCP or hook activity arrives later.
- Manual restoration clears archived status without tracking when the item was restored.
- Configuration offers no setting to control or disable automated archiving of inactive items.

## Desired State

Subfleet periodically and quietly archives idle managed chats, external sessions, and standalone workflow runs whose inactivity exceeds a configurable threshold (defaulting to 30 days, with an option to disable), while never interrupting active turns or active subagents and without immediately re-archiving items an operator has recently restored manually.

## Problem Boundary

Covered:
- All top-level items in the active workspace list: managed chats, external sessions, and standalone workflow runs.
- Skipping items with active execution (a running managed turn or active subagents); idle abandoned items without active execution, including stale workflow runs with no active subagents, are eligible once inactive past the threshold.
- Measuring inactivity from the later of an item's last committed activity or its last manual restore, without distorting the item's displayed last-activity timestamp in the UI, so manually restored items receive a full fresh inactivity window.
- Minimal server-level configuration: a single inactivity threshold in days (default `30`, with `0` disabling auto-archiving), supporting live configuration reload, paired with a built-in periodic check (on daemon startup and periodically thereafter).
- Quiet, reversible archiving reusing the existing archive lifecycle, live Web Workbench synchronization, and automatic external-session unarchiving on renewed activity.

Not covered:
- Automatic permanent deletion of chats, sessions, standalone workflow runs, or archived items.
- Force-stopping running managed chats or active subagents during background archiving.
- Separate sweep-interval configuration, per-project or per-item retention policies, or pinning exemptions beyond the fresh grace period on manual restore.
- Pop-up toast notifications or distinct visual badges for background-archived items.
- Modifying repository files or closing external CLI processes.

## Assumptions

- ASM.01: A default inactivity window of 30 days (with `0` to disable) and a built-in periodic check cadence (for example, on daemon startup and hourly thereafter) satisfy routine workspace hygiene without requiring extra tuning parameters.
- ASM.02: Because archiving is reversible, searchable from the active sidebar via Archive match hints, and automatically undone on renewed external CLI activity, silent background archiving carries low risk of disrupting ongoing workflows once active work and recent manual restores are protected.

## Open Questions

No open questions.
