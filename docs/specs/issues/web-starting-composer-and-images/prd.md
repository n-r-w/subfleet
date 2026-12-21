# Idea: Seamless Starting-Chat Composer and Image Attachments (ISS.40)

## Definitions

- **Initial startup (`starting`)**: The asynchronous phase while a newly created or reopened managed chat launches its backend process and discovers runtime capabilities (models, commands, image limits, steering support) before becoming `ready`.
- **Pending initial turn**: A direct first message admitted while the chat is in `starting` status and waiting for handle readiness before dispatch (`delivery = preparing`).
- **Host image limits**: Subfleet's backend-independent upload bounds (`image/png` and `image/jpeg`, up to 4 images, 5 MiB per image, 12 MiB total, 24,000,000 pixels per image).
- **Capability epoch**: The capability snapshot published for a single live backend handle generation.

## Context and Problem

See [problem.md](problem.md).

During the `starting` phase of a newly created or reopened managed chat in Web Workbench, internal backend initialization currently leaks into the user interface and blocks normal composition:

1. Pasting an image during initial startup immediately fails with `Queue: Images unavailable. Remove images or change the model.` while hiding `Attach images` in the `+` menu (and hiding the paperclip in queue-item edits), and backend admission rejects images with `409 Conflict`.
2. An empty newly opened `starting` chat displays `Queue ↵` instead of `Send ↵` and places the first message into the queue panel instead of sending it as a direct first turn.
3. Reopening an existing chat in `starting` status exposes stale capabilities from the previous handle epoch, enabling model selection against stale choices and rendering a spurious `Steer ↵` action even though no turn is running.

## Goal

Make managed chat startup transparent for composing and attaching images in Web Workbench:

- An idle `starting` chat immediately presents standard `Send` controls, accepts image attachments via both paste and the attachment menu within host image limits, and accepts direct submission of the first message into the chat stream alongside startup progress.
- Once a first turn is pending during `starting`, subsequent messages transition cleanly to `Queue` with host image limits.
- Reopened `starting` chats never surface stale prior-epoch capabilities as active controls until the new handle becomes ready.
- Startup failures or post-discovery capability rejections report the error promptly and preserve the user's text and attached images for recovery.

## Affected Scenarios

- Creating a new managed chat and immediately pasting or attaching screenshots and sending the first message before backend startup completes.
- Sending follow-up messages (with or without images) or editing queued items while the first message is still waiting for startup to finish.
- Reopening a stopped or failed managed chat (`Resume chat` / `Retry launch`) when the global sending preference is `Steer` or when prior model/image capabilities existed.
- Recovering when startup fails or when the initialized backend/model does not support images or enforces stricter image limits than the submitted first message.

## Scope and Non-Scope

### In Scope
- Managed chat lifecycle admission predicates and image budget validation during `starting` (both newly created and reopened chats).
- Clearing prior-epoch capabilities when entering `starting` and publishing newly discovered capabilities atomically when the handle becomes ready (while preserving retained capabilities in `released` status).
- Web Workbench composer, attachment picker, queue editor, settings visibility, and failure/recovery reconciliation during `starting` and immediately upon startup or post-discovery failure.
- Unit, integration, end-to-end, and Web UI tests covering these behaviors.

### Out of Scope
- Re-binding manually typed backend skill invocations (for example, `/skill:...`) submitted before command discovery completes.
- Changing header `Stop`/`Cancel` button visibility during `starting` (governed separately by ISS.39).
- Changing OpenAPI schema structure or adding new HTTP endpoints.

## Requirements

### Functional Requirements

