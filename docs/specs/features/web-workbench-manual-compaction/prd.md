# Idea: Manual Context Compaction in Web Workbench

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context and Problem

See [problem.md](problem.md) and [docs/roadmap.md](../../../roadmap.md#rm42implemented-manual-context-compaction-in-web-workbench). Operators need to manually free up context in the current managed chat across every backend that supports native compaction without losing chat history, active workflows, or subagent links, and without `/compact` ever falling through as an ordinary prompt.

## Goal

Deliver safe, in-place manual context compaction for compaction-capable managed chats in Web Workbench through both a `/compact` slash command and a confirmed pointer trigger inside the `Context window` popover, supporting both idle and busy chats with strict after-reply / before-queue ordering.

## Affected Scenarios

- Triggering manual compaction via `/compact` in an idle or busy managed chat.
- Triggering manual compaction via the `Context window` popover and anchored `Compact context?` confirmation in dark and light themes on desktop and touch devices.
- Queueing follow-up messages before or during compaction so they execute on the compacted context.
- Continuing work after compaction with existing chat history, active workflow, and subagent links intact.
- Handling unsupported backends, invalid `/compact` drafts (arguments or images), released handles, Stop, and compaction refusals/failures safely.

## Scope and Non-Scope

### In Scope

- Native manual compaction across all managed backends that support it: Pi (`pi`), Codex (`codex`), and ACP Antigravity (`acp` with `antigravity` profile).
- Exposing compaction capability and availability on managed chats in the Operator Web API and adding a dedicated asynchronous compaction operation.
- Strict scheduling order when busy: current reply completes first, compaction executes next, and queued messages dispatch only after compaction succeeds.
- On-demand reopen for idle-released (non-blocked) compaction-capable chats so operators can compact without sending a throwaway prompt first.
- Blocking `/compact` from ever being sent as an ordinary prompt, queued message, edited queue item, or steering message across all managed chats (including unsupported backends).
- Web Workbench slash menu `/compact` entry (immediate submission without confirmation and without opening the context popover) and `Context window` popover `Compact context` icon button with `topRight` anchored `Popconfirm` matching the approved dark and light designs.
- Updating the usage ring when fresh usage arrives (and clearing known-stale pre-compaction usage when a backend does not immediately emit fresh usage) without opening or reopening either popover.
- Automated unit, integration, end-to-end, and Web UI tests plus visual browser verification in dark and light themes.

### Out of Scope

- Compaction on generic ACP (`acp` `generic` profile), external read-only sessions, delegated subagent views, or terminal-only `tmux` drivers.
- Optional custom compaction instructions or `/compact <arguments>`.
- Automatic compaction thresholds or policies.
- Synthetic client-side post-compaction token estimation.
- Dedicated compaction transcript cards or extra toast banners on success.

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Backend native compaction coverage):** Manual context compaction is supported in managed chats on every Subfleet managed backend with a verified native compaction operation: Pi, Codex, and ACP Antigravity. Backends without verified native compaction (such as generic ACP) do not advertise compaction capability or show compaction controls.
- [X] **FRQ.02 (Continuity preservation):** Running manual context compaction operates in place on the current managed conversation and preserves durable Web Workbench chat history, the active workflow (run, stage, and revision), and links to child subagents. Subsequent turns continue with current active workflow guidance on the same conversation.
- [X] **FRQ.03 (Idle and busy scheduling order):**
  - When the managed chat is idle, manual compaction executes immediately on the native backend session.
  - When the managed chat is busy with an active reply, manual compaction is accepted immediately and runs after the current reply settles successfully and before any queued messages are claimed or dispatched.
  - Queued messages already waiting (or queued while compaction is pending or running) are dispatched only after compaction completes successfully.
