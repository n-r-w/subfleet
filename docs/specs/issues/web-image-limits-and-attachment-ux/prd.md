# Idea: Remove artificial image attachment limits (ISS.41)

[Issue register](../issues.md) · [Problem statement](problem.md) · [Terms](terms.md) · [Technical solution](solution.md)

## Definitions

See [ISS.41: Terms](terms.md).

## Context and Problem

See [ISS.41: Artificial limits on image attachments](problem.md). Subfleet currently imposes fixed host limits (`4` images, `5 MiB` per file, `12 MiB` combined, `24` megapixels, PNG/JPEG only), `16 MiB` outbound frame thresholds across drivers, and a `2000 px` Pi steering guard independently of what each backend and model actually supports.

Primary-source verification of the supported backends established what each tool actually reports or requires:

- **Pi (`1.12.0`):** Reports per-model image support via `input` (`"image"`) and optional model-specific count limits (`inputLimits.images.maxPerMessage`, `inputLimits.images.maxPerRequest`) as well as downstream provider `inputLimits.maxRequestBytes`. Its RPC JSONL reader has no line-size ceiling. Pi natively accepts `image/png`, `image/jpeg`, `image/gif`, and `image/webp`, converts other raster formats via Photon (which can emit PNG or JPEG after resize), and automatically resizes oversized images on both ordinary prompts and steering before calling the model provider. When Pi cannot convert or resize an image (for example, SVG), Pi omits the image block, appends a `[Image omitted: ...]` notice to the user message, and still acknowledges the RPC as started/queued. Because Pi resizes images before building the provider HTTP request, raw RPC bytes do not establish a violation of `maxRequestBytes` when images are attached.
- **Codex (`0.179.0`):** Reports per-model image support via `model/list` `inputModalities` (`"image"`). Both `turn/start` and `turn/steer` accept `image` (`data:` URI with media type) and `localImage` parts. Codex publishes no numeric count, byte, pixel, or format limits in discovery.
- **ACP / Antigravity ACP (`1.6.5`):** Reports session-level image support via `initialize` `agentCapabilities.promptCapabilities.image` (boolean). `session/prompt` accepts `ImageContent` blocks with arbitrary `image/*` `mimeType` and base64 `data`. ACP publishes no numeric count, byte, pixel, or format limits in discovery.

## Goal

Eliminate all artificial Subfleet image restrictions across upload, startup, queue editing, steering, and delivery so that users can attach any number, size, resolution, and image format not ruled out by a known constraint of the selected tool, while still receiving upfront explanations for known tool constraints, honest diagnostics when a tool omits an attachment, and original tool errors on backend rejection.

## Affected Scenarios

- Attaching more than four images to a single message or across a grouped queue turn on a model that allows it (or publishes no count cap).
- Attaching full-page or high-resolution screenshots larger than `5 MiB`, `24` megapixels, or `2000 px` on ordinary send, queue, and steering (including Pi steering).
- Attaching multiple screenshots whose combined size exceeds `12 MiB` (or `16 MiB` base64-encoded).
- Attaching images in formats beyond PNG and JPEG (such as WebP, GIF, BMP, AVIF, HEIC, HEIF, TIFF, or SVG) and viewing or downloading them in Web Workbench.
- Staging images in an idle starting chat and queuing follow-up images behind a cold-start preparing turn before capability discovery finishes, then revalidating against discovered capabilities before dispatch.
- Switching between vision models with different published limits or to a text-only model while drafting, steering, or holding queued messages.
- Upgrading an existing Subfleet database containing released vision chats, queued image messages, and stored PNG/JPEG blobs.

## Scope and Non-Scope

**In scope:**
- Shared domain capability and validation model separating image support from optional tool-reported limits.
- Driver capability reporting, outbound request validation, Pi omission diagnostic reporting, and Pi steering delivery correlation for Pi, Codex, generic ACP, and Antigravity ACP.
- HTTP multipart upload validation, attachment persistence of media types, forward SQLite migration of persisted blob media types and saved capability snapshots, and image serving endpoint.
- Operator/Web API contract for image capabilities, image metadata, and image serving.
- Web Workbench file picker filter, attachment preview/viewer/download behavior, and pre-submission validation messages within existing composer and queue controls.

