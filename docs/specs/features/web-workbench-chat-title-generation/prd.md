# Idea: Automatic Chat Title Generation in Web Workbench (RM52)

## Definitions

See [terms.md](terms.md) and [docs/terms.md](../../../terms.md).

## Context and Problem

See [problem.md](problem.md) and [proposal.md](proposal.md).

## Goal

Provide opt-in background generation of concise, scannable single-line managed chat titles from the complete first user prompt using a separately configured Subfleet CLI backend, model, and prompt (with per-project prompt overrides), without blocking chat startup, disturbing manual renames, spending tokens by default, or cluttering the chat UI with auxiliary errors.

## Affected Scenarios

- Starting a managed chat and sending its first user prompt (text-only, multi-paragraph, very long, text with images, or image-only).
- Manually renaming a managed chat before the first turn is acknowledged, while background title generation is in flight, or after a title has been generated.
- Configuring global chat title preferences in Web Workbench `SettingsModal` and overriding title instructions per registered project (both Git and non-Git) in `ProjectSettingsModal`.
- Upgrading an existing `subfleet.db` containing prior managed chats without losing or overwriting existing session titles.

## Scope and Non-Scope

**In scope:**
- Opt-in (disabled by default) background title generation on the first acknowledged user prompt of a managed chat.
- Durable title provenance (`managed_chats.title_source`) with migration preserving existing session rows and titles.
- Sanitized full first-prompt input preparation with image markers and head+tail truncation.
- Single-line output normalization up to 80 runes with noise/placeholder rejection.
- Shared stateless one-shot CLI runner across configured non-terminal CLI backends (`pi`, `codex`, `acp`; excluding `tmux`), reused with RM46 Git text drafting without coupling settings or lifecycles.
- Independent RM50 shared SQLite settings (`chat.title`) with global settings in `SettingsModal`, per-project prompt override in `ProjectSettingsModal`, and compact last-failure diagnostics in Settings.
- Live sidebar and header title refresh over existing Workbench SSE invalidations (`fleet_changed`, `task_changed`).

**Out of scope:**
- Manual "Regenerate title" button or API action in v1.
- Changes to `Composer` or chat-creation / launch logic.
- Next-prompt suggestions (RM51) or persistent shadow sessions.
- Generating titles for external (unmanaged) sessions or delegated subagents.

## Requirements

### Functional Requirements

