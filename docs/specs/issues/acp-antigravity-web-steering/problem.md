# Problem Statement

**ISS.09 — Open.**

## Key definitions and abbreviations

- **Steering (`Steer`):** Sending guidance to an active agent turn so the agent adjusts its current reply instead of waiting for the turn to finish.
- **Queue (`Queue`):** Holding a follow-up message until the active turn completes before sending it as the next turn.
- **Sending while working:** The web UI top-bar setting that lets an operator choose between `Queue` and `Steer` for messages submitted while a session is `Working`.

## Context

In the Subfleet web UI, operators can open the top-bar settings menu during an active session and switch **Sending while working** from `Queue` to `Steer`. Antigravity supports concurrent prompt steering over ACP (used both in other ACP clients and in Subfleet's own ACP driver for non-interactive delegation).

## Observed Problem

- PRM.01: Operators using Antigravity ACP sessions in the Subfleet web UI cannot steer an active reply even after selecting `Steer`, forcing them either to wait for the current turn to finish or to stop and restart the turn.
  - PRB.01: While an Antigravity session is `Working`, the operator opens the top-bar settings menu and selects `Steer` under **Sending while working**. The composer action button at the bottom of the chat stays `Queue ↵` and never switches to `Steer`, so any submitted message is queued instead of steering the active reply.

## Affected Audience

Operators running Antigravity (ACP) sessions in the Subfleet web UI.

## Evidence

- Observed in the Subfleet web UI on an active (`Working`) Antigravity session: switching **Sending while working** to `Steer` leaves the composer button labeled `Queue ↵`.
- Antigravity's ACP profile already advertises steering support (`SupportsSteering() == true` in [profile.go](../../../../internal/infra/driver/acp/antigravity/profile.go#L193-L195)), and the ACP submission layer handles concurrent steering ([submission.go](../../../../internal/infra/driver/acp/submission/submission.go#L248-L290)).
- The ACP web-chat capabilities currently report `Steer: false` ([controls.go](../../../../internal/infra/driver/acp/controls.go#L35)), and the web composer falls back to `Queue` whenever `controls.steer` is false ([Composer.tsx](../../../../web/src/components/Composer.tsx#L110-L135)).

## Impact

MEDIUM. Operators lose mid-turn course correction in Antigravity web sessions, wasting time and tokens waiting for off-track turns to finish or cancelling them manually.

## Current State

Selecting `Steer` in **Sending while working** activates steering in the web UI only for Codex sessions. For Antigravity ACP sessions, the web UI always keeps the composer in `Queue` mode while `Working`, even though Antigravity supports steering over ACP.

## Desired State

When an operator selects `Steer` under **Sending while working** during an active Antigravity ACP session in the web UI, the composer switches to `Steer` and sends the message as mid-turn steering for the active reply (and reflects steering availability accurately, including image limits if applicable).

## Problem Boundary

This issue covers mid-turn steering in the Subfleet web UI for Antigravity ACP sessions (and any ACP profile that supports steering). Codex sessions already support web UI steering; non-steering ACP profiles and the Pi driver are outside this specific defect unless they also support native steering.

## Assumptions

- Antigravity ACP's concurrent `session/prompt` steering behavior is suitable for interactive web UI steering under Subfleet's delivery/confirmation expectations.

## Open Questions

- Should web UI steering for Antigravity ACP also support image attachments during a steer, or text-only initially? (Purpose: clarify the expected user-facing capability scope before design; without an answer, image support during steering remains ambiguous.)
