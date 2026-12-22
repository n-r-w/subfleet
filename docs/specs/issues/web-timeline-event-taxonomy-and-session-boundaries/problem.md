# Problem Statement

## Key definitions and abbreviations

- **Current agent timeline**: The event stream rendered for whichever agent the operator is currently inspecting — the orchestrator in Main Chat (or External Session) and a specific subagent in Subagent Detail.
- **Delegation lifecycle actions**: Direct interactions between the current agent and its subagents (`Start`, `Send`, `Stop`, `Wait`, `Finished`, and subagent list/status queries).
- **Subfleet domain operations**: Session setup (`Setup`), workflow operations and transitions, subagent delegation actions, and wait calls managed by Subfleet, as distinct from ordinary or external tool invocations (such as file reads or shell commands).

## Context

Web Workbench displays chronological event streams in two surfaces: Main Chat (for the orchestrator) and Subagent Detail (for an individual subagent), complemented by the right-hand `Activity` panel where each subagent card shows live status and active workflow stage. Over successive features, event rows in both streams evolved independently, mixing child subagent workflow events into the parent stream, reusing icons across unrelated categories, formatting equivalent actions differently across views, and applying inconsistent visibility rules to `Wait` rows.

## Observed Problem

- PRM.01: Main Chat mixes child subagents' internal workflow events into the orchestrator's stream using misleading indentation and ambiguous role pills, making parallel activity unreadable.
  - PRB.01: When two or more subagents run concurrently (for example, two `coder` subagents alongside a reviewer), Main Chat appends each subagent's internal `subagent-coding` workflow transitions into the flat chronological stream with a left indent and vertical bar (`sf-subagent-step`) plus a grey role pill (`coder`). The indent visually attaches one subagent's transitions underneath a different subagent launched just above it, while the bare role pill duplicates the role during sequential runs, fails to distinguish parallel subagents sharing a role, and uses the same grey pill appearance as workflow transition grounds (`User changes scope`).
- PRM.02: Entity icons and action labels conflate distinct event categories and fail to distinguish delegation actions from one another or from waits.
  - PRB.02: Session initialization (`Setup`) wears the purple subagent icon instead of a dedicated setup icon, while ordinary tools must stay visually separate from Subfleet domain operations (workflow and subagent actions).
  - PRB.03: Launching a subagent (`Start`), sending a follow-up message (`Send`), and displaying an unmatched standalone completion all render identically in Main Chat as bare blue links with the subagent icon (`coder: <description>`), making it impossible to tell whether a repeated entry represents a second launch, a follow-up message, or completion. Meanwhile, regular subagent completions are folded silently back into the launch row, so operators cannot see at the live tail when a subagent finished.
  - PRB.04: Single-target `Wait` rows omit the word `Wait` and copy the full subagent launch title next to a clock icon (`🕒 arch-assessor: Architectural assessment...`), making a wait timeout appear as if the subagent's icon changed into a clock. Furthermore, external sessions suppress routine `Wait` rows altogether even though knowing that an orchestrator is waiting (and on whom) is essential operational visibility.
- PRM.03: Main Chat and Subagent Detail format equivalent events inconsistently.
  - PRB.05: The same operation renders in three different formats across the product (`coder: <desc>` for journaled delegation in Main Chat, `Started · coder` for native fallback rows in Main Chat, and `Start [coder] · <desc>` in Subagent Detail). Similarly, Subagent Detail prepends a redundant `Stage changed` label to workflow transitions and renders system/diagnostic events with different badge styling than Main Chat.

## Affected Audience

Developers operating and monitoring multi-agent sessions in Web Workbench across managed chats, external orchestrator sessions, and nested subagent transcripts.

## Evidence

- Main Chat stream rendering in [History.tsx](../../../../web/src/components/History.tsx) and [Delegation.tsx](../../../../web/src/components/Delegation.tsx) (indented `sf-subagent-step` workflow rows with grey role pills, identical bare links for `Start` and `Send`, single-target wait copying launch title, and external-session wait suppression).
- Subagent Detail stream rendering in [TranscriptView.tsx](../../../../web/src/components/TranscriptView.tsx) and [format.ts](../../../../web/src/utils/format.ts) (`Start [role] · ...`, `Stage changed`, and `Setup` mapped to the `subagent` icon).
- Silent completion folding in [taskHistory.ts](../../../../web/src/state/taskHistory.ts).
- Live visual observations of parallel multi-coder sessions and timed-out wait sequences in Web Workbench.

## Impact

HIGH: Operators monitoring parallel subagent sessions cannot tell at a glance which subagent owns an indented workflow transition, whether a subagent row is a launch or follow-up, when a subagent finished, or whether a clock-icon row represents a wait timeout or a changed agent state.

## Current State

- Main Chat interleaves child subagents' internal workflow transitions into the orchestrator timeline with left indentation and grey role pills.
- `Setup` uses the subagent icon; `Start`, `Send`, and standalone completion share identical bare-link formatting; normal subagent completions fold into `Start`/`Send` without a completion row.
- Single-target `Wait` omits `Wait` and repeats the launch title; external sessions hide routine waits.
- Main Chat and Subagent Detail use divergent formats for delegations, workflow transitions, waits, and system/diagnostic events.

## Desired State

Every timeline (Main Chat, External Session, and Subagent Detail) shows strictly the chronological events of the currently inspected agent, using one shared domain-specific icon vocabulary, explicit action verbs (`Start`, `Send`, `Stop`, `Finished`, `Wait`), always-visible waits, and identical row formatting across Main Chat and Subagent Detail.

## Problem Boundary

Applies to Web Workbench chronological event streams (Main Chat, External Session, and Subagent Detail) and their governing UI guidelines. Excludes `Activity` card layout (which already displays each subagent's live workflow stage), terminal monitor (`subfleet watch`, planned for removal in `RM27`), and intermediate-step collapsing mechanics (`RM22`).

## Assumptions

- Right-panel `Activity` cards and Subagent Detail headers remain the primary live summary of each subagent's current workflow stage, so removing child workflow events from Main Chat does not reduce live stage visibility.

## Open Questions

None.