**Out of scope:**
- Visual redesign of attachment tiles, composer chrome, or queue-editor layout (tracked in [RM21](../../features/web-workbench-visual-rebuild/problem.md)).
- Changing chat lifecycle eligibility rules for Send during startup, Steer-vs-Queue routing, or pending steering lists (tracked in [ISS.51](../web-outgoing-messages/prd.md)).
- Automatic client-side or daemon-side image resizing, recompression, or format conversion.
- Automatic splitting of oversized queued message groups.
- Non-image file attachments (for example, PDF or plain text documents in the image slot).

## Requirements

### Functional Requirements

- [ ] **FRQ.01** *(Decided under delegated authority)*: **Separate image support from numeric limits.** For every managed backend, image support for a model and operation is represented independently of any numeric ceiling. An unpublished limit does not disable images and does not apply a fallback count, byte, pixel, or dimension cap.
- [ ] **FRQ.02** *(Decided under delegated authority)*: **No artificial count, size, pixel, or transport caps.** Subfleet imposes no fixed ceiling on image count, per-image byte size, combined byte size, pixel count, pixel dimensions, or outbound driver frame size on ordinary send, queue, queue edit, or steering across Pi, Codex, generic ACP, and Antigravity ACP.
- [ ] **FRQ.03** *(Decided under delegated authority)*: **Apply only genuine published tool constraints.** When a backend reports per-model count limits (`max_per_message`, `max_per_request` in Pi), Subfleet preserves the full reported values without clamping them to a lower host default, advertises them for the relevant model and operation, enforces `max_per_message` and `max_per_request` on single messages and flattened grouped requests, and leaves omitted limits unbounded. Subfleet does not pre-reject image-bearing Pi prompts using downstream post-resize `maxRequestBytes`.
- [ ] **FRQ.04** *(Decided under delegated authority)*: **Accept image formats without forced conversion.** Upload handling accepts any non-empty image file (`image/*`) without restricting to PNG or JPEG, preserving original bytes and the canonical detected media type (or valid non-conflicting claimed `image/*` type for opaque binary inputs) through storage, native driver dispatch, and Web Workbench image retrieval. When bytes are recognized as a concrete image format (including APNG normalized to `image/png`), the canonical detected image type governs rather than rejecting unusual browser image labels. Empty files, clearly non-image files (including non-SVG XML even when mentioning `<svg` in a comment or child element), opaque binary payloads spoofing a strictly recognized image format, malformed `Content-Type` headers, and corrupted or truncated headers of locally inspected raster formats (`PNG`, `JPEG`, `GIF`) are rejected before admission; deeper format or payload validation is left to the selected tool.
- [ ] **FRQ.05** *(Decided under delegated authority)*: **Unrestricted provisional startup and live revalidation.** While a chat is starting before capability discovery completes (`revision == 0`), non-steering capabilities advertise image support with no artificial limits (allowing unbounded drafting when idle and unbounded queuing whenever queuing is permitted, such as behind a cold-start preparing turn), while steering image support remains unavailable until discovery confirms it. Existing Send/Queue lifecycle permissions remain unchanged. Once discovery finishes (or when model/capabilities change), pending turns, queued groups, and dispatch revalidate strictly against discovered capabilities without host fallbacks.
- [ ] **FRQ.06** *(Decided under delegated authority)*: **Preserve retain-only queue edits and operation-specific model scoping.** Ordinary `Send` and `Queue` operations validate against the desired (otherwise effective) model; true `Steer` operations validate against the effective model only. Editing an ordinary queued message to keep, reorder, or remove retained images succeeds without upload approval even after switching to a narrower or text-only model, while adding new uploads validates the complete resulting attachment set against the target model's current limits. Clearing an image overflow diagnostic does not silently release an independent recovery pause.
- [ ] **FRQ.07** *(Decided under delegated authority)*: **Pi steering accepts normalized images without an artificial dimension cap.** Pi steering does not reject images above `2000 px`, `5 MiB`, or outside PNG/JPEG. When Pi resizes or converts steered images during delivery (including format changes to PNG or JPEG and images whose original dimensions were not locally decoded), Subfleet correlates Pi's ordered normalization evidence and delivered image block attributes with the original submission to confirm delivery, while continuing to treat unexplained payload changes or ambiguous attribution as uncertain.
- [ ] **FRQ.08** *(Decided under delegated authority)*: **Web Workbench pre-submission feedback, previews, and retrieval.** The attachment picker accepts `image/*` whenever images are supported. Pre-submission validation blocks only unavailable image support, published count violations (naming the published per-message or per-request limit), empty files, and clearly non-image files (treating empty or `application/octet-stream` client MIME as unknown for server inspection). Browser previews attempt inline image display for `image/*` and unknown-MIME local files and include a slide in the lightbox only after its image successfully loads. Valid files that the browser cannot natively decode (including empty-type files whose format the browser cannot infer locally) display the unavailable-preview tile with filename and remove control without blocking submission, do not appear as broken slides in the lightbox, and remain downloadable directly from stored tiles. Local active-document or unknown-MIME `blob:` previews (such as SVG, including parameterized MIME strings) are not opened as top-level browser documents outside the server's sandbox policy.
- [ ] **FRQ.09** *(Decided under delegated authority)*: **Preserve original backend errors and tool-generated omissions.** When a backend or model rejects an image attachment at submission, Subfleet preserves and surfaces the tool's original error diagnostic rather than masking it or silently dropping images. When Pi accepts an RPC but omits an attachment with its own omission notice during delivery (ordinary prompt including verified skill expansion, or steer), Subfleet surfaces Pi's original omission diagnostic via an attempt diagnostic (for ordinary prompts, without replaying the started turn) or an ordered action-scoped `uncertain` outcome carrying Pi's omission notice (for steer, reflecting that partial message content entered the reply so retry carries duplicate-work risk, while keeping the active turn and handle healthy without retiring the session or marking full delivery).

