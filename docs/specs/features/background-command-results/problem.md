# Problem Statement

## Key definitions and abbreviations

See [background command results terms](terms.md).

## Context

An operator runs an agent in Web Workbench (either a managed chat or a delegated subagent) that starts one or more shell commands in the background, continues other work, and later receives the backend completion results.

## Observed Problem

- PRM.01: Web Workbench treats a background command's immediate launch receipt as command completion and drops the actual completion result.
  - PRB.01: In a managed or delegated Pi session using `background-tools`, the model runs `bash` with `background: true`. Pi immediately ends the tool call with `"Bash command started in background as task bg-1"` (`structuredContent.backgrounded: true`, `task_id: "bg-1"`), and later appends a `background-task-result` custom message via `entry_appended` with the actual command output and exit status. Subfleet persists the launch receipt as a completed `tool_result` (showing a finished tool with `0s` duration and launch text) and ignores `entry_appended`. The user never sees the command's real output, exit failure, or true duration in chat history unless the agent happens to repeat it in assistant prose.
- PRM.02: Running or unfinished background commands are visually indistinguishable from normal foreground or completed commands.
  - PRB.02: While a background command continues running alongside subsequent tool calls, or if a chat stops or fails before any completion event arrives, the user cannot tell from the command row whether the command is still running in the background, finished successfully, or ended without reporting a result.

## Affected Audience

Web Workbench operators viewing managed chats and delegated subagent transcripts where backends report asynchronous background command launches and completions.

## Evidence

- `docs/roadmap.md` (`RM39`).
- `internal/infra/driver/pi/framing/lf_jsonl.go` and `internal/infra/driver/pi/settlement/agent_settled.go`: Pi `tool_execution_end` marks the tool call settled on the launch receipt, and `entry_appended` is not decoded or routed.
- `internal/infra/driver/tmux/antigravity/observation/tool_tracking.go`: Antigravity tmux already tracks `BackgroundTasks` across out-of-order `SYSTEM_MESSAGE` completions, without signaling background status while running.
- `web/src/components/transcript/History.tsx` and `web/src/components/transcript/TranscriptView.tsx`: settled turns clear `pending` on unsettled tool calls without indicating that no result was reported.

## Impact

HIGH: Operators cannot verify command output or diagnose failed background builds and tests from chat history, and may mistakenly believe a still-running or interrupted background command already succeeded.

## Current State

Pi background commands appear finished immediately with launch receipt text, and their subsequent completion events are discarded. Antigravity tmux pairs in-turn background completions by task ID without distinguishing running-in-background rows from foreground calls. ACP v1 and Codex app-server do not emit a separate post-launch background command completion lifecycle.

## Desired State

As a Web Workbench operator, I can tell when a command has started in the background versus finished, inspect its real output and success or failure on the original command row even when multiple commands finish out of order, and see those results preserved in chat history without creating extra turns or relying on the agent to repeat them.

## Problem Boundary

Web Workbench managed chats and delegated subagent transcripts for backends that report distinct background command launch and completion events (specifically Pi with `background-tools` and Antigravity tmux). Automatic orchestrator resumption and the chat progress row are covered separately by RM41 ([managed-pi-delivery](../managed-pi-delivery/prd.md)). ACP v2 agent-initiated work is covered separately by RM38.

## Assumptions

None.

## Open Questions

None.
