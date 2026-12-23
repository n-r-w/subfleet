# ISS.41: Artificial host image limits

[Issue register](../issues.md)

*(Scope note: Web Workbench attachment tile layout, MIME validation copy, and queue-editor UI defects originally listed as `PRM.02` / `PRB.04`–`PRB.06` have been consolidated into [`RM21`: Web Workbench unified visual interface rebuild](../../features/web-workbench-visual-rebuild/problem.md). This issue tracks only the remaining backend and driver host image limits.)*

## Key definitions and abbreviations

- **Host image limits**: Subfleet's hardcoded backend-independent upload bounds (`MaxImages = 4`, `MaxImageBytes = 5 MiB`, `MaxTotalBytes = 12 MiB`, `MaxPixels = 24,000,000`, `PNG`/`JPEG` only) enforced in `internal/domain/chat/images.go` and `internal/controller/web/upload.go`.
- **Transport / backend ceiling**: Real physical or protocol limits imposed by the underlying driver transport (for example, JSON-RPC / JSONL line framing) or the active backend/model.

## Context

Subfleet currently enforces arbitrary hardcoded image upload ceilings (`4` images, `5 MiB` per file, `24,000,000` pixels per image) across all managed backends, even though none of the drivers (`acp`, `codex`, `pi`) receive a 4-image ceiling from their backends and Subfleet is a single-owner local developer tool where anti-decompression-bomb pixel caps and artificial per-file ceilings add friction without protecting against a real threat.

## Observed Problem

- PRM.01: Image attachments are blocked by arbitrary hardcoded limits instead of actual physical, transport, or backend/model constraints.
  - PRB.01: A user attaching more than 4 screenshots (for example, 5 small screenshots well within transport size) is blocked by the artificial `MaxImages = 4` constant, even though all drivers (`acp`, `codex`, `pi`) simply hardcode `chat.MaxImages` rather than reporting a real model count limit.
  - PRB.02: A user attaching a single high-resolution screenshot larger than `5 MiB` or `24,000,000` pixels (for example, a full-page or retina capture) is rejected by `MaxImageBytes` / `MaxPixels` even when the payload fits within the actual transport frame.
  - PRB.03: The `12 MiB` combined payload cap is derived from Subfleet's internal `16 MiB` JSON-RPC / JSONL line buffer (`MaxRPCFrame` / `MaxFrameBytes`) with base64 overhead rather than being tied cleanly to actual transport/backend capabilities.

## Affected Audience

Web Workbench users attaching screenshots or multiple images to managed chats.

## Evidence

- [internal/domain/chat/images.go](../../../../internal/domain/chat/images.go#L9-L17) defines hardcoded `MaxImages = 4`, `MaxImageBytes = 5 << 20`, `MaxTotalBytes = 12 << 20`, `MaxPixels = 24_000_000`, `PNG`, and `JPEG`.
- [internal/infra/driver/acp/controls.go](../../../../internal/infra/driver/acp/controls.go#L41-L51), [internal/infra/driver/codex/session/controls.go](../../../../internal/infra/driver/codex/session/controls.go#L89-L93), and [internal/infra/driver/pi/submission/managed_session.go](../../../../internal/infra/driver/pi/submission/managed_session.go#L299) all substitute `chat.MaxImages` rather than backend-reported counts; `MaxRPCFrame` / `MaxFrameBytes` are hardcoded to `16 MiB` in `acp`, `codex`, and `pi` framing packages.
- [internal/controller/web/upload.go](../../../../internal/controller/web/upload.go#L29-L202) enforces `maxUpload`, `MaxImages`, `MaxImageBytes`, `MaxTotalBytes`, and `MaxPixels` with full `image.Decode`.

## Impact

MEDIUM. Artificial limits block legitimate multi-screenshot and high-resolution screenshot workflows without real physical justification.

## Current State

- Uploads are capped at 4 PNG/JPEG images, 5 MiB per file, 12 MiB total, and 24,000,000 pixels per image regardless of actual physical/transport constraints.

## Desired State

- Image attachment bounds reflect only real physical, transport, or backend/model constraints instead of arbitrary hardcoded counts, per-file byte caps, or pixel caps.

## Problem Boundary

Managed chat image upload/capability limits across domain, Web controller, and managed drivers (`acp`, `codex`, `pi`). Visual attachment tiles, validation copy, and queue-editor UI are tracked separately in [web-workbench-visual-rebuild/problem.md](../../features/web-workbench-visual-rebuild/problem.md).

## Assumptions

No assumptions.

## Open Questions

- Which exact transport/memory bounds (and additional image formats such as WebP, if any) should serve as the real physical ceiling across HTTP upload, SQLite storage, and driver framing?