- [ ] FRQ.01 (Decided under delegated authority): On a `starting` managed chat with no pending turn, direct message submission (`Send`) MUST be available and queueing (`Queue`) MUST NOT be the primary composer mode. Submitting text, images, or both MUST admit a direct pending turn in the chat stream alongside startup progress (`Preparing <configuration>…`) and dispatch it automatically once startup completes.
- [ ] FRQ.02 (Decided under delegated authority): Once a `starting` managed chat has a pending turn (whether admitted during `starting` or via cold-send from `released`), direct `Send` MUST become unavailable and `Queue` MUST become available for follow-up messages, never displaying `Steer` while the chat is in `starting`.
- [ ] FRQ.03 (Decided under delegated authority): Throughout the `starting` phase before handle readiness, non-steer image validation and composer/queue-editor image controls MUST use host image limits (`image/png` and `image/jpeg`, up to 4 images, 5 MiB per image, 12 MiB total, 24,000,000 pixels per image), so clipboard paste, `+ -> Attach images`, the queue-edit attachment button, and backend admission (`Send`, `Queue`, `Edit`) behave consistently without raising `Images unavailable`.
- [ ] FRQ.04 (Decided under delegated authority): Entering `starting` on a reopened or cold-sent chat MUST clear prior-epoch capabilities so no stale models, slash commands, steering flags, or prior image limits are exposed as active controls during `starting`, while preserving any saved desired model selection as non-interactive status and preserving retained capabilities while the chat remains `released`.
- [ ] FRQ.05 (Decided under delegated authority): Newly discovered capabilities from the launching handle MUST NOT be exposed unfiltered during `starting`; they MUST be filtered against the live handle's supported interfaces and published atomically upon handle readiness.
- [ ] FRQ.06 (Decided under delegated authority): Backend steering permission (`can_steer`) MUST be true only when a turn is actively running (`working`) and acknowledged on a steer-capable handle, never during `starting`; during `starting`, the composer MUST never render `Steer` (only `Send` when idle or `Queue` when a turn is pending).
- [ ] FRQ.07 (Decided under delegated authority): While already in `starting`, resuming or auto-claiming a held or existing queue MUST wait until handle readiness discovers real model capabilities, rather than claiming prematurely against provisional host limits, while queue item editing and withdrawal remain permitted during `starting`.
- [ ] FRQ.08 (Decided under delegated authority): If a pending turn submitted during `starting` fails because startup fails or because the initialized backend/model rejects its images or enforces stricter image limits, the live handle (for post-discovery rejection) MUST be retained in `ready`, the UI MUST fetch the authoritative operation receipt immediately upon receiving the settled chat snapshot (without waiting for periodic polling), the user's text and attached images MUST be preserved for recovery (`Original message` and `Restore draft`), and restoring a draft with images onto a `failed` chat MUST NOT display a misleading `Images unavailable` alert while the composer is disabled.
- [ ] FRQ.09 (Decided under delegated authority): When the handle becomes ready and publishes real capabilities, if the next eligible queue group (head group) violates the discovered model's image budget or preserved encoded-overflow evidence, the queue MUST be placed in a persisted recovery pause (`paused`) with the overflow diagnostic preserved, without consuming members, splitting the head group, invalidating an active editor, or losing any queued text or images.

### Non-Functional Requirements

- [ ] NRQ.01 (Decided under delegated authority): Existing Web Workbench API schema contracts (`api/operator/main.tsp`) MUST remain unchanged without adding new endpoints or breaking existing fields.
- [ ] NRQ.02 (Decided under delegated authority): Existing `released` chat capabilities (retained model catalog, settings edits, and image validation before cold-send) MUST remain intact.

## Justification of Requirements

- `FRQ.01`, `FRQ.02` resolve PRM.02 / PRB.04 by presenting `Send ↵` for the first message on a `starting` chat, displaying it in the chat stream alongside startup progress, and switching to `Queue ↵` for subsequent messages.
- `FRQ.03`, `FRQ.08`, `FRQ.09` resolve PRM.01 / PRB.01–PRB.03 by applying provisional host image limits consistently across paste, `+ -> Attach images`, queue-edit paperclip, and backend admission during `starting`, while enforcing real model limits at dispatch/readiness with lossless, immediate recovery.
- `FRQ.04`, `FRQ.05`, `FRQ.06`, `FRQ.07` resolve PRM.03 / PRB.05–PRB.06 by clearing stale prior-epoch capabilities when entering `starting`, preventing unfiltered mid-startup capability flicker, tightening `CanSteer` to active `working` turns, and deferring queue resume/auto-claim until real capabilities are published.
- `NRQ.01`, `NRQ.02` preserve existing API contracts and `released`-chat workflows.

## Critical Scenarios

- SCN.01: **New chat paste and send during startup**
  - Actor: Web Workbench user.
  - Precondition: User creates a new managed chat; backend is in `starting` before capability discovery finishes.
  - Trigger: User opens `+` menu, pastes a PNG/JPEG screenshot (within host limits), types text, and clicks `Send ↵`.
  - Expected: `+` menu includes `Attach images`; no `Images unavailable` alert appears; submit button reads `Send ↵`; clicking `Send ↵` returns `202 Accepted`, clears the draft, displays the message bubble with image thumbnail and `Sending` badge in the chat stream alongside `Preparing <configuration>…`, switches the composer to `Queue ↵`, and dispatches the message once startup finishes.
- SCN.02: **Follow-up queueing and editing during startup**
  - Actor: Web Workbench user.
  - Precondition: Chat is in `starting` with a pending first turn (`delivery = preparing`).
  - Trigger: User attaches a host-valid image and submits a second message (`Queue ↵`), then opens that queued item for editing and pastes/attaches another host-valid image and saves.
  - Expected: Second message enters the `Queue` panel (no `409 Conflict`); queue editor shows the attachment paperclip and accepts both paste and file picking within host limits; composer shows `Queue ↵` (never `Steer ↵`).
- SCN.03: **Host image limit rejection during startup**
  - Actor: Web Workbench user.
  - Precondition: Chat is in `starting` before capability discovery finishes.
  - Trigger: User attaches an unsupported file type, more than 4 images, an image over 5 MiB, combined images over 12 MiB, or an image exceeding 24,000,000 pixels (or submits a mixed queue edit whose retained plus uploaded images exceed host limits).
  - Expected: Composer surfaces the specific host limit error before submission; direct API calls return `400 Bad Request` for invalid multipart uploads and `409 Conflict` when resolved retained-plus-new edit parts exceed host limits.
