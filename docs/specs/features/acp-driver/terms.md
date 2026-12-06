# Feature Terminology: ACP Driver

For project-wide definitions (`subfleet`, `daemon`, `host agent`, `orchestrator`, `caller`, `backend`, `driver`, `subagent`, `session`, `turn`, `settlement`, `failure facts`, `session actor`, `driver event`, `managed agent`, `adoption`, `resumption`, `watch`, `stdio bridge`), see `docs/terms.md`.

## Terminology Layers

Subfleet separates user-facing configuration concepts from internal development concepts and states explicitly where a term is shared across both layers:

| Concept | User-facing layer (YAML config, user docs) | Internal development layer (architecture, code) | Alignment |
| --- | --- | --- | --- |
| Configured CLI installation | `backend` (`backends.<name>`) | `backend` (`config.Backend`) | Shared 1-to-1 |
| Delegation target | `agent` / `role` (`agents.<name>`) | `agent` / `role` (`config.Agent`) | Shared 1-to-1 |
| Protocol adapter | Selected via `backend type` (`type`) | `driver` (`driver.Kind`) | Separate (`type` in YAML maps to `driver` in code) |
| CLI-specific adaptation inside a multi-CLI driver | `profile` (second-level selector under a multi-CLI `type`) | `profile` (`driver.ProfileKind`) | Shared 1-to-1 |
| Standard ACP without CLI-specific adaptation | `generic` default under `type: acp` (when `profile` is omitted or set to `generic`) | `generic profile` (`driver.ProfileKind`) | Shared 1-to-1 |

## Feature Terms

- **ACP (Agent Client Protocol)**: Standard JSON-RPC 2.0 protocol over `stdin`/`stdout` used by coding-agent CLIs to expose session creation, resumption, prompting, cancellation, structured progress updates, and permission requests.
- **backend type**: User-facing `type` field on a `backend` entry in Subfleet YAML configuration that selects the protocol family (such as `pi`, `codex`, `tmux`, or `acp`).
- **profile**: CLI-specific strategy plugged into a multi-CLI driver (such as `tmux_session` or `acp`) to handle CLI-specific launch conventions, capabilities, instruction delivery, permissions, error classification, or observation. This broadens the existing `profile` definition in `docs/terms.md` from `tmux_session`-only to any multi-CLI driver, and is also used directly as the user-facing `profile` selector in YAML configuration.
- **generic profile**: Built-in baseline ACP `profile` used when a `backend` connects an ACP-compatible CLI without a dedicated CLI-specific profile.
- **poisoned session**: Saved conversation whose native state is permanently corrupted (for example, corrupted thought signature, leaked placeholder model key, or failed agent rebuild) and can no longer accept new turns, requiring a fresh session.
