# ISS.49: Antigravity steering can cut off a subagent or report delivery too early in chat

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Steering**: Sending guidance while an assistant is working, rather than queuing a separate task for later.
- **ACP**: Agent Client Protocol. Antigravity accepts the original prompt and the guidance as two `session/prompt` requests on one session. Each request receives its own response; assistant text arrives separately.

## Context

An orchestrator can ask a running subagent to wrap up and return its findings. A Web Workbench operator can use [Steer](../acp-antigravity-web-steering/problem.md) to make the same correction in a chat. Both need to know whether the assistant received the correction and which output answers it.

## Observed Problem

- PRM.01: The same sequence of Antigravity events leads to conflicting conclusions about a pending correction.
  - PRB.01: An orchestrator asks a working subagent to finish. Subfleet ends the session with `steering_delivery_unconfirmed` and no answer while the follow-up request can still produce a result.
  - PRB.02: An operator steers a streaming chat. Subfleet reports delivery when the original request ends, even though the assistant can still be sending the original answer. The operator cannot tell whether subsequent text reflects the correction.

## Affected Audience

Orchestrators directing Antigravity subagents and operators steering Antigravity chats in Web Workbench.

## Evidence

**Incident, 2026-12-25.** After roughly six minutes of investigation, a subagent was asked to summarize its findings. Six milliseconds after recording the guidance as queued, Subfleet recorded an empty completed result for the original request and an uncertain failure for the guidance, then disconnected. The saved Antigravity conversation ended at the last tool result. Neither the guidance nor the requested summary was present. The original ACP exchange was not retained.

**Controlled reproduction.** In three fresh `agy acp` 1.6.4 sessions with `gemini-4-neon` and high thinking, the first prompt requested 20 numbered lines containing `BLUE`. The second asked the assistant to stop and return only a unique marker absent from the first prompt. The observer kept the connection open through both responses. Times are relative to sending the second prompt.

| When guidance was sent | Original request returned `end_turn` | What followed | Second request returned `end_turn` |
|---|---:|---|---:|
| 1.4 s after starting, before any text | +9.2 ms | All 10 original text chunks, then `usage_update`, then the marker | +15.17 s |
| On the first text chunk | +7.4 ms | 9 more chunks of the same message, then `usage_update`, then the marker in a new message | +4.79 s |
| Immediately after the original answer's `usage_update`, before its request returned | +8.9 ms | The marker arrived **before** the next `usage_update` | +2.94 s |

All three saved conversations contained the marker in the second input and its answer. This confirms eventual processing, not when the guidance reached the assistant or whether it changed the step already in progress. No explicit delivery acknowledgment identifying the guidance appeared in these exchanges.

**Subfleet replay.** With both requests outstanding and no intervening `usage_update`, replaying the original `end_turn` through [ACP submission](../../../../internal/infra/driver/acp/submission/submission.go#L383-L429) ended observation for the subagent but signaled delivery for chat. In a separate synthetic test with the second response arriving first, neither path reported that response as a distinct outcome. That reverse order was not observed live.

## Impact

HIGH. A request to finish can cost the caller the entire result of a long investigation. An unreliable delivery indication also makes it difficult to decide whether to wait or risk repeating work.

## Current State

The [delegated steering decision](../../features/acp-driver/decisions.md#L11-L12) treats completion before delivery as grounds to close the pending request. The [chat fallback](../../../../internal/infra/driver/acp/submission/submission_test.go#L381-L438) treats the original `end_turn` as delivery. Neither the original response nor the next `usage_update` consistently separates the two answers in the observed exchanges.

## Desired State

Subfleet interprets the same ACP evidence consistently for subagents and chats. Finishing the original request, confirming delivery of guidance and receiving its result are distinct events. Callers can obtain the follow-up result without losing or misattributing earlier output, and see genuine uncertainty when delivery cannot be established.

## Problem Boundary

Concurrent steering in Antigravity ACP sessions, including guidance sent near the end of an answer. Ordinary queued messages, other drivers and the availability of the Steer control itself are outside this issue.

## Assumptions

The incident is consistent with the reproduced ordering, but its precise wire order is unknown. The live cases used text only and do not establish guarantees for other CLI versions or tool execution.

## Open Questions

- QST.01: What evidence, if any, distinguishes guidance applied to the active work from a follow-up processed only after that work finished? Without that distinction, eventual success cannot establish the [targeted delivery](../../features/web-workbench/solution.md#L116) promised by Steer.
