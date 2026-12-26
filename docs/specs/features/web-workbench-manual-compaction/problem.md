# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

- **Manual context compaction**: An operator-initiated backend operation that summarizes and shrinks the active model context of the current managed chat in place without starting a new chat or erasing Subfleet history.
- **Managed chat**: A Web Workbench conversation operated directly through Subfleet rather than observed passively from an external CLI.

## Context

Operators use Web Workbench to run extended multi-turn engineering sessions across managed assistants (Pi, Codex, and ACP Antigravity). With context window usage telemetry visible in the composer (`RM25`), operators can see when a managed chat is filling up toward its model limit, but they still cannot manually trigger native context compaction from Web Workbench.

## Observed Problem

- **PRM.01**: Operators running long managed chats in Web Workbench have no safe way to manually free up model context in place, forcing them either to wait for unscheduled auto-compaction, risk degraded or failing turns, or abandon the current chat and lose conversational continuity.
  - **PRB.01**: No manual compaction action in Web Workbench. An operator sees the context usage ring approach capacity (for example, `82%`) and wants to compact before sending a large follow-up prompt or attachment. Web Workbench exposes neither a `/compact` slash command nor a compaction control inside the `Context window` popover.
  - **PRB.02**: Unsafe fallback when typing `/compact`. An operator accustomed to native CLIs types `/compact` into the composer or a queued message. Because Subfleet does not handle `/compact` as a dedicated native compaction action, typing it can submit `/compact` as an ordinary prompt to the model or fail unpredictably instead of invoking native compaction.
  - **PRB.03**: Cannot schedule compaction ahead of queued follow-ups while the assistant is busy. An operator working in an active managed chat notices high context usage while the assistant is still replying and already has (or wants to queue) follow-up instructions. Existing standalone commands require an idle chat, and normal turn settlement immediately dispatches queued messages before an operator can compact between turns.

## Affected Audience

- Operators running interactive managed chats in Web Workbench on backends that support native context compaction (Pi, Codex, and ACP Antigravity).

## Evidence

- [docs/roadmap.md](../../../roadmap.md#rm42implemented-manual-context-compaction-in-web-workbench) defines `RM42` along with approved dark and light UI previews ([dark](../../../artefacts/manual-compaction/dark.png), [light](../../../artefacts/manual-compaction/light.png)).
- Installed managed backends expose native in-place compaction mechanisms: Pi RPC provides `compact`, Codex app-server provides `thread/compact/start`, and Antigravity ACP provides native bare `/compact`.
- Current Web Workbench controls only support idle-only generic standalone commands, immediately claim queued messages upon turn settlement, and provide no compaction affordance in the slash menu or `Context window` popover.

## Impact

- **HIGH (Operator productivity and session continuity)**: Operators cannot proactively reclaim context headroom in place while preserving chat history, active workflows, and subagent links, and risk accidental ordinary prompt submission when typing `/compact`.
- **MEDIUM (Workflow interruption during busy turns)**: Without deferred busy scheduling, operators must wait for the current reply to finish and pause or manually hold queued messages before compacting.

## Current State

- Web Workbench displays context usage via the composer ring and read-only `Context window` popover, but provides no manual compaction capability, API action, slash command, or pointer trigger.
- Typing `/compact` is not protected from ordinary prompt submission, and no managed driver invokes native compaction on operator request.

## Desired State

On every managed backend that supports native compaction, operators can compact the current managed chat either via `/compact` in the slash menu (immediate, no confirmation) or via the `Compact context` icon button and anchored confirmation inside the `Context window` popover, both when idle and while the assistant is replying (running after the current reply and before queued messages), while preserving chat history, active workflow, and subagent links, never sending `/compact` as an ordinary prompt, and updating the usage ring when fresh usage arrives.

## Problem Boundary

- Covers manual context compaction for managed chats in Web Workbench across Subfleet's managed backends (Pi, Codex, and ACP).
- Excludes external (read-only) sessions, delegated subagent views, terminal-only `tmux` drivers, automatic compaction policy changes, custom compaction prompt arguments, and backends without verified native compaction support (such as `acp` generic).

## Assumptions

- Backends that do not have a verified native compaction protocol (for example, arbitrary generic ACP agents) should not expose compaction controls rather than guessing or sending `/compact` as ordinary text.
- Reopening an idle-released managed chat on demand when the operator triggers compaction matches how direct message sending already hides internal handle release.

## Open Questions

No open questions.
