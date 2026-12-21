# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context

In Web Workbench, operators start managed chats from the **New chat** modal by selecting a named managed orchestrator (`antigravity`, `codex`, `pi`, and similar configurations), a workspace directory, and an optional initial workflow. Inside an active chat, operators can switch the model and thinking level in the composer toolbar or activate/replace a workflow via `/workflow`.

## Observed Problem

- **PRM.01**: Operators cannot choose or verify the model and thinking level when creating a new managed chat, and Subfleet does not remember an operator's last-used model and thinking level per orchestrator across chats.
  - **PRB.01**: Starting a chat with a non-default model or thinking level requires extra steps and wasted latency. In the **New chat** modal, there are no model or thinking controls; the operator must start the chat, wait for the driver session to open with static configuration or native CLI defaults, and only then change the model and thinking level in the composer before sending the first prompt. Examples: launching an `antigravity` or `codex` chat when the operator wants a specific high-reasoning model immediately instead of the CLI's default.
  - **PRB.02**: Changing the model or thinking level in one chat does not persist as the default for subsequent chats on the same orchestrator. Static `model` and `thinking` values exist only in `config.yaml` (`orchestrator.managed.<name>`), while runtime selections live only inside individual chat records (`managed_chats.controls`) and ephemeral React component refs. Examples: an operator repeatedly switches every newly created `codex` chat to the same preferred model and reasoning effort because Subfleet forgets the choice on the next **New chat**.
  - **PRB.03**: Model and thinking catalogs cannot be refreshed on demand when provider models change or before the first chat opens. Drivers currently discover models and thinking tiers only when opening a chat session, and there is no control in either **New chat** or the active chat composer to refresh available models when a provider adds models, an account changes, or CLI configuration is updated.
- **PRM.02**: Workflow selectors in Web Workbench display only workflow IDs without descriptions, making workflow choice opaque compared to other pickers in the same interface.
  - **PRB.04**: In the **New chat** modal, the workflow dropdown is locked to the narrow trigger button width and lists bare workflow IDs (`code-assessment`, `coding`, `git-merge`, `refactoring`, `tech-solution`) without their descriptions, even though every workflow definition already has a mandatory `description`. Examples: choosing an initial workflow without remembering exact scope distinctions between `coding`, `refactoring`, and `tech-solution`.
  - **PRB.05**: In an active chat, the `/workflow` modal (`WorkflowPicker`) likewise renders bare workflow ID buttons with no descriptions, creating inconsistency with the `/` skills and commands menu that already displays a name on the left and a muted description on the right.

## Affected Audience

Operators using Web Workbench (desktop and mobile browsers, local or LAN) to launch and manage orchestrator chats and workflows.

## Evidence

- `web/src/components/Launch.tsx` renders only orchestrator selection, workspace selection, and a narrow `Select` of raw workflow ID strings; `POST /api/v1/web/tasks` (`WebCreateTask` in `api/operator/main.tsp`) has no `model` or `thinking` fields.
- `internal/config/managed.go` supports static `model` and `thinking` in `config.yaml`, while `web/src/components/Launch.tsx` persists only `subfleet:last-orchestrator` in `localStorage` and `web/src/components/Settings.tsx` retains per-model thinking levels only in a component-scoped `useRef`.
- `internal/infra/driver/{codex,pi,acp}` discover model catalogs during session open; no persisted per-orchestrator catalog cache or on-demand refresh endpoint exists.
- `internal/config/workflows.go` requires `description` on every workflow definition, but `internal/usecase/catalog/managed.go` (`Service.LaunchOptions`) projects workflows to `[]string` IDs only, consumed by both `Launch.tsx` and `WorkflowPicker.tsx`.
- `web/src/components/DraftEditor.tsx` and `web/src/styles.css` (`.sf-command-item`, `.sf-command-name`, `.sf-command-hint`) already establish the two-column left-name / right-muted-description pattern for skills and slash commands.

## Impact

- **PRM.01**: **MEDIUM**. Adds friction and delay to every new chat launch when operators work with multiple models or thinking levels, and makes newly released provider models invisible until a fresh session is created.
- **PRM.02**: **LOW-MEDIUM**. Slows workflow selection and increases the chance of picking an unintended workflow when multiple workflows share similar names.

## Current State

- **New chat** receives `configurations: string[]`, `directories: string[]`, and `workflows: string[]` from `GET /api/v1/web/launch-options`.
- Creating a chat submits workspace, configuration name, catalog revision, operation ID, and optional workflow ID. Initial model and thinking come solely from `config.yaml` (`orchestrator.managed.<name>`) or the underlying CLI's native default.
- Model and thinking pickers appear only inside an opened chat after the driver reports `CapabilitiesChanged`.
- Both the **New chat** workflow dropdown and the in-chat `/workflow` modal display workflow IDs without descriptions.

## Desired State

Operators can view and override the model and thinking level directly in **New chat** with instant pre-populated defaults remembered per orchestrator on the server, refresh available models on demand in both **New chat** and active chats without UI shifts under the cursor, and scan workflow descriptions alongside workflow IDs in both **New chat** and `/workflow`.

## Problem Boundary

Covers the Web Workbench **New chat** flow, active chat model/thinking toolbar refresh, `/workflow` picker, and the Operator API / daemon persistence / driver catalog discovery that back them. Does not cover external read-only CLI sessions, `sfw` terminal UI, or MCP tool contracts.

## Assumptions

- Operators typically have a preferred model and thinking level per named orchestrator configuration rather than per individual project.
- Managed drivers that support lightweight pre-session model listing (`codex`, `pi`, Antigravity `agy`) can respond within a few seconds when the underlying CLI is installed and authenticated.

## Open Questions

None for problem framing. Solution and product details are tracked in [prd.md](prd.md) and [solution.md](solution.md).
