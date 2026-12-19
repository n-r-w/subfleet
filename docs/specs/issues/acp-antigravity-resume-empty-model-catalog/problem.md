# Problem Statement

**ISS.13 — Open.**

## Key definitions and abbreviations

- **Managed chat:** An interactive orchestrator conversation launched and managed by the Subfleet daemon through Web Workbench or the Operator API.
- **Model catalog:** The list of selectable models and effective model settings reported by an ACP backend in session configuration options (`configOptions`).
- **Poisoned session (`NonResumable`):** A driver classification indicating that a native conversation is permanently corrupted and cannot be resumed.

## Context

In Subfleet Web Workbench, operators can run managed Antigravity (ACP) chats without configuring an explicit default `model` under `orchestrator.managed.antigravity`. Stopping an active turn releases the managed chat and closes the `agy acp` subprocess; sending a queued follow-up message spawns a replacement `agy acp` process and resumes the saved native conversation.

Antigravity can occasionally finish opening or resuming an ACP session before its model catalog is populated. Subfleet already includes startup retry logic for empty model catalogs on fresh Antigravity sessions, but only under restricted conditions.

## Observed Problem

- PRM.01: Resuming an Antigravity ACP managed chat (or starting one without an explicitly configured model) can send a prompt before Antigravity's model catalog is loaded, causing executor construction to fail and Subfleet to classify an intact on-disk session as permanently poisoned.
  - PRB.01: An operator starts a managed Antigravity chat, stops an active turn while a follow-up message is queued, and sends the queued message. Subfleet launches a replacement `agy acp` process and resumes the saved session without verifying that the model catalog is populated. When the prompt is submitted against the empty catalog, Antigravity fails with `failed to construct executor: unknown model key MODEL_PLACEHOLDER_M532: model not found`, and Subfleet unconditionally marks the session as permanently poisoned (`NonResumable`) even though the native conversation exists on disk.
  - PRB.02: When no explicit `model` is configured for a managed Antigravity orchestrator, Subfleet skips the startup model-catalog readiness check and retry even on fresh sessions, leaving chats exposed to launching with an empty model catalog (`Models: []`, `Effective: null`).

## Affected Audience

Operators running managed Antigravity (ACP) chats in Subfleet Web Workbench, especially when stopping and resuming chats or when relying on Antigravity's default model without an explicit `model` in configuration.

## Evidence

- Observed in Web Workbench on a managed Antigravity chat (`agy 1.6.1`, empty `model` in `orchestrator.managed.antigravity`): after stopping an active turn and sending a queued follow-up message, the resumed chat recorded `Capabilities.Models: []`, `Effective: null`, and only `/usage` in commands (compared to 8 models and 50+ commands on healthy chats), then failed with `failed to construct executor: unknown model key MODEL_PLACEHOLDER_M532: model not found` while `native_id` remained persisted in SQLite.
- [managed.go](../../../../internal/infra/driver/acp/managed.go#L89-L126): fresh managed launches go through `openAndApply`, whereas resumed launches (`saved != ""`) call `handshake.ResumeSession` directly and bypass the Antigravity startup retry wrapper.
- [session.go](../../../../internal/infra/driver/acp/antigravity/session.go#L60-L118): `launchSession.OpenSession` returns immediately without checking `offersModelSelection` or retrying whenever `s.ctx.Snapshot.Model == ""`.
- [outcome_classify.go](../../../../internal/infra/driver/acp/antigravity/outcome_classify.go#L21-L29) and [outcome_classify.go](../../../../internal/infra/driver/acp/antigravity/outcome_classify.go#L347-L370): `hasExplicitPoisonMarker` and `isPoisoned` unconditionally treat any error containing `MODEL_PLACEHOLDER_` as a permanently poisoned (`NonResumable`) session, without checking whether the model catalog failed to load or whether the session is actually corrupted.
- Generic managed-chat blocking behavior triggered by `NonResumable` is tracked separately in [ISS.14](../managed-chat-permanent-block-resumability/problem.md).

## Impact

HIGH. Routine operations such as stopping an active Antigravity chat and sending a queued follow-up can immediately fail and destroy access to an ongoing multi-turn conversation.

## Current State

Resumed Antigravity ACP sessions and default-model launches bypass model-catalog readiness retries, submit prompts to sessions with an empty model catalog, and classify resulting `MODEL_PLACEHOLDER_*` executor errors as permanently poisoned sessions.

## Desired State

Both fresh and resumed Antigravity ACP sessions (with or without an explicit configured model) verify model-catalog readiness with appropriate retry handling before sending prompts, and a transient empty-catalog / unresolved-model failure does not misclassify an intact native conversation as permanently poisoned.

## Problem Boundary

This issue covers Antigravity ACP startup and resume model-catalog readiness and failure classification for `MODEL_PLACEHOLDER_*` errors. General managed-chat continuity rules, permanent `Blocked` state policy, and Web Workbench recovery UI are covered in [ISS.14](../managed-chat-permanent-block-resumability/problem.md).

## Assumptions

- On `agy 1.6.1`, `session/resume` normally returns the full model catalog once Antigravity finishes initializing, matching fresh `session/new` behavior when catalog loading succeeds.

## Open Questions

- On `agy 1.6.1`, why did `session/resume` return an empty model catalog (`Models: []`, `Effective: null`, single `/usage` command): is it the same transient startup model-catalog timeout seen on `session/new`, or a `1.6.1`-specific `session/resume` behavior? (Purpose: determine whether retrying `session/resume` or waiting for catalog/config updates resolves it reliably; without an answer, retry alone might repeat the same empty response.)
- Does stopping a managed ACP turn need to terminate the `agy acp` subprocess immediately, or could keeping a healthy process alive after `session/cancel` avoid unnecessary cold resumes altogether? (Purpose: clarify whether process teardown on Stop is an intentional invariant or an avoidable trigger for resume failures; without an answer, resume reliability remains on the critical path of every Stop.)