- [ ] **FRQ.04 (Released chat reopen, failure, and interruption handling — Decided under delegated authority):**
  - When a non-blocked compaction-capable managed chat is in an idle-released state, requesting compaction reopens its native conversation in place and runs compaction before any queued work.
  - Duplicate compaction requests while one is already pending or running are rejected without running a second compaction.
  - If the active reply fails or is stopped before a pending compaction starts, the pending compaction does not run and settles as failed; if compaction itself is refused by the backend (for example, session too small or already compacted), the live chat remains usable in `ready`, the failure is surfaced inline with original backend details, and any queued messages are held for explicit recovery.
  - Stop and lifecycle archive/delete treat pending or running compaction as active work and interrupt/release it cleanly.
- [X] **FRQ.05 (Never send `/compact` as an ordinary prompt):** Leading `/compact` input is never submitted as an ordinary prompt, queued message, edited queue item, or steering message on any managed chat (including chats whose backend does not support compaction, or drafts with trailing arguments or attached images). Both the Web Workbench UI and the Operator API enforce this invariant.
- [X] **FRQ.06 (Slash command interaction):**
  - On compaction-capable managed chats, `/compact` is listed in the composer slash command menu (including when triggered from the `+` menu).
  - Submitting `/compact` runs compaction immediately without confirmation and clears the submitted `/compact` draft from the composer.
  - Neither typing nor submitting `/compact` opens the `Context window` popover or confirmation popover.
- [X] **FRQ.07 (Pointer interaction and anchored confirmation):**
  - Hovering over or tapping the context usage ring opens the `Context window` popover, not compaction; the ring remains a non-focusable indicator.
  - On compaction-capable chats, the `Context window` popover displays a `Compact context` ghost icon button (`CompressOutlined`, `26×26px`, accessible label and title) to the right of the `Context window` title. On non-capable chats, the icon button is omitted. When compaction is temporarily unavailable (for example, already pending/running, stopping, or failed), the icon button is disabled.
  - Clicking the `Compact context` icon button opens a `Popconfirm` anchored above it (`topRight`) with title `Compact context?`, description `The assistant may forget some details.`, secondary `Cancel`, and primary `Compact`, identical for idle and busy chats with no queue or timing details.
  - Moving the pointer from the `Context window` popover into the confirmation buttons keeps the `Context window` popover open.
  - Clicking `Cancel` or pressing `Escape` dismisses the confirmation without requesting compaction; clicking `Compact` requests compaction (without erasing an unrelated composer draft) and immediately closes both popovers.
- [X] **FRQ.08 (Usage ring refresh behavior):**
  - When fresh post-compaction context usage becomes available (immediately on backends that emit it during compaction, or on a subsequent turn), the ring updates in place without opening or reopening either popover.
  - When a backend succeeds at compaction without emitting fresh usage (such as Pi or Antigravity ACP), stale pre-compaction usage is cleared rather than left showing pre-compaction numbers. Failed or cancelled compaction preserves the prior usage snapshot.

### Non-Functional Requirements

- [ ] **NRQ.01 (Architectural isolation and generated API contracts — Decided under delegated authority):** Backend-specific compaction protocols remain strictly inside their respective drivers (`pi`, `codex`, `acp`) and profiles (`acp/antigravity`) behind consumer-owned optional capability interfaces; all Operator REST changes are defined in `api/operator/main.tsp` and generated via `task generate`; no existing SQLite schema migration is required unless strictly needed.
- [ ] **NRQ.02 (Verification, performance, and visual parity — Decided under delegated authority):** Full static checks (`task lint`), Go unit/integration/E2E suites (`task check`), and Web unit/integration tests pass without flaky sleeps or wall-time regression above 10%. Rendered UI matches the approved dark and light previews in real Chromium across desktop and narrow viewports.

## Justification of Requirements

