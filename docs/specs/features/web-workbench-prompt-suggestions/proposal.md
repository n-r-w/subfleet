# RM51: Automatic next-prompt suggestions in Web Workbench

## Overview

When the composer input of a managed chat is empty, show an automatically generated next-prompt suggestion in dimmed ghost text based on the chat's durable history in `subfleet.db`. Generation runs asynchronously in the background using a separately configured Subfleet CLI backend, model, and prompt so it never blocks typing, sending, or ongoing agent work.

## Planned Scope

### Composer interaction

- Show the suggestion as dimmed ghost text only when the composer input is empty; never overwrite user-typed text or queued drafts.
- Show the regular placeholder on new chats without prior history.
- Accept the ghost suggestion with `Tab`, inserting it into the editor as editable text without sending automatically.
- Hide the suggestion as soon as the user starts typing, and allow explicit dismissal with `Esc`.
- If the user starts typing before an in-flight background generation finishes, ignore the result for display without disturbing the draft (it may remain available if the editor is cleared before a new turn starts).

### Triggering and lifecycle

- Generate asynchronously after a managed turn settles (`completed`, `failed`, or `stopped`) for the currently open chat.
- When opening another idle managed chat that does not yet have a suggestion for its latest settled turn, trigger generation lazily on open rather than eagerly across all background chats.
- Cancel or supersede any in-flight suggestion request when a new turn starts in the same chat or when suggestion settings change.

### History selection from `subfleet.db`

Read durable managed chat history from `subfleet.db`, reusing the sanitized block-category extraction introduced in [RM49](../session-memory-and-search/architecture.md):

- **Include:** user messages (replacing image attachments with a compact marker such as `[image attached]`), assistant visible replies, turn outcomes (`completed`, `failed`, `stopped` with diagnostics), and compact one-line markers for workflow transitions and subagent settlements, capping oversized pasted blocks per turn.
- **Exclude:** binary image data, inline base64 payloads, internal Subfleet protocol tokens and coordinates, assistant `thinking` traces, and verbose `tool_output` / full `tool_call` arguments (at most a tiny per-turn tool activity marker when helpful).

### Backend execution and prompt caching

- Reuse existing non-terminal Subfleet CLI backends (`pi`, `codex`, `acp`; excluding `tmux`) so operators can pick a fast, inexpensive model already covered by their CLI subscriptions without configuring separate API keys.
- Run a dedicated lightweight background shadow session per managed chat, evicted after idle TTL and resumable when needed, isolated from Subfleet MCP tools and main-chat orchestration.
- Apply backend-supported isolation: disable tools, disable MCP, replace the native coding system prompt, and isolate session storage where supported (`pi` supports `--no-mcp`, `tools: []`, `replace_system_prompt: true`, and a separate `session_dir`; `acp` Antigravity supports an empty tool list). On backends that retain their native preamble or tool definitions (`codex`, generic `acp`), run in read-only / no-MCP mode with explicit prompt instructions to reply only with the suggested prompt.
- Preserve provider prompt caching while bounding context growth via an **append-only prefix with high-water / low-water epoch rollover**:
  - Keep the configured system prompt fixed without volatile timestamps or changing metadata.
  - Format each newly settled turn once into a deterministic snapshot and send only the new delta to the shadow session so the existing prefix stays unchanged and hits provider prompt caches.
  - Avoid per-turn sliding-window trimming (which invalidates prefix caches on every turn). When accumulated shadow-session history crosses a high-water budget threshold, retire the shadow session and open a fresh one seeded with the chat title (and optionally a short digest of dropped turns) plus the most recent filtered turns up to a lower low-water threshold, restoring cache hits for subsequent turns.

### Settings and RM50 dependency

Use [RM50 shared settings in SQLite](../shared-settings/proposal.md) for persistent preferences editable from Web Workbench Settings UI:

- **Global settings:** enable/disable toggle (off by default until configured), selected backend, model (plus optional thinking/effort level), and suggestion system prompt.
- **Project overrides:** allow overriding the suggestion prompt per registered project while inheriting the global backend, model, and toggle by default.

## Open Questions

Full requirements (`problem.md`, `terms.md`, `prd.md`, `solution.md`) have not yet been authored. Key questions to resolve during formal specification:

- **QST.01 (MEDIUM):** Should the latest generated suggestion per chat live only in daemon memory or be persisted in SQLite across daemon restarts (and cleaned up on chat deletion)?
- **QST.02 (MEDIUM):** What concrete high-water / low-water budget thresholds should govern epoch rollover, and should rollover seed a generated summary of dropped turns or only the chat title plus recent turns?
- **QST.03 (LOW):** What should the built-in default suggestion prompt specify regarding length, single- vs multi-line output, and matching the conversation's language?
- **QST.04 (LOW):** Beyond `Tab`, what keyboard or touch affordances (for example, `ArrowRight` on an empty editor or a subtle tap target on touch devices) should accept a ghost suggestion?
- **QST.05 (LOW):** How should generation failures (misconfigured model, quota exhaustion, backend crash) surface in diagnostics without cluttering the composer, and what cooldown should prevent repeated failing calls?
- **QST.06 (LOW):** Can shadow-session or auxiliary text-generation execution share an internal runner abstraction with [RM46](../web-workbench-git-operations/proposal.md) drafting without coupling their lifecycles?
