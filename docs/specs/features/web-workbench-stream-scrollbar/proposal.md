# RM29 Proposal: History-Wide Consistent Stream Scrollbar and Scrubber

## Overview

Replace the jumping native viewport scrollbar on paginated Web Workbench streams (Main Chat, External Session, and Subagent Detail) with a consistent history-wide custom scrollbar/scrubber whose thumb position and scale reflect the full committed conversation rather than only the currently loaded page window.

## Planned Scope

1. **Index-backed pagination counts:** Extend `GetTask` and `GetSessionDetail` pagination responses with lightweight index-backed position counts (records before, within, and after the returned window) without scanning `payload_json` or projecting unloaded pages.
2. **Custom overlay scrollbar/scrubber:** Hide the native stream scrollbar (`scrollbar-width: none`) and render a slim custom overlay scrollbar/scrubber whose thumb tracks overall history position smoothly across page prepends and appends without jumping or abruptly shrinking, optionally supporting click/drag seeking to arbitrary history positions.

## Open Questions

Superseded by the [requirements](prd.md) and [technical solution](solution.md). Click and drag navigation are required.