- `FRQ.01`, `FRQ.02`, and `FRQ.03` directly eliminate `PRM.01` (`PRB.01`, `PRB.03`) and satisfy the core `RM42` goal.
- `FRQ.04` closes operational lifecycle gaps for idle-TTL released chats, duplicate requests, Stop, and backend refusals so operators never encounter dead controls or silent queue corruption.
- `FRQ.05` eliminates `PRB.02` across both client and server boundaries.
- `FRQ.06`, `FRQ.07`, and `FRQ.08` implement the exact approved `RM42` slash command, pointer, confirmation, and result behaviors.
- `NRQ.01` and `NRQ.02` preserve repository architecture, UI guidelines, and verification standards.

## Critical Scenarios

- **SCN.01 (Idle manual compaction across Pi, Codex, and ACP Antigravity):** An idle managed chat with existing history, an active workflow, and a child subagent compacts via native backend protocol (Pi RPC `compact`, Codex `thread/compact/start` through `turn/completed`, Antigravity ACP bare `/compact`). The operation completes without emitting an ordinary prompt, chat history/workflow/subagent links remain unchanged, Codex updates context usage immediately from fresh token usage, Pi and Antigravity clear stale pre-compaction usage, and a subsequent turn succeeds with active workflow guidance.
- **SCN.02 (Busy ordering: current reply -> compaction -> queued messages):** While an active reply is in flight and one or more follow-up messages are queued (or queued right after requesting compaction), the operator triggers compaction. The current reply completes first, compaction executes before any queued message is submitted, and upon compaction success the queued messages dispatch automatically on the compacted context.
- **SCN.03 (Never send `/compact` as an ordinary prompt):** Typing `/compact` on an unsupported backend (generic ACP), `/compact extra args`, `/compact` with attached images, or `/compact` inside a queued message edit is blocked in the UI and rejected by the API on `Send`, `Queue`, `Edit`, `Steer`, and generic `Native` command routes.
- **SCN.04 (Slash menu immediate execution):** On a compaction-capable chat (idle or busy), opening the `/` menu lists `/compact`. Selecting and submitting `/compact` triggers compaction immediately without confirmation, clears the `/compact` draft, and does not open either context popover.
- **SCN.05 (Pointer flow, nested popover stability, and draft preservation):** Hovering or tapping the usage ring opens `Context window` with the `Compact context` icon button (`CompressOutlined`). Clicking it opens `Compact context?` (`topRight`) above the icon; moving the pointer to `Cancel` / `Compact` keeps `Context window` open; `Cancel` and `Escape` close only the confirmation without compacting; `Compact` triggers compaction, closes both popovers, and preserves any unrelated unsent composer draft. When fresh usage later arrives, the ring updates without opening either popover.
- **SCN.06 (Backend refusal, released chat reopen, and Stop):** A backend refusal (for example, Pi `"Already compacted"`, Codex failed compaction turn, or Antigravity non-empty rejection text) keeps the live handle healthy in `ready`, holds any queued messages for recovery, preserves prior context usage, and surfaces the backend diagnostic inline. Requesting compaction on an idle-released compaction-capable chat reopens the native session and compacts it. Stopping a chat with active or pending compaction interrupts and releases cleanly.
- **SCN.07 (Unsupported backend omission):** On a generic ACP chat, `controls.compact` is `false`, `/compact` is absent from the slash menu, and the `Context window` popover omits the `Compact context` icon button completely.
- **NRQ.01, NRQ.02:** Verified via `task lint`, `task check`, Web Vitest suite, and real-browser inspection in dark and light themes.

## Open Questions

No open questions.

## Technical Supplement

None. Implementation architecture, wire contracts, and UI details are specified in [solution.md](solution.md).

## References

- [problem.md](problem.md) - Problem statement.
- [terms.md](terms.md) - Feature terminology.
- [solution.md](solution.md) - Technical solution.
- [docs/roadmap.md](../../../roadmap.md#rm42implemented-manual-context-compaction-in-web-workbench) - Roadmap item `RM42`.
- [docs/artefacts/manual-compaction/dark.png](../../../artefacts/manual-compaction/dark.png) and [light.png](../../../artefacts/manual-compaction/light.png) - Approved UI designs.
- [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - UI controls and confirmation placement guidelines.
