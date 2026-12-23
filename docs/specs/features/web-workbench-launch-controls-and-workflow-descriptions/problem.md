# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context

In Web Workbench, operators start managed chats from **New chat** by choosing an orchestrator configuration (such as Antigravity, Codex, Pi, or another compatible assistant), a workspace directory, and an optional initial workflow. After a chat is created, Subfleet starts and initializes the underlying assistant session before the chat becomes ready. Inside a chat, operators choose the model and thinking level in the composer and activate or replace workflows through the **Choose workflow** modal opened from the chat header.

## Observed Problem

- **PRM.01**: Operators face avoidable waiting and repetitive manual reconfiguration when starting and using managed chats across models and thinking levels: they cannot see or set the model and thinking level before launch or while a new chat is starting, cannot submit their first prompt until assistant initialization finishes, cannot rely on Subfleet remembering their last choice per orchestrator configuration, and cannot refresh available model lists when provider availability changes.
  - **PRB.01**: An operator opens **New chat** intending to start work with a specific non-default model or thinking level. Step where it breaks: **New chat** offers only orchestrator configuration, workspace directory, and optional workflow, with no model or thinking controls, so the chat always starts with static configuration or assistant defaults and forces the operator to wait for startup and switch settings afterward. Examples: starting an Antigravity or Codex chat when the operator wants a specific high-reasoning model immediately rather than the default.
  - **PRB.01.1**: After creating a new chat, an operator wants to set or adjust the model and thinking level right away (so they do not forget before sending) or finish typing or pasting their first prompt and submit it immediately while the assistant CLI is still starting. Step where it breaks: Throughout the chat startup period, model and thinking selectors are unavailable (because available options appear only after the assistant session finishes initializing) and submitting a message is disabled, forcing the operator to sit idle waiting for startup to complete before configuring the model or clicking Send. Examples: creating a new Antigravity, Codex, or Pi chat, drafting or pasting a task prompt within a few seconds, and having to wait for the startup indicator to clear before selecting the model or sending the message.
  - **PRB.02**: An operator selects a preferred model and thinking level in one chat and later opens **New chat** for the same orchestrator configuration (in the same or another browser or device). Step where it breaks: Subfleet does not persist the last-used model and thinking level per orchestrator configuration, so every subsequent chat reverts to static configuration or assistant defaults and must be switched again manually. Examples: repeatedly switching every newly created Codex chat to the same preferred model and reasoning effort.
  - **PRB.03**: A provider adds new models, changes supported thinking tiers, or the operator updates an account or CLI configuration, and wants to choose from the updated model list before starting a chat or inside an existing chat. Step where it breaks: Model and thinking options are discovered only when an assistant session opens, with no way to refresh the model catalog on demand in **New chat** or inside an existing chat, leaving newly available models invisible and outdated lists stale until a fresh session is created. Examples: enabling a new model or updating provider settings and seeing only old choices in an existing chat or no choices at all before launching a new one.
- **PRM.02**: Workflow selectors in Web Workbench display only bare workflow identifiers without descriptions, making workflow choice opaque and error-prone compared to other pickers in the same interface.
  - **PRB.04**: An operator opens **New chat** and opens the workflow selector to attach an initial workflow. Step where it breaks: The dropdown is constrained to the narrow trigger button width and lists only raw workflow identifiers without their configured descriptions, forcing the operator to remember the scope distinctions between similarly named workflows. Examples: choosing between `coding`, `refactoring`, and `tech-solution` without seeing what each workflow covers.
  - **PRB.05**: Inside a chat, an operator opens **Choose workflow** from the chat header to activate or replace a workflow. Step where it breaks: The modal displays bare workflow identifier buttons with no descriptions, creating inconsistency with the `/` skills and commands menu that already shows names alongside descriptions. Examples: switching workflows mid-conversation when multiple workflows are permitted for the orchestrator.

## Affected Audience

Operators using Web Workbench (desktop and mobile browsers, local or remote LAN access) to start and direct managed orchestrator chats and workflows.

## Evidence

- **New chat** currently offers only orchestrator configuration, workspace directory, and a narrow dropdown of raw workflow identifiers, with no model or thinking selection.
- Immediately after a new chat is created, the chat enters its startup period with no model or thinking controls in the composer and with message submission disabled until assistant initialization and tool discovery finish; the operator can type a draft, but cannot set the model or submit the message until startup completes.
- Model and thinking selections made in one chat are not persisted across new chats for the same orchestrator configuration; only the last-used orchestrator name is remembered locally in the browser, while static model and thinking defaults exist solely in Subfleet's configuration file.
- Web Workbench offers no on-demand refresh control for model catalogs in **New chat** or in the chat composer, and model lists are populated only when a live assistant session opens.
- Every configured workflow already requires a human-readable description, yet both the **New chat** workflow dropdown and the chat header's **Choose workflow** modal render bare workflow identifiers only, whereas the `/` skills and commands palette already displays entries with descriptions.

## Impact

- **PRM.01**: **HIGH**. Adds recurring wait time and manual reconfiguration friction to every new chat launch, forces operators to pause during chat startup before selecting a model or submitting their first prompt, and hides newly available provider models until a new session opens.
- **PRM.02**: **LOW-MEDIUM**. Slows workflow selection and increases the chance of picking an unintended workflow when multiple workflows share similar names.

## Current State

- **New chat** displays orchestrator configurations, workspace directories, and bare workflow identifiers; initial model and thinking come solely from Subfleet's static configuration file or the underlying assistant's native default.
- While a newly created chat is in its startup period, model and thinking selectors do not appear in the composer and sending the first prompt is blocked until the assistant finishes starting.
- Model and thinking controls appear in the composer only after the assistant session becomes ready, and selections made there apply only to that individual chat without carrying over to future chats.
- Neither **New chat** nor the chat composer provides a way to refresh available model catalogs on demand.
- Both the **New chat** workflow dropdown and the **Choose workflow** modal show workflow identifiers without descriptions.

## Desired State

Operators can view and choose the model and thinking level directly in **New chat** with pre-populated per-orchestrator defaults (remembering their last choice while honoring explicit edits to Subfleet's static configuration), adjust the model or thinking level and submit their first prompt immediately during the chat startup period without waiting for assistant initialization to complete, refresh available model catalogs on demand when provider availability changes, and scan workflow descriptions alongside workflow identifiers in both **New chat** and **Choose workflow**.

## Problem Boundary

Covers the Web Workbench **New chat** dialog, newly created managed chats during their chat startup period, existing managed chat composer model/thinking controls and the chat header's **Choose workflow** modal, and operator-visible model catalog and default-selection behavior across managed orchestrator configurations.

Does not cover speeding up underlying assistant CLI cold starts or maintaining pre-warmed CLI process pools, external read-only CLI sessions, the terminal monitor (`sfw`), or MCP tool contracts.

## Assumptions

- Operators typically have one preferred working model and thinking level per named orchestrator configuration rather than a separate default per project directory.
- Assistants that support listing models outside a live conversation can return their catalog promptly when installed and authenticated, while assistants without such capability still populate their catalog once a chat session opens.
- When an operator explicitly changes the static model or thinking level for an orchestrator configuration in Subfleet's configuration file and reloads configuration, they intend the updated static value to take effect rather than remain overridden by an older remembered selection.

## Open Questions

No open questions remain for problem framing. Requirement details (such as catalog freshness policy, cold-chat refresh behavior, and validation edge cases) are deferred to the requirements stage.
