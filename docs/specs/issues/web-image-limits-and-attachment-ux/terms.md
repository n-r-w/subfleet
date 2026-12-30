# ISS.41: Terms

[Problem statement](problem.md) · [Requirements](prd.md) · [Technical solution](solution.md)

- **Artificial limit**: A restriction on attachment count, byte size, pixel count, dimensions, or image format imposed by Subfleet without a corresponding tool constraint. A Subfleet buffer or framing constant is not evidence of a tool constraint.
- **Image support**: The boolean fact that a model, session, or operation accepts image attachments, independent of whether any numeric or format ceiling is known.
- **Per-message constraint**: A tool-reported maximum number of images accepted within a single message.
- **Per-request constraint**: A tool-reported maximum number of images accepted across one backend request, including a grouped turn that combines multiple queued messages.
- **Provisional startup budget**: The temporary attachment availability advertised for non-steering input while a newly started chat is still discovering live backend capabilities, imposing no artificial limits until discovery completes.
- **Retained image**: An image already stored by Subfleet on an existing queued message and referenced by its part identifier during a queue edit rather than re-uploaded.
- **Tool constraint**: A restriction actually documented or reported by the selected backend, model, operation, or transport protocol, applied only where that tool imposes it.
- **Unpublished limit**: A constraint dimension that a backend or model does not report; it indicates that Subfleet imposes no cap on that dimension rather than that images are unsupported.
