# RM42 Proposal: Manual Context Compaction in Web Workbench

## Overview

Let users free up context in the current managed chat on every backend that supports native compaction. Preserve chat history, the active workflow, and links to subagents. If the orchestrator is busy, run compaction after the current reply and before queued messages. Never send `/compact` as an ordinary prompt.

## Approved Interaction Design

- **Command:** List `/compact` in the slash menu. Submitting it runs the action without confirmation. Neither typing nor submitting the command opens the context popover.
- **Pointer:** Hovering over or tapping the usage ring opens `Context window`, not compaction. Add a `Compact context` icon button (`CompressOutlined`) to the right of the title. Clicking it opens a [confirmation anchored to the icon](../../../guidelines/ui-controls-and-navigation.md#keep-confirmations-close-to-the-trigger) above it (`Popconfirm`, `topRight`). Keep the usage popover open while the pointer moves to the buttons.
- **Confirmation:** Use the same `Compact context?` prompt for idle and busy chats, with `The assistant may forget some details.` and `Cancel` / `Compact`. Omit queue and timing details. Only `Compact` requests compaction and closes both popovers.
- **Result:** Update the ring when fresh usage is available without opening or reopening either popover.

## Design Assets

- Approved dark theme design: [dark.png](dark.png)
- Approved light theme design: [light.png](light.png)

## Status

Superseded historical proposal for `RM42`; see the implemented specifications in [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), and [solution.md](solution.md).
