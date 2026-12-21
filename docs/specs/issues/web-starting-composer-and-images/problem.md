# ISS.40: Pasting images during chat startup fails with "Images unavailable" and exposes internal startup state in the composer

[Issue register](../issues.md) · [Requirements](prd.md) · [Technical solution](solution.md)

## Key definitions and abbreviations

- **Initial startup (`starting`)**: The asynchronous phase while a newly created or reopened managed chat launches its backend process and discovers runtime capabilities (models, commands, image limits, steering support) before becoming `ready`.
- **Host image limits**: Subfleet's backend-independent upload bounds (`image/png` and `image/jpeg`, up to 4 images, 5 MiB per image, 12 MiB total, 24,000,000 pixels per image).
- **Capability epoch**: The capability snapshot published for a single live backend handle generation.

## Context

When a user creates a new managed chat or reopens a stopped/failed one in Web Workbench, the daemon starts the backend process asynchronously and displays a startup progress row (`Preparing <configuration>…`). Runtime capabilities such as supported models, image limits, and steering support are discovered only after backend handshake and catalog queries finish, which can take several seconds.

From the user's perspective, backend initialization is an internal detail: opening a new chat should immediately feel ready for composing, attaching images, and sending the first message, surfacing an error only if initialization fails or the initialized model rejects the submitted content.

## Observed Problem

- PRM.01: During initial startup of a newly created managed chat, pasting an image immediately displays a misleading error and blocks submission, while the attachment menu hides image upload altogether.
  - PRB.01: A user opens a new managed chat (showing `New chat` and `Preparing antigravity…`) and pastes a screenshot into the composer before backend capability discovery finishes. The thumbnail appears, but the composer immediately shows `Queue: Images unavailable. Remove images or change the model.` and disables submission, even though the backend supports images and no model selector is rendered to change the model.
  - PRB.02: In the same startup window, opening the composer `+` menu omits `Attach images` (and editing a queued item omits the image paperclip while still accepting clipboard paste and showing `Images unavailable. Remove images or change the model.`), creating inconsistent behavior between paste and file picking.
  - PRB.03: Even if a client submits a message with images during `starting` before capabilities are discovered, the backend rejects the request with `409 Conflict` (`images unavailable for this model or operation`) instead of accepting host-valid images pending capability resolution.
- PRM.02: Initial startup exposes internal backend initialization state through the submit control instead of presenting an idle chat ready for a first `Send`.
  - PRB.04: On a newly opened empty chat with no active turn, the composer displays `Queue ↵` (and prefixes validation messages with `Queue:`) rather than `Send ↵`. Submitting a text message during startup places it in the composer `Queue` panel instead of sending it into the chat stream as a first turn.
- PRM.03: Reopening an existing managed chat in `starting` status exposes stale capabilities from the previous handle epoch before the new handle reports its capabilities.
  - PRB.05: When reopening a previously ready chat (`Resume chat` or `Retry launch`) while the sending preference is `steer`, the composer retains the prior epoch's `steer` capability and renders `Steer ↵` even though no turn is running (and clicking it queues the message instead).
  - PRB.06: During a reopening `starting` phase, the model/thinking selector and image validation remain enabled against the prior epoch's cached capability snapshot rather than waiting for the new epoch's capabilities.

## Affected Audience

Web Workbench users creating new managed chats or reopening existing managed chats, especially on backends whose startup and model-catalog discovery take multiple seconds (for example, Antigravity ACP, Codex, or Pi).

## Evidence