### Non-Functional Requirements

- [ ] **NRQ.01** *(Decided under delegated authority)*: **Bounded memory on large-dimension uploads.** Upload header inspection for high-resolution images uses header-only metadata parsing rather than allocating full decoded pixel buffers.
- [ ] **NRQ.02** *(Decided under delegated authority)*: **Safe serving and seamless state upgrade.** Serving persisted message images returns each image's recorded media type with `X-Content-Type-Options: nosniff` and a sandboxed `Content-Security-Policy` so active content (such as inline scripts in SVG) cannot execute in the Workbench origin. Upgrading an existing Subfleet database preserves stored PNG/JPEG retrieval, converts persisted positive legacy image support on released/saved chats into supported snapshots with unknown ceilings (without fabricating old caps), and clears obsolete legacy encoded-overflow blocks without auto-resuming held queues.

## Justification of Requirements

- `FRQ.01`, `FRQ.02`, `FRQ.03` close `PRB.01`, `PRB.02`, and `PRB.03` by decoupling support from limits, removing all Subfleet host/framing caps (`4`, `5 MiB`, `12 MiB`, `16 MiB`, `24 MP`), and passing through genuine published Pi limits unclamped.
- `FRQ.04`, `FRQ.08`, `NRQ.02` close `PRB.07` by accepting, storing, dispatching, previewing, downloading, and safely serving arbitrary `image/*` formats without forced conversion while preserving saved state across upgrades.
- `FRQ.05`, `FRQ.06`, `FRQ.09` fulfill the problem boundary across startup, queue edits, retained images, model changes, Pi omissions, and original tool-error passthrough without colliding with `ISS.51` lifecycle ownership.
- `FRQ.07`, `NRQ.01` close the Pi steering `2000 px` artificial guard cleanly for both known-dimension and unknown-dimension normalized images and prevent OOM when uploading large full-page screenshots (`PRB.02`).

## Critical Scenarios

- **FRQ.01 / FRQ.02 (Many screenshots and large aggregate payload):**
  - *Actor:* Web Workbench user on Codex, ACP, or Pi (with a vision model publishing no count cap or a cap above 4, such as `maxPerMessage: 20`).
  - *Pre-condition:* Chat is ready on an image-capable model.
  - *Trigger:* User attaches 5 PNG/WebP screenshots whose individual sizes exceed `5 MiB` (or a high-resolution image exceeding `24` megapixels) and whose combined size exceeds `12 MiB` (and `16 MiB` base64-encoded), then submits via Send, Queue, or Steer.
  - *Expected:* Composer allows selection and submission with no artificial warning; HTTP upload accepts the multipart body; driver transmits all attachments in order without local frame-size rejection; stored images are retrievable via the image endpoint with exact bytes and media type.
