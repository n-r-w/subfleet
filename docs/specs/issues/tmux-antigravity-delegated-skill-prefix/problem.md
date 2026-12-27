# ISS.54: Workflow guidance prepended ahead of leading slash skills in delegated tmux Antigravity sessions

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Delegated tmux Antigravity session**: A subagent conversation launched and driven through the `tmux_session` driver with the `antigravity` profile (`subagent_start` / `subagent_send`).
- **Workflow guidance**: Active workflow activation or follow-up instructions attached by Subfleet to delegated turns when a workflow run is assigned to the session.
- **Slash skill or prompt-bound command**: A leading `/<name>` invocation supported by Antigravity (for example, a user skill such as `/check-instructions` or a built-in prompt command such as `/plan` or `/grill-me`), as opposed to interactive TUI-only commands such as `/help` or `/model`.

## Context

An orchestrator can delegate work to a `tmux` Antigravity subagent with an active workflow while invoking an Antigravity skill or prompt-bound slash command at the start of the task prompt (for example, `/check-instructions ...`). Antigravity expands slash commands and skills when they lead the submitted prompt, especially for skills configured with `disable-model-invocation: true` that are omitted from the model's autonomous skill catalog.

## Observed Problem

- PRM.01: In delegated `tmux` Antigravity sessions with active workflow guidance, a prompt starting with an Antigravity skill or prompt-bound slash command is prefixed with workflow guidance before being sent to the terminal, so the slash token no longer starts the submitted message.
  - PRB.01: An orchestrator starts or messages a delegated `tmux` Antigravity subagent with an active workflow using a leading `/<skill>` prompt (such as `/check-instructions ...`). Because the slash token is not in the fixed TUI command list, Subfleet prepends the workflow guidance text ahead of the prompt; the skill token is displaced from the start of the message and risks going unrecognized by Antigravity (especially for `disable-model-invocation: true` skills that the assistant cannot discover on its own).
  - PRB.02: An orchestrator invokes an Antigravity built-in prompt command (such as `/plan`, `/grill-me`, or `/goal`) in the same delegated workflow context. The command is likewise omitted from the fixed TUI command list and prefixed with workflow guidance rather than leading the prompt.

## Affected Audience

Orchestrators delegating tasks to `tmux_session` Antigravity subagents that use workflows alongside Antigravity skills or prompt-bound slash commands.

## Evidence

- [terminal_commands.go](../../../../internal/infra/driver/tmux/antigravity/control/terminal_commands.go#L16-L125) classifies only a hardcoded set of interactive built-in TUI commands (`/help`, `/model`, `/skills`, etc.) as commands and treats all user skills and prompt-bound commands (`/plan`, `/grill-me`, `/goal`, `/<skill>`) as ordinary text.
- [submission.go](../../../../internal/infra/driver/tmux/submission.go#L19-L53) and [driver_contract.go](../../../../internal/usecase/execution/driver_contract.go#L160-L165) prepend `input.Context` (workflow guidance) directly ahead of `input.Text` whenever a prompt is not classified as a command.
- Live verification on Antigravity CLI 1.6.4 (ACP mode) confirmed that leading slash commands and `disable-model-invocation: true` skills are expanded only at offset 0 of the submitted prompt and fail to expand when preceded by injected instruction text (even with a blank line separating them).

## Impact

MEDIUM. Delegated `tmux` Antigravity subagents running under a workflow cannot reliably invoke Antigravity skills or prompt-bound slash commands; `disable-model-invocation: true` skills fail outright because the assistant has no catalog entry to fall back on. Managed Web Workbench chats and ACP, Pi, and Codex drivers are unaffected.

## Current State

Delegated `tmux` Antigravity submission classifies prompts against a static list of interactive TUI commands and prepends active workflow guidance in front of every non-matching prompt, including leading `/<skill>` and prompt-bound slash invocations.

## Desired State

Leading Antigravity skills and prompt-bound slash invocations sent to delegated `tmux` Antigravity sessions remain recognizable to Antigravity without losing active workflow guidance.

## Problem Boundary

Delegated `tmux_session` Antigravity prompt delivery when active workflow guidance is present. Managed Web Workbench chats, ACP, Pi, Codex, and interactive TUI-only commands already recognized by `ClassifyPrompt` are outside this issue.

## Assumptions

- Antigravity's interactive TUI prompt parser applies the same offset-0 requirement for `/<skill>` and prompt-bound slash command expansion observed in `agy acp` 1.6.4.

## Open Questions

- QST.01: Does Antigravity's interactive TUI (`agy`) require offset 0 for `/<skill>` and prompt-bound commands, or does it expand them after a newline following prepended text? Obtaining this answer determines whether a leading slash token must strictly precede workflow guidance in the TUI input buffer; without it, delivery behavior under interactive TUI remains inferred from ACP mode.