- [X] FRQ.01: Automatic chat title generation MUST be disabled by default (`enabled = false`) so no tokens are spent until the operator explicitly enables it in Settings.
- [X] FRQ.02: Keep the immediate first-line fallback title (`Message.Title()`) when the first turn is acknowledged so the sidebar and header display a readable label immediately without blocking chat startup or the first turn.
- [X] FRQ.03: When `enabled` is `true`, trigger one asynchronous background title generation immediately after the first live turn is acknowledged (when the fallback title is persisted), running in parallel with the main agent's first turn without waiting for the agent's reply (`Decided under delegated authority`: applies to live acknowledgements and actorless stop promotions; startup crash recovery remains fallback-only and never retroactively scans historic fallbacks).
- [X] FRQ.04: Persist title provenance (`title_source`: `""`, `"fallback"`, `"generated"`, `"manual"`) in SQLite. Apply a generated title only if the chat's title provenance is still `"fallback"`. A manual rename (before acknowledgement, while generation is in flight, or after generation, including renaming to the same text) MUST take permanent precedence and cancel any in-flight generation for that chat.
- [X] FRQ.05: Skip background title generation when the first user prompt contains no usable text (for example, image-only input or text that reduces to empty after redaction), retaining the fallback title quietly.
- [X] FRQ.06: Read the complete first user prompt from `subfleet.db`, redact inline binary/base64 payloads and Subfleet protocol tokens, append a compact image marker (`[image attached]` / `[N images attached]`) when images accompany text, and bound the combined prepared prompt to at most 8,000 runes using head+tail truncation (`Decided under delegated authority`: 8,000-rune total budget including any image marker, with head+tail split around a central truncation marker).
- [X] FRQ.07: Normalize generated output into a single clean plain-text line of at most 80 runes (`Decided under delegated authority`: strip reasoning tags, outer Markdown fences, accidental JSON `{"title": ...}` wrappers, leading Markdown headings/bullets, common `Title:` prefixes, wrapping quotes/emphasis, trailing `.` / `:` / `;` / `,`, collapse whitespace, reject empty or placeholder echoes such as `"title"` / `"New chat"` / `"Untitled"`, and truncate cleanly at a word boundary with `…` when exceeding 80 runes).
- [X] FRQ.08: If title generation fails, times out, finds no available backend, or produces unusable/empty output, retain the fallback title quietly without disturbing the chat card, chat header, or live chat fault state. Log full structured diagnostics in the daemon log and expose the most recent failure (`Decided under delegated authority`: in-memory last failure with backend, timestamp, and diagnostic, cleared on next success or `chat.title` settings update) in Settings only.
- [X] FRQ.09: Reuse one stateless one-shot CLI text-generation runner implementation (`internal/usecase/textgen`) across RM46 Git text drafting and RM52 chat title generation without coupling their settings namespaces, eligible driver sets, timeouts, cancellation scopes, or lifecycles. Preserve RM46's existing Git eligible drivers (`pi`, `codex`); enable configured non-terminal drivers (`pi`, `codex`, `acp`; excluding `tmux`) for chat title generation, gating eligibility per configured launch rather than by driver name alone (for example, declining ACP Antigravity backends configured with conflicting native `--agent` or `--dangerously-skip-permissions` flags for one-shot use without affecting ordinary chats). Apply the strongest isolation each backend natively supports:
  - `pi`: `--print --no-session --no-tools --no-mcp --no-extensions --no-skills --no-prompt-templates --no-context-files --no-approve --system-prompt` in an empty temp dir (no Subfleet or Pi session persistence, no tools, no MCP, native system-prompt replacement).
  - `codex`: `exec --ephemeral --sandbox read-only --ignore-user-config --ignore-rules --no-subagents --skip-git-repo-check -c project_doc_max_bytes=0` in an empty temp dir (read-only sandbox, ephemeral Subfleet/Codex run, explicit instructions to output only the title; note that read-only mode is not equivalent to peer-enforced no-tools).
  - `acp` Antigravity: `agy acp --disable-telemetry --log-file <temp>` (omitting `--dangerously-skip-permissions`) with an ephemeral per-run `tools: []` agent definition (disabling built-in tools), empty temp dir, `HeadlessCapabilities`, empty `mcpServers: []` (injecting no Subfleet MCP servers), immediate denial of permission/tool reverse requests, abort on `tool_call` notifications, and full profile turn filtering/classification (`Decided under delegated authority`: client-side refusal and built-in allowlist do not disable arbitrary pre-existing peer-side local MCP configurations; standard Antigravity auth/config boundary preserved).
  - `acp` generic: empty temp dir, `HeadlessCapabilities`, empty `mcpServers: []`, immediate denial of permission/tool reverse requests, abort on `tool_call` notifications, turn-completion verification, and explicit instructions to output only the title (`Decided under delegated authority`: best-effort client-side isolation; does not control peer-internal history or built-in server-side capabilities).
- [X] FRQ.10: Persist preferences in RM50 shared SQLite settings under namespace `chat.title`: global `enabled` (bool, default `false`), `backend` (string, default `""` auto), `model` (string, default `""`), `thinking` (string, default `""`), and `instructions` (string, built-in default); allow per-project overrides for `instructions` on any registered project (Git and non-Git) while inheriting global `enabled`, `backend`, `model`, and `thinking`.
- [X] FRQ.11: Provide editing UI for global chat title settings in a dedicated `Chat titles` tab inside `SettingsModal` (keeping configuration fields editable even while disabled so operators can select backend/model/prompt before enabling, plus a collapsible single-source full-prompt preview and contextual last-failure diagnostic when present) and per-project `instructions` override UI in a dedicated `Chat titles` tab inside `ProjectSettingsModal` for registered projects (both Git and non-Git; omitted for unregistered observed-only projects).
- [X] FRQ.12: Do not add a manual "Regenerate title" button or endpoint in v1.
- [X] FRQ.13: Broadcast title updates to connected Web Workbench clients over existing SSE invalidations (`fleet_changed` and `task_changed`) without clearing live execution faults, refreshing both sidebar and header automatically.

### Non-Functional Requirements

- [X] NRQ.01: Preserve all existing session data and existing chat titles across the SQLite schema migration; treat pre-migration non-NULL titles as authoritative (`"manual"`) so they are never retroactively overwritten.
- [X] NRQ.02: Keep `Composer` and chat-start / launch logic untouched. Keep changes in `api/operator/main.tsp` strictly additive. Place new UI styles in local CSS files and comply with `web/build/startupPolicy.ts` startup bundle limits (`<= 140 KiB` entry, `<= 600 KiB` total Brotli) and deferred-module / deferred-CSS boundaries.
- [ ] NRQ.03 (`Decided under delegated authority`): Bound background title generation resource usage with a per-run timeout (45 seconds), bounded worker concurrency (at most 2 concurrent generations), and clean cancellation/draining on daemon shutdown.
- [X] NRQ.04: Never access or handle Antigravity authentication tokens outside a standard `agy acp` launch (`AGENTS.md`).

## Justification of Requirements