- **FRQ.03 (Published Pi count limits preserved unclamped and enforced on single message and group):**
  - *Actor:* Web Workbench user on Pi.
  - *Pre-condition:* Model A reports `maxPerMessage: 20`; Model B reports `maxPerRequest: 2`; Model C reports `input: ["text"]`.
  - *Trigger:* (a) On Model A, user attaches 5 images -> accepted; attaches 21 images -> UI and admission reject explaining the 20-per-message limit. (b) On Model B, user queues two messages with 2 images each -> individual appends succeed, combined group of 4 pauses Queue with per-request overflow explaining maximum 2 images per request. (c) On Model C, Attach images is hidden and attaching/submitting images is rejected as unavailable.
  - *Expected:* Each constraint applies strictly to the model that published it; switching back from Model B to Model A clears overflow without trimming images or silently releasing an independent recovery pause.
- **FRQ.04 / NRQ.02 (Diverse formats accepted and safely served; invalid inputs rejected; v032 upgrade):**
  - *Actor:* Web Workbench user and daemon upgrading from schema v032.
  - *Pre-condition:* Chat supports images; separately, an existing v032 database holds a released vision chat, a text-only model entry, a pending queued image group, a pause, legacy `EncodedOverflow`, and legacy PNG/JPEG blobs.
  - *Trigger:* (a) User uploads valid WebP, GIF, BMP, APNG (with `image/png` header), PNG with an unusual browser image label (such as `image/jpeg`), HEIC/AVIF, SVG (including leading comments, XML declaration, or omitted browser `File.type`), and an opaque binary file with a valid non-conflicting `image/*` header; separately uploads plain text, non-SVG XML (`<?xml ...?><doc><svg/></doc>` and `<doc><!-- <svg/> --></doc>`) claiming `image/svg+xml`, an empty 0-byte file, a PNG with a corrupted header, random opaque bytes claiming `image/png`, and text claiming `image/png`. (b) Daemon starts against the v032 database.
  - *Expected:* (a) Valid images are accepted, persisted with canonical `media_type`, dispatched verbatim, and served with matching `Content-Type`, `X-Content-Type-Options: nosniff`, and sandbox CSP; invalid uploads return HTTP 400 on `images` without admission. (b) Upgraded released vision chat retains image support with unknown ceilings before reopen, clears obsolete `EncodedOverflow` while preserving recovery pause and edit holds, serves legacy PNG/JPEG blobs accurately, and revalidates strictly upon rediscovery.
- **FRQ.05 (Unbounded provisional startup vs lifecycle permissions and discovery revalidation):**
  - *Actor:* Web Workbench user.
  - *Pre-condition:* (a) Brand-new idle chat held in `starting` (`revision == 0`); (b) Released chat reopened via cold Send, held in `starting` + `preparing` (`revision == 0`).
  - *Trigger:* In (a), inspect controls and stage 5 images in composer (Send and Queue remain governed by existing lifecycle rules). In (b), queue 5 images (including WebP) behind the preparing cold Send before discovery completes; then release discovery reporting (1) vision model with no count cap, (2) vision model with `maxPerRequest: 2`, or (3) text-only model.
  - *Expected:* Startup advertises `images: {}` and omits `steer_images`; (b) admits all 5 queued images with no premature backend writes. After discovery: (1) dispatches cleanly; (2) pauses Queue with per-request overflow; (3) rejects/pauses with images-unavailable overflow.
- **FRQ.06 (Retain-only queue edit and desired-vs-effective scoping):**
  - *Actor:* Web Workbench user with a queued message holding 5 images, and an active turn on a vision `effective` model with a text-only `desired` model selected.
  - *Pre-condition:* Active turn supports Steer with images on `effective`; `desired` is text-only or `maxPerMessage: 2`.
  - *Trigger:* User edits the queued message to remove 3 images (retaining 2) without uploading new files, then saves; separately attempts to add a 3rd new upload under `maxPerMessage: 2`; separately steers the active turn with an image while `desired` is text-only.
  - *Expected:* Retain-only edit succeeds; adding an upload over `maxPerMessage: 2` is rejected; true Steer uses `effective` image support independently of `desired`.