- Observed live in a newly opened `antigravity` managed chat showing `Preparing antigravity…`, an attached screenshot thumbnail, a disabled `Queue ↵` button, and the red alert `Queue: Images unavailable. Remove images or change the model.`.
- [Controls.CanQueue](../../../../internal/domain/chat/controls.go#L297) returns `true` during `chat.Starting` while [State.CanSend](../../../../internal/domain/chat/chat.go#L67-L69) returns `false`, causing [Composer.tsx](../../../../web/src/components/Composer.tsx#L58) (`const working = !!controls?.can_queue`) and [Composer.tsx](../../../../web/src/components/Composer.tsx#L150-L156) to render `Queue ↵` on an empty starting chat.
- Before capability discovery completes, [Capabilities.ImageBudget](../../../../internal/domain/chat/images.go#L44-L53) returns a zero budget, so [imageLimits](../../../../internal/controller/web/images.go#L37-L48) omits `controls.images` and [State.ResolveImages](../../../../internal/domain/chat/images.go#L85-L126) rejects `POST /queue` with images at [managedRuntime.admit](../../../../internal/usecase/execution/chat_commands.go#L55-L58).
- [DraftEditor.tsx](../../../../web/src/components/DraftEditor.tsx#L284-L290) accepts clipboard file pastes unconditionally while [Composer.tsx](../../../../web/src/components/Composer.tsx#L207-L226) hides `Attach images` when `limits` is absent; [useImages](../../../../web/src/components/Attachments.tsx#L274-L276) returns `'Images unavailable. Remove images or change the model.'` whenever `!limits`, rendered with the `action.label` prefix at [Composer.tsx](../../../../web/src/components/Composer.tsx#L164-L168), while [Settings.tsx](../../../../web/src/components/Settings.tsx#L51-L59) renders nothing when no models are loaded yet.
- [Queue.tsx](../../../../web/src/components/Queue.tsx#L51-L52) and [Queue.tsx](../../../../web/src/components/Queue.tsx#L86-L122) repeat the same paste-vs-picker mismatch during queue-item edits while `controls.images` is absent.
- Reopening a chat retains prior-epoch `Capabilities` until `CapabilitiesChanged` or [readyChat](../../../../internal/usecase/execution/chat_actor.go#L408-L429), causing [Composer.tsx](../../../../web/src/components/Composer.tsx#L124-L144) to label the submit button `Steer` when `work.sending[0] === 'steer'` and [Composer.tsx](../../../../web/src/components/Composer.tsx#L244-L254) to keep model settings enabled against stale choices.

## Impact

MEDIUM. Pasting a screenshot immediately after opening a new chat is a routine developer workflow; hitting a contradictory error (`Queue: Images unavailable. Remove images or change the model.` with no model control visible) interrupts work and makes a healthy chat look broken until startup finishes.

## Current State

- A newly created chat starts in `starting` with empty capabilities, displays `Queue ↵`, hides `Attach images` in the `+` menu, accepts clipboard image paste into the draft, immediately raises `Queue: Images unavailable. Remove images or change the model.`, and blocks both frontend and backend submission of images until capability discovery completes.
- A reopened chat in `starting` exposes prior-epoch capabilities until the new handle reports capabilities, enabling model settings against stale choices and displaying `Steer ↵` when steering preference is active despite no running turn.

## Desired State

- Initial backend initialization is transparent to the user: on a `starting` chat with no pending turn yet, the composer presents normal `Send` controls (not `Queue`), allows pasting and attaching images via `+` within host image limits, allows writing text, and accepts direct submission (`Send`) of the first message (text and/or images).
- A submitted first message during `starting` appears in the chat stream alongside startup progress (reusing the cold-send flow) and dispatches automatically once initialization completes; subsequent messages submitted while that turn is pending or active use `Queue`.
- If initialization fails, or succeeds with a backend/model that does not support images or enforces stricter image limits than the submitted message, the failure is clearly reported without losing the user's text or images (allowing recovery/restoration to the draft, editing/removing images, or changing the model once available).
- On a reopened chat in `starting` status, stale capabilities from a prior handle epoch are not surfaced as active controls (no spurious `Steer` label and no active model selection against stale capabilities) until the current handle reports its capabilities.

## Problem Boundary

Managed chat lifecycle admission, capability projection, image validation, and Web Workbench composer/queue behavior during the `starting` phase (both initial creation and reopening of existing managed chats). Does not cover re-binding manually typed backend skill invocations (for example, `/skill:...`) submitted before command discovery completes.

## Assumptions

No assumptions.

## Open Questions

No open questions.
