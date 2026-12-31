# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context

In Web Workbench, operators start managed chats from **New chat** (opened for a project or checkout from the Chats sidebar, Project Workspace, or chat header) by choosing an orchestrator configuration (such as Antigravity, Codex, Pi, or another compatible assistant), a workspace checkout or worktree, and an optional initial workflow. After a chat is created, Subfleet starts and initializes the underlying assistant session while allowing early first-prompt submission and follow-up queueing. Inside a chat, operators choose the model and thinking level in the composer and activate or replace workflows through the **Choose workflow** modal opened from the chat header.

## Observed Problem

- **PRM.01**: Operators face avoidable waiting and repetitive manual reconfiguration when starting and using managed chats across models and thinking levels: they cannot see or set the model and thinking level before launch or during the chat startup period, cannot rely on Subfleet remembering their last choice per orchestrator configuration, cannot safely hold an early prompt when a cached choice turns out to be unsupported on readiness, and cannot refresh available model lists when provider availability changes.
  - **PRB.01**: An operator opens **New chat** intending to start work with a specific non-default model or thinking level. Step where it breaks: **New chat** offers only orchestrator configuration, checkout/worktree selection, and optional workflow, with no model or thinking controls, so the chat always starts with static configuration or assistant defaults and forces the operator to wait for startup and switch settings afterward. Examples: starting an Antigravity or Codex chat when the operator wants a specific high-reasoning model immediately rather than the default.
  - **PRB.01.1**: After creating or reopening a chat, an operator wants to inspect or adjust the model and thinking level immediately while the assistant CLI is still starting (before or alongside submitting their first prompt), and recover cleanly if a cached setting is no longer supported or if startup fails after an early prompt was submitted. Step where it breaks: Throughout the chat startup period, model and thinking selectors are unavailable (capabilities are cleared on open and populated only after readiness), stale cached selections cannot be safely reconciled into a paused hold before dispatch, and a startup failure after admitting an early prompt surfaces `Resume chat` instead of `Retry launch`. Examples: creating a new Antigravity, Codex, or Pi chat, drafting a prompt while startup runs, and having to wait for initialization to finish before switching models.
  - **PRB.02**: An operator selects a preferred model and thinking level in one chat and later opens **New chat** for the same orchestrator configuration (in the same or another browser or device). Step where it breaks: Subfleet does not durably persist the last-used model and thinking level per orchestrator configuration across chats, so every subsequent chat reverts to static configuration or assistant defaults and must be switched again manually. Examples: repeatedly switching every newly created Codex chat to the same preferred model and reasoning effort.
  - **PRB.03**: A provider adds new models, changes supported thinking tiers, or the operator updates an account or CLI configuration, and wants to choose from the updated model list before starting a chat or inside an existing chat. Step where it breaks: Model and thinking options are discovered only inside live assistant sessions, with no durable per-orchestrator model catalog and no way to refresh the model catalog on demand in **New chat** or inside an existing chat, leaving newly available models invisible and outdated lists stale until a fresh session opens. Examples: enabling a new model or updating provider settings and seeing only old choices in an existing chat or no choices at all before launching a new one.
- **PRM.02**: Workflow selectors in Web Workbench display only bare workflow identifiers without descriptions, making workflow choice opaque and error-prone compared to other pickers in the same interface.
  - **PRB.04**: An operator opens **New chat** and opens the workflow selector to attach an initial workflow. Step where it breaks: The dropdown is constrained to the narrow trigger button width and lists only raw workflow identifiers without their configured descriptions, forcing the operator to remember the scope distinctions between similarly named workflows. Examples: choosing between `coding`, `refactoring`, and `tech-solution` without seeing what each workflow covers.
  - **PRB.05**: Inside a chat, an operator opens **Choose workflow** from the chat header to activate or replace a workflow. Step where it breaks: The modal displays bare workflow identifier buttons with no descriptions, triggers the full launch-options endpoint, and presents an inconsistent replacement confirmation without standard header navigation and footer structure. Examples: switching workflows mid-conversation when multiple workflows are permitted for the orchestrator.

