# Terms: Automatic Chat Title Generation (RM52)

- **Fallback title**: the immediate automatic title computed from the first line of the first acknowledged user prompt (`Message.Title()`), displayed until replaced by an automatically generated title or a manual rename.
- **Generated title**: a concise single-line chat title (up to 80 runes) produced asynchronously by a one-shot CLI text-generation call from the sanitized first user prompt.
- **Manual rename**: a title explicitly saved by the operator via `PATCH /api/v1/web/tasks/{id}`, which takes permanent precedence over automatic fallback and generated titles.
- **Title provenance (`title_source`)**: durable classification stored on `managed_chats` with values `""` (no title yet), `"fallback"`, `"generated"`, or `"manual"`.
- **One-shot text generation runner**: a stateless daemon helper (`internal/usecase/textgen`) that dispatches isolated single-prompt invocations across configured non-terminal CLI backends (`pi`, `codex`, `acp`; excluding `tmux`) under the caller's context, shared by Git drafting (RM46) and chat title generation (RM52) without coupling their settings or lifecycles.
- **Head+tail truncation**: bounded input compaction that preserves both the opening context and closing ask of an oversized first user prompt around a central truncation marker when the sanitized prompt exceeds the character budget.
- **Chat title namespace (`chat.title`)**: an RM50 shared SQLite settings namespace storing global automatic title preferences (`enabled`, `backend`, `model`, `thinking`, `instructions`) and per-project `instructions` overrides.
