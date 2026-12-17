# Codex orchestrator instructions

[ISS.03](problem.md) supersedes the instruction delivery part of [FRQ.05](../../features/codex-orchestrator/prd.md). The managed profile still owns Codex settings. Rerunning setup removes the old instruction copy.

The daemon resolves inline and file instructions on configuration load and reload. Its startup and restore responses include the text only for top-level callers, even when startup has no tool grants. Delegated callers can have their own orchestrator token, so the session binding determines eligibility.

Only the Codex adapter requests instruction injection. The hook places the original text ahead of its structured context on startup, clear and compact. On resume, Codex retains the previous developer message. The hook compares a SHA-256 digest in the conversation binding and adds the text only when different or unknown. A missing or stale token still triggers startup fallback. A failed context reset invalidates the digest so the next successful resume can recover the instructions. Losing local state can cause a repeat. Previously delivered messages remain in the host's history.

A local loopback Responses fixture with Codex 0.178.0 captured one complete 18 KB instruction payload in a developer message on app-server startup and one total after resume, compaction, fork and resume of the fork. The managed CLI profile also produced one copy on startup. The integration suite covers the hook lifecycle, delegated roles and configuration changes without a model.

Codex forks inherit the parent history. The hook creates a fresh binding and returns the new token and catalogs without repeating instructions. It records the current digest so the first resume also skips unchanged text. This assumes the parent already received the current instructions. The hook does not read transcripts or look up parent sessions.