## Affected Audience

Operators using Web Workbench (desktop and mobile browsers, local or remote LAN access) to start and direct managed orchestrator chats and workflows.

## Evidence

- **New chat** (`LaunchDialog`) currently offers orchestrator configuration, project checkout/worktree selection, and a narrow dropdown of raw workflow identifiers, with no model or thinking selection.
- While a chat is in its `starting` state, early first-prompt admission, follow-up queueing, and failed-delivery restoration already exist, but capabilities are cleared until readiness so model and thinking controls are absent during startup, stale selections have no safe pre-write queue hold, and startup failure after admitting an early prompt uses attempt presence to label recovery `Resume chat` instead of `Retry launch`.
- Model and thinking selections made in one chat are not persisted across new chats for the same orchestrator configuration; only the last-used orchestrator name is remembered locally in the browser, while static model and thinking defaults exist solely in Subfleet's configuration file.
- Web Workbench offers no durable per-orchestrator model catalog and no on-demand refresh control for model catalogs in **New chat** or in the chat composer.
- Every configured workflow already requires a human-readable description, yet both the **New chat** workflow dropdown and the chat header's **Choose workflow** modal render bare workflow identifiers only, whereas the `/` skills and commands palette already displays entries with descriptions.

## Impact

- **PRM.01**: **HIGH**. Adds recurring wait time and manual reconfiguration friction to every new chat launch, forces operators to pause during chat startup before selecting a model, and hides newly available provider models until a new session opens.
- **PRM.02**: **LOW-MEDIUM**. Slows workflow selection and increases the chance of picking an unintended workflow when multiple workflows share similar names.

## Current State

- **New chat** displays orchestrator configurations, workspace checkouts/worktrees, and bare workflow identifiers; initial model and thinking come solely from Subfleet's static configuration file or the underlying assistant's native default.
- While a chat is in `starting`, early first-prompt submission and follow-up queueing work, but model and thinking selectors do not appear until readiness, and launch failure after admitting an early prompt labels recovery `Resume chat`.
- Model and thinking controls appear in the composer only after the assistant session becomes ready (or from a chat's own prior snapshot while `released`), and selections made there apply only to that individual chat without carrying over to future chats.
- Neither **New chat** nor the chat composer provides a way to refresh available model catalogs on demand.
- Both the **New chat** workflow dropdown and the **Choose workflow** modal show workflow identifiers without descriptions.

## Desired State

Operators can view and choose the model and thinking level directly in **New chat** with pre-populated per-orchestrator defaults (remembering their last choice while honoring explicit edits to Subfleet's static configuration), view or adjust the model and thinking level during the chat startup period alongside immediate prompt submission and safe pre-write reconciliation (plus explicit `Retry launch` on startup failure), refresh available model catalogs on demand when provider availability changes, and scan workflow descriptions alongside workflow identifiers in both **New chat** and **Choose workflow**.

## Problem Boundary

Covers the Web Workbench **New chat** dialog, managed chats during their chat startup period, existing managed chat composer model/thinking controls and the chat header's **Choose workflow** modal, and operator-visible model catalog and default-selection behavior across managed orchestrator configurations.

Does not cover speeding up underlying assistant CLI cold starts or maintaining pre-warmed CLI process pools, external read-only CLI sessions, the terminal monitor (`sfw`), or MCP tool contracts.

## Assumptions

- Operators typically have one preferred working model and thinking level per named orchestrator configuration rather than a separate default per project directory.
- Assistants that support listing models outside a live conversation can return their catalog promptly when installed and authenticated, while assistants without such capability still populate their catalog once a chat session opens.
- When an operator explicitly changes the static model or thinking level for an orchestrator configuration in Subfleet's configuration file and reloads configuration, they intend the updated static value to take effect rather than remain overridden by an older remembered selection.

## Open Questions

No open questions remain for problem framing.
