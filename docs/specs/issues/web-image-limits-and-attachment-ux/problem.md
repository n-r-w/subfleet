# ISS.41: Artificial host image limits and Web Workbench image attachment UI defects

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Host image limits**: Subfleet's hardcoded backend-independent upload bounds (`MaxImages = 4`, `MaxImageBytes = 5 MiB`, `MaxTotalBytes = 12 MiB`, `MaxPixels = 24,000,000`, `PNG`/`JPEG` only) enforced in `internal/domain/chat/images.go` and `internal/controller/web/upload.go`.
- **Transport / backend ceiling**: Real physical or protocol limits imposed by the underlying driver transport (for example, JSON-RPC / JSONL line framing) or the active backend/model.

## Context

Subfleet currently enforces arbitrary hardcoded image upload ceilings (`4` images, `5 MiB` per file, `24,000,000` pixels per image) across all managed backends, even though none of the drivers (`acp`, `codex`, `pi`) receive a 4-image ceiling from their backends and Subfleet is a single-owner local developer tool where anti-decompression-bomb pixel caps and artificial per-file ceilings add friction without protecting against a real threat. During visual inspection of attachment flows in Web Workbench, three related attachment UI polish defects were also observed.

## Observed Problem

- PRM.01: Image attachments are blocked by arbitrary hardcoded limits instead of actual physical, transport, or backend/model constraints.
  - PRB.01: A user attaching more than 4 screenshots (for example, 5 small screenshots well within transport size) is blocked by the artificial `MaxImages = 4` constant, even though all drivers (`acp`, `codex`, `pi`) simply hardcode `chat.MaxImages` rather than reporting a real model count limit.
  - PRB.02: A user attaching a single high-resolution screenshot larger than `5 MiB` or `24,000,000` pixels (for example, a full-page or retina capture) is rejected by `MaxImageBytes` / `MaxPixels` even when the payload fits within the actual transport frame.
  - PRB.03: The `12 MiB` combined payload cap is derived from Subfleet's internal `16 MiB` JSON-RPC / JSONL line buffer (`MaxRPCFrame` / `MaxFrameBytes`) with base64 overhead rather than being tied cleanly to actual transport/backend capabilities.
- PRM.02: Web Workbench attachment controls and error feedback have visual and consistency defects.
  - PRB.04: When an unsupported non-image file (for example, `anim.gif`) is pasted into the composer, the circular remove (`×`) button at `top: -6px; right: -6px` overlaps and obscures the filename chip (`anim[×]`), hiding the extension so the user cannot easily read which file failed validation.
  - PRB.05: The unsupported-format validation message displays raw MIME types (`Replace unsupported image. Choose image/png or image/jpeg.`) instead of user-facing format names (for example, `PNG or JPEG`).
  - PRB.06: The queue-item editor exposes image upload via a bare paperclip icon immediately adjacent to `Cancel`, whereas the composer directly below uses `+` -> `Attach images`, creating inconsistent affordances for the same action in adjacent stacked panels.

## Affected Audience

Web Workbench users attaching screenshots or multiple images to managed chats and editing queued messages with attachments.

## Evidence

- [internal/domain/chat/images.go](../../../../internal/domain/chat/images.go#L9-L17) defines hardcoded `MaxImages = 4`, `MaxImageBytes = 5 << 20`, `MaxTotalBytes = 12 << 20`, `MaxPixels = 24_000_000`, `PNG`, and `JPEG`.
- [internal/infra/driver/acp/controls.go](../../../../internal/infra/driver/acp/controls.go#L41-L51), [internal/infra/driver/codex/session/controls.go](../../../../internal/infra/driver/codex/session/controls.go#L89-L93), and [internal/infra/driver/pi/submission/managed_session.go](../../../../internal/infra/driver/pi/submission/managed_session.go#L299) all substitute `chat.MaxImages` rather than backend-reported counts; `MaxRPCFrame` / `MaxFrameBytes` are hardcoded to `16 MiB` in `acp`, `codex`, and `pi` framing packages.
- [internal/controller/web/upload.go](../../../../internal/controller/web/upload.go#L29-L202) enforces `maxUpload`, `MaxImages`, `MaxImageBytes`, `MaxTotalBytes`, and `MaxPixels` with full `image.Decode`.
- [web/src/styles.css](../../../../web/src/styles.css#L717-L734) positions `.sf-preview-remove.ant-btn` over the non-image fallback filename chip; observed visually in headless Chromium with `anim.gif`.
- [web/src/components/Attachments.tsx](../../../../web/src/components/Attachments.tsx#L284) formats the validation alert with `limits.media_types.join(' or ')`, outputting raw MIME strings.
- [web/src/components/Queue.tsx](../../../../web/src/components/Queue.tsx#L99-L124) renders `<PaperClipOutlined />` directly beside `Cancel` while [web/src/components/Composer.tsx](../../../../web/src/components/Composer.tsx#L207-L226) uses `+` -> `Attach images`.

## Impact

MEDIUM. Artificial limits block legitimate multi-screenshot and high-resolution screenshot workflows without real physical justification, and the attachment UI defects obscure failing filenames and expose raw MIME strings.

## Current State

- Uploads are capped at 4 PNG/JPEG images, 5 MiB per file, 12 MiB total, and 24,000,000 pixels per image regardless of actual physical/transport constraints.
- Non-image fallback chips are overlapped by their remove (`×`) button, format errors display raw MIME types, and queue-editor vs composer attachment controls use mismatched affordances without clear separation from `Cancel`.

## Desired State

- Image attachment bounds reflect only real physical, transport, or backend/model constraints instead of arbitrary hardcoded counts, per-file byte caps, or pixel caps.
- Unsupported attachment chips remain fully readable alongside their remove button, format validation errors use plain human-readable format names, and attachment controls across the composer and queue editor are visually clear and consistent.

## Problem Boundary

Managed chat image upload/capability limits across domain, Web controller, and managed drivers (`acp`, `codex`, `pi`), plus Web Workbench attachment chip layout, format validation copy, and queue-editor attachment affordance.

## Assumptions

No assumptions.

## Open Questions

- Which exact transport/memory bounds (and additional image formats such as WebP, if any) should serve as the real physical ceiling across HTTP upload, SQLite storage, and driver framing?