- SCN.04: **Post-discovery image rejection and lossless recovery**
  - Actor: Web Workbench user.
  - Precondition: User submits a first message with an image during `starting`; the backend initializes with a text-only active model (and optionally a vision-capable alternative model).
  - Trigger: Backend finishes startup and attempts dispatch.
  - Expected: Dispatch fails pre-write with the image budget error; handle is retained in `ready` with discovered models; chat transitions to `delivery = refused`; Web UI immediately (without polling delay) unlocks the composer, shows `The message was not delivered.` with technical details once, presents `Original message` (preserving text and image thumbnail) with `Restore draft` and `Dismiss`, and exposes the live model selector so the user can restore the draft and either remove the image or switch models.
- SCN.05: **Startup failure with pending first message and draft restoration**
  - Actor: Web Workbench user.
  - Precondition: User submits a first message with text and an image during `starting`.
  - Trigger: Backend launch fails (or times out), transitioning the chat to `failed` / `refused`.
  - Expected: Web UI immediately reconciles the pending operation, shows the failure notice and `Resume chat`, and offers `Original message` + `Restore draft`. Clicking `Restore draft` while `failed` restores text and image to the draft without displaying `Images unavailable`; clicking `Resume chat` re-enters `starting` with the restored draft ready to `Send ↵`.
- SCN.06: **Idle reopen clears stale capabilities (failed Web reopen and released API open)**
  - Actor: Web Workbench user (with global sending preference set to `Steer`) or Operator API caller.
  - Precondition: A previously ready chat (which had models and `steer: true` in its prior epoch) is `failed` (in Web UI) or `released` (via Operator API).
  - Trigger: User clicks `Resume chat` / `Retry launch` on a `failed` chat in Web Workbench, or caller invokes `POST /api/v1/web/tasks/{id}/open` on a `released` chat, entering `starting` without a pending turn.
  - Expected: During `starting`, `controls.models` is empty, `controls.steer` and `controls.can_steer` are `false`, `can_send` is `true`, `can_queue` is `false`, `controls.images` reflects host limits, composer shows `Send ↵` (not `Steer ↵` or `Queue ↵`), and model selector does not offer stale prior-epoch dropdown choices (displaying any saved desired selection only as non-interactive quiet text). When the new handle becomes ready, fresh handle-filtered capabilities appear atomically.
- SCN.06.1: **Released Web cold-send clears stale capabilities while transitioning to Queue**
  - Actor: Web Workbench user with global sending preference set to `Steer`.
  - Precondition: A previously ready chat (which had models and `steer: true` in its prior epoch) is `released`.
  - Trigger: User submits a direct message (`Send ↵`) from the `released` chat, entering `starting` with `delivery = preparing`.
  - Expected: During `starting`, prior-epoch `controls.models`, `controls.commands`, and `controls.steer` are cleared (`controls.steer: false`, `controls.can_steer: false`), `can_send` is `false`, `can_queue` is `true`, `controls.images` reflects host limits, any saved `desired` selection renders only as quiet non-interactive text, and composer shows `Queue ↵` (never `Steer ↵`).
- SCN.07: **Queued images and encoded overflow evaluated at readiness (with or without pending first turn)**
  - Actor: Web Workbench user.
  - Precondition: Chat enters `starting` with either (a) a pending text first turn plus a follow-up queued image, (b) an existing queued image (with or without an active queue edit), or (c) an unchanged queue previously rejected for encoded overflow on model `M` with no desired override.
  - Trigger: New handle becomes ready with a text-only or stricter model (cases a/b), or with the same default model `M` (case c).
  - Expected: During `starting`, the queue does not show a false `images unavailable` overflow and `Resume` stays unavailable; upon readiness, the head group is checked independently of claiming and placed into a persisted recovery pause (`paused: true`) without losing members, splitting the head group, or clearing an active editor's ownership (case a/b), and preserved encoded overflow for unchanged model `M` remains active until corrected or until a different real model is published (case c).
- SCN.08: **Released chat retains prior-epoch capabilities before reopen**
  - Actor: Web Workbench user.
  - Precondition: A chat with discovered capabilities transitions to `released`.
  - Trigger: User inspects controls, adjusts model/thinking settings, or validates images while `released`.
  - Expected: Retained capabilities remain available while `released`; only upon entering `starting` (via `Open` or cold-send) are prior-epoch capabilities cleared.
- NRQ.01: no scenario. Verified by existing OpenAPI contract test (`TestWebMonitorOpenAPIContract`) and absence of schema changes in `api/operator/main.tsp`.
- NRQ.02: covered by SCN.08.

## Open Questions

No open questions.

## Technical Supplement

No technical supplement needed.

## References

- [problem.md](problem.md) - ISS.40 problem statement and evidence.
- [ISS.19 problem statement](../web-cold-send-progress/problem.md) - Cold-send pending message and startup progress flow reused for starting-chat first sends.
- [ISS.39 problem statement](../web-starting-cancel-button/problem.md) - Starting-chat header stop/cancel behavior preserved unchanged.
