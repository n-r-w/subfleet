# ISS.41: Artificial limits on image attachments

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Tool constraint**: A restriction imposed by the selected backend, model, operation, or transport protocol. It applies only where that tool imposes it.
- **Artificial limit**: A restriction imposed by Subfleet without a corresponding tool constraint. A Subfleet buffer size is not evidence of a protocol limit.

## Context

Web Workbench users attach images to messages across different backends. A tool can support images without publishing a maximum count, size, or resolution. Knowing that images are supported and knowing the limits on them are separate facts.

## Observed Problem

- PRM.01: Subfleet rejects attachments before the selected tool can accept them, even when no known tool constraint rules them out.
  - PRB.01: A user attaches five small screenshots to explain one failure. Subfleet blocks the fifth even if the model accepts more than four, forcing the user to split the evidence across messages.
  - PRB.02: A user attaches a full-page screenshot. Subfleet rejects it above 5 MiB or 24 million pixels, forcing the user to resize or crop it even when the tool accepts the original.
  - PRB.03: A user attaches several screenshots that together exceed 12 MiB. Subfleet rejects the set regardless of how the selected tool transmits images or what request size it accepts.
  - PRB.07: A user has an image in a format other than PNG or JPEG. Subfleet requires conversion even if the selected tool accepts that format directly.

## Affected Audience

Web Workbench users sending, steering, queuing, or editing managed chat messages with images.

## Evidence

- The shared [session capabilities](../../../../internal/domain/chat/controls.go#L120-L128) and [image budget](../../../../internal/domain/chat/images.go#L34-L53) already carry model counts, a session byte budget, and steering support. The budget requires positive numeric limits to represent available images and caps them at Subfleet defaults.
- [Pi](../../../../internal/infra/driver/pi/submission/managed_session.go#L360-L372) reads model limits per message and per request, but starts at four and can only reduce that number. [ACP](../../../../internal/infra/driver/acp/controls.go#L41-L52) and [Codex](../../../../internal/infra/driver/codex/session/controls.go#L216) also use the shared count when reporting image support.
- [Chat validation](../../../../internal/domain/chat/images.go) and [Web upload handling](../../../../internal/controller/web/upload.go) enforce host restrictions independently of the selected tool. [Startup](../../../../internal/domain/chat/images.go#L84-L101) also uses fixed limits before capabilities arrive.

## Impact

MEDIUM. Users lose context or image detail, spend time converting files, or cannot submit an otherwise valid message.

## Current State

Subfleet applies the same baseline restrictions across backends. A backend can narrow some limits but cannot express image support without a numeric ceiling or allow attachments beyond the baseline.

## Desired State

Subfleet imposes no artificial attachment restrictions. One shared capability contract lets each backend describe image support and only the constraints that actually apply to its models and operations. A known violation is explained before submission. An unpublished limit does not mean images are unsupported and does not trigger a fallback cap. If the tool rejects the message, the user sees its original error.

## Problem Boundary

This covers the complete message from attachment selection and upload through startup, queue edits, and delivery, including retained images and changes of model. A per-request constraint applies to the actual request, not indiscriminately to every message or backend. Attachment layout, validation copy, and queue-editor visual defects are tracked in [RM21](../../features/web-workbench-visual-rebuild/problem.md).

## Assumptions

No assumptions about individual tools' unpublished limits or supported formats.

## Open Questions

Which constraints do the supported tools document or report for each model, operation, and request? This determines which rejections Subfleet can explain in advance and which only the tool can determine at submission.
