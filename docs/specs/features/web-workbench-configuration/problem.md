# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `operator`, `orchestrator`, `managed orchestrator`, `external orchestrator`, `backend`, `driver`, `profile`, `subagent`, `session`, `workflow`), see [docs/terms.md](../../../terms.md). For Web Workbench definitions (`orchestrator configuration`), see [docs/specs/features/web-workbench/terms.md](../web-workbench/terms.md).

- **Browser-local preferences**: Client-side Web Workbench settings stored in the browser (currently sending behavior while working, `Queue` vs. `Steer`, and color theme) that affect only the local browser UI and never modify daemon files.
- **Daemon configuration**: The server-side YAML configuration file (`config.yaml`) read by `subfleet serve` and `subfleet setup`, together with the external files it references (`instructions_file` instruction documents and workflow definitions plus `{{...}}` prompt includes under `workflows_dir`).
- **Startup-bound settings**: Configuration values bound to host resources at daemon startup that cannot be safely changed remotely without risking loss of Web UI connectivity or broken/disconnected durable state (`server.host`, `server.port`, `server.web.host`, `server.web.port`, and `server.state_dir`).

## Context

Subfleet already provides a Web Workbench usable both locally and remotely over a trusted network, along with an atomic live configuration reload endpoint (`POST /api/v1/reload`, wired to the Top Bar reload button) that validates and applies changes to `backends`, `agents`, `orchestrator`, `workflows_dir`, `server.max_depth`, `server.idle_ttl_seconds`, `server.log_level`, and driver-owned server settings (such as `server.tmux_socket`) without restarting the daemon or interrupting active sessions.

Despite this live-reload capability, Web Workbench currently offers no way to inspect or edit daemon configuration from the browser. The settings menu in the Top Bar controls only the browser-local sending mode (`Queue` vs. `Steer`), so every actual system configuration change requires direct filesystem access on the host running `subfleet serve`.

## Observed Problem

- PRM.01: Operators working through Web Workbench cannot view or edit Subfleet's daemon configuration or linked instruction and workflow files from the browser, forcing them to switch to host shell or editor access even for routine runtime adjustments.
  - PRB.01: Remote and browser-first operators cannot adjust server runtime settings, backends, subagent roles, permissions, or managed orchestrator choices without leaving Web Workbench. Scenario: An operator using Web Workbench (especially from another computer, tablet, or remote browser session) wants to add or tweak a subagent role, adjust `model`, `thinking`, `idle_ttl_seconds`, `max_depth`, `log_level`, tool filters, or grants, and immediately apply the change. Step where it breaks: Web Workbench exposes only the local `Queue / Steer` toggle and a `Reload config` trigger; there is no interface to inspect or modify `config.yaml`, so the operator must SSH into the server or open a local editor on the host to edit the YAML file manually before clicking reload. Examples: Raising `server.log_level` to `debug` during troubleshooting, adding a new `orchestrator.managed` choice, or updating an agent's model, tools, or grants while working remotely.
  - PRB.02: Operators cannot view or refine linked instruction files and workflow definitions from the browser. Scenario: Real Subfleet setups routinely store role and orchestrator prompts in external `instructions_file` Markdown files and define workflows in `workflows_dir` YAML files (including `{{relative/path}}` rule includes). Step where it breaks: Even if `config.yaml` alone were editable, any change to role instructions or workflow stage prompts still forces direct file editing on the server host, breaking the browser-first workflow. Examples: Tightening a reviewer's `instructions_file` or adjusting a workflow transition prompt mid-project.

## Affected Audience

- Subfleet operators managing the daemon, backends, subagent roles, orchestrator setups, and workflows through Web Workbench, especially when accessing Workbench remotely from another machine or device.

## Evidence

