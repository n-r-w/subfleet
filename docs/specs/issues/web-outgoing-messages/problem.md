# ISS.51: Outgoing messages in Web Workbench can disappear, repeat or reach the wrong reply

[Issue register](../issues.md) · [Requirements and decisions](prd.md) · [Scenarios](scenarios.md) · [Technical solution](solution.md) · [Mockup](mockup.html)

## Key definitions and abbreviations

See [Outgoing messages: terms](terms.md). In particular, acceptance by Subfleet, delivery to the intended work and completion of a reply are different events.

## Context

An operator directs a coding assistant while it is working, sometimes across long tool calls or a change of device. After submitting a correction, the operator needs to decide whether to wait, intervene again or recover the original message. The initial observation was a delayed correction in Pi with Steer selected. Queue was not used deliberately in that report.

## Observed Problem

- **PRM.01: The operator loses track of an accepted message.** A missing message looks unsent; two copies look like two submissions.
  - **PRB.01:** During a long tool call the operator submits a correction. The editor clears. The correction is absent even after a reload and appears only when the assistant takes it in. Resending seems reasonable but can repeat the instruction.
  - **PRB.02:** A queued message disappears as preparation starts, before it appears in the conversation. With a different update order it can instead appear both in the conversation and still waiting in Queue. The operator cannot tell whether it is still possible to change it.
  - **PRB.03:** During preparation, the submitting browser can show a direct Send while a second browser shows only progress. Stopping before delivery can leave even the original browser without the text to recover.
- **PRM.02: The operator cannot rely on which reply receives a correction or on what the delivery indication means.**
  - **PRB.04:** While one correction is waiting, the operator submits another through a button still labelled Steer. It goes to Queue and starts later work. The current reply can continue without the correction.
  - **PRB.05:** In an Antigravity chat, delivery can be reported while output from the original answer is still arriving, without establishing that the correction reached the intended work. The operator cannot safely infer which work reflects the correction.
- **PRM.03: A single correction can be sent to the assistant twice.**
  - **PRB.06:** The operator submits one correction to Codex and changes the model for the next reply while delivery is pending. The assistant receives two requests for that correction. This creates a risk of repeated work, distinct from seeing two copies on screen.

## Affected Audience

Operators directing managed Workbench chats, especially during long-running work, consecutive corrections, changes to next-reply settings and reopening a chat on another device.

## Evidence

- [Controlled Workbench observations](assessment.md): PRB.01–04 were reproduced in Chromium with Subfleet and a test peer standing in for Pi. [Waiting](evidence/pending.png), [second correction](evidence/before-second.png), [later work](evidence/second.png), [two visible copies](evidence/delayedRead.png).
- [Recorded Antigravity observations, ISS.49](../acp-antigravity-steering-delivery/problem.md): PRB.05 concerns the managed chat only.
- [Controlled Codex observation](assessment.md#findings): PRB.06 establishes two requests to a test peer, not two executions by a live model.

## Impact

**HIGH.** Operators can repeat instructions, miss a correction while work continues, start unintended later work or lose access to a message they need to recover. Repeated execution could affect files or external actions; no such damage was observed.

## Current State

A chat can show progress without identifying the message being processed. What the operator sees depends on the sending mode, timing and browser. Selecting Steer does not always distinguish waiting for the current reply from starting a later one.

## Desired State

On any device, the operator can find each accepted message once and retrieve its text, attachments and status from Subfleet, even after non-delivery. Subfleet does not send the same submission twice. When Steer is temporarily unavailable, Subfleet accepts the correction immediately for the first opportunity within that reply only, never as Queue or later work. The operator is notified if the reply ends first or the correction is refused, and can distinguish known non-delivery from uncertain delivery.

## Problem Boundary

Managed Workbench chats across supported assistants, from choosing Send, Steer or Queue through delivery, interruption, recovery or a known or uncertain outcome. Includes text and attachments. Excludes unsent draft synchronization, delegated subagent messaging, standalone commands and whether a model follows an instruction after delivery.

## Assumptions

A fresh browser context represents a device without the submitting browser's local data. Controlled observations establish reachable behavior, not its frequency or the exact timing of the original Pi incident.

## Open Questions

No missing facts prevent agreement on the problem. The original live session was not traced.
