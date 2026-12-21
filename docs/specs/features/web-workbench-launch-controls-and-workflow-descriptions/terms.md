# Web Workbench launch controls and workflow descriptions glossary

See the [Subfleet glossary](../../../terms.md) and the [Web Workbench glossary](../web-workbench/terms.md) for general orchestrator, managed chat, session, capability, and workflow terminology.

- **Orchestrator configuration**: A named entry under `orchestrator.managed` in `config.yaml`. Multiple configurations may share the same backend while carrying different instructions, static defaults, or remembered defaults.
- **Model catalog cache**: A server-persisted snapshot of the models and supported thinking tiers last discovered for an orchestrator configuration (along with its freshness timestamp), updated passively from live sessions and actively by driver probes.
- **Remembered default**: The last-used `(model, thinking)` pair stored on the server for a specific orchestrator configuration, used to pre-populate **New chat** ahead of static `config.yaml` defaults and native CLI defaults.
- **Launch override**: An explicit `(model, thinking)` selection submitted in **New chat** to start a new managed chat, overriding `config.yaml` and native CLI defaults for that launch.
- **Pre-session catalog probe**: A lightweight, driver-specific query that fetches available models and thinking levels without creating a persistent chat session or conversation rollout (for example, Codex `model/list`, Pi `--no-session` `get_available_models`, or Antigravity `agy models`).
- **Frozen modal snapshot**: The rule that while **New chat** is open and showing a model catalog, background cache refreshes update only server storage for subsequent opens and never mutate the open dialog's option list unless the operator explicitly triggers **Refresh**.
- **Workflow option**: A workflow entry exposed to Web Workbench pickers containing both its identifier (`id`) and its configured human-readable `description`.