- FRQ.01 prevents unexpected token spend and lets operators pick their preferred model before activation (PRM.01 / PRB.02).
- FRQ.02, FRQ.03, FRQ.06, FRQ.07, FRQ.13 replace uninformative first-line titles with concise full-prompt summaries without delaying chat startup (PRB.01).
- FRQ.04, FRQ.05, FRQ.08 ensure manual renames always win, image-only chats stay clean, and auxiliary failures never disrupt active chats (PRB.02).
- FRQ.09–FRQ.12 deliver shared one-shot execution and RM50 settings cleanly without duplicating runners or expanding v1 scope.
- NRQ.01–NRQ.04 enforce migration safety, merge isolation, bundle budgets, bounded concurrency, and Antigravity auth rules.

## Critical Scenarios

- SCN.01 (FRQ.01, FRQ.02): **Disabled by default.** With default settings (`enabled = false`), send a multi-line first prompt to a new managed chat. The fallback first-line title is saved with `title_source = 'fallback'`, no one-shot CLI process is spawned, and no tokens are spent.
- SCN.02 (FRQ.02, FRQ.03, FRQ.06, FRQ.07, FRQ.13): **Enabled full-prompt title generation and live refresh.** Enable `chat.title` with a configured backend (`pi`, `codex`, or `acp`), send a multi-line first prompt whose real subject is on later lines. The fallback title appears immediately on acknowledgement; in parallel with the agent's first turn, the background runner generates a normalized single-line title (`<= 80` runes), atomically updates `managed_chats` (`title_source = 'generated'`), and notifies SSE listeners so both sidebar and header update live.
- SCN.03 (FRQ.04): **Manual rename precedence (before ack, in-flight, and same-text).**
  - Rename a chat before its first prompt is acknowledged: fallback does not overwrite it and background generation does not run.
  - While background generation is running (delayed fake CLI), manually rename the chat (including to the same string as the fallback): in-flight generation is canceled and even a racing late write leaves the manual title intact (`title_source = 'manual'`).
- SCN.04 (FRQ.05, FRQ.06): **Image-only vs text+image and oversized prompt.**
  - Image-only first prompt keeps `"Image"` and skips title generation.
  - Text + image first prompt strips inline base64/protocol tokens, applies head+tail truncation when exceeding 8,000 runes, appends `[image attached]`, and generates a title.
- SCN.05 (FRQ.08): **Quiet failure and Settings diagnostics.** When the selected backend fails, times out, or outputs empty/placeholder text, the chat retains its fallback title with zero chat-list/header alerts or live faults, while `GET /api/v1/web/chat-titles/status` exposes `last_failure` in Settings until cleared by a subsequent success or `chat.title` settings edit.
- SCN.06 (FRQ.09, FRQ.10, FRQ.11): **Independent RM50 settings and project prompt override.** Configure global `chat.title` settings separately from `git.commit`/`git.review`, override `instructions` on a registered project (Git or non-Git), verify chats in that project (including worktrees) receive the project prompt override while other projects inherit global instructions, and verify resetting restores inheritance.
- SCN.07 (NRQ.01): **SQLite migration preserves existing sessions.** Open a pre-migration database containing existing titled and untitled managed chats; after migrating to `039_chat_title_provenance.sql`, all existing rows and titles remain intact, existing non-NULL titles have `title_source = 'manual'`, and existing untitled chats have `title_source = ''`.
- NRQ.02, NRQ.03, NRQ.04: verified via build/lint/startup-budget checks (`task build-web`, `task lint`), shutdown-drain unit/integration tests, and code inspection.

## Open Questions

None. All open questions from [proposal.md](proposal.md) are settled:
- QST.01 (manual regenerate button): No in v1 (FRQ.12).
- QST.02 (normalization & max length): Single line, <= 80 runes, stripping reasoning/fences/JSON/markdown/quotes/prefixes/trailing punctuation and placeholder echoes (FRQ.07).
- QST.03 (truncation limit & strategy): 8,000 runes with head+tail split around a central truncation marker (FRQ.06).
- QST.04 (failure visibility): Quiet fallback in chat UI; structured daemon logs + compact last-failure banner in Settings cleared on next success or settings edit (FRQ.08).
- QST.05 (shared runner): Stateless `internal/usecase/textgen` runner shared with RM46 across `pi`, `codex`, and `acp` without coupling settings or lifecycles (FRQ.09).

## References

- [problem.md](problem.md)
- [terms.md](terms.md)
- [proposal.md](proposal.md)
- [solution.md](solution.md)
- [mockup.html](mockup.html)
- [RM46 Architecture](../web-workbench-git-operations/architecture.md)
- [RM50 Shared Settings PRD](../shared-settings/prd.md)
