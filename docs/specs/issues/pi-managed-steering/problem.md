# ISS.20: Managed Pi chats cannot steer an active reply

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

Steering guides a turn already in progress. A queued follow-up starts a later turn.

## Context

An operator can send corrections while an assistant is working. In this case the assistant was waiting for subagents.

## Observed Problem

- PRM.01: Managed Pi chats cannot steer an active reply.
  - PRB.01: An operator chooses Steer while Pi is working and sends a correction with a screenshot. The button still says Queue. The message appears under pending messages while the original work continues.

## Affected Audience

Operators guiding long-running managed Pi chats.

## Evidence

The reported Pi screen shows Steer selected, a queued image and a Queue button. The managed capability list explicitly disables both text and image steering. Installed Pi 1.10.0 accepts a steer RPC with a message and images.

## Impact

HIGH. Pi can finish work based on an assumption the operator already corrected. An image is not necessary to trigger the fallback.

## Current State

Managed Pi advertises neither capability. Steering in a delegated Pi conversation is a different path.

Relevant sources:

- [`internal/infra/driver/pi/submission/managed_session.go`](../../../../internal/infra/driver/pi/submission/managed_session.go#L332-L378)
- [`internal/infra/driver/pi/managed.go`](../../../../internal/infra/driver/pi/managed.go)
- [`internal/infra/driver/pi/submission/correlated_steer.go`](../../../../internal/infra/driver/pi/submission/correlated_steer.go)
- [`internal/usecase/execution/chat_commands.go`](../../../../internal/usecase/execution/chat_commands.go#L188-L202)

## Desired State

An operator can guide the intended active Pi turn and tell whether the guidance was accepted.

## Problem Boundary

Managed Pi only. The explanation for an unsupported route belongs to [ISS.21](../web-steer-fallback/problem.md).

## Assumptions

Which supported Pi versions expose a reliable disposition for text and image steering? The installed version alone does not establish version coverage.

## Open Questions

None.
