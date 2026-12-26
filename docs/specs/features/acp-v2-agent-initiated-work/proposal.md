# RM38 Proposal: Support ACP v2 and Agent-Initiated Work in Managed Chats

## Overview

Negotiate ACP v2 with compatible backends and use its [foreground and background work states](https://agentclientprotocol.com/protocol/v2/prompt-lifecycle#foreground-and-background-work) to track work started by the agent without a new user prompt.

## Planned Scope

- Show agent-initiated work in chat history.
- Allow the operator to stop agent-initiated work.
- Keep an active session from being released as idle while agent-initiated work is running.
- Ensure background progress alone does not start a new turn.

## Compatibility Boundary

- For backends that only support ACP v1, retain the [current behavior](../../../operation.md#acp-v1-and-background-work).
- Do not infer autonomous turns from output, usage reports, local files, or silence.

## Open Questions

Formal requirements (`problem.md`, `terms.md`, `prd.md`, `solution.md`) have not yet been authored.
