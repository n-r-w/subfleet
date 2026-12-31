# RM51: Automatic next-prompt suggestions in Web Workbench

## Overview

When the composer input of a managed chat is empty, show an automatically generated next-prompt suggestion in dimmed ghost text based on the chat's durable history in `subfleet.db`. Generation runs asynchronously in the background using a separately configured Subfleet CLI backend, model, and prompt so it never blocks typing, sending, or ongoing agent work.

## Scope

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
- Keep a filtered main-chat prefix per managed chat. Generate each suggestion independently, without resuming generator history. Only sent messages enter the prefix, including any edits made before sending.
- Apply backend-supported isolation: disable tools, disable MCP, replace the native coding system prompt, and isolate session storage where supported (`pi` supports `--no-mcp`, `tools: []`, `replace_system_prompt: true`, and a separate `session_dir`; `acp` Antigravity supports an empty tool list). On backends that retain their native preamble or tool definitions (`codex`, generic `acp`), run in read-only / no-MCP mode with explicit prompt instructions to reply only with the suggested prompt.
- Preserve provider prompt caching while bounding context growth via an **append-only prefix with high-water / low-water epoch rollover**:
  - Keep the configured system prompt fixed without volatile timestamps or changing metadata.
  - Append newly settled turns to the local prefix and send the complete window on each request. Preserve the prefix byte for byte for provider caching; actual cache hits depend on the backend. Pi keeps a stable session ID with fresh session storage, Codex runs ephemeral requests, and ACP opens a fresh session per request.
  - Avoid per-turn sliding-window trimming (which invalidates prefix caches on every turn). When the window exceeds 64 KiB, rebuild it from the chat title and the newest whole turns fitting in 32 KiB.

### Settings and RM50 dependency

Use [RM50 shared settings in SQLite](../shared-settings/proposal.md) for persistent preferences editable from Web Workbench Settings UI:

- **Global settings:** enable/disable toggle (off by default until configured), selected backend, model (plus optional thinking/effort level), and suggestion system prompt.
- **Project overrides:** allow overriding the suggestion prompt per registered project while inheriting the global backend, model, and toggle by default.

## Implementation decisions

- Keep the latest suggestion in daemon memory, not in the chat transcript. Evict idle shadow state after 15 minutes. A later request can rebuild the context from durable history.
- Count filtered UTF-8 input bytes. Per turn, allow 4 KiB for user messages and 8 KiB for assistant replies. For oversized content, keep roughly one third from the beginning and two thirds from the end, separated by `[…]`, without splitting UTF-8 characters.
- The default prompt asks for a single short next message in the conversation language. Tab accepts without sending; Esc dismisses.
- Log generation errors and suppress repeated requests for the failed result for one minute. Do not display errors in the composer.
- Reuse the text generation backend selection and isolated driver launches used for titles, with independent session ownership for suggestions. Generic ACP isolation applies to client-mediated permissions and tools; the peer controls its own built-in capabilities.
