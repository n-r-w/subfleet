# RM52: Automatic chat title generation in Web Workbench

## Overview

Automatically generate a concise managed chat title in the background from the entire first user prompt instead of relying solely on the truncated first-line fallback. Generation uses its own separately configured Subfleet CLI backend, model, and prompt (independent of [RM51](../web-workbench-prompt-suggestions/proposal.md) prompt suggestions) and never blocks chat startup, messaging, or manual renaming.

## Planned Scope

### Triggering, fallback, and manual rename precedence

- Preserve the immediate first-line fallback title (`Message.Title()`) when the first turn is accepted so the sidebar and header show a readable label immediately.
- Trigger background title generation asynchronously as soon as the first prompt is accepted, running in parallel with the main agent's first turn without waiting for the agent's reply.
- Replace the fallback title and broadcast the update over SSE once generation succeeds, **only if the operator has not manually renamed the chat** in the meantime. Persist title provenance (automatic fallback/generated vs explicit manual rename) so late background completions can never overwrite a manual title.
- Keep the existing manual rename controls available at all times; if generation fails, times out, or returns empty text, retain the fallback title quietly without interrupting the chat.
- Skip generation when the first prompt contains no text (for example, image-only input), keeping the existing fallback title.

### Input preparation from `subfleet.db`

- Read the complete first user prompt from `subfleet.db` (not just its first line).
- Strip binary/inline base64 payloads and internal Subfleet protocol tokens, note image attachments with a compact marker such as `[image attached]`, and cap excessively large first prompts so they stay safely within the title model's context window.
- Normalize the model's output into a clean single-line title before persisting.

### Backend execution

- Reuse configured non-terminal Subfleet CLI backends (`pi`, `codex`, `acp`; excluding `tmux`), configured independently from both the main chat and [RM51](../web-workbench-prompt-suggestions/proposal.md).
- Run as a **one-shot ephemeral/stateless call** per chat rather than holding a persistent background shadow session (title generation runs once on the first prompt and does not require multi-turn prefix caching).
- Apply backend-supported isolation: disable session persistence, MCP, and tools and replace the native coding system prompt where supported (`pi` with `--no-session`, `--no-mcp`, `tools: []`, `replace_system_prompt: true`; `acp` Antigravity with an empty tool list); on backends that retain their native preamble (`codex`, generic `acp`), run in read-only / no-MCP mode with explicit instructions to output only the title.

### Settings and RM50 dependency

Use [RM50 shared settings in SQLite](../shared-settings/proposal.md) for persistent preferences editable from Web Workbench Settings UI, stored independently from RM51:

- **Global settings:** enable/disable toggle (off by default until configured), selected backend, model (plus optional thinking/effort level), and custom title-generation prompt.
- **Project overrides:** allow overriding the title prompt per registered project (for example, repository or ticket naming conventions) while inheriting global backend, model, and toggle by default.

## Open Questions

Full requirements (`problem.md`, `terms.md`, `prd.md`, `solution.md`) have not yet been authored. Key questions to resolve during formal specification:

- **QST.01 (MEDIUM):** Should Web Workbench also provide an explicit manual **Regenerate title** action (for example, in the chat header/card menu) in addition to automatic generation on the first prompt? - no
- **QST.02 (LOW):** What output normalization rules and maximum character length should constrain generated titles (for example, stripping quotes, markdown, or trailing punctuation)?
- **QST.03 (LOW):** What size limit and truncation strategy (head-only vs head plus tail) should bound very large first prompts sent to the title model?
- **QST.04 (LOW):** How should generation failures surface in Settings/diagnostics without adding visual noise to the chat list or header?
- **QST.05 (LOW):** Can the one-shot auxiliary CLI execution path share an internal runner abstraction with [RM46](../web-workbench-git-operations/proposal.md) drafting and [RM51](../web-workbench-prompt-suggestions/proposal.md) without coupling their settings or lifecycles?
