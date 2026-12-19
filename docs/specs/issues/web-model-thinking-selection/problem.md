# ISS.18 — Model switching hides ACP thinking levels while idle and fails to restore previous thinking levels

**Status:** Fixed.

## Problem

1. When an operator selects a different model on an idle ACP chat, `chat.Settings` only updates durable desired settings and defers `SelectSettings` until the next prompt is submitted. Because ACP replaces dependent `thought_level` options only after `session/set_config_option` switches the model, the newly selected model stays at `thinking: []` and the thinking dropdown disappears while idle.
2. In `web/src/components/Settings.tsx`, switching to a model-only selection hid `effective.thinking` whenever a model-only `desired` override was pending, and switching back from a model without thinking levels to a model with thinking levels entered `choosing` mode (`"Send: Choose a thinking level or return to the previous model."`) instead of restoring the previous/remembered thinking level.

## Root Cause

- `internal/usecase/execution/chat.go` did not wake the resident `chatActor` for `chat.Settings`, and `chatActor` only called `SelectSettings` inside `submit(...)`.
- `web/src/components/Settings.tsx` only matched `target.thinking` when switching models and did not remember per-model or last-used thinking levels across model switches.

## Fix

- Wake the resident idle `chatActor` on `chat.Settings` (`needsDispatch` in `internal/usecase/execution/chat.go`) and apply pending settings eagerly via `dispatchIdleSettings` in `internal/usecase/execution/chat_actor.go` (without auto-applying saved overrides on cold open/resume before the next turn).
- Add an optional `ModelThinkingProfile` interface in `internal/infra/driver/acp/` and implement it in `internal/infra/driver/acp/antigravity/models_catalog.go` via a cached `agy models` probe so inactive Antigravity models retain their supported thinking levels across `ready`, `working`, and `released` states while live ACP `configOptions` remain authoritative for the active model.
- In `web/src/components/Settings.tsx`, fall back to `effective.thinking` when `target` is model-only for the effective model, remember per-model and last-used thinking levels per chat `id`, and restore the best matching supported level automatically when switching back to a thinking-capable model.