- **FRQ.07 (Pi steering with normalized images vs unexplained mismatch):**
  - *Actor:* Web Workbench user steering an active Pi turn.
  - *Pre-condition:* Pi turn is streaming on an image-capable model.
  - *Trigger:* (a) User steers with a `3000×1500` PNG, a large BMP (converted to JPEG and resized), an oversized WebP (unknown source dimensions), and a mixed `2000×100` BMP (converted without resize) followed by a `3000×150` WebP (resized to `2000×100`) alongside an unchanged neighbor image; Pi emits `queue_update` and `message_start` with its deterministic ordered hints and transformed blocks. (b) In negative checks, peer mutates image bytes without matching hints, reuses a hint, or emits a mismatched target MIME.
  - *Expected:* (a) Subfleet sends each steer without `2000 px` refusal and confirms delivery; (b) Subfleet marks each negative case uncertain without false confirmation.
- **FRQ.08 (Browser preview, viewer isolation, download, and validation):**
  - *Actor:* Web Workbench user.
  - *Pre-condition:* Chat supports images (`controls.images` present).
  - *Trigger:* User attaches a WebP image, a PNG with `application/octet-stream` type, a valid `image/heic` file (unpreviewable in Chromium), a local SVG (including parameterized `image/svg+xml;charset=utf-8`), and a `text/plain` file; after sending a mixed WebP + HEIC message, user inspects history while the HEIC image load is delayed/failed, opens the lightbox on WebP, steps through slides, and downloads the stored HEIC.
  - *Expected:* WebP and generic-typed PNG render thumbnails and lightbox once loaded; local and stored HEIC show unavailable-preview tiles without blocking submission and never enter lightbox slides (neither while pending nor after failing); stored unavailable HEIC offers direct download; local SVG previews safely without an open-in-new-tab document link; `text/plain` blocks submission with a pre-submission alert until removed.
- **FRQ.09 (Original backend errors and Pi silent omission surfaced):**
  - *Actor:* Web Workbench user.
  - *Pre-condition:* Subfleet has no published limit ruling out the attachment.
  - *Trigger:* (a) Backend returns an error rejecting an image format or payload size. (b) Controlled Pi peer accepts an ordinary grouped prompt, a verified `/skill:...` prompt, or a steer (immediately followed by settlement or during Stop drain) containing an SVG alongside a PNG, echoes the user message with the SVG block omitted and Pi's `[Image omitted: ...]` notice, then answers normally. (c) Control: user quotes `[Image omitted: ...]` as literal prompt text (plain or skill arguments) while all attached images are echoed intact.
  - *Expected:* (a) User sees the backend's original error diagnostic. (b) Ordinary and skill prompts record Pi's omission notice as an attempt diagnostic visible in Workbench without replaying the turn; steer resolves in stream order as `uncertain` carrying Pi's omission notice (reflecting partial consumption without claiming full delivery or safe non-delivery) while keeping the active turn and handle healthy (no handle retirement, no `SteeringDelivered`). (c) Control produces no spurious omission diagnostic.
- **NRQ.01 (Large-dimension image header decode):**
  - *Actor:* HTTP upload handler receiving a valid `10000×10000` (100 MP) PNG.
  - *Pre-condition:* Upload middleware and `decodeImage` process the multipart body.
  - *Trigger:* Request is uploaded to Send, Queue, or Edit.
  - *Expected:* Upload succeeds using header-only `image.DecodeConfig` without full pixel decoding or pixel-cap rejection.

## Open Questions

None. The research question from [problem.md](problem.md#open-questions) is answered above from installed Pi `1.12.0`, Codex `0.179.0`, and ACP specification / Antigravity `1.6.5` sources.

## References

- [ISS.41 problem statement](problem.md)
- [ISS.51 outgoing messages requirements](../web-outgoing-messages/prd.md)
- [RM21 visual rebuild specification](../../features/web-workbench-visual-rebuild/prd.md)
- [Web Workbench specification](../../features/web-workbench/prd.md)
