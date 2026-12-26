# RM34 Proposal: Remaining Subscription Quota Display for Codex and Antigravity

## Overview

Collect and display remaining subscription quota for configured Codex and Antigravity backends in Web Workbench, surfacing quota data through backend-specific driver/profile capabilities and the Operator API.

## Constraints

- Keep quota retrieval strictly within each backend's standard CLI or protocol surface.
- Never access, read, copy, mount, or pass Antigravity authentication tokens outside standard `agy` invocations.

## Open Questions

Formal requirements (`problem.md`, `terms.md`, `prd.md`, `solution.md`) and UI design have not yet been authored.