- [web/src/components/TopBar.tsx](../../../../web/src/components/TopBar.tsx) implements the settings control (`SendingSettings`) solely as a popover for the browser-local `Queue / Steer` preference, alongside the separate `Reload config` (`POST /api/v1/reload`) and theme buttons.
- [docs/operation.md](../../../operation.md#configuration) and [docs/examples/config.full.yaml](../../../examples/config.full.yaml) document the full YAML configuration schema (`server`, `backends`, `agents`, `orchestrator`, `workflows_dir`) and confirm that configuration is authored exclusively in host files.
- [internal/usecase/daemon/service.go](../../../../internal/usecase/daemon/service.go) and [docs/arch.md](../../../arch.md#configuration) already enforce strict candidate validation before publishing reloads while keeping startup-bound resources (`server.port`, `server.web`, `server.state_dir`, `server.log_max_size_mib`, `server.log_max_archives`) fixed across reloads, and leaving existing sessions pinned to their launch settings.
- [internal/config/orchestrator_agent.go](../../../../internal/config/orchestrator_agent.go) and [docs/operation.md](../../../operation.md#connect-a-client) show that `subfleet setup <client>` reads `config.yaml` directly from disk and materializes `orchestrator.clients.*` and `orchestrator.agent_name` into external CLI configs independently of daemon reloads (whereas Codex `instructions` are supplied live from the daemon via hook).
- [internal/config/fields.go](../../../../internal/config/fields.go) resolves `{{relative/path}}` file references inside workflow prompts relative to `workflows_dir`, and [internal/infra/antigravity/auth_paths.go](../../../../internal/infra/antigravity/auth_paths.go) enforces lexical denial on protected Antigravity authentication paths.

## Impact

- **HIGH (Remote operability):** Operators working from a remote browser cannot perform routine configuration changes (roles, models, permissions, workflows, log level, instructions) without dropping out to SSH or host filesystem access.
- **MEDIUM (Local ergonomics and discoverability):** Even on the host machine, inspecting active configuration and iterating on role instructions, grants, or workflows requires juggling external text editors alongside Web Workbench and manually triggering reload.

## Current State

- Web Workbench exposes only browser-local preferences (`Queue / Steer` sending mode in the settings popover, theme toggle in the Top Bar) and a one-click `Reload config` action that re-reads the existing `config.yaml` file on disk.
- All edits to `config.yaml`, `instructions_file` documents, and `workflows_dir` definitions must be performed directly on the server filesystem outside Subfleet.
- `POST /api/v1/reload` validates the on-disk configuration before applying live-reloadable settings, rejects invalid configurations without replacing the active snapshot, and preserves startup-bound settings (`server.port`, `server.web`, `server.state_dir`, `server.log_max_size_mib`, `server.log_max_archives`).

## Desired State

Operators can view and manage Subfleet's full day-to-day configuration directly from Web Workbench in a unified settings area that distinguishes browser-local preferences, persistent global and project preferences, and daemon configuration. Daemon configuration edits validate before writing, save atomically to the active `config.yaml` (keeping `config.yaml` on disk as the single source of truth) and linked `instructions_file` / `workflows_dir` files, and apply immediately via the daemon's live-reload lifecycle, while startup-bound host/listener and state-directory settings remain read-only so remote edits cannot strand the UI or break daemon startup.

## Problem Boundary

Covered:
- Keeping `config.yaml` on disk as the single source of truth for daemon configuration: browser edits validate through the daemon's existing configuration and materialization checks before writing, replace the file atomically, and apply immediately via live reload (preserving full compatibility with `subfleet setup`, manual file edits, version control, and daemon restarts).
- Separating browser-local UI preferences (such as sending mode and theme) from persistent preferences and daemon configuration. Use [RM50](../shared-settings/proposal.md) to view, edit and reset global and project preferences. Only this part of the editor depends on RM50. Saving these preferences does not rewrite YAML or trigger a configuration reload.
- Keeping startup-bound listener and storage settings (`server.host`, `server.port`, `server.web.host`, `server.web.port`, and `server.state_dir`) visible as read-only information from the browser so remote changes cannot disconnect Web Workbench or point the daemon at an unreachable or empty state directory on restart.
- Making all other `config.yaml` settings editable from the browser:
  - Live-reloadable `server` runtime settings (`max_depth`, `idle_ttl_seconds`, `log_level`, `tmux_socket`, and future live-reloadable server settings such as `RM32` auto-archiving).
  - Log rotation limits (`server.log_max_size_mib`, `server.log_max_archives`), either upgraded to apply live or explicitly marked as taking effect after restart.
  - `backends`, `agents`, `workflows_dir`, and `orchestrator` (grants, `managed` choices, shared instructions, `agent_name`, and `clients.*`), with a clear indicator on external-CLI setup fields (`orchestrator.clients.*`, `agent_name`) that external CLIs require re-running `subfleet setup <client>` to materialize changes.
- Viewing and editing linked external configuration files referenced by the active configuration (`instructions_file` documents and workflow YAML files plus referenced prompt/rule files under `workflows_dir`), subject to the existing Antigravity protected-path restrictions.
- Defining and managing reusable default worktree setup script templates (for example, per language or build toolchain) so projects in Web Workbench can select a project default from predefined templates (see [Web Workbench Worktrees PRD](../web-workbench-worktrees/prd.md)).
- Keeping the configuration UI itself accessible even if misconfigured backends, roles, or workflows prevent starting new chats, so operators can always recover from the browser.

Not covered:
- Storing overrides of file-backed daemon configuration in SQLite or migrating daemon configuration away from YAML files on disk.
- Remotely changing daemon or Web Workbench listen addresses/ports (`server.host`, `server.port`, `server.web.*`), switching to a different config file path, changing `server.state_dir`, or restarting/shutting down the daemon process from the browser.
- Adding authentication or multi-user access control layers to Web Workbench (Web Workbench remains a single-owner tool for trusted networks, matching the existing security model in [docs/examples/config.full.yaml](../../../examples/config.full.yaml)).
- Automatically executing `subfleet setup <client>` on external CLI directories during browser saves (unless explicitly added in a later scope).
- Applying modified launch settings retroactively to already-running delegated or managed sessions (existing sessions retain their saved launch settings, matching `POST /api/v1/reload`).

## Assumptions

- ASM.01: Keeping `config.yaml` on disk as the single source of truth avoids split-brain precedence conflicts between file edits, `subfleet setup`, `Reload config`, and UI edits.
- ASM.02: Pre-write validation plus atomic file replacement prevents invalid browser edits from leaving an unbootable `config.yaml` on disk, while valid-but-broken runtime choices (such as a wrong executable path or empty `orchestrator.managed`) do not break the Web Workbench UI itself and remain recoverable from the browser.
- ASM.03: Allowing daemon configuration edits from Web Workbench fits the existing trusted-network single-owner security model because anyone who can reach Web Workbench can already start coding agents and reload configuration.

## Open Questions

- QST.01: Which browser editing paradigm offers the best ergonomics-to-maintenance balance for Subfleet's polymorphic, driver-specific configuration (`pi`, `codex`, `acp`, `tmux`) and linked files? Needs interactive UI prototyping before authoring requirements and a technical solution. Candidate options to prototype and compare:
  - **Option A (Hybrid: structured UI + raw YAML editor):** Sectioned forms/cards (`Server`, `Backends`, `Agents`, `Orchestrator`, `Workflows`) paired with a raw YAML editor view (reusing the bundled CodeMirror editor) for bulk edits, copying blocks, and preserving comments; optionally deliverable in phases.
  - **Option B (Structured UI only):** Guided section forms without a raw YAML tab; highest discoverability for routine edits, with higher UI maintenance across backend/profile-specific fields and AST-preservation considerations for YAML comments.
  - **Option C (Raw YAML editor only):** Integrated YAML/file editor with live validation diagnostics, error locations, and save-and-apply; fastest path to 100% schema coverage and lossless comment preservation, with lower ergonomics for frequent small adjustments.
- QST.02: Should `server.log_max_size_mib` and `server.log_max_archives` be updated to take effect live on reload (via synchronized rotation configuration), or remain startup-bound with a clear "applies after restart" indicator in the UI?
- QST.03: If structured form editing is included (Option A or B), should saving preserve existing YAML comments and formatting (for example, via YAML AST patching), or is canonical YAML re-serialization acceptable?
